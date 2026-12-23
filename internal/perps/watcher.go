package perps

import (
	"context"
	"errors"
	"log"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"supplydemand/internal/rsi"
	"supplydemand/internal/zones"
)

type Asset struct {
	Instrument
	Price   float64
	Candles []Candle
	Fine    []Candle
	Daily   []Candle
	Moves   []float64
	Zones   []float64
	Series  rsi.Series
	Err     string

	dailyDue time.Time
}

const day = 24 * time.Hour

var MoveWindows = []time.Duration{time.Hour, 4 * time.Hour, 12 * time.Hour, day, 7 * day, 14 * day, 30 * day, 91 * day, 182 * day, 365 * day, 730 * day}

const (
	fineHistory   = 7*day + time.Hour
	dailyRefresh  = 12 * time.Hour
	dailyRetry    = time.Hour
	dailyMaxDrift = 0.25
)

type Snapshot struct {
	Assets    []Asset
	UpdatedAt time.Time
	Params    rsi.Params
	Err       string
}

type CandleStore interface {
	LoadCandles(id int, since time.Time) ([]Candle, error)
	SaveCandles(id int, candles []Candle, keepFrom time.Time) error
	PruneCandles(keep []int) error
}

type Config struct {
	Store      CandleStore
	Client     *Client
	Params     rsi.Params
	Symbols    []string
	Categories []string
	Refresh    time.Duration
	Pacing     time.Duration
	History    int
	Daily      func(symbol string) ([]Candle, error)
	OnUpdate   func(Snapshot)
}

type Watcher struct {
	cfg  Config
	mu   sync.RWMutex
	snap Snapshot
}

func NewWatcher(cfg Config) *Watcher {
	if cfg.Client == nil {
		cfg.Client = NewClient()
	}
	if cfg.Refresh <= 0 {
		cfg.Refresh = 10 * time.Minute
	}
	return &Watcher{cfg: cfg, snap: Snapshot{Params: cfg.Params}}
}

func (w *Watcher) Snapshot() Snapshot {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.snap
}

func (w *Watcher) Run(ctx context.Context) {
	for {
		w.refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.cfg.Refresh):
		}
	}
}

func (w *Watcher) wanted(in Instrument) bool {
	if in.Close {
		return false
	}
	if len(w.cfg.Symbols) == 0 && len(w.cfg.Categories) == 0 {
		return true
	}
	if slices.ContainsFunc(w.cfg.Categories, func(c string) bool { return strings.EqualFold(c, in.Category) }) {
		return true
	}
	return slices.ContainsFunc(w.cfg.Symbols, func(s string) bool {
		return strings.EqualFold(s, in.Name()) || strings.EqualFold(s, in.Base) || strings.EqualFold(s, in.Symbol)
	})
}

func (w *Watcher) refresh(ctx context.Context) {
	instruments, err := w.cfg.Client.Instruments(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("perps: listing instruments: %v", err)
			w.mu.Lock()
			w.snap.Err = err.Error()
			w.mu.Unlock()
		}
		return
	}
	tickers, err := w.cfg.Client.Tickers(ctx)
	if err != nil && ctx.Err() == nil {
		log.Printf("perps: loading tickers: %v", err)
	}

	prev := map[int]Asset{}
	for _, a := range w.Snapshot().Assets {
		prev[a.ID] = a
	}

	now := time.Now()
	since := time.Unix(0, 0).UTC()
	if w.cfg.History > 0 {
		since = now.Add(-time.Duration(w.cfg.History) * Interval)
	}
	var assets []Asset
	for _, in := range instruments {
		if !w.wanted(in) {
			continue
		}
		a := Asset{Instrument: in}
		if t, ok := tickers[in.ID]; ok {
			a.Price = parse(t.MarkPrice)
		}
		cached := prev[in.ID].Candles
		cold := len(cached) == 0
		if cold && w.cfg.Store != nil {
			if stored, err := w.cfg.Store.LoadCandles(in.ID, since); err != nil {
				log.Printf("perps: loading cached candles for %s: %v", in.Name(), err)
			} else {
				cached = stored
			}
		}
		var backfill []Candle
		if cold && len(cached) > 0 && cached[0].Time.After(since.Add(Interval)) {
			older, err := w.cfg.Client.CandlesBetween(ctx, in.ID, since, cached[0].Time)
			if err != nil && ctx.Err() == nil {
				log.Printf("perps: backfilling older candles for %s: %v", in.Name(), err)
			}
			backfill = older
		}
		from := since
		if n := len(cached); n > 0 {
			from = cached[n-1].Time
		}
		fetched, err := w.cfg.Client.Candles(ctx, in.ID, from)
		candles := mergeCandles(since, backfill, cached, fetched)
		if err == nil && len(candles) == 0 {
			err = errNoCandles
		}
		a.Fine = w.fineCandles(ctx, in, prev[in.ID].Fine, now)
		a.Daily, a.dailyDue = w.dailyCandles(in, prev[in.ID], now)
		if ctx.Err() != nil {
			return
		}
		if err == nil && w.cfg.Store != nil {
			if saveErr := w.cfg.Store.SaveCandles(in.ID, append(backfill, fetched...), since); saveErr != nil {
				log.Printf("perps: caching candles for %s: %v", in.Name(), saveErr)
			}
		}
		if err != nil {
			log.Printf("perps: candles for %s: %v", in.Name(), err)
			old := prev[in.ID]
			old.Instrument, old.Err = in, err.Error()
			if a.Price != 0 {
				old.Price = a.Price
			}
			assets = append(assets, old)
		} else {
			assets = append(assets, Evaluate(a, candles, w.cfg.Params, now))
		}
		if w.cfg.Pacing > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(w.cfg.Pacing):
			}
		}
	}

	if w.cfg.Store != nil {
		keep := make([]int, len(assets))
		for i, a := range assets {
			keep[i] = a.ID
		}
		if err := w.cfg.Store.PruneCandles(keep); err != nil {
			log.Printf("perps: pruning cached candles: %v", err)
		}
	}

	snap := Snapshot{Assets: assets, UpdatedAt: now, Params: w.cfg.Params}
	w.mu.Lock()
	w.snap = snap
	w.mu.Unlock()
	if w.cfg.OnUpdate != nil {
		w.cfg.OnUpdate(snap)
	}
}

func (w *Watcher) fineCandles(ctx context.Context, in Instrument, cached []Candle, now time.Time) []Candle {
	since := now.Add(-fineHistory)
	from := since
	if n := len(cached); n > 0 && cached[n-1].Time.After(since) {
		from = cached[n-1].Time
	}
	fetched, err := w.cfg.Client.FineCandles(ctx, in.ID, from)
	if err != nil && ctx.Err() == nil {
		log.Printf("perps: 15m candles for %s: %v", in.Name(), err)
	}
	return mergeCandles(since, cached, fetched)
}

func (w *Watcher) dailyCandles(in Instrument, prev Asset, now time.Time) ([]Candle, time.Time) {
	symbol := in.dailySymbol()
	if w.cfg.Daily == nil || symbol == "" || now.Before(prev.dailyDue) {
		return prev.Daily, prev.dailyDue
	}
	daily, err := w.cfg.Daily(symbol)
	if err != nil {
		log.Printf("perps: daily history for %s: %v", in.Name(), err)
		return prev.Daily, now.Add(dailyRetry)
	}
	return daily, now.Add(dailyRefresh)
}

var errNoCandles = errors.New("no candles returned")

func mergeCandles(since time.Time, lists ...[]Candle) []Candle {
	byTime := map[int64]Candle{}
	for _, list := range lists {
		for _, c := range list {
			if !c.Time.Before(since) {
				byTime[c.Time.UnixMilli()] = c
			}
		}
	}
	out := make([]Candle, 0, len(byTime))
	for _, c := range byTime {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Candle) int { return a.Time.Compare(b.Time) })
	return out
}

func Evaluate(a Asset, candles []Candle, p rsi.Params, now time.Time) Asset {
	a.Candles = candles
	closes := make([]float64, len(candles))
	for i, c := range candles {
		closes[i] = c.Close
	}
	if n := len(candles); n > 0 && a.Price > 0 && candles[n-1].Time.Add(Interval).After(now) {
		closes[len(closes)-1] = a.Price
	}
	a.Series = rsi.EvaluateSeries(closes, p)
	if a.Price == 0 && len(candles) > 0 {
		a.Price = candles[len(candles)-1].Close
	}
	a.Moves = make([]float64, len(MoveWindows))
	a.Zones = make([]float64, len(MoveWindows))
	for i, window := range MoveWindows {
		a.Moves[i], a.Zones[i] = readWindow(a, window, now)
	}
	return a
}

func readWindow(a Asset, window time.Duration, now time.Time) (move, zone float64) {
	at := now.Add(-window)
	candles, interval := a.Fine, fineInterval
	past := priceAt(candles, interval, at)
	if past == 0 && window >= Interval {
		candles, interval = a.Candles, Interval
		past = priceAt(candles, interval, at)
	}
	if past == 0 && window >= day && sameAsset(a) {
		candles, interval = a.Daily, 0
		past = priceAt(candles, interval, at)
	}
	if past == 0 || a.Price == 0 {
		return math.NaN(), math.NaN()
	}
	low, high := min(past, a.Price), max(past, a.Price)
	for _, c := range slices.Backward(candles) {
		if !c.Time.Add(interval).After(at) {
			break
		}
		low, high = min(low, c.Low), max(high, c.High)
	}
	return (a.Price/past - 1) * 100, zones.Position(low, high, a.Price)
}

func (a Asset) DailyBars() []Candle {
	if !sameAsset(a) {
		return nil
	}
	return a.Daily
}

func sameAsset(a Asset) bool {
	n := len(a.Daily)
	return n > 0 && a.Price > 0 && math.Abs(a.Daily[n-1].Close/a.Price-1) <= dailyMaxDrift
}

func priceAt(candles []Candle, interval time.Duration, at time.Time) float64 {
	i, found := slices.BinarySearchFunc(candles, at, func(c Candle, t time.Time) int { return c.Time.Compare(t) })
	if !found {
		i--
	}
	if i < 0 {
		return 0
	}
	if candles[i].Time.Add(interval).After(at) {
		return candles[i].Open
	}
	return candles[i].Close
}

func Finite(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

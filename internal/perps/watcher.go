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
)

type Asset struct {
	Instrument
	Price       float64
	FundingRate float64
	Candles     []Candle
	Closed      rsi.Signal
	Live        rsi.Signal
	RSI         []float64
	RSIMA       []float64
	LastClosed  time.Time
	Err         string
}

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
	if cfg.History <= 0 {
		cfg.History = 300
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
	since := now.Add(-time.Duration(w.cfg.History) * Interval)
	var assets []Asset
	for _, in := range instruments {
		if !w.wanted(in) {
			continue
		}
		a := Asset{Instrument: in}
		if t, ok := tickers[in.ID]; ok {
			a.Price = parse(t.MarkPrice)
			a.FundingRate = parse(t.FundingRate)
		}
		cached := prev[in.ID].Candles
		if len(cached) == 0 && w.cfg.Store != nil {
			if stored, err := w.cfg.Store.LoadCandles(in.ID, since); err != nil {
				log.Printf("perps: loading cached candles for %s: %v", in.Name(), err)
			} else {
				cached = stored
			}
		}
		from := since
		if n := len(cached); n > 0 {
			from = cached[n-1].Time
		}
		fetched, err := w.cfg.Client.Candles(ctx, in.ID, from)
		candles := mergeCandles(cached, fetched, since)
		if err == nil && len(candles) == 0 {
			err = errNoCandles
		}
		if ctx.Err() != nil {
			return
		}
		if err == nil && w.cfg.Store != nil {
			if saveErr := w.cfg.Store.SaveCandles(in.ID, fetched, since); saveErr != nil {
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

var errNoCandles = errors.New("no candles returned")

func mergeCandles(cached, fetched []Candle, since time.Time) []Candle {
	out := make([]Candle, 0, len(cached)+len(fetched))
	for _, c := range cached {
		if c.Time.Before(since) {
			continue
		}
		if len(fetched) > 0 && !c.Time.Before(fetched[0].Time) {
			break
		}
		out = append(out, c)
	}
	return append(out, fetched...)
}

func Evaluate(a Asset, candles []Candle, p rsi.Params, now time.Time) Asset {
	a.Candles = candles
	closedCount := len(candles)
	for closedCount > 0 && candles[closedCount-1].Time.Add(Interval).After(now) {
		closedCount--
	}
	closes := make([]float64, len(candles))
	for i, c := range candles {
		closes[i] = c.Close
	}
	if closedCount < len(closes) && a.Price > 0 {
		closes[len(closes)-1] = a.Price
	}
	if closedCount > 0 {
		a.LastClosed = candles[closedCount-1].Time
	}
	series := rsi.EvaluateSeries(closes, closedCount, p)
	a.Closed, a.Live, a.RSI, a.RSIMA = series.Closed, series.Live, series.RSI, series.RSIMA
	if a.Price == 0 && len(candles) > 0 {
		a.Price = candles[len(candles)-1].Close
	}
	return a
}

func Finite(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

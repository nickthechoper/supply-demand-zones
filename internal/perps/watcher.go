package perps

import (
	"context"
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

type Config struct {
	Client   *Client
	Params   rsi.Params
	Symbols  []string
	Refresh  time.Duration
	Pacing   time.Duration
	History  int
	OnUpdate func(Snapshot)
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
	if len(w.cfg.Symbols) == 0 {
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
		candles, err := w.cfg.Client.Candles(ctx, in.ID, since)
		if ctx.Err() != nil {
			return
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

	snap := Snapshot{Assets: assets, UpdatedAt: now, Params: w.cfg.Params}
	w.mu.Lock()
	w.snap = snap
	w.mu.Unlock()
	if w.cfg.OnUpdate != nil {
		w.cfg.OnUpdate(snap)
	}
}

func Evaluate(a Asset, candles []Candle, p rsi.Params, now time.Time) Asset {
	a.Candles = candles
	closed := candles
	for len(closed) > 0 && closed[len(closed)-1].Time.Add(Interval).After(now) {
		closed = closed[:len(closed)-1]
	}
	closes := make([]float64, len(closed))
	for i, c := range closed {
		closes[i] = c.Close
	}
	a.Closed = rsi.Evaluate(closes, p)
	if len(closed) > 0 {
		a.LastClosed = closed[len(closed)-1].Time
	}

	live := closes
	if len(candles) > len(closed) {
		live = append(slices.Clone(closes), candles[len(candles)-1].Close)
	}
	if a.Price > 0 && len(live) > 0 && len(candles) > len(closed) {
		live[len(live)-1] = a.Price
	}
	a.Live = rsi.Evaluate(live, p)
	a.RSI = rsi.Compute(live, p.Period)
	a.RSIMA = rsi.SMA(a.RSI, p.MAPeriod)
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

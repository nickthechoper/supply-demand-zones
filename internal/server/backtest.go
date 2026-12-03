package server

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"supplydemand/internal/backtest"
	"supplydemand/internal/perps"
	"supplydemand/internal/rsi"
)

const (
	backtestStockBars = 1000
	backtestCacheTTL  = 5 * time.Minute
	backtestMaxTrades = 1000
)

type backtestAssetDTO struct {
	Name  string         `json:"name"`
	Title string         `json:"title,omitempty"`
	Stats backtest.Stats `json:"stats"`
	Open  int            `json:"open"`
}

type backtestResponse struct {
	Market    string             `json:"market"`
	Hold      int                `json:"hold"`
	HoldLabel string             `json:"holdLabel"`
	FeePct    float64            `json:"feePct"`
	Stake     float64            `json:"stake"`
	Params    rsi.Params         `json:"params"`
	From      *int64             `json:"from"`
	To        *int64             `json:"to"`
	Assets    int                `json:"assets"`
	Summary   backtest.Summary   `json:"summary"`
	PerAsset  []backtestAssetDTO `json:"perAsset"`
	Trades    []backtest.Trade   `json:"trades"`
	Truncated bool               `json:"truncated"`
	Error     string             `json:"error,omitempty"`
}

type backtestCache struct {
	mu      sync.Mutex
	entries map[string]backtestCacheEntry
}

type backtestCacheEntry struct {
	at   time.Time
	resp backtestResponse
}

type backtestInput struct {
	name, title string
	bars        []backtest.Bar
}

func holdLabel(market string, hold int) string {
	if market == "stocks" {
		if hold == 1 {
			return "1 trading day"
		}
		return fmt.Sprintf("%d trading days", hold)
	}
	hours := hold * int(perps.Interval/time.Hour)
	if hours%24 == 0 {
		if hours == 24 {
			return "1 day"
		}
		return fmt.Sprintf("%d days", hours/24)
	}
	return fmt.Sprintf("%dh", hours)
}

func queryFloat(r *http.Request, key string, def, lo, hi float64) float64 {
	v, err := strconv.ParseFloat(r.URL.Query().Get(key), 64)
	if err != nil || v < lo || v > hi {
		return def
	}
	return v
}

func (s *Server) perpsBacktestInputs() ([]backtestInput, rsi.Params, string) {
	if s.config.Perps == nil {
		return nil, rsi.Params{}, "perps watcher is disabled"
	}
	snap := s.config.Perps.Snapshot()
	if snap.UpdatedAt.IsZero() {
		return nil, snap.Params, "Polymarket perps are still loading, try again in a minute"
	}
	now := time.Now()
	var inputs []backtestInput
	for _, a := range snap.Assets {
		var bars []backtest.Bar
		for _, c := range a.Candles {
			if c.Time.Add(perps.Interval).After(now) {
				break
			}
			bars = append(bars, backtest.Bar{Time: c.Time, Close: c.Close})
		}
		inputs = append(inputs, backtestInput{name: a.Name(), bars: bars})
	}
	return inputs, snap.Params, ""
}

func (s *Server) stocksBacktestInputs() ([]backtestInput, rsi.Params, string) {
	infos, err := s.store.ListSymbolInfo()
	if err != nil {
		return nil, s.config.StockRSI, err.Error()
	}
	onPerps := s.perpNames()
	now := time.Now()
	var inputs []backtestInput
	for _, info := range infos {
		if onPerps[strings.ToUpper(info.Symbol)] {
			continue
		}
		stored, err := s.store.LatestBars(info.Symbol, backtestStockBars)
		if err != nil {
			continue
		}
		if n := len(stored); n > 0 && now.Before(stored[n-1].Time.Add(stockSessionAfter)) {
			stored = stored[:n-1]
		}
		bars := make([]backtest.Bar, len(stored))
		for i, b := range stored {
			bars[i] = backtest.Bar{Time: b.Time, Close: b.Close}
		}
		inputs = append(inputs, backtestInput{name: info.Symbol, title: info.Name, bars: bars})
	}
	return inputs, s.config.StockRSI, ""
}

func (s *Server) handleBacktest(w http.ResponseWriter, r *http.Request) {
	market := r.URL.Query().Get("market")
	if market != "stocks" {
		market = "perps"
	}
	defHold := 6.0
	if market == "stocks" {
		defHold = 1
	}
	hold := int(queryFloat(r, "hold", defHold, 1, 100))
	fee := queryFloat(r, "fee", 0, 0, 5)
	stake := queryFloat(r, "stake", 100, 1, 1e9)

	key := fmt.Sprintf("%s|%d|%g|%g", market, hold, fee, stake)
	s.backtests.mu.Lock()
	defer s.backtests.mu.Unlock()
	if e, ok := s.backtests.entries[key]; ok && time.Since(e.at) < backtestCacheTTL {
		writeJSON(w, "/api/backtest", e.resp)
		return
	}

	var inputs []backtestInput
	var p rsi.Params
	var errMsg string
	if market == "stocks" {
		inputs, p, errMsg = s.stocksBacktestInputs()
	} else {
		inputs, p, errMsg = s.perpsBacktestInputs()
	}
	resp := backtestResponse{
		Market:    market,
		Hold:      hold,
		HoldLabel: holdLabel(market, hold),
		FeePct:    fee,
		Stake:     stake,
		Params:    p,
		Error:     errMsg,
		PerAsset:  []backtestAssetDTO{},
		Trades:    []backtest.Trade{},
	}
	if errMsg != "" {
		writeJSON(w, "/api/backtest", resp)
		return
	}

	var all []backtest.Trade
	var from, to time.Time
	for _, in := range inputs {
		if len(in.bars) == 0 {
			continue
		}
		resp.Assets++
		if from.IsZero() || in.bars[0].Time.Before(from) {
			from = in.bars[0].Time
		}
		if last := in.bars[len(in.bars)-1].Time; last.After(to) {
			to = last
		}
		trades := backtest.Trades(in.name, in.bars, p, hold, fee)
		if len(trades) == 0 {
			continue
		}
		sum := backtest.Summarize(trades, stake)
		resp.PerAsset = append(resp.PerAsset, backtestAssetDTO{Name: in.name, Title: in.title, Stats: sum.All, Open: sum.OpenTrades})
		all = append(all, trades...)
	}
	resp.From, resp.To = unixPtr(from), unixPtr(to)
	resp.Summary = backtest.Summarize(all, stake)
	sort.Slice(resp.PerAsset, func(i, j int) bool { return resp.PerAsset[i].Stats.PnL > resp.PerAsset[j].Stats.PnL })
	sort.SliceStable(all, func(i, j int) bool { return all[i].EntryTime.After(all[j].EntryTime) })
	if len(all) > backtestMaxTrades {
		all, resp.Truncated = all[:backtestMaxTrades], true
	}
	resp.Trades = all

	if s.backtests.entries == nil {
		s.backtests.entries = map[string]backtestCacheEntry{}
	}
	s.backtests.entries[key] = backtestCacheEntry{at: time.Now(), resp: resp}
	writeJSON(w, "/api/backtest", resp)
}

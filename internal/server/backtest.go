package server

import (
	"fmt"
	"hash/fnv"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"supplydemand/internal/backtest"
	"supplydemand/internal/perps"
	"supplydemand/internal/rsi"
	"supplydemand/internal/setups"
	"supplydemand/internal/shortvol"
	"supplydemand/internal/yahoo"
	"supplydemand/internal/zones"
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
	Market     string                    `json:"market"`
	Signal     string                    `json:"signal"`
	Single     bool                      `json:"single"`
	BySignal   map[string]backtest.Stats `json:"bySignal"`
	Hold       int                       `json:"hold"`
	HoldLabel  string                    `json:"holdLabel"`
	FeePct     float64                   `json:"feePct"`
	Stake      float64                   `json:"stake"`
	ShortSpike float64                   `json:"shortSpikePts"`
	Params     rsi.Params                `json:"params"`
	RunAt      *int64                    `json:"runAt"`
	From       *int64                    `json:"from"`
	To         *int64                    `json:"to"`
	Assets     int                       `json:"assets"`
	Summary    backtest.Summary          `json:"summary"`
	PerAsset   []backtestAssetDTO        `json:"perAsset"`
	Trades     []backtest.Trade          `json:"trades"`
	Checks     *backtest.Checks          `json:"checks,omitempty"`
	Truncated  bool                      `json:"truncated"`
	Error      string                    `json:"error,omitempty"`
}

type stockInputCache struct {
	mu      sync.Mutex
	entries map[string]stockInputEntry
}

type stockInputEntry struct {
	barsKey, shortsKey string
	stored             []yahoo.Bar
	shorts             []shortvol.Day
}

type signalCache struct {
	mu      sync.Mutex
	entries map[string]signalCacheEntry
}

type backtestCache struct {
	mu      sync.Mutex
	entries map[string]backtestCacheEntry
}

type backtestCacheEntry struct {
	at       time.Time
	params   rsi.Params
	err      string
	assets   int
	from, to time.Time
	titles   map[string]string
	trades   []backtest.Trade
	forward  map[string]backtest.Forward
	covered  int
}

type backtestInput struct {
	id          int
	funding     backtest.Funding
	name, title string
	bars        []backtest.Bar
	shorts      []shortvol.Day
}

var backtestSignals = map[string][]string{
	"perps":  {"long", "both"},
	"stocks": {"rsi", "demand", "shorts", "all"},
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
			bars = append(bars, backtest.Bar{Time: c.Time, High: c.High, Low: c.Low, Close: c.Close, Volume: c.Volume})
		}
		in := backtestInput{id: a.ID, name: a.Name(), bars: bars}
		if times, rates, err := s.store.FundingRates(a.ID); err == nil {
			in.funding = backtest.NewFunding(times, rates)
		}
		inputs = append(inputs, in)
	}
	return inputs, snap.Params, ""
}

func (s *Server) stocksBacktestInputs(shorts bool) ([]backtestInput, rsi.Params, string) {
	infos, err := s.store.ListSymbolInfo()
	if err != nil {
		return nil, s.config.StockRSI, err.Error()
	}
	markers, err := s.store.DataMarkers()
	if err != nil {
		return nil, s.config.StockRSI, err.Error()
	}
	onPerps := s.perpNames()
	now := time.Now()
	s.stockInputs.mu.Lock()
	defer s.stockInputs.mu.Unlock()
	if s.stockInputs.entries == nil {
		s.stockInputs.entries = map[string]stockInputEntry{}
	}
	var inputs []backtestInput
	for _, info := range infos {
		if onPerps[strings.ToUpper(info.Symbol)] {
			continue
		}
		mark := markers[info.Symbol]
		cached := s.stockInputs.entries[info.Symbol]
		if cached.stored == nil || cached.barsKey != mark.Bars {
			stored, err := s.store.LatestBars(info.Symbol, backtestStockBars)
			if err != nil {
				continue
			}
			cached.stored, cached.barsKey = stored, mark.Bars
		}
		if shorts && cached.shortsKey != "s"+mark.Shorts {
			cached.shorts, cached.shortsKey = nil, "s"+mark.Shorts
			if days, err := s.store.ShortVolume(info.Symbol, backtestStockBars+shortvol.Baseline); err == nil {
				cached.shorts = days
			}
		}
		s.stockInputs.entries[info.Symbol] = cached
		stored := cached.stored
		if n := len(stored); n > 0 && now.Before(stored[n-1].Time.Add(setups.SessionLength)) {
			stored = stored[:n-1]
		}
		bars := make([]backtest.Bar, len(stored))
		for i, b := range stored {
			bars[i] = backtest.Bar{Time: b.Time, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume}
		}
		in := backtestInput{name: info.Symbol, title: info.Name, bars: bars}
		if shorts {
			in.shorts = cached.shorts
		}
		inputs = append(inputs, in)
	}
	return inputs, s.config.StockRSI, ""
}

type signalCacheEntry struct {
	key     string
	entries []backtest.Entry
}

func signalKinds(market, signal string) []string {
	switch {
	case market == "perps" && signal == "both":
		return []string{"rsi-both"}
	case market == "perps":
		return []string{"rsi-long"}
	case signal == "running":
		return []string{"rsi", "demand"}
	case signal == "all":
		return []string{"rsi", "demand", "shorts"}
	}
	return []string{signal}
}

func inputKey(kind string, in backtestInput) string {
	key := fmt.Sprintf("%d", len(in.bars))
	if n := len(in.bars); n > 0 {
		last := in.bars[n-1]
		key += fmt.Sprintf("|%d|%g", last.Time.Unix(), last.Close)
	}
	if n := len(in.shorts); kind == "shorts" && n > 0 {
		key += fmt.Sprintf("|s%d|%s|%s", n, in.shorts[0].Date, in.shorts[n-1].Date)
	}
	return key
}

func (s *Server) entries(market, signal string, in backtestInput, p rsi.Params) []backtest.Entry {
	var out []backtest.Entry
	for _, kind := range signalKinds(market, signal) {
		key := inputKey(kind, in)
		cacheKey := market + "|" + kind + "|" + in.name
		s.signals.mu.Lock()
		cached, ok := s.signals.entries[cacheKey]
		s.signals.mu.Unlock()
		if !ok || cached.key != key {
			cached = signalCacheEntry{key: key, entries: s.kindEntries(kind, in, p)}
			s.signals.mu.Lock()
			if s.signals.entries == nil {
				s.signals.entries = map[string]signalCacheEntry{}
			}
			s.signals.entries[cacheKey] = cached
			s.signals.mu.Unlock()
		}
		out = append(out, cached.entries...)
	}
	return out
}

func (s *Server) kindEntries(kind string, in backtestInput, p rsi.Params) []backtest.Entry {
	if kind == "rsi-long" || kind == "rsi-both" {
		return backtest.RSIEntries(backtest.Closes(in.bars), p, kind == "rsi-both")
	}
	var out []backtest.Entry
	if kind == "rsi" {
		for _, e := range backtest.RSIEntries(backtest.Closes(in.bars), p, false) {
			e.Signal = "rsi"
			out = append(out, e)
		}
		return out
	}
	sbars := make([]setups.Bar, len(in.bars))
	for i, b := range in.bars {
		sbars[i] = setups.Bar(b)
	}
	switch kind {
	case "demand":
		deep := setups.DeepDemand(sbars, setups.ZoneParams{
			Lookback: s.config.Lookback,
			Zones:    zones.Params{ThresholdPct: s.config.ThresholdPct, Resolution: s.config.Resolution},
			Depth:    s.config.DeepDemand,
		})
		reason := fmt.Sprintf("Closed in the bottom %.0f%% of its demand zone", s.config.DeepDemand*100)
		for _, e := range backtest.EdgeEntries(deep, func(int) string { return reason }) {
			e.Signal = "demand"
			out = append(out, e)
		}
	case "shorts":
		if len(in.shorts) == 0 {
			return nil
		}
		trapped, detail := setups.TrappedShorts(sbars, in.shorts, s.config.ShortSpike)
		for _, e := range backtest.EdgeEntries(trapped, func(i int) string { return detail[i].Reason() }) {
			e.Signal = "shorts"
			out = append(out, e)
		}
	}
	return out
}

func (s *Server) handleBacktest(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	market := q.Get("market")
	if market != "stocks" {
		market = "perps"
	}
	signal := q.Get("signal")
	if !slices.Contains(backtestSignals[market], signal) {
		signal = backtestSignals[market][0]
	}
	single := q.Get("single") != "0"
	defHold := 6.0
	if market == "stocks" {
		defHold = 20
	}
	hold := int(queryFloat(r, "hold", defHold, 1, 100))
	fee := queryFloat(r, "fee", 0, 0, 5)
	stake := queryFloat(r, "stake", 100, 1, 1e9)

	run := s.backtestRun(market, signal, single, hold)
	resp := backtestResponse{
		Market:     market,
		Signal:     signal,
		Single:     single,
		BySignal:   map[string]backtest.Stats{},
		Hold:       hold,
		HoldLabel:  holdLabel(market, hold),
		FeePct:     fee,
		Stake:      stake,
		ShortSpike: s.config.ShortSpike,
		Params:     run.params,
		Error:      run.err,
		PerAsset:   []backtestAssetDTO{},
		Trades:     []backtest.Trade{},
	}
	if run.err != "" {
		writeJSON(w, "/api/backtest", resp)
		return
	}
	resp.RunAt, resp.From, resp.To, resp.Assets = unixPtr(run.at), unixPtr(run.from), unixPtr(run.to), run.assets

	all := make([]backtest.Trade, len(run.trades))
	byAsset := map[string][]backtest.Trade{}
	groups := map[string][]backtest.Trade{}
	var order []string
	for i, t := range run.trades {
		t.ReturnPct -= 2 * fee
		all[i] = t
		if _, seen := byAsset[t.Asset]; !seen {
			order = append(order, t.Asset)
		}
		byAsset[t.Asset] = append(byAsset[t.Asset], t)
		groups[t.Signal] = append(groups[t.Signal], t)
	}
	for _, name := range order {
		sum := backtest.Summarize(byAsset[name], stake)
		resp.PerAsset = append(resp.PerAsset, backtestAssetDTO{Name: name, Title: run.titles[name], Stats: sum.All, Open: sum.OpenTrades})
	}
	resp.Summary = backtest.Summarize(all, stake)
	for sig, ts := range groups {
		resp.BySignal[sig] = backtest.Summarize(ts, stake).All
	}
	sort.Slice(resp.PerAsset, func(i, j int) bool { return resp.PerAsset[i].Stats.PnL > resp.PerAsset[j].Stats.PnL })
	sort.SliceStable(all, func(i, j int) bool { return all[i].EntryTime.After(all[j].EntryTime) })
	if len(all) > backtestMaxTrades {
		all, resp.Truncated = all[:backtestMaxTrades], true
	}
	resp.Trades = all
	resp.Checks = s.backtestChecks(market, signal, single, hold, fee, run)
	writeJSON(w, "/api/backtest", resp)
}

func (s *Server) backtestRun(market, signal string, single bool, hold int) backtestCacheEntry {
	key := fmt.Sprintf("%s|%s|%t|%d", market, signal, single, hold)
	s.backtests.mu.Lock()
	defer s.backtests.mu.Unlock()
	if e, ok := s.backtests.entries[key]; ok && time.Since(e.at) < backtestCacheTTL {
		return e
	}

	var inputs []backtestInput
	var run backtestCacheEntry
	perpsReady := market != "stocks" || s.config.Perps == nil || !s.config.Perps.Snapshot().UpdatedAt.IsZero()
	if market == "stocks" {
		inputs, run.params, run.err = s.stocksBacktestInputs(signal == "shorts" || signal == "all")
	} else {
		inputs, run.params, run.err = s.perpsBacktestInputs()
	}
	if run.err != "" {
		return run
	}
	run.titles = map[string]string{}
	run.forward = map[string]backtest.Forward{}
	for _, in := range inputs {
		if len(in.bars) == 0 {
			continue
		}
		run.assets++
		if run.from.IsZero() || in.bars[0].Time.Before(run.from) {
			run.from = in.bars[0].Time
		}
		if last := in.bars[len(in.bars)-1].Time; last.After(run.to) {
			run.to = last
		}
		trades := backtest.Run(in.name, "rsi", in.bars, s.entries(market, signal, in, run.params), hold, 0, single)
		if market == "perps" {
			for i := range trades {
				t := &trades[i]
				paid := in.funding.Sum(t.EntryTime.Add(perps.Interval), t.ExitTime.Add(perps.Interval)) * 100
				if t.Side == rsi.Short {
					paid = -paid
				}
				t.FundingPct = paid
				t.ReturnPct -= paid
				if in.funding.Covers(t.EntryTime) {
					run.covered++
				}
			}
		}
		if len(trades) > 0 {
			run.forward[in.name] = backtest.ForwardReturns(in.bars, hold, in.funding, perps.Interval)
		}
		if len(trades) > 0 && in.title != "" {
			run.titles[in.name] = in.title
		}
		run.trades = append(run.trades, trades...)
	}
	run.at = time.Now()
	if !perpsReady {
		return run
	}
	if s.backtests.entries == nil {
		s.backtests.entries = map[string]backtestCacheEntry{}
	}
	s.backtests.entries[key] = run
	return run
}

const luckIterations = 2000

func (s *Server) backtestChecks(market, signal string, single bool, hold int, fee float64, run backtestCacheEntry) *backtest.Checks {
	trades := make([]backtest.Trade, len(run.trades))
	for i, t := range run.trades {
		t.ReturnPct -= 2 * fee
		trades[i] = t
	}
	h := fnv.New64a()
	fmt.Fprintf(h, "%s|%s|%t|%d", market, signal, single, hold)
	c := backtest.Luck(trades, run.forward, fee, luckIterations, int64(h.Sum64()))
	if market == "perps" && len(run.trades) > 0 {
		c.FundingCovered = float64(run.covered) / float64(len(run.trades)) * 100
	}
	for _, nh := range []int{max(hold/2, 1), hold * 2} {
		if nh == hold || nh > 100 {
			continue
		}
		other := s.backtestRun(market, signal, single, nh)
		nb := backtest.Neighbor{Hold: nh, Label: holdLabel(market, nh)}
		for _, t := range other.trades {
			if !t.Open {
				nb.Trades++
				nb.AvgPct += t.ReturnPct - 2*fee
			}
		}
		if nb.Trades > 0 {
			nb.AvgPct /= float64(nb.Trades)
		}
		c.Neighbors = append(c.Neighbors, nb)
	}
	c.Judge()
	return &c
}

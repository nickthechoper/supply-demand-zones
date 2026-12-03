package server

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"supplydemand/internal/alert"
	"supplydemand/internal/perps"
	"supplydemand/internal/rsi"
	"supplydemand/internal/setups"
	"supplydemand/internal/yahoo"
)

const (
	stockRSIBars     = 300
	stockRSICacheTTL = 2 * time.Minute
)

var (
	perpMoveLabels  = []string{"4h", "24h", "7d"}
	stockMoveLabels = []string{"1d", "5d", "1m"}
)

type perpSignalDTO struct {
	Side     rsi.Side   `json:"side"`
	Label    string     `json:"label"`
	Reason   string     `json:"reason"`
	RSI      *float64   `json:"rsi"`
	RSIMA    *float64   `json:"rsiMa"`
	Diff     *float64   `json:"diff"`
	PrevDiff *float64   `json:"prevDiff"`
	Moves    []*float64 `json:"moves"`
}

type perpPointDTO struct {
	Time  int64    `json:"time"`
	Open  float64  `json:"open"`
	High  float64  `json:"high"`
	Low   float64  `json:"low"`
	Close float64  `json:"close"`
	RSI   *float64 `json:"rsi"`
	RSIMA *float64 `json:"rsiMa"`
}

type perpAssetDTO struct {
	ID          int            `json:"id"`
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Category    string         `json:"category"`
	Leverage    int            `json:"leverage,omitempty"`
	Price       float64        `json:"price"`
	FundingRate float64        `json:"fundingRate"`
	Candles     int            `json:"candles"`
	LastClosed  *int64         `json:"lastClosed"`
	Closed      perpSignalDTO  `json:"closed"`
	Live        perpSignalDTO  `json:"live"`
	Setups      []string       `json:"setups,omitempty"`
	History     []perpPointDTO `json:"history,omitempty"`
	Error       string         `json:"error,omitempty"`
}

type perpsResponse struct {
	UpdatedAt  *int64         `json:"updatedAt"`
	Params     rsi.Params     `json:"params"`
	MoveLabels []string       `json:"moveLabels"`
	Excluded   []string       `json:"excluded,omitempty"`
	Error      string         `json:"error,omitempty"`
	Assets     []perpAssetDTO `json:"assets"`
}

type stockRSICache struct {
	mu      sync.Mutex
	builtAt time.Time
	resp    perpsResponse
}

func perpSignal(s rsi.Signal) perpSignalDTO {
	moves := make([]*float64, len(s.Moves))
	for i, m := range s.Moves {
		moves[i] = perps.Finite(m)
	}
	return perpSignalDTO{
		Side:     s.Side,
		Label:    alert.SideLabel(s.Side),
		Reason:   s.Reason,
		RSI:      perps.Finite(s.RSI),
		RSIMA:    perps.Finite(s.RSIMA),
		Diff:     perps.Finite(s.Diff),
		PrevDiff: perps.Finite(s.PrevDiff),
		Moves:    moves,
	}
}

func unixPtr(t time.Time) *int64 {
	if t.IsZero() {
		return nil
	}
	v := t.Unix()
	return &v
}

type ohlc struct {
	time                   time.Time
	open, high, low, close float64
}

func historyPoints(bars []ohlc, r, ma []float64, limit int) []perpPointDTO {
	var out []perpPointDTO
	start := 0
	if limit > 0 {
		start = max(len(bars)-limit, 0)
	}
	for i := start; i < len(bars) && i < len(r); i++ {
		b := bars[i]
		out = append(out, perpPointDTO{
			Time:  b.time.Unix(),
			Open:  b.open,
			High:  b.high,
			Low:   b.low,
			Close: b.close,
			RSI:   perps.Finite(r[i]),
			RSIMA: perps.Finite(ma[i]),
		})
	}
	return out
}

func writeJSON(w http.ResponseWriter, path string, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("encoding %s response: %v", path, err)
	}
}

func (s *Server) handlePerps(w http.ResponseWriter, r *http.Request) {
	if s.config.Perps == nil {
		http.Error(w, "perps watcher is disabled", http.StatusServiceUnavailable)
		return
	}
	snap := s.config.Perps.Snapshot()
	detail := r.URL.Query().Get("detail")
	resp := perpsResponse{
		UpdatedAt:  unixPtr(snap.UpdatedAt),
		Params:     snap.Params,
		MoveLabels: perpMoveLabels,
		Error:      snap.Err,
		Assets:     make([]perpAssetDTO, 0, len(snap.Assets)),
	}
	for _, a := range snap.Assets {
		if detail != "" && !strings.EqualFold(detail, a.Name()) {
			continue
		}
		dto := perpAssetDTO{
			ID:          a.ID,
			Name:        a.Name(),
			Category:    a.Category,
			Leverage:    a.Leverage,
			Price:       a.Price,
			FundingRate: a.FundingRate,
			Candles:     len(a.Candles),
			LastClosed:  unixPtr(a.LastClosed),
			Closed:      perpSignal(a.Closed),
			Live:        perpSignal(a.Live),
			Error:       a.Err,
		}
		if detail != "" {
			bars := make([]ohlc, len(a.Candles))
			for i, c := range a.Candles {
				bars[i] = ohlc{c.Time, c.Open, c.High, c.Low, c.Close}
			}
			if n := len(bars); n > 0 && a.Price > 0 && a.Candles[n-1].Time.Add(perps.Interval).After(time.Now()) {
				bars[n-1].close = a.Price
				bars[n-1].high = max(bars[n-1].high, a.Price)
				bars[n-1].low = min(bars[n-1].low, a.Price)
			}
			dto.History = historyPoints(bars, a.RSI, a.RSIMA, 0)
		}
		resp.Assets = append(resp.Assets, dto)
	}
	writeJSON(w, "/api/perps", resp)
}

func (s *Server) perpNames() map[string]bool {
	if s.config.Perps == nil {
		return nil
	}
	names := map[string]bool{}
	for _, a := range s.config.Perps.Snapshot().Assets {
		if a.Category == "crypto" || a.Category == "commodity" {
			continue
		}
		names[strings.ToUpper(a.Name())] = true
		names[strings.ToUpper(a.Base)] = true
	}
	return names
}

func (s *Server) stockAsset(symbol, name string, now time.Time, full bool) (perpAssetDTO, error) {
	all, err := s.store.LatestBars(symbol, max(stockRSIBars, s.config.Lookback))
	if err != nil {
		return perpAssetDTO{}, err
	}
	bars := all[max(len(all)-stockRSIBars, 0):]
	series, closedCount := setups.StockSignal(bars, s.config.StockRSI, now)
	dto := perpAssetDTO{
		Name:     symbol,
		Title:    name,
		Category: "stock",
		Candles:  len(bars),
		Closed:   perpSignal(series.Closed),
		Live:     perpSignal(series.Live),
	}
	if len(bars) > 0 {
		dto.Price = bars[len(bars)-1].Close
	}
	if closedCount > 0 {
		dto.LastClosed = unixPtr(bars[closedCount-1].Time)
	}
	dto.Setups = s.stockSetups(symbol, all, now)
	if full {
		points := make([]ohlc, len(bars))
		for i, b := range bars {
			points[i] = ohlc{b.Time, b.Open, b.High, b.Low, b.Close}
		}
		dto.History = historyPoints(points, series.RSI, series.RSIMA, 0)
	}
	return dto, nil
}

func (s *Server) stockSetups(symbol string, bars []yahoo.Bar, now time.Time) []string {
	var out []string
	if len(bars) > 0 {
		z := s.zonesFromBars(bars)
		last := bars[len(bars)-1].Close
		if z.DemandReached && last >= z.DemandBtm && last <= z.DemandBtm+(z.DemandTop-z.DemandBtm)*s.config.DeepDemand {
			out = append(out, "deep-demand")
		}
	}
	trades, _, ok, err := s.store.InsiderTrades(symbol)
	if err != nil {
		log.Printf("stocks rsi: loading insider trades for %s: %v", symbol, err)
	} else if ok && setups.ClusterOn(setups.Buys(trades), now).Active() {
		out = append(out, "insider-cluster")
	}
	return out
}

func (s *Server) handleStocksRSI(w http.ResponseWriter, r *http.Request) {
	if detail := r.URL.Query().Get("detail"); detail != "" {
		name, err := s.store.SymbolName(detail)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		dto, err := s.stockAsset(detail, name, time.Now(), true)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, "/api/rsi/stocks", perpsResponse{Params: s.config.StockRSI, MoveLabels: stockMoveLabels, Assets: []perpAssetDTO{dto}})
		return
	}

	s.stockRSI.mu.Lock()
	defer s.stockRSI.mu.Unlock()
	if time.Since(s.stockRSI.builtAt) < stockRSICacheTTL && r.URL.Query().Get("fresh") == "" {
		writeJSON(w, "/api/rsi/stocks", s.stockRSI.resp)
		return
	}

	infos, err := s.store.ListSymbolInfo()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	onPerps := s.perpNames()
	now := time.Now()
	resp := perpsResponse{
		UpdatedAt:  unixPtr(now),
		Params:     s.config.StockRSI,
		MoveLabels: stockMoveLabels,
		Assets:     make([]perpAssetDTO, 0, len(infos)),
	}
	for _, info := range infos {
		if onPerps[strings.ToUpper(info.Symbol)] {
			resp.Excluded = append(resp.Excluded, info.Symbol)
			continue
		}
		dto, err := s.stockAsset(info.Symbol, info.Name, now, false)
		if err != nil {
			log.Printf("stocks rsi: loading bars for %s: %v", info.Symbol, err)
			continue
		}
		resp.Assets = append(resp.Assets, dto)
	}
	if len(onPerps) == 0 && s.config.Perps != nil {
		resp.Error = "Polymarket perps are still loading, so stocks listed there are not hidden yet"
	} else {
		s.stockRSI.builtAt, s.stockRSI.resp = now, resp
	}
	writeJSON(w, "/api/rsi/stocks", resp)
}

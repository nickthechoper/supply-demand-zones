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
	"supplydemand/internal/yahoo"
)

const (
	perpHistoryPoints = 60
	stockRSIBars      = 300
	stockSessionAfter = 7 * time.Hour
	stockRSICacheTTL  = 2 * time.Minute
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
	History     []perpPointDTO `json:"history"`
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

func historyPoints(times []time.Time, closes, r, ma []float64) []perpPointDTO {
	var out []perpPointDTO
	for i := max(len(times)-perpHistoryPoints, 0); i < len(times) && i < len(r); i++ {
		out = append(out, perpPointDTO{
			Time:  times[i].Unix(),
			Close: closes[i],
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
	resp := perpsResponse{
		UpdatedAt:  unixPtr(snap.UpdatedAt),
		Params:     snap.Params,
		MoveLabels: perpMoveLabels,
		Error:      snap.Err,
		Assets:     make([]perpAssetDTO, 0, len(snap.Assets)),
	}
	for _, a := range snap.Assets {
		times := make([]time.Time, len(a.Candles))
		closes := make([]float64, len(a.Candles))
		for i, c := range a.Candles {
			times[i], closes[i] = c.Time, c.Close
		}
		resp.Assets = append(resp.Assets, perpAssetDTO{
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
			History:     historyPoints(times, closes, a.RSI, a.RSIMA),
			Error:       a.Err,
		})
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

func StockSignal(bars []yahoo.Bar, p rsi.Params, now time.Time) (rsi.Series, int) {
	closes := make([]float64, len(bars))
	for i, b := range bars {
		closes[i] = b.Close
	}
	closedCount := len(bars)
	if closedCount > 0 && now.Before(bars[closedCount-1].Time.Add(stockSessionAfter)) {
		closedCount--
	}
	return rsi.EvaluateSeries(closes, closedCount, p), closedCount
}

func (s *Server) handleStocksRSI(w http.ResponseWriter, r *http.Request) {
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
	p := s.config.StockRSI
	resp := perpsResponse{
		UpdatedAt:  unixPtr(now),
		Params:     p,
		MoveLabels: stockMoveLabels,
		Assets:     make([]perpAssetDTO, 0, len(infos)),
	}
	for _, info := range infos {
		if onPerps[strings.ToUpper(info.Symbol)] {
			resp.Excluded = append(resp.Excluded, info.Symbol)
			continue
		}
		bars, err := s.store.LatestBars(info.Symbol, stockRSIBars)
		if err != nil {
			log.Printf("stocks rsi: loading bars for %s: %v", info.Symbol, err)
			continue
		}
		series, closedCount := StockSignal(bars, p, now)
		times := make([]time.Time, len(bars))
		closes := make([]float64, len(bars))
		for i, b := range bars {
			times[i], closes[i] = b.Time, b.Close
		}
		dto := perpAssetDTO{
			Name:     info.Symbol,
			Title:    info.Name,
			Category: "stock",
			Candles:  len(bars),
			Closed:   perpSignal(series.Closed),
			Live:     perpSignal(series.Live),
			History:  historyPoints(times, closes, series.RSI, series.RSIMA),
		}
		if len(bars) > 0 {
			dto.Price = bars[len(bars)-1].Close
		}
		if closedCount > 0 {
			dto.LastClosed = unixPtr(bars[closedCount-1].Time)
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

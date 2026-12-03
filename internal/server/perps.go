package server

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"supplydemand/internal/alert"
	"supplydemand/internal/perps"
	"supplydemand/internal/rsi"
)

const perpHistoryPoints = 60

type perpSignalDTO struct {
	Side     rsi.Side `json:"side"`
	Label    string   `json:"label"`
	Reason   string   `json:"reason"`
	RSI      *float64 `json:"rsi"`
	RSIMA    *float64 `json:"rsiMa"`
	Diff     *float64 `json:"diff"`
	PrevDiff *float64 `json:"prevDiff"`
	Change1  *float64 `json:"change4h"`
	Change6  *float64 `json:"change24h"`
	Change42 *float64 `json:"change7d"`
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
	Category    string         `json:"category"`
	Leverage    int            `json:"leverage"`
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
	UpdatedAt *int64         `json:"updatedAt"`
	Params    rsi.Params     `json:"params"`
	Error     string         `json:"error,omitempty"`
	Assets    []perpAssetDTO `json:"assets"`
}

func perpSignal(s rsi.Signal) perpSignalDTO {
	return perpSignalDTO{
		Side:     s.Side,
		Label:    alert.SideLabel(s.Side),
		Reason:   s.Reason,
		RSI:      perps.Finite(s.RSI),
		RSIMA:    perps.Finite(s.RSIMA),
		Diff:     perps.Finite(s.Diff),
		PrevDiff: perps.Finite(s.PrevDiff),
		Change1:  perps.Finite(s.Change1),
		Change6:  perps.Finite(s.Change6),
		Change42: perps.Finite(s.Change42),
	}
}

func unixPtr(t time.Time) *int64 {
	if t.IsZero() {
		return nil
	}
	v := t.Unix()
	return &v
}

func (s *Server) handlePerps(w http.ResponseWriter, r *http.Request) {
	if s.config.Perps == nil {
		http.Error(w, "perps watcher is disabled", http.StatusServiceUnavailable)
		return
	}
	snap := s.config.Perps.Snapshot()
	resp := perpsResponse{
		UpdatedAt: unixPtr(snap.UpdatedAt),
		Params:    snap.Params,
		Error:     snap.Err,
		Assets:    make([]perpAssetDTO, 0, len(snap.Assets)),
	}
	for _, a := range snap.Assets {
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
		start := max(len(a.Candles)-perpHistoryPoints, 0)
		for i := start; i < len(a.Candles) && i < len(a.RSI); i++ {
			dto.History = append(dto.History, perpPointDTO{
				Time:  a.Candles[i].Time.Unix(),
				Close: a.Candles[i].Close,
				RSI:   perps.Finite(a.RSI[i]),
				RSIMA: perps.Finite(a.RSIMA[i]),
			})
		}
		resp.Assets = append(resp.Assets, dto)
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encoding /api/perps response: %v", err)
	}
}

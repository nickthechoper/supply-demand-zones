package server

import (
	"math"
	"net/http"
	"time"
)

const hoursPerYear = 24 * 365

type carryAssetDTO struct {
	Name         string   `json:"name"`
	Category     string   `json:"category"`
	Mark         float64  `json:"mark"`
	Index        float64  `json:"index"`
	FundingNow   float64  `json:"fundingNow"`
	AprNow       float64  `json:"aprNow"`
	Apr24h       *float64 `json:"apr24h"`
	Apr7d        *float64 `json:"apr7d"`
	Apr30d       *float64 `json:"apr30d"`
	AprAll       *float64 `json:"aprAll"`
	Paid30dPct   *float64 `json:"paid30dPct"`
	Positive30d  *float64 `json:"positive30d"`
	FundingHours int      `json:"fundingHours"`
	FundingSince *int64   `json:"fundingSince"`
	HistoryDone  bool     `json:"historyDone"`
	PremiumNow   *float64 `json:"premiumNow"`
	Premium24h   *float64 `json:"premium24h"`
	Premium7d    *float64 `json:"premium7d"`
	PremiumMax7d *float64 `json:"premiumMax7d"`
	PremiumTicks int      `json:"premiumTicks"`
	OpenInterest float64  `json:"openInterestUsd"`
	Longs        int      `json:"longs"`
	Shorts       int      `json:"shorts"`
}

type carryResponse struct {
	UpdatedAt    *int64          `json:"updatedAt"`
	PremiumSince *int64          `json:"premiumSince"`
	Error        string          `json:"error,omitempty"`
	Assets       []carryAssetDTO `json:"assets"`
}

func pctPtr(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	v *= 100
	return &v
}

func (s *Server) handleCarry(w http.ResponseWriter, r *http.Request) {
	if s.config.Perps == nil {
		http.Error(w, "perps watcher is disabled", http.StatusServiceUnavailable)
		return
	}
	snap := s.config.Perps.Snapshot()
	now := time.Now()
	resp := carryResponse{UpdatedAt: unixPtr(snap.UpdatedAt), Error: snap.Err, Assets: []carryAssetDTO{}}
	funding, err := s.store.FundingStats(now)
	if err != nil {
		resp.Error = err.Error()
	}
	premium, err := s.store.PremiumStats(now)
	if err != nil {
		resp.Error = err.Error()
	}
	var premiumSince time.Time
	for _, a := range snap.Assets {
		dto := carryAssetDTO{
			Name:         a.Name(),
			Category:     a.Category,
			Mark:         a.Price,
			Index:        a.IndexPrice,
			FundingNow:   a.FundingRate * 100,
			AprNow:       a.FundingRate * hoursPerYear * 100,
			OpenInterest: a.OpenInterest * a.Price,
			Longs:        a.Longs,
			Shorts:       a.Shorts,
		}
		if a.IndexPrice > 0 && a.Price > 0 {
			dto.PremiumNow = pctPtr(a.Price/a.IndexPrice - 1)
		}
		if f, ok := funding[a.ID]; ok {
			dto.Apr24h = pctPtr(f.Avg24h * hoursPerYear)
			dto.Apr7d = pctPtr(f.Avg7d * hoursPerYear)
			dto.Apr30d = pctPtr(f.Avg30d * hoursPerYear)
			dto.AprAll = pctPtr(f.AvgAll * hoursPerYear)
			dto.Paid30dPct = pctPtr(f.Sum30d)
			dto.Positive30d = pctPtr(f.Positive30d)
			dto.FundingHours = f.Hours
			dto.FundingSince = unixPtr(f.Since)
			dto.HistoryDone = f.Complete
		}
		if p, ok := premium[a.ID]; ok {
			dto.Premium24h = pctPtr(p.Avg24h)
			dto.Premium7d = pctPtr(p.Avg7d)
			dto.PremiumMax7d = pctPtr(p.MaxAbs7d)
			dto.PremiumTicks = p.Ticks
			if premiumSince.IsZero() || p.Since.Before(premiumSince) {
				premiumSince = p.Since
			}
		}
		resp.Assets = append(resp.Assets, dto)
	}
	resp.PremiumSince = unixPtr(premiumSince)
	writeJSON(w, "/api/perps/carry", resp)
}

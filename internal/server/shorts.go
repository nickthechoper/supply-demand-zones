package server

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"supplydemand/internal/setups"
	"supplydemand/internal/shortvol"
	"supplydemand/internal/yahoo"
)

const shortChartDays = 800

type shortInfoDTO struct {
	VolumeDate      string            `json:"volumeDate,omitempty"`
	VolumePct       *float64          `json:"volumePct"`
	VolumeBaseline  *float64          `json:"volumeBaseline"`
	VolumeSpikePts  *float64          `json:"volumeSpikePts"`
	PctFloat        *float64          `json:"pctFloat"`
	DaysToCover     *float64          `json:"daysToCover"`
	SharesShort     *float64          `json:"sharesShort"`
	SharesChangePct *float64          `json:"sharesChangePct"`
	InterestDate    string            `json:"interestDate,omitempty"`
	SSR             *setups.SSRStatus `json:"ssr"`
	Trapped         *trappedSignalDTO `json:"trapped"`
}

type trappedSignalDTO struct {
	Date   string `json:"date"`
	Reason string `json:"reason"`
}

type shortDayDTO struct {
	Date        string   `json:"date"`
	ShortPct    float64  `json:"shortPct"`
	BaselinePct *float64 `json:"baselinePct"`
	Short       float64  `json:"short"`
	Total       float64  `json:"total"`
}

func setupBars(bars []yahoo.Bar) []setups.Bar {
	out := make([]setups.Bar, len(bars))
	for i, b := range bars {
		out[i] = setups.Bar{Time: b.Time, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume}
	}
	return out
}

func (s *Server) shortInfo(symbol string, bars []yahoo.Bar, f yahoo.Fundamentals, days []shortvol.Day) shortInfoDTO {
	info := shortInfoDTO{
		PctFloat:     f.ShortPctFloat,
		DaysToCover:  f.ShortRatio,
		SharesShort:  f.SharesShort,
		InterestDate: f.ShortDate,
	}
	if f.SharesShort != nil && f.SharesShortPrior != nil && *f.SharesShortPrior > 0 {
		v := (*f.SharesShort / *f.SharesShortPrior - 1) * 100
		info.SharesChangePct = &v
	}
	if sum, ok := shortvol.Summarize(days); ok {
		info.VolumeDate, info.VolumeBaseline, info.VolumeSpikePts = sum.Date, sum.BaselinePct, sum.SpikePts
		pct := sum.ShortPct
		info.VolumePct = &pct
	}
	sbars := setupBars(bars)
	if ssr, ok := setups.LatestSSR(sbars); ok {
		info.SSR = &ssr
	}
	if len(sbars) > 0 {
		on, detail := setups.TrappedShorts(sbars, days, s.config.ShortSpike)
		if last := len(sbars) - 1; on[last] {
			info.Trapped = &trappedSignalDTO{Date: sbars[last].Time.Format(time.DateOnly), Reason: detail[last].Reason()}
		}
	}
	return info
}

func (s *Server) handleShorts(w http.ResponseWriter, r *http.Request) {
	symbol, ok := s.symbolFor(r)
	if !ok {
		http.Error(w, fmt.Sprintf("unknown symbol %q", r.URL.Query().Get("symbol")), http.StatusBadRequest)
		return
	}
	limit := shortChartDays
	if n, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && n > 0 && n <= 2000 {
		limit = n
	}
	days, err := s.store.ShortVolume(symbol, limit+shortvol.Baseline)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	bars, err := s.store.LatestBars(symbol, limit+shortvol.Baseline)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	f, _, _, err := s.store.Fundamentals(symbol)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	series := []shortDayDTO{}
	for j, d := range days {
		if j < len(days)-limit {
			continue
		}
		p := shortDayDTO{Date: d.Date, ShortPct: d.Pct(), Short: d.Short, Total: d.Total}
		if base, ok := shortvol.BaselineAt(days, j); ok {
			p.BaselinePct = &base
		}
		series = append(series, p)
	}

	sbars := setupBars(bars)
	signals := []trappedSignalDTO{}
	on, detail := setups.TrappedShorts(sbars, days, s.config.ShortSpike)
	for i, hit := range on {
		if hit {
			signals = append(signals, trappedSignalDTO{Date: sbars[i].Time.Format(time.DateOnly), Reason: detail[i].Reason()})
		}
	}
	ssrDays := []string{}
	for i, hit := range setups.SSRTriggers(sbars) {
		if hit {
			ssrDays = append(ssrDays, sbars[i].Time.Format(time.DateOnly))
		}
	}

	writeJSON(w, "/api/shorts", map[string]any{
		"symbol":   symbol,
		"days":     series,
		"signals":  signals,
		"ssrDays":  ssrDays,
		"spikePts": s.config.ShortSpike,
		"info":     s.shortInfo(symbol, bars, f, days),
	})
}

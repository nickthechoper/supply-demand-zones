package setups

import (
	"fmt"
	"time"

	"supplydemand/internal/shortvol"
)

const (
	SSRDropPct      = 10
	TrappedVolMult  = 1.5
	trappedVolWidth = 20
)

func SSRTriggers(bars []Bar) []bool {
	out := make([]bool, len(bars))
	for i := 1; i < len(bars); i++ {
		prev := bars[i-1].Close
		out[i] = prev > 0 && bars[i].Low <= prev*(1-SSRDropPct/100.0)
	}
	return out
}

type SSRStatus struct {
	Triggered string `json:"triggered"`
	Until     string `json:"until"`
}

func LatestSSR(bars []Bar) (SSRStatus, bool) {
	trig := SSRTriggers(bars)
	for i := len(bars) - 1; i >= max(len(bars)-2, 0); i-- {
		if !trig[i] {
			continue
		}
		until := nextWeekday(bars[i].Time)
		if i+1 < len(bars) {
			until = bars[i+1].Time
		}
		return SSRStatus{Triggered: bars[i].Time.Format(time.DateOnly), Until: until.Format(time.DateOnly)}, true
	}
	return SSRStatus{}, false
}

func nextWeekday(t time.Time) time.Time {
	t = t.AddDate(0, 0, 1)
	for t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

type Trapped struct {
	ShortPct    float64
	BaselinePct float64
	VolMult     float64
	ChangePct   float64
}

func (t Trapped) Reason() string {
	return fmt.Sprintf("Short volume %.0f%% vs %.0f%% average on %.1fx volume, closed %+.1f%%", t.ShortPct, t.BaselinePct, t.VolMult, t.ChangePct)
}

func TrappedShorts(bars []Bar, days []shortvol.Day, spikePts float64) ([]bool, map[int]Trapped) {
	out := make([]bool, len(bars))
	detail := map[int]Trapped{}
	index := make(map[string]int, len(days))
	for j, d := range days {
		index[d.Date] = j
	}
	for i := trappedVolWidth; i < len(bars); i++ {
		j, ok := index[bars[i].Time.Format(time.DateOnly)]
		if !ok {
			continue
		}
		base, ok := shortvol.BaselineAt(days, j)
		if !ok {
			continue
		}
		pct := days[j].Pct()
		if pct-base < spikePts {
			continue
		}
		avgVol := 0.0
		for _, b := range bars[i-trappedVolWidth : i] {
			avgVol += b.Volume
		}
		avgVol /= trappedVolWidth
		prev := bars[i-1].Close
		if avgVol <= 0 || prev <= 0 || bars[i].Volume < avgVol*TrappedVolMult || bars[i].Close <= prev {
			continue
		}
		out[i] = true
		detail[i] = Trapped{ShortPct: pct, BaselinePct: base, VolMult: bars[i].Volume / avgVol, ChangePct: (bars[i].Close/prev - 1) * 100}
	}
	return out, detail
}

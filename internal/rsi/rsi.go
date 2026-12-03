package rsi

import (
	"fmt"
	"math"
)

type Params struct {
	Period   int
	MAPeriod int
	Low      float64
	High     float64
	Window   int
}

func DefaultParams() Params {
	return Params{Period: 14, MAPeriod: 14, Low: 17, High: 83, Window: 6}
}

func Compute(closes []float64, period int) []float64 {
	out := make([]float64, len(closes))
	for i := range out {
		out[i] = math.NaN()
	}
	if period <= 0 || len(closes) <= period {
		return out
	}
	var gain, loss float64
	for i := 1; i <= period; i++ {
		d := closes[i] - closes[i-1]
		if d > 0 {
			gain += d
		} else {
			loss -= d
		}
	}
	gain /= float64(period)
	loss /= float64(period)
	out[period] = value(gain, loss)
	for i := period + 1; i < len(closes); i++ {
		d := closes[i] - closes[i-1]
		g, l := 0.0, 0.0
		if d > 0 {
			g = d
		} else {
			l = -d
		}
		gain = (gain*float64(period-1) + g) / float64(period)
		loss = (loss*float64(period-1) + l) / float64(period)
		out[i] = value(gain, loss)
	}
	return out
}

func value(gain, loss float64) float64 {
	if loss == 0 {
		if gain == 0 {
			return 50
		}
		return 100
	}
	return 100 - 100/(1+gain/loss)
}

func SMA(values []float64, period int) []float64 {
	out := make([]float64, len(values))
	sum, n := 0.0, 0
	for i, v := range values {
		out[i] = math.NaN()
		if math.IsNaN(v) {
			sum, n = 0, 0
			continue
		}
		sum += v
		n++
		if n > period {
			sum -= values[i-period]
			n = period
		}
		if n == period {
			out[i] = sum / float64(period)
		}
	}
	return out
}

type Side string

const (
	Long         Side = "long"
	Short        Side = "short"
	WatchLong    Side = "watch-long"
	WatchShort   Side = "watch-short"
	LeanLong     Side = "lean-long"
	LeanShort    Side = "lean-short"
	Neutral      Side = "neutral"
	Insufficient Side = "insufficient"
)

func (s Side) Actionable() bool {
	return s == Long || s == Short || s == WatchLong || s == WatchShort
}

type Signal struct {
	Side      Side    `json:"side"`
	Reason    string  `json:"reason"`
	RSI       float64 `json:"rsi"`
	RSIMA     float64 `json:"rsiMa"`
	Diff      float64 `json:"diff"`
	PrevDiff  float64 `json:"prevDiff"`
	WindowMin float64 `json:"windowMin"`
	WindowMax float64 `json:"windowMax"`
	Change1   float64 `json:"change1Pct"`
	Change6   float64 `json:"change6Pct"`
	Change42  float64 `json:"change42Pct"`
}

func Evaluate(closes []float64, p Params) Signal {
	r := Compute(closes, p.Period)
	ma := SMA(r, p.MAPeriod)
	n := len(closes)
	if n < 2 || math.IsNaN(ma[n-1]) || math.IsNaN(ma[n-2]) {
		nan := math.NaN()
		return Signal{Side: Insufficient, Reason: "not enough 4h candles yet", RSI: nan, RSIMA: nan, Diff: nan, PrevDiff: nan, WindowMin: nan, WindowMax: nan, Change1: nan, Change6: nan, Change42: nan}
	}
	s := Signal{
		RSI:       r[n-1],
		RSIMA:     ma[n-1],
		Diff:      r[n-1] - ma[n-1],
		PrevDiff:  r[n-2] - ma[n-2],
		WindowMin: math.Inf(1),
		WindowMax: math.Inf(-1),
		Change1:   pctChange(closes, 1),
		Change6:   pctChange(closes, 6),
		Change42:  pctChange(closes, 42),
	}
	window := max(p.Window, 1)
	for i := max(n-window, 0); i < n; i++ {
		if math.IsNaN(r[i]) {
			continue
		}
		s.WindowMin = math.Min(s.WindowMin, r[i])
		s.WindowMax = math.Max(s.WindowMax, r[i])
	}

	rising := r[n-1] > r[n-2]
	turningUp := rising && (s.Diff > 0 || s.Diff > s.PrevDiff)
	turningDown := !rising && (s.Diff < 0 || s.Diff < s.PrevDiff)
	crossedUp := s.PrevDiff <= 0 && s.Diff > 0
	crossedDown := s.PrevDiff >= 0 && s.Diff < 0

	switch {
	case s.RSI <= p.Low && !turningUp:
		s.Side = WatchLong
		s.Reason = fmt.Sprintf("RSI %.1f is oversold (<= %.0f) and still falling below its MA; wait for it to turn up", s.RSI, p.Low)
	case s.WindowMin <= p.Low && turningUp:
		s.Side = Long
		s.Reason = fmt.Sprintf("RSI hit %.1f (<= %.0f) in the last %d candles and is turning up (RSI - MA %+.1f)", s.WindowMin, p.Low, window, s.Diff)
	case s.RSI >= p.High && !turningDown:
		s.Side = WatchShort
		s.Reason = fmt.Sprintf("RSI %.1f is overbought (>= %.0f) and still rising above its MA; wait for it to roll over", s.RSI, p.High)
	case s.WindowMax >= p.High && turningDown:
		s.Side = Short
		s.Reason = fmt.Sprintf("RSI hit %.1f (>= %.0f) in the last %d candles and is rolling over (RSI - MA %+.1f)", s.WindowMax, p.High, window, s.Diff)
	case crossedUp && s.RSI < 50:
		s.Side = LeanLong
		s.Reason = fmt.Sprintf("RSI %.1f crossed above its MA in the lower half", s.RSI)
	case crossedDown && s.RSI > 50:
		s.Side = LeanShort
		s.Reason = fmt.Sprintf("RSI %.1f crossed below its MA in the upper half", s.RSI)
	default:
		s.Side = Neutral
		s.Reason = fmt.Sprintf("RSI %.1f between %.0f and %.0f, no fresh MA cross", s.RSI, p.Low, p.High)
	}
	return s
}

func pctChange(closes []float64, bars int) float64 {
	n := len(closes)
	if n <= bars || closes[n-1-bars] == 0 {
		return math.NaN()
	}
	return (closes[n-1]/closes[n-1-bars] - 1) * 100
}

package rsi

import (
	"math"
	"testing"
)

func TestComputeMatchesWilder(t *testing.T) {
	closes := []float64{44.34, 44.09, 44.15, 43.61, 44.33, 44.83, 45.10, 45.42, 45.84, 46.08, 45.89, 46.03, 45.61, 46.28, 46.28, 46.00, 46.03, 46.41, 46.22, 45.64}
	r := Compute(closes, 14)
	if !math.IsNaN(r[13]) {
		t.Fatalf("expected NaN before the first full period, got %v", r[13])
	}
	want := map[int]float64{14: 70.53, 15: 66.32, 19: 57.92}
	for i, w := range want {
		if math.Abs(r[i]-w) > 0.1 {
			t.Errorf("rsi[%d] = %.2f, want %.2f", i, r[i], w)
		}
	}
}

func TestSMA(t *testing.T) {
	got := SMA([]float64{math.NaN(), 1, 2, 3, 4}, 2)
	if !math.IsNaN(got[1]) || got[2] != 1.5 || got[4] != 3.5 {
		t.Fatalf("unexpected SMA %v", got)
	}
}

func series(start float64, steps ...float64) []float64 {
	out := []float64{start}
	for _, s := range steps {
		out = append(out, out[len(out)-1]*(1+s))
	}
	return out
}

func repeat(v float64, n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func wiggle(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		if i%2 == 0 {
			out[i] = 0.01
		} else {
			out[i] = -0.01
		}
	}
	return out
}

func TestEvaluateSides(t *testing.T) {
	p := DefaultParams()
	base := wiggle(40)

	crash := series(100, append(base, repeat(-0.03, 12)...)...)
	if s := Evaluate(crash, p); s.Side != WatchLong {
		t.Errorf("steady crash: got %s (%s)", s.Side, s.Reason)
	}

	bounce := series(100, append(append(base, repeat(-0.03, 12)...), 0.04, 0.03)...)
	if s := Evaluate(bounce, p); s.Side != Long {
		t.Errorf("bounce after crash: got %s (%s)", s.Side, s.Reason)
	}

	rally := series(100, append(base, repeat(0.03, 12)...)...)
	if s := Evaluate(rally, p); s.Side != WatchShort {
		t.Errorf("steady rally: got %s (%s)", s.Side, s.Reason)
	}

	rollover := series(100, append(append(base, repeat(0.03, 12)...), -0.04, -0.03)...)
	if s := Evaluate(rollover, p); s.Side != Short {
		t.Errorf("rollover after rally: got %s (%s)", s.Side, s.Reason)
	}

	if s := Evaluate(series(100, base...), p); s.Side.Actionable() {
		t.Errorf("chop should not be actionable: got %s (%s)", s.Side, s.Reason)
	}

	if s := Evaluate(series(100, 0.01, 0.02), p); s.Side != Insufficient {
		t.Errorf("short history: got %s", s.Side)
	}
}

func TestAtMatchesEvaluateOnPrefix(t *testing.T) {
	p := DefaultParams()
	closes := series(100, append(append(wiggle(40), repeat(-0.03, 12)...), 0.04, 0.03, 0.01, -0.02)...)
	r := Compute(closes, p.Period)
	ma := SMA(r, p.MAPeriod)
	for i := range closes {
		if got, want := At(closes, r, ma, i, p), Evaluate(closes[:i+1], p); got.Side != want.Side || got.Reason != want.Reason {
			t.Fatalf("bar %d: At %s (%s), Evaluate %s (%s)", i, got.Side, got.Reason, want.Side, want.Reason)
		}
	}
}

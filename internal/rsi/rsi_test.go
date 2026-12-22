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

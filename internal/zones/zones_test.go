package zones

import "testing"

func TestLabel(t *testing.T) {
	r := Result{SupplyReached: true, SupplyTop: 100, SupplyBtm: 90, DemandReached: true, DemandTop: 20, DemandBtm: 10}
	for price, want := range map[float64]string{0: "none", 5: "demand", 10: "demand", 20: "demand", 21: "none", 89: "none", 90: "supply", 100: "supply", 105: "supply"} {
		if got := r.Label(price); got != want {
			t.Errorf("Label(%v) = %q, want %q", price, got, want)
		}
	}
	if got := (Result{}).Label(50); got != "none" {
		t.Errorf("label without zones = %q, want none", got)
	}
}

func TestComputeCountsVolumeAtHighsAndLows(t *testing.T) {
	bars := []Bar{
		{High: 95, Low: 5, Volume: 1000},
		{High: 100, Low: 50, Volume: 1000},
		{High: 50, Low: 0, Volume: 1000},
		{High: 90, Low: 10, Volume: 1000},
		{High: 85, Low: 25, Volume: 1000},
		{High: 75, Low: 35, Volume: 1000},
	}
	r := Compute(bars, Params{ThresholdPct: 10, Resolution: 10})
	if !r.SupplyReached || r.SupplyTop != 100 || r.SupplyBtm != 80 {
		t.Errorf("supply = %v %v-%v, want 80-100", r.SupplyReached, r.SupplyBtm, r.SupplyTop)
	}
	if !r.DemandReached || r.DemandBtm != 0 || r.DemandTop != 30 {
		t.Errorf("demand = %v %v-%v, want 0-30", r.DemandReached, r.DemandBtm, r.DemandTop)
	}
	if r.EquilibriumAvg != 50 {
		t.Errorf("equilibrium = %v, want 50", r.EquilibriumAvg)
	}
}

func TestComputeNeedsVolumeAboveTheThreshold(t *testing.T) {
	bars := []Bar{{High: 100, Low: 0, Volume: 900}, {High: 95, Low: 5, Volume: 100}}
	if r := Compute(bars, Params{ThresholdPct: 10, Resolution: 10}); r.SupplyReached || r.DemandReached {
		t.Errorf("zones reached at exactly the threshold: %+v", r)
	}
}

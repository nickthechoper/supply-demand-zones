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

package setups

import (
	"testing"
	"time"

	"supplydemand/internal/openinsider"
	"supplydemand/internal/zones"
)

func day(d int) time.Time {
	return time.Date(2026, 3, d, 14, 30, 0, 0, time.UTC)
}

func buy(insider, filed string, value float64) openinsider.Trade {
	return openinsider.Trade{Code: "P", Insider: insider, FilingDate: filed, Value: &value}
}

func TestInsiderClusterNeedsTwoBuyersAndANewFiling(t *testing.T) {
	trades := []openinsider.Trade{
		buy("Ann", "2026-03-02", 100000),
		{Code: "S", Insider: "Bob", FilingDate: "2026-03-03"},
		buy("Ann", "2026-03-04", 50000),
		buy("Cat", "2026-03-06", 300000),
	}
	var bars []Bar
	for d := 1; d <= 8; d++ {
		bars = append(bars, Bar{Time: day(d), Close: 10})
	}
	got := InsiderCluster(bars, Buys(trades))
	want := []bool{false, false, false, false, false, true, false, false}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("day %d: got %v, want %v (all %v)", i+1, got[i], want[i], got)
		}
	}
	if c := ClusterOn(Buys(trades), day(8)); c.Buyers != 2 || c.Value != 450000 || c.NewFiling {
		t.Fatalf("cluster on day 8: %+v", c)
	}
}

func TestDeepDemandFlagsTheBottomOfTheRange(t *testing.T) {
	var bars []Bar
	for i := 0; i < 60; i++ {
		price := 100.0 - float64(i%20)
		bars = append(bars, Bar{Time: day(1).AddDate(0, 0, i), High: price + 1, Low: price - 1, Close: price, Volume: 1000})
	}
	bars = append(bars, Bar{Time: day(1).AddDate(0, 0, 60), High: 80.5, Low: 79.5, Close: 79.52, Volume: 1000})
	got := DeepDemand(bars, ZoneParams{Lookback: 40, Zones: zones.Params{ThresholdPct: 10, Resolution: 50}, Depth: 0.05})
	if !got[len(got)-1] {
		t.Fatalf("expected the final low close to be in deep demand")
	}
	if got[45] {
		t.Fatalf("a mid-range close should not be deep demand")
	}
}

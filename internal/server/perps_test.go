package server

import (
	"math"
	"testing"

	"supplydemand/internal/perps"
	"supplydemand/internal/yahoo"
)

func TestStockZoneUsesOnlyItsWindow(t *testing.T) {
	bars := []yahoo.Bar{
		{High: 500, Low: 1, Close: 100},
		{High: 200, Low: 100, Close: 120},
		{High: 160, Low: 140, Close: 150},
	}
	if got := stockZone(bars, 1); got != 50 {
		t.Errorf("one day zone = %v, want 50", got)
	}
	if got := stockZone(bars, 2); got != 50 {
		t.Errorf("two day zone = %v, want 50", got)
	}
	bars[2].Close = 145
	if got := stockZone(bars, 1); got != 25 {
		t.Errorf("one day zone = %v, want 25", got)
	}
	if got := stockZone(bars, 3); !math.IsNaN(got) {
		t.Errorf("zone without enough history = %v, want none", got)
	}
}

func TestPerpZoneUsesDailyVolume(t *testing.T) {
	s := &Server{config: Config{Lookback: 500, ThresholdPct: 10, Resolution: 50}}
	daily := []perps.Candle{
		{High: 110, Low: 100, Close: 105, Volume: 100},
		{High: 200, Low: 190, Close: 195, Volume: 100},
		{High: 199, Low: 185, Close: 190, Volume: 100},
		{High: 161, Low: 125, Close: 150, Volume: 100},
	}
	for price, want := range map[float64]string{199: "supply", 150: "none", 400: "none"} {
		if got := s.perpZone(perps.Asset{Price: price, Daily: daily}); got != want {
			t.Errorf("zone at %v = %q, want %q", price, got, want)
		}
	}
	if got := s.perpZone(perps.Asset{Price: 150}); got != "none" {
		t.Errorf("zone without daily bars = %q, want none", got)
	}
}

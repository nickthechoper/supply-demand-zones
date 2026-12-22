package server

import (
	"math"
	"testing"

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

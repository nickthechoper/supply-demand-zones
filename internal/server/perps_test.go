package server

import (
	"testing"

	"supplydemand/internal/perps"
	"supplydemand/internal/zones"
)

func TestZonePosition(t *testing.T) {
	z := zones.Result{Min: 100, Max: 200}
	for price, want := range map[float64]float64{150: 50, 90: 0, 230: 100} {
		if got := zonePosition(z, price); got == nil || *got != want {
			t.Errorf("zonePosition(%v) = %v, want %v", price, got, want)
		}
	}
	if zonePosition(zones.Result{}, 10) != nil || zonePosition(z, 0) != nil {
		t.Error("expected no position without a range or a price")
	}
}

func TestPerpZoneSource(t *testing.T) {
	s := &Server{config: Config{Lookback: 500, Resolution: 50, ThresholdPct: 10}}
	fourHour := []perps.Candle{{High: 110, Low: 90, Close: 100, Volume: 1}}
	daily := []perps.Candle{{High: 120, Low: 20, Close: 100, Volume: 1}}
	for _, tc := range []struct {
		asset perps.Asset
		pct   float64
		unit  string
	}{
		{perps.Asset{Price: 100, Candles: fourHour, Daily: daily}, 80, "daily bars"},
		{perps.Asset{Price: 100, Candles: fourHour}, 50, "4h candles"},
	} {
		dto := perpAssetDTO{Price: tc.asset.Price}
		s.setPerpZone(&dto, tc.asset)
		if dto.ZonePct == nil || *dto.ZonePct != tc.pct || dto.ZoneUnit != tc.unit || dto.ZoneBars != 1 {
			t.Errorf("got %+v, want %v from %s", dto, tc.pct, tc.unit)
		}
	}
}

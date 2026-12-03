package setups

import (
	"testing"
	"time"

	"supplydemand/internal/rsi"
	"supplydemand/internal/yahoo"
)

func dailyBars(n int, last time.Time) []yahoo.Bar {
	bars := make([]yahoo.Bar, n)
	for i := range bars {
		bars[i] = yahoo.Bar{Time: last.AddDate(0, 0, i-n+1), Close: 100 + float64(i%3)}
	}
	return bars
}

func TestStockSignalTreatsTodaysSessionAsLive(t *testing.T) {
	p := rsi.DefaultParams()
	open := time.Date(2026, 12, 3, 14, 30, 0, 0, time.UTC)
	bars := dailyBars(60, open)

	_, closed := StockSignal(bars, p, open.Add(2*time.Hour))
	if closed != 59 {
		t.Fatalf("mid-session: closed = %d, want 59", closed)
	}
	_, closed = StockSignal(bars, p, open.Add(8*time.Hour))
	if closed != 60 {
		t.Fatalf("after the close: closed = %d, want 60", closed)
	}

	series, _ := StockSignal(bars[:5], p, open.Add(8*time.Hour))
	if series.Closed.Side != rsi.Insufficient || series.Closed.Reason != "not enough 4h candles yet" {
		t.Fatalf("short history: %+v", series.Closed)
	}
}

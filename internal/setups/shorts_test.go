package setups

import (
	"testing"
	"time"

	"supplydemand/internal/shortvol"
)

func weekdayBars(n int, start time.Time) []Bar {
	bars := make([]Bar, n)
	day := start
	for i := range bars {
		for day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
			day = day.AddDate(0, 0, 1)
		}
		bars[i] = Bar{Time: day, High: 101, Low: 99, Close: 100, Volume: 1000}
		day = day.AddDate(0, 0, 1)
	}
	return bars
}

func TestLatestSSR(t *testing.T) {
	start := time.Date(2026, 11, 30, 14, 30, 0, 0, time.UTC)
	bars := weekdayBars(4, start)
	bars[2].Low = 89.9

	got, ok := LatestSSR(bars)
	if !ok || got.Triggered != "2026-12-02" || got.Until != "2026-12-03" {
		t.Fatalf("got %+v %v", got, ok)
	}

	bars[2].Low = 99
	bars[3].Low = 90
	got, ok = LatestSSR(bars)
	if !ok || got.Triggered != "2026-12-03" || got.Until != "2026-12-04" {
		t.Fatalf("trigger on the last bar should run to the next weekday, got %+v", got)
	}

	bars = weekdayBars(5, start)
	bars[4].Low = 90
	if got, _ := LatestSSR(bars); got.Until != "2026-12-07" {
		t.Fatalf("a Friday trigger should run through Monday, got %+v", got)
	}

	bars = weekdayBars(5, start)
	bars[1].Low = 85
	if _, ok := LatestSSR(bars); ok {
		t.Fatal("an older trigger has expired")
	}
}

func TestTrappedShorts(t *testing.T) {
	bars := weekdayBars(30, time.Date(2026, 10, 1, 14, 30, 0, 0, time.UTC))
	var days []shortvol.Day
	for _, b := range bars {
		days = append(days, shortvol.Day{Date: b.Time.Format(time.DateOnly), Short: 45, Total: 100})
	}
	last := len(bars) - 1
	days[last].Short = 60
	bars[last].Volume = 2000
	bars[last].Close = 103

	on, detail := TrappedShorts(bars, days, 10)
	if !on[last] {
		t.Fatal("expected a signal on the last bar")
	}
	if d := detail[last]; d.ShortPct != 60 || d.BaselinePct != 45 || d.VolMult != 2 {
		t.Fatalf("unexpected detail %+v", d)
	}

	bars[last].Close = 99
	if on, _ := TrappedShorts(bars, days, 10); on[last] {
		t.Fatal("a red close means shorts are winning, not trapped")
	}
	bars[last].Close = 103
	bars[last].Volume = 1200
	if on, _ := TrappedShorts(bars, days, 10); on[last] {
		t.Fatal("needs a volume spike")
	}
	bars[last].Volume = 2000
	if on, _ := TrappedShorts(bars, days, 20); on[last] {
		t.Fatal("15 points is below a 20 point spike threshold")
	}
	if on, _ := TrappedShorts(bars, days[:len(days)-1], 10); on[last] {
		t.Fatal("no short data for the day means no signal")
	}
}

package backtest

import (
	"math"
	"testing"
	"time"

	"supplydemand/internal/rsi"
)

func barsFrom(steps ...float64) []Bar {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	price := 100.0
	bars := []Bar{{Time: start, Close: price}}
	for i, s := range steps {
		price *= 1 + s
		bars = append(bars, Bar{Time: start.Add(time.Duration(i+1) * 4 * time.Hour), Close: price})
	}
	return bars
}

func pattern() []float64 {
	var steps []float64
	for i := 0; i < 40; i++ {
		steps = append(steps, []float64{0.01, -0.01}[i%2])
	}
	for i := 0; i < 12; i++ {
		steps = append(steps, -0.03)
	}
	steps = append(steps, 0.04, 0.03, 0.02, 0.02, 0.02, 0.02, 0.02, 0.02)
	return steps
}

func TestTradesEnterOnceAtTheLongSignalAndHold(t *testing.T) {
	bars := barsFrom(pattern()...)
	trades := Trades("X", bars, rsi.DefaultParams(), 6, 0)
	if len(trades) != 1 {
		t.Fatalf("got %d trades: %+v", len(trades), trades)
	}
	tr := trades[0]
	if tr.Side != rsi.Long || tr.Open {
		t.Fatalf("unexpected trade %+v", tr)
	}
	if got := tr.ExitTime.Sub(tr.EntryTime); got != 24*time.Hour {
		t.Fatalf("held %s, want 24h", got)
	}
	want := (tr.ExitPrice/tr.EntryPrice - 1) * 100
	if math.Abs(tr.ReturnPct-want) > 1e-9 || tr.ReturnPct <= 0 {
		t.Fatalf("return %.4f, want %.4f > 0", tr.ReturnPct, want)
	}

	withFees := Trades("X", bars, rsi.DefaultParams(), 6, 0.1)
	if math.Abs(withFees[0].ReturnPct-(tr.ReturnPct-0.2)) > 1e-9 {
		t.Fatalf("fees not applied on both sides: %.4f vs %.4f", withFees[0].ReturnPct, tr.ReturnPct)
	}
}

func TestTradesNearTheEndStayOpen(t *testing.T) {
	steps := pattern()
	bars := barsFrom(steps[:len(steps)-6]...)
	trades := Trades("X", bars, rsi.DefaultParams(), 6, 0)
	if len(trades) != 1 || !trades[0].Open {
		t.Fatalf("expected one open trade, got %+v", trades)
	}
	if s := Summarize(trades, 100); s.All.Trades != 0 || s.OpenTrades != 1 {
		t.Fatalf("open trades must not count: %+v", s)
	}
}

func TestSummarize(t *testing.T) {
	at := func(h int) time.Time { return time.Date(2026, 1, 1, h, 0, 0, 0, time.UTC) }
	trades := []Trade{
		{Side: rsi.Long, ExitTime: at(1), ReturnPct: 10},
		{Side: rsi.Short, ExitTime: at(2), ReturnPct: -20},
		{Side: rsi.Long, ExitTime: at(3), ReturnPct: 5},
	}
	s := Summarize(trades, 200)
	if s.All.Trades != 3 || s.All.Wins != 2 || math.Abs(s.All.PnL-(-10)) > 1e-9 {
		t.Fatalf("all: %+v", s.All)
	}
	if s.Long.Trades != 2 || s.Short.Trades != 1 || s.All.MedianPct != 5 {
		t.Fatalf("split: %+v", s)
	}
	if math.Abs(s.MaxDrawdown-40) > 1e-9 {
		t.Fatalf("max drawdown %.2f, want 40", s.MaxDrawdown)
	}
	if len(s.Equity) != 3 || math.Abs(s.Equity[2].Equity-(-10)) > 1e-9 {
		t.Fatalf("equity %+v", s.Equity)
	}
}

func TestRunOneAtATimeSkipsEntriesWhileATradeIsOpen(t *testing.T) {
	bars := barsFrom(0.01, 0.01, 0.01, 0.01, 0.01, 0.01, 0.01, 0.01)
	entries := []Entry{{I: 1, Side: rsi.Long}, {I: 2, Side: rsi.Long}, {I: 4, Side: rsi.Long}, {I: 5, Side: rsi.Long}}
	if got := Run("X", "rsi", bars, entries, 3, 0, false); len(got) != 4 {
		t.Fatalf("overlapping run: %d trades", len(got))
	}
	got := Run("X", "rsi", bars, entries, 3, 0, true)
	if len(got) != 2 || !got[0].EntryTime.Equal(bars[1].Time) || !got[1].EntryTime.Equal(bars[5].Time) {
		t.Fatalf("one at a time: %+v", got)
	}
}

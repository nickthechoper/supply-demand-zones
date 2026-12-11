package backtest

import (
	"testing"
	"time"

	"supplydemand/internal/rsi"
)

func noisyForward(n int) Forward {
	fw := Forward{Price: make([]float64, n), Funding: make([]float64, n)}
	for i := range fw.Price {
		fw.Price[i] = float64(i%11) - 5
	}
	return fw
}

func trades(n int, ret float64) []Trade {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	out := make([]Trade, n)
	for i := range out {
		out[i] = Trade{Asset: "X", Side: rsi.Long, EntryTime: start.Add(time.Duration(i) * 24 * time.Hour), ReturnPct: ret + float64(i%3) - 1}
	}
	return out
}

func TestLuckFlagsARealEdge(t *testing.T) {
	c := Luck(trades(60, 3), map[string]Forward{"X": noisyForward(500)}, 0, 1000, 1)
	c.Neighbors = []Neighbor{{Trades: 50, AvgPct: 2}, {Trades: 40, AvgPct: 1}}
	c.Judge()
	if c.PValue > 0.01 || c.EdgePct < 2.5 || c.Verdict != "Promising" {
		t.Fatalf("p=%v edge=%v verdict=%q reasons=%v", c.PValue, c.EdgePct, c.Verdict, c.Reasons)
	}
}

func TestLuckFlagsNoise(t *testing.T) {
	c := Luck(trades(60, 0), map[string]Forward{"X": noisyForward(500)}, 0, 1000, 1)
	c.Judge()
	if c.PValue < 0.2 || c.Verdict != "Looks like luck" {
		t.Fatalf("p=%v verdict=%q", c.PValue, c.Verdict)
	}
}

func TestLuckNeedsEnoughTrades(t *testing.T) {
	c := Luck(trades(10, 5), map[string]Forward{"X": noisyForward(500)}, 0, 200, 1)
	c.Judge()
	if c.Verdict != "Too few trades to tell" {
		t.Fatalf("verdict=%q", c.Verdict)
	}
}

func TestFundingSumAndShortsReceive(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	times := []time.Time{base.Add(time.Hour), base.Add(2 * time.Hour), base.Add(3 * time.Hour)}
	f := NewFunding(times, []float64{0.001, 0.002, 0.003})
	if got := f.Sum(base.Add(time.Hour), base.Add(3*time.Hour)); got < 0.00499 || got > 0.00501 {
		t.Fatalf("sum=%v", got)
	}
	fw := Forward{Price: []float64{1}, Funding: []float64{0.5}}
	if fw.at(0, rsi.Long) != 0.5 || fw.at(0, rsi.Short) != -0.5 {
		t.Fatalf("long=%v short=%v", fw.at(0, rsi.Long), fw.at(0, rsi.Short))
	}
}

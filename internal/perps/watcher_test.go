package perps

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"supplydemand/internal/rsi"
)

func ramp(now time.Time, interval, history time.Duration) []Candle {
	var out []Candle
	for t := now.Add(-history).Truncate(interval); !t.After(now); t = t.Add(interval) {
		price := func(at time.Time) float64 { return 20000 - now.Sub(at).Hours() }
		out = append(out, Candle{Time: t, Open: price(t), Close: price(t.Add(interval))})
	}
	return out
}

func TestMovesCompareWithThePriceThatLongAgo(t *testing.T) {
	now := time.Date(2026, 12, 22, 13, 0, 0, 0, time.UTC)
	a := Evaluate(Asset{Price: 20000, Fine: ramp(now, fineInterval, fineHistory)}, ramp(now, Interval, 740*24*time.Hour), rsi.DefaultParams(), now)
	for i, window := range MoveWindows {
		at := now.Add(-window)
		if window > fineHistory {
			at = at.Truncate(Interval)
		}
		want := (20000/(20000-now.Sub(at).Hours()) - 1) * 100
		if math.Abs(a.Moves[i]-want) > 1e-9 {
			t.Errorf("%s: got %v, want %v", window, a.Moves[i], want)
		}
	}
}

func TestMovesWithoutFineCandles(t *testing.T) {
	now := time.Date(2026, 12, 22, 13, 0, 0, 0, time.UTC)
	a := Evaluate(Asset{Price: 20000}, ramp(now, Interval, 2*24*time.Hour), rsi.DefaultParams(), now)
	if !math.IsNaN(a.Moves[0]) || math.IsNaN(a.Moves[1]) || math.IsNaN(a.Moves[3]) || !math.IsNaN(a.Moves[4]) {
		t.Fatalf("expected only 4h to 1d from two days of 4h candles, got %v", a.Moves)
	}
}

func TestZonesUseEachWindowsRange(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	bar := func(ago time.Duration, low, high float64) Candle {
		return Candle{Time: now.Add(-ago), Open: 100, Close: 100, Low: low, High: high}
	}
	a := Asset{
		Price: 100,
		Fine:  []Candle{bar(6*time.Hour, 60, 110), bar(3*time.Hour, 80, 120), bar(time.Hour, 90, 110)},
		Daily: []Candle{bar(800*day, 1, 900), bar(400*day, 0, 400), bar(day, 100, 100)},
	}
	a = Evaluate(a, []Candle{bar(20*day, 50, 250), bar(10*day, 75, 175)}, rsi.DefaultParams(), now)
	for i, w := range map[int]float64{0: 50, 1: 50, 5: 25, 10: 25} {
		if math.Abs(a.Zones[i]-w) > 1e-9 {
			t.Errorf("%s zone = %v, want %v", MoveWindows[i], a.Zones[i], w)
		}
	}
	for i := range a.Zones {
		if math.IsNaN(a.Moves[i]) && !math.IsNaN(a.Zones[i]) {
			t.Errorf("%s: zone %v but move %v", MoveWindows[i], a.Zones[i], a.Moves[i])
		}
	}
}

func TestLongMovesFallBackToDailyHistory(t *testing.T) {
	now := time.Date(2026, 12, 22, 13, 0, 0, 0, time.UTC)
	daily := func(last float64) []Candle {
		return []Candle{
			{Time: now.Add(-800 * day), Close: 50},
			{Time: now.Add(-400 * day), Close: 80},
			{Time: now.Add(-day), Close: last},
		}
	}
	candles := []Candle{{Time: now.Add(-2 * day), Open: 90, Close: 90}}
	a := Evaluate(Asset{Price: 100, Daily: daily(98)}, candles, rsi.DefaultParams(), now)
	if n := len(a.Moves); math.Abs(a.Moves[n-1]-100) > 1e-9 || math.Abs(a.Moves[n-2]-25) > 1e-9 {
		t.Errorf("1y and 2y = %v, want 25 and 100", a.Moves[n-2:])
	}
	a = Evaluate(Asset{Price: 100, Daily: daily(500)}, candles, rsi.DefaultParams(), now)
	if n := len(a.Moves); !math.IsNaN(a.Moves[n-1]) || !math.IsNaN(a.Moves[n-2]) {
		t.Errorf("daily history of a differently priced asset was used: %v", a.Moves[n-2:])
	}
}

func TestDailyHistoryIsFetchedOnlyWhenDue(t *testing.T) {
	calls := 0
	w := NewWatcher(Config{Daily: func(symbol string) ([]Candle, error) {
		calls++
		if symbol != "BTC-USD" {
			t.Errorf("symbol = %q", symbol)
		}
		return []Candle{{Close: 1}}, nil
	}})
	in := Instrument{Symbol: "BTC-USD", Category: "crypto"}
	now := time.Now()
	var a Asset
	for _, at := range []time.Time{now, now.Add(time.Hour), now.Add(13 * time.Hour)} {
		a.Daily, a.dailyDue = w.dailyCandles(in, a, at)
	}
	if calls != 2 || len(a.Daily) != 1 {
		t.Fatalf("calls=%d daily=%d", calls, len(a.Daily))
	}
}

func TestRefreshLoadsBothIntervals(t *testing.T) {
	calls := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/instruments":
			json.NewEncoder(w).Encode([]map[string]any{{"instrument_id": 1, "symbol": "NVDA-USD", "category": "equity"}})
		case "/tickers":
			json.NewEncoder(w).Encode([]map[string]any{{"instrument_id": 1, "mark_price": "110"}})
		case "/klines":
			interval := r.URL.Query().Get("interval")
			calls[interval]++
			step := map[string]time.Duration{"4h": Interval, "15m": fineInterval}[interval]
			since, _ := strconv.ParseInt(r.URL.Query().Get("start_timestamp"), 10, 64)
			var rows [][]any
			for at := time.Now().Add(-740 * 24 * time.Hour).Truncate(step); at.Before(time.Now()); at = at.Add(step) {
				if at.UnixMilli() >= since {
					rows = append(rows, []any{at.UnixMilli(), "100", "100", "100", "100", "1"})
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"data": rows, "more": false})
		}
	}))
	defer srv.Close()
	w := NewWatcher(Config{Client: &Client{HTTP: srv.Client(), Base: srv.URL}, Params: rsi.DefaultParams()})
	w.refresh(context.Background())
	w.refresh(context.Background())
	assets := w.Snapshot().Assets
	if len(assets) != 1 || calls["4h"] != 2 || calls["15m"] != 2 {
		t.Fatalf("assets=%d calls=%v", len(assets), calls)
	}
	for i, m := range assets[0].Moves {
		if math.Abs(m-10) > 1e-9 {
			t.Errorf("%s move = %v, want 10", MoveWindows[i], m)
		}
	}
}

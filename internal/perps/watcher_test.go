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
		price := func(at time.Time) float64 { return 1000 - now.Sub(at).Hours() }
		out = append(out, Candle{Time: t, Open: price(t), Close: price(t.Add(interval))})
	}
	return out
}

func TestMovesCompareWithThePriceThatLongAgo(t *testing.T) {
	now := time.Date(2026, 12, 22, 13, 0, 0, 0, time.UTC)
	a := Evaluate(Asset{Price: 1000, Fine: ramp(now, fineInterval, fineHistory)}, ramp(now, Interval, 10*24*time.Hour), rsi.DefaultParams(), now)
	for i, window := range MoveWindows {
		want := (1000/(1000-window.Hours()) - 1) * 100
		if math.Abs(a.Moves[i]-want) > 1e-9 {
			t.Errorf("%s: got %v, want %v", window, a.Moves[i], want)
		}
	}
}

func TestMovesWithoutFineCandles(t *testing.T) {
	now := time.Date(2026, 12, 22, 13, 0, 0, 0, time.UTC)
	a := Evaluate(Asset{Price: 1000}, ramp(now, Interval, 2*24*time.Hour), rsi.DefaultParams(), now)
	if !math.IsNaN(a.Moves[0]) || math.IsNaN(a.Moves[1]) || math.IsNaN(a.Moves[3]) || !math.IsNaN(a.Moves[4]) {
		t.Fatalf("expected only 4h to 1d from two days of 4h candles, got %v", a.Moves)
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
			for at := time.Now().Add(-8 * 24 * time.Hour).Truncate(step); at.Before(time.Now()); at = at.Add(step) {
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

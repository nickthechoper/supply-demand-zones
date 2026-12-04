package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"supplydemand/internal/store"
	"supplydemand/internal/yahoo"
)

func TestAddAndRemoveSymbol(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	fetchDaily = func(symbol, _ string) ([]yahoo.Bar, error) {
		if symbol == "NOPE" {
			return nil, errors.New("404")
		}
		return []yahoo.Bar{{Time: time.Date(2026, 12, 3, 14, 30, 0, 0, time.UTC), High: 11, Low: 9, Close: 10, Volume: 100}}, nil
	}
	defer func() { fetchDaily = yahoo.FetchDaily }()

	changed := 0
	h := New(st, Config{Lookback: 500, ChartBars: 800, ThresholdPct: 10, Resolution: 50, SymbolsChanged: func() { changed++ }}).Routes()
	do := func(method, target, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, target, strings.NewReader(body)))
		return rec
	}

	if rec := do(http.MethodPost, "/api/symbols", `{"symbol":" brk.b "}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"added":true`) {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	if ok, _ := st.HasSymbol("BRK-B"); !ok {
		t.Fatal("BRK.B should be stored as Yahoo's BRK-B")
	}
	if bars, _ := st.LatestBars("BRK-B", 10); len(bars) != 1 {
		t.Fatalf("bars should be fetched on add, got %d", len(bars))
	}
	if rec := do(http.MethodPost, "/api/symbols", `{"symbol":"BRK-B"}`); !strings.Contains(rec.Body.String(), `"added":false`) {
		t.Fatalf("re-adding should be a no-op: %s", rec.Body)
	}
	if rec := do(http.MethodPost, "/api/symbols", `{"symbol":"NOPE"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown ticker should be rejected, got %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/api/data?symbol=brk-b", ""); rec.Code != http.StatusOK {
		t.Fatalf("an added ticker should be served right away, got %d %s", rec.Code, rec.Body)
	}
	if rec := do(http.MethodDelete, "/api/symbols?symbol=BRK-B", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/api/data?symbol=BRK-B", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("a removed ticker should no longer be served, got %d", rec.Code)
	}
	if changed != 2 {
		t.Fatalf("workers should be nudged on add and remove, got %d", changed)
	}
}

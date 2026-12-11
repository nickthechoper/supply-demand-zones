package perps

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"testing"
	"time"
)

type memFunding struct {
	rates    map[int64]float64
	complete bool
}

func (m *memFunding) SaveFunding(id int, rates []FundingRate) error {
	for _, r := range rates {
		m.rates[r.Time.UnixMilli()] = r.Rate
	}
	return nil
}

func (m *memFunding) FundingRange(id int) (time.Time, time.Time, error) {
	var lo, hi int64
	for ts := range m.rates {
		if lo == 0 || ts < lo {
			lo = ts
		}
		if ts > hi {
			hi = ts
		}
	}
	if lo == 0 {
		return time.Time{}, time.Time{}, nil
	}
	return time.UnixMilli(lo).UTC(), time.UnixMilli(hi).UTC(), nil
}

func (m *memFunding) FundingComplete(id int) (bool, error) { return m.complete, nil }
func (m *memFunding) SetFundingComplete(id int) error      { m.complete = true; return nil }

func fakeFundingAPI(t *testing.T, hours []int64, pageSize int) (*httptest.Server, *int) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		end, _ := strconv.ParseInt(r.URL.Query().Get("end_timestamp"), 10, 64)
		var page []map[string]any
		more := false
		for i := len(hours) - 1; i >= 0; i-- {
			if hours[i] > end {
				continue
			}
			if len(page) == pageSize {
				more = true
				break
			}
			page = append(page, map[string]any{"funding_rate": "0.0001", "timestamp": hours[i]})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": page, "more": more})
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func hourly(n int) []int64 {
	start := time.Now().Add(-time.Duration(n) * time.Hour).Truncate(time.Hour)
	out := make([]int64, n)
	for i := range out {
		out[i] = start.Add(time.Duration(i) * time.Hour).UnixMilli()
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func TestFundingSyncBackfillsThenCatchesUp(t *testing.T) {
	hours := hourly(450)
	srv, calls := fakeFundingAPI(t, hours, 100)
	store := &memFunding{rates: map[int64]float64{}}
	f := &FundingSyncer{Store: store, Client: &Client{HTTP: srv.Client(), Base: srv.URL}, Pacing: time.Nanosecond, BackfillMax: 2}

	more, err := f.sync(context.Background(), 1)
	if err != nil || !more || len(store.rates) != 300 || store.complete {
		t.Fatalf("first cycle: more=%v err=%v stored=%d complete=%v", more, err, len(store.rates), store.complete)
	}
	more, err = f.sync(context.Background(), 1)
	if err != nil || more || len(store.rates) != 450 || !store.complete {
		t.Fatalf("second cycle: more=%v err=%v stored=%d complete=%v", more, err, len(store.rates), store.complete)
	}

	*calls = 0
	if more, err = f.sync(context.Background(), 1); err != nil || more || *calls != 1 {
		t.Fatalf("idle cycle: more=%v err=%v calls=%d", more, err, *calls)
	}
}

func TestFundingSyncShortHistoryCompletesAtOnce(t *testing.T) {
	srv, _ := fakeFundingAPI(t, hourly(40), 100)
	store := &memFunding{rates: map[int64]float64{}}
	f := &FundingSyncer{Store: store, Client: &Client{HTTP: srv.Client(), Base: srv.URL}, Pacing: time.Nanosecond}
	more, err := f.sync(context.Background(), 1)
	if err != nil || more || len(store.rates) != 40 || !store.complete {
		t.Fatalf("more=%v err=%v stored=%d complete=%v", more, err, len(store.rates), store.complete)
	}
}

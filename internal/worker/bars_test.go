package worker

import (
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"supplydemand/internal/store"
	"supplydemand/internal/yahoo"
)

type fakeYahoo struct {
	ranges map[string]yahoo.History
	errs   map[string]error
	calls  []string
}

func (f *fakeYahoo) fetch(_, rangeStr string) (yahoo.History, error) {
	f.calls = append(f.calls, rangeStr)
	return f.ranges[rangeStr], f.errs[rangeStr]
}

func dailyBars(end time.Time, n int, price func(age int) float64) []yahoo.Bar {
	bars := make([]yahoo.Bar, n)
	for i := range bars {
		age := n - 1 - i
		p := price(age)
		bars[i] = yahoo.Bar{Time: end.AddDate(0, 0, -age), Open: p, High: p, Low: p, Close: p, Volume: 1000 / p}
	}
	return bars
}

func flat(p float64) func(int) float64 { return func(int) float64 { return p } }

func setup(t *testing.T) (Config, *fakeYahoo, time.Time) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertSymbol("ABC"); err != nil {
		t.Fatal(err)
	}
	fake := &fakeYahoo{ranges: map[string]yahoo.History{}, errs: map[string]error{}}
	fetchHistory = fake.fetch
	t.Cleanup(func() {
		fetchHistory = yahoo.FetchHistory
		st.Close()
	})
	return Config{Store: st, FetchRange: "5y"}, fake, time.Now().UTC().Truncate(24 * time.Hour).Add(-10 * time.Hour)
}

func refresh(t *testing.T, cfg Config, fake *fakeYahoo, want outcome, calls ...string) {
	t.Helper()
	fake.calls = nil
	if got := refreshBars(cfg, "ABC"); got != want {
		t.Fatalf("outcome %v, want %v", got, want)
	}
	if !reflect.DeepEqual(fake.calls, calls) {
		t.Fatalf("fetched %v, want %v", fake.calls, calls)
	}
}

func checkCloses(t *testing.T, cfg Config, count int, want func(age int) float64) {
	t.Helper()
	bars, err := cfg.Store.LatestBars("ABC", 10000)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != count {
		t.Fatalf("%d bars saved, want %d", len(bars), count)
	}
	for i, b := range bars {
		age := count - 1 - i
		if math.Abs(b.Close-want(age)) > 1e-9 {
			t.Fatalf("close %d days back is %v, want %v", age, b.Close, want(age))
		}
	}
}

func TestAlreadyBrokenHistoryIsRepairedOnce(t *testing.T) {
	cfg, fake, end := setup(t)
	broken := func(age int) float64 {
		if age < 26 {
			return 100
		}
		return 800
	}
	if err := cfg.Store.UpsertBars("ABC", dailyBars(end, 120, broken)); err != nil {
		t.Fatal(err)
	}
	split := yahoo.Split{Time: end.AddDate(0, 0, -19), Ratio: 8}
	fake.ranges["5y"] = yahoo.History{Bars: dailyBars(end, 100, flat(100)), Splits: []yahoo.Split{split}}
	fake.ranges["5d"] = yahoo.History{Bars: dailyBars(end, 5, flat(100))}

	refresh(t, cfg, fake, fetched, "5y")
	checkCloses(t, cfg, 120, flat(100))
	refresh(t, cfg, fake, fetched, "5d")
	refresh(t, cfg, fake, fetched, "5d")
}

func TestNewSplitReplacesHistory(t *testing.T) {
	for name, splits := range map[string]bool{"overlap differs": false, "split event": true} {
		t.Run(name, func(t *testing.T) {
			cfg, fake, end := setup(t)
			if err := cfg.Store.ReplaceHistory("ABC", dailyBars(end, 100, flat(300)), end); err != nil {
				t.Fatal(err)
			}
			ratio := 3.0
			var events []yahoo.Split
			if splits {
				ratio = 1.05
				events = []yahoo.Split{{Time: time.Now().Add(-time.Minute), Ratio: ratio}}
			}
			fake.ranges["5y"] = yahoo.History{Bars: dailyBars(end, 90, flat(300/ratio)), Splits: events}
			fake.ranges["5d"] = yahoo.History{Bars: dailyBars(end, 5, flat(300/ratio)), Splits: events}

			refresh(t, cfg, fake, fetched, "5d", "5y")
			checkCloses(t, cfg, 100, flat(300/ratio))
			refresh(t, cfg, fake, fetched, "5d")
		})
	}
}

func TestGenuineMoveIsKept(t *testing.T) {
	cfg, fake, end := setup(t)
	jump := func(age int) float64 {
		if age < 3 {
			return 277
		}
		return 100
	}
	fake.ranges["5y"] = yahoo.History{Bars: dailyBars(end, 100, jump)}
	fake.ranges["5d"] = yahoo.History{Bars: dailyBars(end, 5, jump)}

	refresh(t, cfg, fake, fetched, "5y")
	refresh(t, cfg, fake, fetched, "5d")
	checkCloses(t, cfg, 100, jump)
}

func TestFailedRepairKeepsSavedBarsAndRetries(t *testing.T) {
	cfg, fake, end := setup(t)
	if err := cfg.Store.ReplaceHistory("ABC", dailyBars(end, 100, flat(300)), end); err != nil {
		t.Fatal(err)
	}
	fake.ranges["5d"] = yahoo.History{Bars: dailyBars(end, 5, flat(100))}
	fake.errs["5y"] = errors.New("503")
	refresh(t, cfg, fake, failed, "5d", "5y")
	checkCloses(t, cfg, 100, flat(300))

	delete(fake.errs, "5y")
	fake.ranges["5y"] = yahoo.History{Bars: dailyBars(end, 100, flat(300))}
	refresh(t, cfg, fake, failed, "5d", "5y")
	checkCloses(t, cfg, 100, flat(300))

	fake.ranges["5y"] = yahoo.History{Bars: dailyBars(end, 100, flat(100))}
	refresh(t, cfg, fake, fetched, "5d", "5y")
	checkCloses(t, cfg, 100, flat(100))
}

func TestDelistedStockKeepsItsHistory(t *testing.T) {
	cfg, fake, end := setup(t)
	if err := cfg.Store.UpsertBars("ABC", dailyBars(end, 100, flat(50))); err != nil {
		t.Fatal(err)
	}
	fake.ranges["5y"] = yahoo.History{Bars: dailyBars(end, 1, flat(50))}
	refresh(t, cfg, fake, fetched, "5y")
	checkCloses(t, cfg, 100, flat(50))
}

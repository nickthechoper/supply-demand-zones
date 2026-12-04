package worker

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"supplydemand/internal/shortvol"
	"supplydemand/internal/store"
)

func TestSyncShortVolume(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	var calls []string
	fetch := func(date time.Time, symbols []string) (map[string]shortvol.Day, bool, error) {
		key := date.Format(time.DateOnly)
		calls = append(calls, key)
		if key == "2026-12-04" || key == "2026-11-26" {
			return nil, false, nil
		}
		rows := map[string]shortvol.Day{}
		for _, s := range symbols {
			rows[s] = shortvol.Day{Date: key, Short: 40, Total: 100}
		}
		return rows, true, nil
	}
	ctx := context.Background()

	stored, missing, err := syncShortVolume(ctx, st, []string{"MCD"}, 10, now, 0, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if stored != 7 || missing != 2 || len(calls) != 9 {
		t.Fatalf("stored=%d missing=%d calls=%v", stored, missing, calls)
	}
	if calls[0] != "2026-12-04" {
		t.Fatalf("newest day should be fetched first, got %v", calls)
	}

	calls = nil
	if _, _, err := syncShortVolume(ctx, st, []string{"MCD"}, 10, now.Add(30*time.Minute), 0, fetch); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("nothing should be refetched yet, got %v", calls)
	}

	calls = nil
	if _, _, err := syncShortVolume(ctx, st, []string{"MCD"}, 10, now.Add(2*time.Hour), 0, fetch); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != "2026-12-04" {
		t.Fatalf("only today's missing file should be retried, and not the settled holiday: %v", calls)
	}

	calls = nil
	if _, _, err := syncShortVolume(ctx, st, []string{"GRAB", "MCD"}, 10, now.Add(2*time.Hour), 0, fetch); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 7 {
		t.Fatalf("a newly tracked symbol should refetch the found days, got %v", calls)
	}

	days, err := st.ShortVolume("GRAB", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 7 || days[0].Date != "2026-11-24" || days[6].Date != "2026-12-03" {
		t.Fatalf("unexpected GRAB days %+v", days)
	}
}

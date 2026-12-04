package worker

import (
	"context"
	"log"
	"time"

	"supplydemand/internal/shortvol"
	"supplydemand/internal/store"
)

const (
	shortVolumeRefresh    = 30 * time.Minute
	shortVolumeRetryAfter = time.Hour
	shortVolumeSettled    = 4 * 24 * time.Hour
)

type shortVolumeFetch func(date time.Time, symbols []string) (map[string]shortvol.Day, bool, error)

func RunShortVolume(ctx context.Context, st *store.Store, historyDays int, pacing time.Duration, wake <-chan struct{}) {
	for {
		sorted, err := st.ListSymbols()
		if err != nil {
			log.Printf("worker: listing symbols for short volume: %v", err)
		}
		if len(sorted) > 0 {
			stored, missing, err := syncShortVolume(ctx, st, sorted, historyDays, time.Now().UTC(), pacing, shortvol.Fetch)
			if err != nil {
				log.Printf("worker: short volume sync stopped early: %v", err)
			}
			if stored > 0 || missing > 0 {
				activity.Printf("worker: short volume sync stored %d day(s), %d day(s) without a FINRA file", stored, missing)
			}
		}
		if !wait(ctx, shortVolumeRefresh, wake) {
			return
		}
	}
}

func syncShortVolume(ctx context.Context, st *store.Store, symbols []string, historyDays int, now time.Time, pacing time.Duration, fetch shortVolumeFetch) (stored, missing int, err error) {
	days, err := st.ShortVolumeDays()
	if err != nil {
		return 0, 0, err
	}
	for _, date := range shortvol.WeekdaysBack(now, historyDays) {
		if ctx.Err() != nil {
			return stored, missing, nil
		}
		key := date.Format(time.DateOnly)
		if rec, ok := days[key]; ok && !needsShortVolume(rec, symbols, date, now) {
			continue
		}
		rows, found, err := fetch(date, symbols)
		if err != nil {
			return stored, missing, err
		}
		if err := st.SaveShortVolumeDay(key, found, symbols, rows, now); err != nil {
			return stored, missing, err
		}
		if found {
			stored++
		} else {
			missing++
		}
		if !sleep(ctx, pacing) {
			return stored, missing, nil
		}
	}
	return stored, missing, nil
}

func needsShortVolume(rec store.ShortVolumeDay, symbols []string, date, now time.Time) bool {
	if !rec.Found {
		return now.Sub(date) < shortVolumeSettled && now.Sub(rec.FetchedAt) >= shortVolumeRetryAfter
	}
	for _, s := range symbols {
		if !rec.Symbols[s] {
			return true
		}
	}
	return false
}

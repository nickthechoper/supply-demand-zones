package worker

import (
	"context"
	"io"
	"log"
	"net/http"
	"sort"
	"time"

	"supplydemand/internal/bondhist"
	"supplydemand/internal/finra"
	"supplydemand/internal/openinsider"
	"supplydemand/internal/store"
	"supplydemand/internal/yahoo"
)

const (
	retryBaseDelay = 5 * time.Minute
	retryMaxDelay  = 6 * time.Hour

	barsEvery         = 5 * time.Minute
	fundamentalsEvery = 12 * time.Hour
	companyEvery      = 24 * time.Hour
	insiderEvery      = 6 * time.Hour
	bondsEvery        = 6 * time.Hour
)

var activity = log.New(io.Discard, "", log.LstdFlags)

func SetActivityLog(w io.Writer) {
	activity.SetOutput(w)
}

type outcome int

const (
	skipped outcome = iota
	fetched
	failed
)

type backoff struct {
	failures int
	retryAt  time.Time
}

type retries map[string]backoff

func (r retries) ready(key string, now time.Time) bool {
	return !now.Before(r[key].retryAt)
}

func (r retries) succeed(key string) {
	delete(r, key)
}

func (r retries) fail(key string, now time.Time) (int, time.Duration) {
	b := r[key]
	b.failures++
	delay := retryDelay(b.failures)
	b.retryAt = now.Add(delay)
	r[key] = b
	return b.failures, delay
}

func retryDelay(failures int) time.Duration {
	if failures <= 1 {
		return retryBaseDelay
	}
	if failures > 8 {
		return retryMaxDelay
	}
	return min(retryBaseDelay<<(failures-1), retryMaxDelay)
}

type Config struct {
	Store      *store.Store
	Peers      map[string][]string
	FetchRange string
	Pacing     time.Duration
	AfterBars  func(symbol string)
	AfterBonds func(symbol string)
	Wake       <-chan struct{}
}

func BackfillNames(st *store.Store, symbols []string) {
	for _, symbol := range symbols {
		name, err := st.SymbolName(symbol)
		if err != nil {
			log.Printf("worker: checking stored name for %s: %v", symbol, err)
			continue
		}
		if name != "" {
			continue
		}

		storedName, err := nameFromStoredCompanyData(st, symbol)
		if err != nil {
			log.Printf("worker: checking stored company data for %s: %v", symbol, err)
			continue
		}
		if storedName == "" {
			continue
		}
		if err := st.SetSymbolName(symbol, storedName); err != nil {
			log.Printf("worker: warning: could not store name for %s: %v", symbol, err)
			continue
		}
		activity.Printf("worker: stored name %q for %s (from cached company data)", storedName, symbol)
	}
}

func nameFromStoredCompanyData(st *store.Store, symbol string) (string, error) {
	companyData, _, ok, err := st.CompanyData(symbol)
	if err != nil || !ok {
		return "", err
	}
	return companyData.OwnName(symbol), nil
}

type task struct {
	symbol    string
	name      string
	updatedAt time.Time
	every     time.Duration
	run       func() outcome
}

func Run(ctx context.Context, cfg Config) {
	pending := retries{}

	for {
		if ctx.Err() != nil {
			return
		}

		client, crumb, err := yahoo.NewAuthedClient()
		if err != nil {
			log.Printf("worker: could not start authed session: %v", err)
			if !sleep(ctx, time.Minute) {
				return
			}
			continue
		}

		tasks, symbols, err := oldestFirst(cfg, client, crumb, time.Now())
		if err != nil {
			log.Printf("worker: listing fetch times: %v", err)
			if !sleep(ctx, time.Minute) {
				return
			}
			continue
		}

		var fetches, failures, deferred int
		for _, t := range tasks {
			key := t.symbol + "/" + t.name
			if time.Since(t.updatedAt) < t.every {
				continue
			}
			if !pending.ready(key, time.Now()) {
				deferred++
				continue
			}

			switch t.run() {
			case skipped:
				continue
			case fetched:
				fetches++
				pending.succeed(key)
			case failed:
				failures++
				attempts, delay := pending.fail(key, time.Now())
				log.Printf("worker: %s for %s failed (attempt %d), retrying in %s", t.name, t.symbol, attempts, delay)
			}

			if !sleep(ctx, cfg.Pacing) {
				return
			}
		}
		if fetches > 0 || failures > 0 {
			activity.Printf("worker: cycle done across %d symbols: %d fetched, %d failed, %d waiting to retry", symbols, fetches, failures, deferred)
		}

		if !wait(ctx, time.Minute, cfg.Wake) {
			return
		}
	}
}

func oldestFirst(cfg Config, client *http.Client, crumb string, now time.Time) ([]task, int, error) {
	times, err := cfg.Store.ListFetchTimes()
	if err != nil {
		return nil, 0, err
	}

	var tasks []task
	for _, ft := range times {
		symbol := ft.Symbol
		if ft.Name == "" {
			tasks = append(tasks, task{symbol, "name", time.Time{}, 0, func() outcome { return refreshSymbolName(cfg, client, crumb, symbol) }})
		}
		tasks = append(tasks,
			task{symbol, "bars", ft.Bars, barsEvery, func() outcome { return refreshBars(cfg, symbol) }},
			task{symbol, "fundamentals", ft.Fundamentals, fundamentalsEvery, func() outcome { return refreshFundamentals(cfg, client, crumb, symbol) }},
			task{symbol, "company data", ft.CompanyData, companyEvery, func() outcome { return refreshCompanyData(cfg, client, crumb, symbol) }},
			task{symbol, "insider trades", ft.Insider, insiderEvery, func() outcome { return refreshInsiderTrades(cfg, symbol) }},
			task{symbol, "bonds", ft.Bonds, bondsEvery, func() outcome { return refreshBonds(cfg, symbol) }},
		)
	}

	sort.SliceStable(tasks, func(i, j int) bool {
		return tasks[i].updatedAt.Before(tasks[j].updatedAt)
	})
	return tasks, len(times), nil
}

func wait(ctx context.Context, d time.Duration, wake <-chan struct{}) bool {
	select {
	case <-time.After(d):
		return true
	case <-wake:
		return true
	case <-ctx.Done():
		return false
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}

var incrementalRanges = []struct {
	maxGap time.Duration
	name   string
}{
	{4 * 24 * time.Hour, "5d"},
	{25 * 24 * time.Hour, "1mo"},
	{85 * 24 * time.Hour, "3mo"},
	{175 * 24 * time.Hour, "6mo"},
	{360 * 24 * time.Hour, "1y"},
}

const restatedPct = 8

var fetchHistory = yahoo.FetchHistory

func barsRange(cfg Config, symbol string, now time.Time) (string, time.Time, error) {
	synced, err := cfg.Store.HistorySyncedAt(symbol)
	if err != nil || synced.IsZero() {
		return cfg.FetchRange, synced, err
	}
	latest, err := cfg.Store.LatestBars(symbol, 1)
	if err != nil || len(latest) == 0 {
		return cfg.FetchRange, synced, err
	}
	gap := now.Sub(latest[0].Time)
	for _, r := range incrementalRanges {
		if gap < r.maxGap {
			return r.name, synced, nil
		}
	}
	return cfg.FetchRange, synced, nil
}

func restated(saved, fresh []yahoo.Bar) bool {
	opens := make(map[string]float64, len(saved))
	for _, b := range saved {
		opens[b.Time.Format(time.DateOnly)] = b.Open
	}
	for _, b := range fresh {
		open := opens[b.Time.Format(time.DateOnly)]
		if open <= 0 || b.Open <= 0 {
			continue
		}
		if max(open/b.Open, b.Open/open) > 1+restatedPct/100.0 {
			return true
		}
	}
	return false
}

func splitSince(splits []yahoo.Split, synced, now time.Time) bool {
	for _, s := range splits {
		if s.Time.After(synced) && !s.Time.After(now) {
			return true
		}
	}
	return false
}

func refreshBars(cfg Config, symbol string) outcome {
	now := time.Now()
	rangeStr, synced, err := barsRange(cfg, symbol, now)
	if err != nil {
		log.Printf("worker: checking saved bars for %s: %v", symbol, err)
		return failed
	}

	history, err := fetchHistory(symbol, rangeStr)
	if err != nil {
		log.Printf("worker: warning: could not fetch bars for %s: %v", symbol, err)
		return failed
	}

	store := func(symbol string, bars []yahoo.Bar) error {
		return cfg.Store.ReplaceHistory(symbol, bars, now)
	}
	if rangeStr != cfg.FetchRange {
		saved, err := cfg.Store.LatestBars(symbol, len(history.Bars)+5)
		if err != nil {
			log.Printf("worker: checking saved bars for %s: %v", symbol, err)
			return failed
		}
		if splitSince(history.Splits, synced, now) || restated(saved, history.Bars) {
			full, err := fetchHistory(symbol, cfg.FetchRange)
			if err != nil {
				log.Printf("worker: warning: could not refetch restated history for %s: %v", symbol, err)
				return failed
			}
			if restated(full.Bars, history.Bars) {
				log.Printf("worker: warning: yahoo's %s and %s bars for %s disagree, keeping the saved ones", rangeStr, cfg.FetchRange, symbol)
				return failed
			}
			log.Printf("worker: yahoo restated %s after a split, replacing its saved history", symbol)
			history, rangeStr = full, cfg.FetchRange
		} else {
			store = cfg.Store.UpsertBars
		}
	}

	if err := store(symbol, history.Bars); err != nil {
		log.Printf("worker: warning: could not store bars for %s: %v", symbol, err)
		return failed
	}
	activity.Printf("worker: stored %d bars for %s (range %s)", len(history.Bars), symbol, rangeStr)
	if cfg.AfterBars != nil {
		cfg.AfterBars(symbol)
	}
	return fetched
}

func refreshFundamentals(cfg Config, client *http.Client, crumb, symbol string) outcome {
	fundamentals, err := yahoo.FetchFundamentalsWithClient(client, crumb, symbol)
	if err != nil {
		log.Printf("worker: warning: could not fetch fundamentals for %s: %v", symbol, err)
		return failed
	}
	if err := cfg.Store.SetFundamentals(symbol, fundamentals); err != nil {
		log.Printf("worker: warning: could not store fundamentals for %s: %v", symbol, err)
		return failed
	}
	activity.Printf("worker: stored fundamentals for %s", symbol)
	return fetched
}

func refreshCompanyData(cfg Config, client *http.Client, crumb, symbol string) outcome {
	companyData, err := yahoo.FetchCompanyDataWithClient(client, crumb, symbol, cfg.Peers[symbol])
	if err != nil {
		log.Printf("worker: warning: could not fetch company data for %s: %v", symbol, err)
		return failed
	}
	if err := cfg.Store.SetCompanyData(symbol, companyData); err != nil {
		log.Printf("worker: warning: could not store company data for %s: %v", symbol, err)
		return failed
	}
	if name := companyData.OwnName(symbol); name != "" {
		if err := cfg.Store.SetSymbolName(symbol, name); err != nil {
			log.Printf("worker: warning: could not store company name for %s: %v", symbol, err)
		}
	}
	activity.Printf("worker: stored company data for %s", symbol)
	return fetched
}

func refreshInsiderTrades(cfg Config, symbol string) outcome {
	trades, err := openinsider.Fetch(symbol, openinsider.WindowDays)
	if err != nil {
		log.Printf("worker: warning: could not fetch insider trades for %s: %v", symbol, err)
		return failed
	}
	if err := cfg.Store.SetInsiderTrades(symbol, trades); err != nil {
		log.Printf("worker: warning: could not store insider trades for %s: %v", symbol, err)
		return failed
	}
	activity.Printf("worker: stored %d insider trades for %s", len(trades), symbol)
	return fetched
}

func refreshBonds(cfg Config, symbol string) outcome {
	name, err := cfg.Store.SymbolName(symbol)
	if err != nil {
		log.Printf("worker: looking up name for %s: %v", symbol, err)
	}
	bonds, err := finra.Fetch(symbol, name)
	if err != nil {
		log.Printf("worker: warning: could not fetch bonds for %s: %v", symbol, err)
		return failed
	}
	if err := cfg.Store.SetBonds(symbol, bonds); err != nil {
		log.Printf("worker: warning: could not store bonds for %s: %v", symbol, err)
		return failed
	}
	activity.Printf("worker: stored %d bonds for %s", len(bonds), symbol)
	if b, ok := finra.Headline(bonds, time.Now().UTC()); ok {
		if history, err := bondhist.Sync(cfg.Store, b); err != nil {
			log.Printf("worker: warning: could not update yield history for %s bond %s: %v", symbol, b.Symbol, err)
		} else {
			activity.Printf("worker: %d days of yield history for %s bond %s", len(history), symbol, b.Symbol)
		}
	}
	if cfg.AfterBonds != nil {
		cfg.AfterBonds(symbol)
	}
	return fetched
}

func refreshSymbolName(cfg Config, client *http.Client, crumb, symbol string) outcome {
	name, err := cfg.Store.SymbolName(symbol)
	if err != nil {
		log.Printf("worker: checking stored name for %s: %v", symbol, err)
		return skipped
	}
	if name != "" {
		return skipped
	}

	if storedName, err := nameFromStoredCompanyData(cfg.Store, symbol); err != nil {
		log.Printf("worker: checking stored company data for %s: %v", symbol, err)
	} else if storedName != "" {
		if err := cfg.Store.SetSymbolName(symbol, storedName); err != nil {
			log.Printf("worker: warning: could not store name for %s: %v", symbol, err)
			return skipped
		}
		activity.Printf("worker: stored name %q for %s (from cached company data)", storedName, symbol)
		return skipped
	}

	quotes, err := yahoo.FetchPeerQuotes(client, crumb, symbol, nil)
	if err != nil || len(quotes) == 0 {
		log.Printf("worker: warning: could not fetch name for %s: %v", symbol, err)
		return failed
	}
	if err := cfg.Store.SetSymbolName(symbol, quotes[0].Name); err != nil {
		log.Printf("worker: warning: could not store name for %s: %v", symbol, err)
		return failed
	}
	activity.Printf("worker: stored name %q for %s", quotes[0].Name, symbol)
	return fetched
}

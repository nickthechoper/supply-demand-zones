package main

import (
	"context"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"supplydemand/internal/boj"
	"supplydemand/internal/openinsider"
	"supplydemand/internal/perps"
	"supplydemand/internal/rsi"
	"supplydemand/internal/server"
	"supplydemand/internal/store"
	"supplydemand/internal/tic"
	"supplydemand/internal/worker"
)

var defaultPeers = map[string][]string{
	"MCD":  {"YUM", "SBUX", "QSR", "WEN"},
	"GRAB": {"UBER", "DASH", "SE"},
	"JOBY": {"ACHR", "LILM", "EH"},
}

func main() {
	symbols := flag.String("symbols", "MCD,GRAB,JOBY", "comma-separated ticker symbols to track")
	symbolsCSV := flag.String("symbols-csv", "", "path to a CSV file with a \"Symbol\" column to import tickers from")
	dbPath := flag.String("db", "data/dashboard.db", "path to the SQLite database file")
	lookback := flag.Int("lookback", 500, "number of most recent daily bars used to build zones")
	chartBars := flag.Int("chart-bars", 800, "number of most recent daily bars served to the chart (>= lookback, gives range buttons like 2Y room to work)")
	threshold := flag.Float64("threshold", 10.0, "volume threshold %% that defines a zone edge")
	resolution := flag.Int("resolution", 50, "number of price bins spanning the lookback's price range")
	addr := flag.String("addr", ":8080", "address to serve the dashboard on")
	webDir := flag.String("webdir", "web", "directory containing the dashboard's static frontend")
	fetchRange := flag.String("fetch-range", "5y", "Yahoo Finance history range to fetch")
	fetchPacing := flag.Duration("fetch-pacing", time.Second, "delay between individual Yahoo Finance requests made by the background worker")
	logPath := flag.String("log-file", "data/dashboard.log", "file that receives all log output, including routine fetch activity kept off the terminal")
	alertDepth := flag.Float64("alert-depth", 0.05, "how far up the demand zone, as a fraction of its height from the bottom, still counts as its low end")
	perpsOn := flag.Bool("perps", true, "watch Polymarket perps on 4h candles for RSI long/short setups")
	perpsSymbols := flag.String("perps-symbols", "BTC,ETH,XRP", "comma-separated perps to watch, e.g. BTC,ETH,NVDA (empty with no categories watches all)")
	perpsCategories := flag.String("perps-categories", "equity", "comma-separated perp categories to watch in full on top of -perps-symbols, e.g. equity,index,pre_ipo")
	perpsLow := flag.Float64("perps-rsi-low", 17, "RSI level that counts as oversold (long setups)")
	perpsHigh := flag.Float64("perps-rsi-high", 83, "RSI level that counts as overbought (short setups)")
	perpsRSIPeriod := flag.Int("perps-rsi-period", 14, "RSI length")
	perpsMAPeriod := flag.Int("perps-rsi-ma", 14, "length of the simple moving average of RSI")
	perpsWindow := flag.Int("perps-window", 6, "4h candles back an RSI extreme still counts once RSI turns (6 = 24h)")
	perpsHistory := flag.Int("perps-history", 0, "4h candles kept per perp, used for RSI and charts (0 keeps the full history the API has)")
	perpsRefresh := flag.Duration("perps-refresh", 10*time.Minute, "how often to refresh perps candles")
	stocksWindow := flag.Int("stocks-rsi-window", 3, "trading days back an RSI extreme still counts once a tracked stock's daily RSI turns")
	shortHistory := flag.Int("short-history-days", 730, "calendar days of FINRA daily short volume to keep downloaded for tracked stocks (0 disables)")
	shortSpike := flag.Float64("short-spike-pts", 10, "points above its own 20-day average a stock's short volume share must reach to count as a spike")
	flag.Parse()

	if err := os.MkdirAll(filepath.Dir(*logPath), 0o755); err != nil {
		log.Fatalf("creating log directory: %v", err)
	}
	logFile, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		log.Fatalf("opening log file: %v", err)
	}
	defer logFile.Close()
	if info, statErr := os.Stderr.Stat(); statErr == nil && info.Mode()&os.ModeCharDevice != 0 {
		log.SetOutput(io.MultiWriter(os.Stderr, logFile))
	} else {
		log.SetOutput(logFile)
	}
	worker.SetActivityLog(logFile)

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("opening store: %v", err)
	}
	defer st.Close()

	explicitSymbols := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "symbols" {
			explicitSymbols = true
		}
	})

	existing, err := st.ListSymbols()
	if err != nil {
		log.Fatalf("listing tracked symbols: %v", err)
	}
	if explicitSymbols || (len(existing) == 0 && *symbolsCSV == "") {
		for _, symbol := range strings.Split(*symbols, ",") {
			symbol = strings.TrimSpace(symbol)
			if symbol == "" {
				continue
			}
			if err := st.UpsertSymbol(symbol); err != nil {
				log.Fatalf("tracking symbol %s: %v", symbol, err)
			}
		}
	}

	if *symbolsCSV != "" {
		imported, err := importSymbolsCSV(st, *symbolsCSV)
		if err != nil {
			log.Fatalf("importing symbols from %s: %v", *symbolsCSV, err)
		}
		log.Printf("imported %d symbols from %s", imported, *symbolsCSV)
	}

	trackedSymbols, err := st.ListSymbols()
	if err != nil {
		log.Fatalf("listing tracked symbols: %v", err)
	}
	if len(trackedSymbols) == 0 {
		log.Fatalf("no symbols tracked; pass -symbols or -symbols-csv")
	}

	stockRSIParams := rsi.Params{
		Period:   *perpsRSIPeriod,
		MAPeriod: *perpsMAPeriod,
		Low:      *perpsLow,
		High:     *perpsHigh,
		Window:   *stocksWindow,
		Moves:    [3]int{1, 5, 21},
		Unit:     "days",
	}

	worker.BackfillNames(st, trackedSymbols)
	openinsider.UseLatestStore(st.LatestInsider, st.SetLatestInsider)
	boj.UseStore(func() ([]byte, time.Time, bool) { return st.Blob("boj_flows") }, func(b []byte) error { return st.SetBlob("boj_flows", b) })
	tic.UseStore(func() ([]byte, time.Time, bool) { return st.Blob("tic_flows") }, func(b []byte) error { return st.SetBlob("tic_flows", b) })

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	openinsider.StartLatestRefresh(ctx)

	var perpsWatcher *perps.Watcher
	if *perpsOn {
		perpsWatcher = perps.NewWatcher(perps.Config{
			Store: st,
			Params: rsi.Params{
				Period:   *perpsRSIPeriod,
				MAPeriod: *perpsMAPeriod,
				Low:      *perpsLow,
				High:     *perpsHigh,
				Window:   *perpsWindow,
				Moves:    [3]int{1, 6, 42},
				Unit:     "4h candles",
			},
			Symbols:    splitList(*perpsSymbols),
			Categories: splitList(*perpsCategories),
			Refresh:    *perpsRefresh,
			History:    *perpsHistory,
			Pacing:     300 * time.Millisecond,
		})
		go supervise(ctx, "perps watcher", func() { perpsWatcher.Run(ctx) })
		funding := &perps.FundingSyncer{Store: st, Watcher: perpsWatcher}
		go supervise(ctx, "perps funding history", func() { funding.Run(ctx) })
	}

	workerWake := make(chan struct{}, 1)
	shortWake := make(chan struct{}, 1)
	nudge := func(ch chan struct{}) {
		select {
		case ch <- struct{}{}:
		default:
		}
	}

	if *shortHistory > 0 {
		go supervise(ctx, "short volume sync", func() { worker.RunShortVolume(ctx, st, *shortHistory, 500*time.Millisecond, shortWake) })
	}

	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		supervise(ctx, "worker", func() {
			worker.Run(ctx, worker.Config{
				Store:      st,
				Peers:      defaultPeers,
				FetchRange: *fetchRange,
				Pacing:     *fetchPacing,
				Wake:       workerWake,
			})
		})
	}()

	srv := server.New(st, server.Config{
		Lookback:     *lookback,
		ChartBars:    *chartBars,
		ThresholdPct: *threshold,
		Resolution:   *resolution,
		WebDir:       *webDir,
		Peers:        defaultPeers,
		DeepDemand:   *alertDepth,
		Perps:        perpsWatcher,
		StockRSI:     stockRSIParams,
		ShortSpike:   *shortSpike,
		SymbolsChanged: func() {
			nudge(workerWake)
			nudge(shortWake)
		},
	})

	httpServer := &http.Server{
		Addr:    *addr,
		Handler: srv.Routes(),
	}

	serveErrs := make(chan error, 1)
	go func() {
		log.Printf("serving dashboard for %d symbols on http://localhost%s", len(trackedSymbols), *addr)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serveErrs <- err
		}
	}()

	select {
	case err := <-serveErrs:
		log.Fatalf("server error: %v", err)
	case <-ctx.Done():
		log.Printf("shutting down...")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("server shutdown error: %v", err)
	}

	select {
	case <-workerDone:
	case <-shutdownCtx.Done():
		log.Printf("worker did not stop before shutdown timeout")
	}
}

func splitList(s string) []string {
	var out []string
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func importSymbolsCSV(st *store.Store, path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	r := csv.NewReader(f)
	header, err := r.Read()
	if err != nil {
		return 0, err
	}
	symbolCol := -1
	for i, col := range header {
		if strings.EqualFold(strings.TrimSpace(col), "Symbol") {
			symbolCol = i
			break
		}
	}
	if symbolCol == -1 {
		return 0, fmt.Errorf("no \"Symbol\" column found in %s", path)
	}

	count := 0
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return count, err
		}
		symbol := strings.TrimSpace(row[symbolCol])
		if symbol == "" {
			continue
		}
		symbol = strings.ReplaceAll(symbol, ".", "-")
		if err := st.UpsertSymbol(symbol); err != nil {
			return count, fmt.Errorf("tracking symbol %s: %w", symbol, err)
		}
		count++
	}

	return count, nil
}

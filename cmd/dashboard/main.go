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

	"supplydemand/internal/alert"
	"supplydemand/internal/boj"
	"supplydemand/internal/mail"
	"supplydemand/internal/openinsider"
	"supplydemand/internal/perps"
	"supplydemand/internal/rsi"
	"supplydemand/internal/server"
	"supplydemand/internal/store"
	"supplydemand/internal/tic"
	"supplydemand/internal/worker"
	"supplydemand/internal/zones"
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
	alertTo := flag.String("alert-to", "", "comma-separated email addresses for alert emails; alerts run whenever SMTP is configured and go to the sender address when this is empty")
	alertCC := flag.String("alert-cc", "", "comma-separated CC addresses for alert emails")
	alertBCC := flag.String("alert-bcc", "", "comma-separated BCC addresses for alert emails")
	alertFromName := flag.String("alert-from-name", "Supply & Demand Dashboard", "sender display name for alert emails")
	alertFrom := flag.String("alert-from", "", "sender address for alert emails (defaults to -alert-smtp-user)")
	alertDepth := flag.Float64("alert-depth", 0.05, "how far up the demand zone, as a fraction of its height from the bottom, still counts as its low end")
	alertBondSigma := flag.Float64("alert-bond-sigma", 3, "sharp jump rule: email when a company's headline bond yield moves this many times its typical move over 1 or 5 trading days (0 disables)")
	alertBondMinBp := flag.Float64("alert-bond-min-bp", 50, "smallest bond yield move, in basis points, that can trigger a bond alert")
	alertBondMinTrades := flag.Int("alert-bond-min-trades", 3, "sharp jump rule: trades the latest day needs before its yield counts")
	alertBondTrendDays := flag.Int("alert-bond-trend-days", 10, "building trend rule: trading days in the trend window (0 disables)")
	alertBondTrendSigma := flag.Float64("alert-bond-trend-sigma", 2, "building trend rule: times the typical move over the window the yield must move")
	alertBondTrendShare := flag.Float64("alert-bond-trend-share", 0.6, "building trend rule: share of days in the window that must move the trend's way")
	alertBondHistoryDays := flag.Int("alert-bond-history-days", 180, "days of bond trade history used to learn a bond's typical yield move")
	smtpHost := flag.String("alert-smtp-host", "", "SMTP server host for alert emails, e.g. smtp.gmail.com")
	smtpPort := flag.String("alert-smtp-port", "", "SMTP server port (465 uses implicit TLS, anything else uses STARTTLS when offered); defaults to the mail config, then 587")
	smtpUser := flag.String("alert-smtp-user", "", "SMTP username; the password comes from ALERT_SMTP_PASSWORD or the mail config")
	mailConfigPath := flag.String("mail-config", "config/mail.json", "JSON file with SMTP user, pass, host and port; flags and ALERT_SMTP_PASSWORD override it")
	perpsOn := flag.Bool("perps", true, "watch Polymarket perps on 4h candles for RSI long/short setups")
	perpsSymbols := flag.String("perps-symbols", "BTC,ETH,XRP", "comma-separated perps to watch, e.g. BTC,ETH,NVDA (empty with no categories watches all)")
	perpsCategories := flag.String("perps-categories", "equity", "comma-separated perp categories to watch in full on top of -perps-symbols, e.g. equity,index,pre_ipo")
	perpsLow := flag.Float64("perps-rsi-low", 17, "RSI level that counts as oversold (long setups)")
	perpsHigh := flag.Float64("perps-rsi-high", 83, "RSI level that counts as overbought (short setups)")
	perpsRSIPeriod := flag.Int("perps-rsi-period", 14, "RSI length")
	perpsMAPeriod := flag.Int("perps-rsi-ma", 14, "length of the simple moving average of RSI")
	perpsWindow := flag.Int("perps-window", 6, "4h candles back an RSI extreme still counts once RSI turns (6 = 24h)")
	perpsHistory := flag.Int("perps-history", 0, "4h candles kept per perp, used for RSI and backtests (0 keeps the full history the API has)")
	perpsRefresh := flag.Duration("perps-refresh", 10*time.Minute, "how often to refresh perps candles")
	stocksWindow := flag.Int("stocks-rsi-window", 3, "trading days back an RSI extreme still counts once a tracked stock's daily RSI turns")
	perpsAlerts := flag.Bool("perps-alerts", false, "email perps 4h RSI setups (off by default: the signal failed the backtest checks)")
	bondAlerts := flag.Bool("bond-alerts", false, "email sharp moves and building trends in company bond yields")
	perpsAlertWatch := flag.Bool("perps-alert-watch", false, "also email when a perp first hits the RSI extreme, before it turns")
	perpsAlertShorts := flag.Bool("perps-alert-shorts", false, "also email SHORT perp setups (backtests showed shorts losing money)")
	stockAlerts := flag.Bool("stock-alerts", true, "with -position-alerts=false, email daily RSI LONG setups for tracked stocks")
	positionAlerts := flag.Bool("position-alerts", true, "email when a stock RSI LONG or deep demand position opens on the Running tab and on the day to sell it; replaces the older demand zone and stock RSI emails")
	stockAlertHold := flag.Int("stock-alert-hold", 20, "trading days the stock alert emails suggest holding (the backtested holding time)")
	perpsAlertHold := flag.Duration("perps-alert-hold", 24*time.Hour, "after a perp alert, stay quiet on that perp for this long (the backtested holding time)")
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

	var afterBars, afterBonds func(symbol string)
	var afterPerps func(perps.Snapshot)
	var positions *alert.PositionsChecker
	mailCfg, err := mail.LoadConfig(*mailConfigPath)
	if err != nil {
		log.Fatalf("loading mail config: %v", err)
	}
	if *alertTo != "" || firstNonEmpty(*smtpHost, mailCfg.Host) != "" {
		password := mailCfg.Pass
		if env := os.Getenv("ALERT_SMTP_PASSWORD"); env != "" {
			password = env
			log.Printf("using SMTP password from the ALERT_SMTP_PASSWORD environment variable, not %s", *mailConfigPath)
		}
		sender, err := newAlertSender(
			firstNonEmpty(*smtpHost, mailCfg.Host),
			firstNonEmpty(*smtpPort, mailCfg.PortString(), "587"),
			firstNonEmpty(*smtpUser, mailCfg.User),
			password,
			*alertFrom,
			*alertFromName,
		)
		switch {
		case err != nil && *alertTo != "":
			log.Fatalf("configuring alerts: %v", err)
		case err != nil:
			log.Printf("email alerts disabled: %v", err)
		default:
			to := firstNonEmpty(*alertTo, sender.FromAddr)
			if *positionAlerts {
				positions = alert.NewPositions(alert.PositionsConfig{
					Store:        st,
					Mailer:       sender,
					To:           splitList(to),
					CC:           splitList(*alertCC),
					BCC:          splitList(*alertBCC),
					DashboardURL: "http://localhost" + *addr + "/perps.html",
				})
				log.Printf("position open and sell emails enabled for %s", to)
			} else {
				afterBars = alert.New(alert.Config{
					Store:    st,
					Mailer:   sender,
					To:       splitList(to),
					CC:       splitList(*alertCC),
					BCC:      splitList(*alertBCC),
					Lookback: *lookback,
					Params:   zones.Params{ThresholdPct: *threshold, Resolution: *resolution},
					Depth:    *alertDepth,
				}).Check
				log.Printf("demand zone email alerts enabled for %s", to)
				if *stockAlerts {
					stocks := alert.NewStocks(alert.StocksConfig{
						Store:        st,
						Mailer:       sender,
						To:           splitList(to),
						CC:           splitList(*alertCC),
						BCC:          splitList(*alertBCC),
						Params:       stockRSIParams,
						HoldDays:     *stockAlertHold,
						DashboardURL: "http://localhost" + *addr + "/perps.html",
					})
					zonesCheck := afterBars
					afterBars = func(symbol string) {
						zonesCheck(symbol)
						stocks.CheckRSI(symbol)
					}
					log.Printf("stock RSI LONG alerts enabled for %s", to)
				}
			}
			bondCfg := alert.BondConfig{
				Store:       st,
				Mailer:      sender,
				To:          splitList(to),
				CC:          splitList(*alertCC),
				BCC:         splitList(*alertBCC),
				Sigma:       *alertBondSigma,
				MinMoveBp:   *alertBondMinBp,
				MinTrades:   *alertBondMinTrades,
				HistoryDays: *alertBondHistoryDays,
				TrendDays:   *alertBondTrendDays,
				TrendSigma:  *alertBondTrendSigma,
				TrendShare:  *alertBondTrendShare,
			}
			if *bondAlerts && bondCfg.Enabled() {
				afterBonds = alert.NewBond(bondCfg).Check
				log.Printf("bond yield alerts enabled for %s: sharp jumps of %.1fx the typical move, building trends over %d days, at least %.0f bp", to, *alertBondSigma, *alertBondTrendDays, *alertBondMinBp)
			}
			if *perpsOn && *perpsAlerts {
				afterPerps = alert.NewPerps(alert.PerpsConfig{
					Store:        st,
					Mailer:       sender,
					To:           splitList(to),
					CC:           splitList(*alertCC),
					BCC:          splitList(*alertBCC),
					Watch:        *perpsAlertWatch,
					Shorts:       *perpsAlertShorts,
					Hold:         *perpsAlertHold,
					DashboardURL: "http://localhost" + *addr + "/perps.html",
				}).Check
				log.Printf("perps 4h RSI alerts enabled for %s", to)
			}
		}
	}

	afterBars = guardSymbol("demand zone and stock RSI alerts", afterBars)
	afterBonds = guardSymbol("bond alerts", afterBonds)
	afterPerps = guardValue("perps alerts", afterPerps)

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
			OnUpdate:   afterPerps,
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
				AfterBars:  afterBars,
				AfterBonds: afterBonds,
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
		PerpsHold:    max(int(*perpsAlertHold/perps.Interval), 1),
		StocksHold:   *stockAlertHold,
		SymbolsChanged: func() {
			nudge(workerWake)
			nudge(shortWake)
		},
	})

	if positions != nil {
		go supervise(ctx, "position emails", func() { runPositionEmails(ctx, srv, positions) })
	}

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

func newAlertSender(host, port, user, password, from, fromName string) (mail.Sender, error) {
	if host == "" {
		return mail.Sender{}, fmt.Errorf("SMTP host is required when -alert-to is set (-alert-smtp-host or the mail config)")
	}
	if user != "" && password == "" {
		return mail.Sender{}, fmt.Errorf("SMTP password is not set (ALERT_SMTP_PASSWORD or the mail config)")
	}
	if from == "" {
		from = user
	}
	if from == "" {
		return mail.Sender{}, fmt.Errorf("sender address is required (-alert-from or the SMTP user)")
	}
	return mail.Sender{Host: host, Port: port, User: user, Password: password, FromAddr: from, FromName: fromName}, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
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

func runPositionEmails(ctx context.Context, srv *server.Server, positions *alert.PositionsChecker) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Minute):
		}
		list, err := srv.StockPositions()
		if err != nil {
			log.Printf("position emails: %v", err)
			continue
		}
		positions.Check(list)
	}
}

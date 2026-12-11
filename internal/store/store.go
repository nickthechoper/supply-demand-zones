package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"supplydemand/internal/finra"
	"supplydemand/internal/openinsider"
	"supplydemand/internal/perps"
	"supplydemand/internal/shortvol"
	"supplydemand/internal/yahoo"
)

type Store struct {
	db *sql.DB
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("opening sqlite db: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS bars (
			symbol   TEXT NOT NULL,
			ts       INTEGER NOT NULL,
			open     REAL NOT NULL,
			high     REAL NOT NULL,
			low      REAL NOT NULL,
			close    REAL NOT NULL,
			volume   REAL NOT NULL,
			PRIMARY KEY (symbol, ts)
		)
	`); err != nil {
		return nil, fmt.Errorf("creating bars table: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS fundamentals (
			symbol             TEXT PRIMARY KEY,
			pe_ratio           REAL,
			peg_ratio          REAL,
			revenue_growth_pct REAL,
			net_margin_pct     REAL,
			fetched_at         INTEGER NOT NULL
		)
	`); err != nil {
		return nil, fmt.Errorf("creating fundamentals table: %w", err)
	}

	if _, err := db.Exec(`ALTER TABLE fundamentals ADD COLUMN forward_pe_ratio REAL`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			return nil, fmt.Errorf("adding forward_pe_ratio column to fundamentals table: %w", err)
		}
	}

	for _, col := range []string{"operating_margin_pct", "ps_ratio", "roic_pct", "shares_short", "shares_short_prior", "short_pct_float", "short_ratio"} {
		if _, err := db.Exec(fmt.Sprintf(`ALTER TABLE fundamentals ADD COLUMN %s REAL`, col)); err != nil {
			if !strings.Contains(err.Error(), "duplicate column name") {
				return nil, fmt.Errorf("adding %s column to fundamentals table: %w", col, err)
			}
		}
	}

	if _, err := db.Exec(`ALTER TABLE fundamentals ADD COLUMN short_date TEXT NOT NULL DEFAULT ''`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			return nil, fmt.Errorf("adding short_date column to fundamentals table: %w", err)
		}
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS company_data (
			symbol     TEXT PRIMARY KEY,
			data       TEXT NOT NULL,
			fetched_at INTEGER NOT NULL
		)
	`); err != nil {
		return nil, fmt.Errorf("creating company_data table: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS symbols (
			symbol   TEXT PRIMARY KEY,
			added_at INTEGER NOT NULL
		)
	`); err != nil {
		return nil, fmt.Errorf("creating symbols table: %w", err)
	}

	if _, err := db.Exec(`ALTER TABLE symbols ADD COLUMN name TEXT NOT NULL DEFAULT ''`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			return nil, fmt.Errorf("adding name column to symbols table: %w", err)
		}
	}

	if _, err := db.Exec(`ALTER TABLE symbols ADD COLUMN bars_fetched_at INTEGER NOT NULL DEFAULT 0`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			return nil, fmt.Errorf("adding bars_fetched_at column to symbols table: %w", err)
		}
	}

	if _, err := db.Exec(`ALTER TABLE symbols ADD COLUMN note TEXT NOT NULL DEFAULT ''`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			return nil, fmt.Errorf("adding note column to symbols table: %w", err)
		}
	}

	if _, err := db.Exec(`ALTER TABLE symbols ADD COLUMN favorite INTEGER NOT NULL DEFAULT 0`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			return nil, fmt.Errorf("adding favorite column to symbols table: %w", err)
		}
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS insider_trades (
			symbol     TEXT PRIMARY KEY,
			data       TEXT NOT NULL,
			fetched_at INTEGER NOT NULL
		)
	`); err != nil {
		return nil, fmt.Errorf("creating insider_trades table: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS insider_latest (
			id         INTEGER PRIMARY KEY CHECK (id = 1),
			data       TEXT NOT NULL,
			fetched_at INTEGER NOT NULL
		)
	`); err != nil {
		return nil, fmt.Errorf("creating insider_latest table: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS bonds (
			symbol     TEXT PRIMARY KEY,
			data       TEXT NOT NULL,
			fetched_at INTEGER NOT NULL
		)
	`); err != nil {
		return nil, fmt.Errorf("creating bonds table: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS demand_alerts (
			symbol  TEXT PRIMARY KEY,
			sent_at INTEGER NOT NULL
		)
	`); err != nil {
		return nil, fmt.Errorf("creating demand_alerts table: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS bond_alerts (
			symbol    TEXT PRIMARY KEY,
			direction TEXT NOT NULL,
			sent_at   INTEGER NOT NULL
		)
	`); err != nil {
		return nil, fmt.Errorf("creating bond_alerts table: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS bond_yields (
			bond      TEXT NOT NULL,
			date      TEXT NOT NULL,
			yield_pct REAL NOT NULL,
			trades    INTEGER NOT NULL,
			PRIMARY KEY (bond, date)
		)
	`); err != nil {
		return nil, fmt.Errorf("creating bond_yields table: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS bond_history (
			bond       TEXT PRIMARY KEY,
			fetched_at INTEGER NOT NULL
		)
	`); err != nil {
		return nil, fmt.Errorf("creating bond_history table: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS perp_alerts (
			symbol  TEXT PRIMARY KEY,
			side    TEXT NOT NULL,
			sent_at INTEGER NOT NULL
		)
	`); err != nil {
		return nil, fmt.Errorf("creating perp_alerts table: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS perp_candles (
			instrument_id INTEGER NOT NULL,
			ts            INTEGER NOT NULL,
			open          REAL NOT NULL,
			high          REAL NOT NULL,
			low           REAL NOT NULL,
			close         REAL NOT NULL,
			volume        REAL NOT NULL,
			PRIMARY KEY (instrument_id, ts)
		)
	`); err != nil {
		return nil, fmt.Errorf("creating perp_candles table: %w", err)
	}

	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS perp_funding (
			instrument_id INTEGER NOT NULL,
			ts            INTEGER NOT NULL,
			rate          REAL NOT NULL,
			PRIMARY KEY (instrument_id, ts)
		)`,
		`CREATE TABLE IF NOT EXISTS position_alerts (
			key       TEXT PRIMARY KEY,
			opened    INTEGER NOT NULL,
			sold      INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS perp_funding_state (
			instrument_id INTEGER PRIMARY KEY,
			complete      INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS perp_ticks (
			instrument_id INTEGER NOT NULL,
			ts            INTEGER NOT NULL,
			mark          REAL NOT NULL,
			idx           REAL NOT NULL,
			funding       REAL NOT NULL,
			open_interest REAL NOT NULL,
			longs         INTEGER NOT NULL,
			shorts        INTEGER NOT NULL,
			PRIMARY KEY (instrument_id, ts)
		)`,
	} {
		if _, err := db.Exec(ddl); err != nil {
			return nil, fmt.Errorf("creating perp funding tables: %w", err)
		}
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS blobs (
			key        TEXT PRIMARY KEY,
			data       TEXT NOT NULL,
			fetched_at INTEGER NOT NULL
		)
	`); err != nil {
		return nil, fmt.Errorf("creating blobs table: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS short_volume (
			symbol TEXT NOT NULL,
			date   TEXT NOT NULL,
			short  REAL NOT NULL,
			exempt REAL NOT NULL,
			total  REAL NOT NULL,
			PRIMARY KEY (symbol, date)
		)
	`); err != nil {
		return nil, fmt.Errorf("creating short_volume table: %w", err)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS short_volume_days (
			date       TEXT PRIMARY KEY,
			found      INTEGER NOT NULL,
			symbols    TEXT NOT NULL,
			fetched_at INTEGER NOT NULL
		)
	`); err != nil {
		return nil, fmt.Errorf("creating short_volume_days table: %w", err)
	}

	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) UpsertBars(symbol string, bars []yahoo.Bar) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	dedupeStmt, err := tx.Prepare(`DELETE FROM bars WHERE symbol = ? AND ts >= ? AND ts < ? AND ts != ?`)
	if err != nil {
		return err
	}
	defer dedupeStmt.Close()

	stmt, err := tx.Prepare(`
		INSERT INTO bars (symbol, ts, open, high, low, close, volume)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(symbol, ts) DO UPDATE SET
			open = excluded.open,
			high = excluded.high,
			low = excluded.low,
			close = excluded.close,
			volume = excluded.volume
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, b := range bars {
		dayStart := time.Date(b.Time.Year(), b.Time.Month(), b.Time.Day(), 0, 0, 0, 0, time.UTC)
		dayEnd := dayStart.AddDate(0, 0, 1)
		if _, err := dedupeStmt.Exec(symbol, dayStart.Unix(), dayEnd.Unix(), b.Time.Unix()); err != nil {
			return fmt.Errorf("removing stale same-day bar for %s: %w", b.Time, err)
		}
		if _, err := stmt.Exec(symbol, b.Time.Unix(), b.Open, b.High, b.Low, b.Close, b.Volume); err != nil {
			return fmt.Errorf("upserting bar at %s: %w", b.Time, err)
		}
	}

	if _, err := tx.Exec(`UPDATE symbols SET bars_fetched_at = ? WHERE symbol = ?`, time.Now().Unix(), symbol); err != nil {
		return fmt.Errorf("stamping bars fetch time: %w", err)
	}

	return tx.Commit()
}

func (s *Store) LatestBars(symbol string, limit int) ([]yahoo.Bar, error) {
	rows, err := s.db.Query(`
		SELECT ts, open, high, low, close, volume
		FROM bars
		WHERE symbol = ?
		ORDER BY ts DESC
		LIMIT ?
	`, symbol, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var bars []yahoo.Bar
	for rows.Next() {
		var ts int64
		var b yahoo.Bar
		if err := rows.Scan(&ts, &b.Open, &b.High, &b.Low, &b.Close, &b.Volume); err != nil {
			return nil, err
		}
		b.Time = time.Unix(ts, 0).UTC()
		bars = append(bars, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i, j := 0, len(bars)-1; i < j; i, j = i+1, j-1 {
		bars[i], bars[j] = bars[j], bars[i]
	}

	return bars, nil
}

func (s *Store) SetFundamentals(symbol string, f yahoo.Fundamentals) error {
	_, err := s.db.Exec(`
		INSERT INTO fundamentals (symbol, pe_ratio, forward_pe_ratio, peg_ratio, ps_ratio, revenue_growth_pct, net_margin_pct, operating_margin_pct, roic_pct,
			shares_short, shares_short_prior, short_pct_float, short_ratio, short_date, fetched_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(symbol) DO UPDATE SET
			shares_short = excluded.shares_short,
			shares_short_prior = excluded.shares_short_prior,
			short_pct_float = excluded.short_pct_float,
			short_ratio = excluded.short_ratio,
			short_date = excluded.short_date,
			pe_ratio = excluded.pe_ratio,
			forward_pe_ratio = excluded.forward_pe_ratio,
			peg_ratio = excluded.peg_ratio,
			ps_ratio = excluded.ps_ratio,
			revenue_growth_pct = excluded.revenue_growth_pct,
			net_margin_pct = excluded.net_margin_pct,
			operating_margin_pct = excluded.operating_margin_pct,
			roic_pct = excluded.roic_pct,
			fetched_at = excluded.fetched_at
	`, symbol, f.PERatio, f.ForwardPERatio, f.PEGRatio, f.PSRatio, f.RevenueGrowthPct, f.NetMarginPct, f.OperatingMarginPct, f.ROICPct,
		f.SharesShort, f.SharesShortPrior, f.ShortPctFloat, f.ShortRatio, f.ShortDate, time.Now().Unix())
	return err
}

func (s *Store) Fundamentals(symbol string) (f yahoo.Fundamentals, fetchedAt time.Time, ok bool, err error) {
	var peRatio, forwardPERatio, pegRatio, psRatio, revenueGrowthPct, netMarginPct, operatingMarginPct, roicPct sql.NullFloat64
	var sharesShort, sharesShortPrior, shortPctFloat, shortRatio sql.NullFloat64
	var ts int64
	row := s.db.QueryRow(`
		SELECT pe_ratio, forward_pe_ratio, peg_ratio, ps_ratio, revenue_growth_pct, net_margin_pct, operating_margin_pct, roic_pct,
			shares_short, shares_short_prior, short_pct_float, short_ratio, short_date, fetched_at
		FROM fundamentals WHERE symbol = ?
	`, symbol)
	if scanErr := row.Scan(&peRatio, &forwardPERatio, &pegRatio, &psRatio, &revenueGrowthPct, &netMarginPct, &operatingMarginPct, &roicPct,
		&sharesShort, &sharesShortPrior, &shortPctFloat, &shortRatio, &f.ShortDate, &ts); scanErr != nil {
		if scanErr == sql.ErrNoRows {
			return f, time.Time{}, false, nil
		}
		return f, time.Time{}, false, scanErr
	}
	if peRatio.Valid {
		f.PERatio = &peRatio.Float64
	}
	if forwardPERatio.Valid {
		f.ForwardPERatio = &forwardPERatio.Float64
	}
	if pegRatio.Valid {
		f.PEGRatio = &pegRatio.Float64
	}
	if psRatio.Valid {
		f.PSRatio = &psRatio.Float64
	}
	if revenueGrowthPct.Valid {
		f.RevenueGrowthPct = &revenueGrowthPct.Float64
	}
	if netMarginPct.Valid {
		f.NetMarginPct = &netMarginPct.Float64
	}
	if operatingMarginPct.Valid {
		f.OperatingMarginPct = &operatingMarginPct.Float64
	}
	if roicPct.Valid {
		f.ROICPct = &roicPct.Float64
	}
	if sharesShort.Valid {
		f.SharesShort = &sharesShort.Float64
	}
	if sharesShortPrior.Valid {
		f.SharesShortPrior = &sharesShortPrior.Float64
	}
	if shortPctFloat.Valid {
		f.ShortPctFloat = &shortPctFloat.Float64
	}
	if shortRatio.Valid {
		f.ShortRatio = &shortRatio.Float64
	}
	return f, time.Unix(ts, 0).UTC(), true, nil
}

type ShortVolumeDay struct {
	Found     bool
	Symbols   map[string]bool
	FetchedAt time.Time
}

func (s *Store) ShortVolumeDays() (map[string]ShortVolumeDay, error) {
	rows, err := s.db.Query(`SELECT date, found, symbols, fetched_at FROM short_volume_days`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ShortVolumeDay{}
	for rows.Next() {
		var date, symbols string
		var found bool
		var ts int64
		if err := rows.Scan(&date, &found, &symbols, &ts); err != nil {
			return nil, err
		}
		day := ShortVolumeDay{Found: found, Symbols: map[string]bool{}, FetchedAt: time.Unix(ts, 0).UTC()}
		for _, sym := range strings.Split(symbols, ",") {
			if sym != "" {
				day.Symbols[sym] = true
			}
		}
		out[date] = day
	}
	return out, rows.Err()
}

func (s *Store) SaveShortVolumeDay(date string, found bool, symbols []string, days map[string]shortvol.Day, fetchedAt time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`
		INSERT INTO short_volume (symbol, date, short, exempt, total) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(symbol, date) DO UPDATE SET short = excluded.short, exempt = excluded.exempt, total = excluded.total
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for symbol, d := range days {
		if _, err := stmt.Exec(symbol, d.Date, d.Short, d.Exempt, d.Total); err != nil {
			return fmt.Errorf("storing short volume for %s on %s: %w", symbol, d.Date, err)
		}
	}
	if _, err := tx.Exec(`
		INSERT INTO short_volume_days (date, found, symbols, fetched_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(date) DO UPDATE SET found = excluded.found, symbols = excluded.symbols, fetched_at = excluded.fetched_at
	`, date, found, strings.Join(symbols, ","), fetchedAt.Unix()); err != nil {
		return fmt.Errorf("stamping short volume day %s: %w", date, err)
	}
	return tx.Commit()
}

type DataMarker struct {
	Bars   string
	Shorts string
}

func (s *Store) DataMarkers() (map[string]DataMarker, error) {
	out := map[string]DataMarker{}
	queries := []struct {
		sql string
		set func(m *DataMarker, v string)
	}{
		{`SELECT symbol, bars_fetched_at || '' FROM symbols`, func(m *DataMarker, v string) { m.Bars += "f" + v }},
		{`SELECT symbol, MAX(ts) || '/' || COUNT(*) FROM bars GROUP BY symbol`, func(m *DataMarker, v string) { m.Bars += "b" + v }},
		{`SELECT symbol, MAX(date) || '/' || COUNT(*) FROM short_volume GROUP BY symbol`, func(m *DataMarker, v string) { m.Shorts = v }},
	}
	for _, q := range queries {
		rows, err := s.db.Query(q.sql)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var symbol, v string
			if err := rows.Scan(&symbol, &v); err != nil {
				rows.Close()
				return nil, err
			}
			m := out[symbol]
			q.set(&m, v)
			out[symbol] = m
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) ShortVolume(symbol string, limit int) ([]shortvol.Day, error) {
	rows, err := s.db.Query(`
		SELECT date, short, exempt, total FROM short_volume
		WHERE symbol = ? ORDER BY date DESC LIMIT ?
	`, symbol, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []shortvol.Day{}
	for rows.Next() {
		var d shortvol.Day
		if err := rows.Scan(&d.Date, &d.Short, &d.Exempt, &d.Total); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

func (s *Store) SetCompanyData(symbol string, data yahoo.CompanyData) error {
	blob, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encoding company data: %w", err)
	}
	_, err = s.db.Exec(`
		INSERT INTO company_data (symbol, data, fetched_at)
		VALUES (?, ?, ?)
		ON CONFLICT(symbol) DO UPDATE SET
			data = excluded.data,
			fetched_at = excluded.fetched_at
	`, symbol, string(blob), time.Now().Unix())
	return err
}

func (s *Store) CompanyData(symbol string) (data yahoo.CompanyData, fetchedAt time.Time, ok bool, err error) {
	var blob string
	var ts int64
	row := s.db.QueryRow(`SELECT data, fetched_at FROM company_data WHERE symbol = ?`, symbol)
	if scanErr := row.Scan(&blob, &ts); scanErr != nil {
		if scanErr == sql.ErrNoRows {
			return data, time.Time{}, false, nil
		}
		return data, time.Time{}, false, scanErr
	}
	if err := json.Unmarshal([]byte(blob), &data); err != nil {
		return data, time.Time{}, false, fmt.Errorf("decoding stored company data: %w", err)
	}
	return data, time.Unix(ts, 0).UTC(), true, nil
}

func (s *Store) SetInsiderTrades(symbol string, trades []openinsider.Trade) error {
	blob, err := json.Marshal(trades)
	if err != nil {
		return fmt.Errorf("encoding insider trades: %w", err)
	}
	_, err = s.db.Exec(`
		INSERT INTO insider_trades (symbol, data, fetched_at)
		VALUES (?, ?, ?)
		ON CONFLICT(symbol) DO UPDATE SET
			data = excluded.data,
			fetched_at = excluded.fetched_at
	`, symbol, string(blob), time.Now().Unix())
	return err
}

func (s *Store) InsiderTrades(symbol string) (trades []openinsider.Trade, fetchedAt time.Time, ok bool, err error) {
	var blob string
	var ts int64
	row := s.db.QueryRow(`SELECT data, fetched_at FROM insider_trades WHERE symbol = ?`, symbol)
	if scanErr := row.Scan(&blob, &ts); scanErr != nil {
		if scanErr == sql.ErrNoRows {
			return nil, time.Time{}, false, nil
		}
		return nil, time.Time{}, false, scanErr
	}
	if err := json.Unmarshal([]byte(blob), &trades); err != nil {
		return nil, time.Time{}, false, fmt.Errorf("decoding stored insider trades: %w", err)
	}
	return trades, time.Unix(ts, 0).UTC(), true, nil
}

func (s *Store) SetLatestInsider(trades []openinsider.Trade) error {
	blob, err := json.Marshal(trades)
	if err != nil {
		return fmt.Errorf("encoding latest insider trades: %w", err)
	}
	_, err = s.db.Exec(`
		INSERT INTO insider_latest (id, data, fetched_at)
		VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			data = excluded.data,
			fetched_at = excluded.fetched_at
	`, string(blob), time.Now().Unix())
	return err
}

func (s *Store) LatestInsider() ([]openinsider.Trade, time.Time, bool) {
	var blob string
	var ts int64
	if err := s.db.QueryRow(`SELECT data, fetched_at FROM insider_latest WHERE id = 1`).Scan(&blob, &ts); err != nil {
		return nil, time.Time{}, false
	}
	var trades []openinsider.Trade
	if err := json.Unmarshal([]byte(blob), &trades); err != nil {
		return nil, time.Time{}, false
	}
	return trades, time.Unix(ts, 0).UTC(), true
}

func (s *Store) SetBonds(symbol string, bonds []finra.Bond) error {
	blob, err := json.Marshal(bonds)
	if err != nil {
		return fmt.Errorf("encoding bonds: %w", err)
	}
	_, err = s.db.Exec(`
		INSERT INTO bonds (symbol, data, fetched_at)
		VALUES (?, ?, ?)
		ON CONFLICT(symbol) DO UPDATE SET
			data = excluded.data,
			fetched_at = excluded.fetched_at
	`, symbol, string(blob), time.Now().Unix())
	return err
}

func (s *Store) Bonds(symbol string) (bonds []finra.Bond, fetchedAt time.Time, ok bool, err error) {
	var blob string
	var ts int64
	row := s.db.QueryRow(`SELECT data, fetched_at FROM bonds WHERE symbol = ?`, symbol)
	if scanErr := row.Scan(&blob, &ts); scanErr != nil {
		if scanErr == sql.ErrNoRows {
			return nil, time.Time{}, false, nil
		}
		return nil, time.Time{}, false, scanErr
	}
	if err := json.Unmarshal([]byte(blob), &bonds); err != nil {
		return nil, time.Time{}, false, fmt.Errorf("decoding stored bonds: %w", err)
	}
	return bonds, time.Unix(ts, 0).UTC(), true, nil
}

func (s *Store) DemandAlertSent(symbol string) (bool, error) {
	var sentAt int64
	err := s.db.QueryRow(`SELECT sent_at FROM demand_alerts WHERE symbol = ?`, symbol).Scan(&sentAt)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) MarkDemandAlert(symbol string) error {
	_, err := s.db.Exec(`
		INSERT INTO demand_alerts (symbol, sent_at) VALUES (?, ?)
		ON CONFLICT(symbol) DO UPDATE SET sent_at = excluded.sent_at
	`, symbol, time.Now().Unix())
	return err
}

func (s *Store) ClearDemandAlert(symbol string) error {
	_, err := s.db.Exec(`DELETE FROM demand_alerts WHERE symbol = ?`, symbol)
	return err
}

func (s *Store) UpsertBondYields(bond string, points []finra.DailyYield) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO bond_yields (bond, date, yield_pct, trades) VALUES (?, ?, ?, ?)
		ON CONFLICT(bond, date) DO UPDATE SET yield_pct = excluded.yield_pct, trades = excluded.trades
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, p := range points {
		if _, err := stmt.Exec(bond, p.Date, p.YieldPct, p.Trades); err != nil {
			return fmt.Errorf("upserting bond yield on %s: %w", p.Date, err)
		}
	}
	if _, err := tx.Exec(`
		INSERT INTO bond_history (bond, fetched_at) VALUES (?, ?)
		ON CONFLICT(bond) DO UPDATE SET fetched_at = excluded.fetched_at
	`, bond, time.Now().Unix()); err != nil {
		return fmt.Errorf("stamping bond history fetch time: %w", err)
	}
	return tx.Commit()
}

func (s *Store) BondYields(bond string) ([]finra.DailyYield, error) {
	rows, err := s.db.Query(`SELECT date, yield_pct, trades FROM bond_yields WHERE bond = ? ORDER BY date`, bond)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	points := []finra.DailyYield{}
	for rows.Next() {
		var p finra.DailyYield
		if err := rows.Scan(&p.Date, &p.YieldPct, &p.Trades); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, rows.Err()
}

func (s *Store) BondHistoryFetchedAt(bond string) (time.Time, bool, error) {
	var ts int64
	err := s.db.QueryRow(`SELECT fetched_at FROM bond_history WHERE bond = ?`, bond).Scan(&ts)
	if err == sql.ErrNoRows {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return time.Unix(ts, 0).UTC(), true, nil
}

func (s *Store) BondAlertDirection(symbol string) (string, error) {
	var direction string
	err := s.db.QueryRow(`SELECT direction FROM bond_alerts WHERE symbol = ?`, symbol).Scan(&direction)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return direction, err
}

func (s *Store) MarkBondAlert(symbol, direction string) error {
	_, err := s.db.Exec(`
		INSERT INTO bond_alerts (symbol, direction, sent_at) VALUES (?, ?, ?)
		ON CONFLICT(symbol) DO UPDATE SET direction = excluded.direction, sent_at = excluded.sent_at
	`, symbol, direction, time.Now().Unix())
	return err
}

func (s *Store) ClearBondAlert(symbol string) error {
	_, err := s.db.Exec(`DELETE FROM bond_alerts WHERE symbol = ?`, symbol)
	return err
}

func (s *Store) UpsertSymbol(symbol string) error {
	_, err := s.db.Exec(`
		INSERT INTO symbols (symbol, added_at) VALUES (?, ?)
		ON CONFLICT(symbol) DO NOTHING
	`, symbol, time.Now().Unix())
	return err
}

func (s *Store) DeleteSymbol(symbol string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM symbols WHERE symbol = ?`, symbol)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) HasSymbol(symbol string) (bool, error) {
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM symbols WHERE symbol = ?`, symbol).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) ListSymbols() ([]string, error) {
	rows, err := s.db.Query(`SELECT symbol FROM symbols ORDER BY symbol`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var symbols []string
	for rows.Next() {
		var symbol string
		if err := rows.Scan(&symbol); err != nil {
			return nil, err
		}
		symbols = append(symbols, symbol)
	}
	return symbols, rows.Err()
}

type SymbolInfo struct {
	Symbol   string
	Name     string
	Note     string
	Favorite bool
}

func (s *Store) ListSymbolInfo() ([]SymbolInfo, error) {
	rows, err := s.db.Query(`SELECT symbol, name, note, favorite FROM symbols ORDER BY symbol`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var infos []SymbolInfo
	for rows.Next() {
		var info SymbolInfo
		if err := rows.Scan(&info.Symbol, &info.Name, &info.Note, &info.Favorite); err != nil {
			return nil, err
		}
		infos = append(infos, info)
	}
	return infos, rows.Err()
}

func (s *Store) SetSymbolName(symbol, name string) error {
	_, err := s.db.Exec(`UPDATE symbols SET name = ? WHERE symbol = ?`, name, symbol)
	return err
}

func (s *Store) SetSymbolNote(symbol, note string) (bool, error) {
	res, err := s.db.Exec(`UPDATE symbols SET note = ? WHERE symbol = ?`, note, symbol)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) SetSymbolFavorite(symbol string, favorite bool) (bool, error) {
	res, err := s.db.Exec(`UPDATE symbols SET favorite = ? WHERE symbol = ?`, favorite, symbol)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) SymbolName(symbol string) (string, error) {
	var name string
	err := s.db.QueryRow(`SELECT name FROM symbols WHERE symbol = ?`, symbol).Scan(&name)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return name, err
}

type FetchTimes struct {
	Symbol       string
	Name         string
	Bars         time.Time
	Fundamentals time.Time
	CompanyData  time.Time
	Insider      time.Time
	Bonds        time.Time
}

func (s *Store) ListFetchTimes() ([]FetchTimes, error) {
	rows, err := s.db.Query(`
		SELECT s.symbol, s.name, s.bars_fetched_at, COALESCE(f.fetched_at, 0), COALESCE(c.fetched_at, 0), COALESCE(i.fetched_at, 0), COALESCE(b.fetched_at, 0)
		FROM symbols s
		LEFT JOIN fundamentals f ON f.symbol = s.symbol
		LEFT JOIN company_data c ON c.symbol = s.symbol
		LEFT JOIN insider_trades i ON i.symbol = s.symbol
		LEFT JOIN bonds b ON b.symbol = s.symbol
		ORDER BY s.symbol
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []FetchTimes
	for rows.Next() {
		var ft FetchTimes
		var bars, fundamentals, companyData, insider, bonds int64
		if err := rows.Scan(&ft.Symbol, &ft.Name, &bars, &fundamentals, &companyData, &insider, &bonds); err != nil {
			return nil, err
		}
		ft.Bars = unixOrZero(bars)
		ft.Fundamentals = unixOrZero(fundamentals)
		ft.CompanyData = unixOrZero(companyData)
		ft.Insider = unixOrZero(insider)
		ft.Bonds = unixOrZero(bonds)
		out = append(out, ft)
	}
	return out, rows.Err()
}

func unixOrZero(ts int64) time.Time {
	if ts == 0 {
		return time.Time{}
	}
	return time.Unix(ts, 0).UTC()
}

func (s *Store) PerpAlertSide(symbol string) (string, error) {
	var side string
	err := s.db.QueryRow(`SELECT side FROM perp_alerts WHERE symbol = ?`, symbol).Scan(&side)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return side, err
}

func (s *Store) SetPerpAlertSide(symbol, side string) error {
	_, err := s.db.Exec(`
		INSERT INTO perp_alerts (symbol, side, sent_at) VALUES (?, ?, ?)
		ON CONFLICT(symbol) DO UPDATE SET side = excluded.side, sent_at = excluded.sent_at
	`, symbol, side, time.Now().Unix())
	return err
}

func (s *Store) PerpAlert(symbol string) (side string, sentAt time.Time, err error) {
	var ts int64
	err = s.db.QueryRow(`SELECT side, sent_at FROM perp_alerts WHERE symbol = ?`, symbol).Scan(&side, &ts)
	if err == sql.ErrNoRows {
		return "", time.Time{}, nil
	}
	if err != nil {
		return "", time.Time{}, err
	}
	return side, time.Unix(ts, 0), nil
}

func (s *Store) SetBlob(key string, data []byte) error {
	_, err := s.db.Exec(`
		INSERT INTO blobs (key, data, fetched_at)
		VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET
			data = excluded.data,
			fetched_at = excluded.fetched_at
	`, key, string(data), time.Now().Unix())
	return err
}

func (s *Store) Blob(key string) ([]byte, time.Time, bool) {
	var data string
	var ts int64
	if err := s.db.QueryRow(`SELECT data, fetched_at FROM blobs WHERE key = ?`, key).Scan(&data, &ts); err != nil {
		return nil, time.Time{}, false
	}
	return []byte(data), time.Unix(ts, 0).UTC(), true
}

func (s *Store) SaveCandles(id int, candles []perps.Candle, keepFrom time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`
		INSERT INTO perp_candles (instrument_id, ts, open, high, low, close, volume)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(instrument_id, ts) DO UPDATE SET
			open = excluded.open,
			high = excluded.high,
			low = excluded.low,
			close = excluded.close,
			volume = excluded.volume
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, c := range candles {
		if _, err := stmt.Exec(id, c.Time.UnixMilli(), c.Open, c.High, c.Low, c.Close, c.Volume); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM perp_candles WHERE instrument_id = ? AND ts < ?`, id, keepFrom.UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) PruneCandles(keep []int) error {
	if len(keep) == 0 {
		return nil
	}
	args := make([]any, len(keep))
	marks := make([]string, len(keep))
	for i, id := range keep {
		args[i] = id
		marks[i] = "?"
	}
	_, err := s.db.Exec(`DELETE FROM perp_candles WHERE instrument_id NOT IN (`+strings.Join(marks, ",")+`)`, args...)
	return err
}

func (s *Store) LoadCandles(id int, since time.Time) ([]perps.Candle, error) {
	rows, err := s.db.Query(`
		SELECT ts, open, high, low, close, volume FROM perp_candles
		WHERE instrument_id = ? AND ts >= ? ORDER BY ts
	`, id, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []perps.Candle
	for rows.Next() {
		var ts int64
		var c perps.Candle
		if err := rows.Scan(&ts, &c.Open, &c.High, &c.Low, &c.Close, &c.Volume); err != nil {
			return nil, err
		}
		c.Time = time.UnixMilli(ts).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) SaveFunding(id int, rates []perps.FundingRate) error {
	if len(rates) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO perp_funding (instrument_id, ts, rate) VALUES (?, ?, ?)
		ON CONFLICT(instrument_id, ts) DO UPDATE SET rate = excluded.rate`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rates {
		if _, err := stmt.Exec(id, r.Time.UnixMilli(), r.Rate); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) FundingRange(id int) (oldest, newest time.Time, err error) {
	var lo, hi sql.NullInt64
	if err := s.db.QueryRow(`SELECT MIN(ts), MAX(ts) FROM perp_funding WHERE instrument_id = ?`, id).Scan(&lo, &hi); err != nil {
		return time.Time{}, time.Time{}, err
	}
	if lo.Valid {
		oldest = time.UnixMilli(lo.Int64).UTC()
	}
	if hi.Valid {
		newest = time.UnixMilli(hi.Int64).UTC()
	}
	return oldest, newest, nil
}

func (s *Store) FundingComplete(id int) (bool, error) {
	var done int
	err := s.db.QueryRow(`SELECT complete FROM perp_funding_state WHERE instrument_id = ?`, id).Scan(&done)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return done == 1, err
}

func (s *Store) SetFundingComplete(id int) error {
	_, err := s.db.Exec(`INSERT INTO perp_funding_state (instrument_id, complete) VALUES (?, 1)
		ON CONFLICT(instrument_id) DO UPDATE SET complete = 1`, id)
	return err
}

func (s *Store) SavePerpTicks(ticks []perps.Tick) error {
	if len(ticks) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT OR REPLACE INTO perp_ticks
		(instrument_id, ts, mark, idx, funding, open_interest, longs, shorts) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, t := range ticks {
		if _, err := stmt.Exec(t.ID, t.Time.UnixMilli(), t.Mark, t.Index, t.Funding, t.OpenInterest, t.Longs, t.Shorts); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type FundingStats struct {
	Avg24h, Avg7d, Avg30d, AvgAll float64
	Sum30d                        float64
	Positive30d                   float64
	Hours                         int
	Since                         time.Time
	Complete                      bool
}

func (s *Store) FundingStats(now time.Time) (map[int]FundingStats, error) {
	d24 := now.Add(-24 * time.Hour).UnixMilli()
	d7 := now.Add(-7 * 24 * time.Hour).UnixMilli()
	d30 := now.Add(-30 * 24 * time.Hour).UnixMilli()
	rows, err := s.db.Query(`
		SELECT f.instrument_id,
			COALESCE(AVG(CASE WHEN ts >= ? THEN rate END), 0),
			COALESCE(AVG(CASE WHEN ts >= ? THEN rate END), 0),
			COALESCE(AVG(CASE WHEN ts >= ? THEN rate END), 0),
			AVG(rate),
			COALESCE(SUM(CASE WHEN ts >= ? THEN rate END), 0),
			COALESCE(AVG(CASE WHEN ts >= ? THEN (rate > 0) END), 0),
			COUNT(*), MIN(ts), COALESCE(MAX(st.complete), 0)
		FROM perp_funding f LEFT JOIN perp_funding_state st ON st.instrument_id = f.instrument_id
		GROUP BY f.instrument_id`, d24, d7, d30, d30, d30)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]FundingStats{}
	for rows.Next() {
		var id, complete int
		var since int64
		var st FundingStats
		if err := rows.Scan(&id, &st.Avg24h, &st.Avg7d, &st.Avg30d, &st.AvgAll, &st.Sum30d, &st.Positive30d, &st.Hours, &since, &complete); err != nil {
			return nil, err
		}
		st.Since, st.Complete = time.UnixMilli(since).UTC(), complete == 1
		out[id] = st
	}
	return out, rows.Err()
}

type PremiumStats struct {
	Avg24h, Avg7d, MaxAbs7d float64
	Ticks                   int
	Since                   time.Time
}

func (s *Store) PremiumStats(now time.Time) (map[int]PremiumStats, error) {
	d24 := now.Add(-24 * time.Hour).UnixMilli()
	d7 := now.Add(-7 * 24 * time.Hour).UnixMilli()
	rows, err := s.db.Query(`
		SELECT instrument_id,
			COALESCE(AVG(CASE WHEN ts >= ? THEN mark / idx - 1 END), 0),
			COALESCE(AVG(CASE WHEN ts >= ? THEN mark / idx - 1 END), 0),
			COALESCE(MAX(CASE WHEN ts >= ? THEN ABS(mark / idx - 1) END), 0),
			COUNT(*), MIN(ts)
		FROM perp_ticks WHERE idx > 0
		GROUP BY instrument_id`, d24, d7, d7)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]PremiumStats{}
	for rows.Next() {
		var id int
		var since int64
		var st PremiumStats
		if err := rows.Scan(&id, &st.Avg24h, &st.Avg7d, &st.MaxAbs7d, &st.Ticks, &since); err != nil {
			return nil, err
		}
		st.Since = time.UnixMilli(since).UTC()
		out[id] = st
	}
	return out, rows.Err()
}

func (s *Store) FundingRates(id int) ([]time.Time, []float64, error) {
	rows, err := s.db.Query(`SELECT ts, rate FROM perp_funding WHERE instrument_id = ? ORDER BY ts`, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var times []time.Time
	var rates []float64
	for rows.Next() {
		var ts int64
		var r float64
		if err := rows.Scan(&ts, &r); err != nil {
			return nil, nil, err
		}
		times = append(times, time.UnixMilli(ts).UTC())
		rates = append(rates, r)
	}
	return times, rates, rows.Err()
}

func (s *Store) PositionAlert(key string) (opened, sold bool, err error) {
	var o, sd int
	err = s.db.QueryRow(`SELECT opened, sold FROM position_alerts WHERE key = ?`, key).Scan(&o, &sd)
	if err == sql.ErrNoRows {
		return false, false, nil
	}
	return o == 1, sd == 1, err
}

func (s *Store) SetPositionAlert(key string, opened, sold bool) error {
	b := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	_, err := s.db.Exec(`INSERT INTO position_alerts (key, opened, sold, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET opened = excluded.opened, sold = excluded.sold, updated_at = excluded.updated_at`,
		key, b(opened), b(sold), time.Now().Unix())
	return err
}

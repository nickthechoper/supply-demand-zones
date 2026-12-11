package server

import (
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"supplydemand/internal/alert"
	"supplydemand/internal/backtest"
	"supplydemand/internal/perps"
	"supplydemand/internal/setups"
)

const runningStaleAfter = 3 * 24 * time.Hour

type runningTradeDTO struct {
	Market     string  `json:"market"`
	Asset      string  `json:"asset"`
	Title      string  `json:"title,omitempty"`
	Signal     string  `json:"signal"`
	Reason     string  `json:"reason"`
	EntryTime  int64   `json:"entryTime"`
	EntryPrice float64 `json:"entryPrice"`
	Price      float64 `json:"price"`
	ReturnPct  float64 `json:"returnPct"`
	Held       int     `json:"held"`
	Hold       int     `json:"hold"`
	ExitAt     int64   `json:"exitAt"`
	TargetPct  float64 `json:"targetPct"`
	MedianPct  float64 `json:"medianPct"`
	WinRate    float64 `json:"winRate"`
	Samples    int     `json:"samples"`
}

type runningResponse struct {
	PerpsHold  string            `json:"perpsHold"`
	StocksHold string            `json:"stocksHold"`
	Errors     []string          `json:"errors,omitempty"`
	Trades     []runningTradeDTO `json:"trades"`
}

func addTradingDays(t time.Time, n int) time.Time {
	for n > 0 {
		t = t.AddDate(0, 0, 1)
		if wd := t.Weekday(); wd != time.Saturday && wd != time.Sunday {
			n--
		}
	}
	return t
}

func (s *Server) runningFor(market, signal string, hold int, price func(string) float64, exitAt func(backtest.Trade) time.Time) ([]runningTradeDTO, string) {
	run := s.backtestRun(market, signal, true, hold)
	if run.err != "" {
		return nil, run.err
	}
	bySignal := map[string][]backtest.Trade{}
	for _, t := range run.trades {
		bySignal[t.Signal] = append(bySignal[t.Signal], t)
	}
	stats := map[string]backtest.Stats{}
	for sig, ts := range bySignal {
		stats[sig] = backtest.Summarize(ts, 100).All
	}
	stale := time.Now().Add(-runningStaleAfter)
	var out []runningTradeDTO
	for _, t := range run.trades {
		if !t.Open || exitAt(t).Before(stale) {
			continue
		}
		p := price(t.Asset)
		if p <= 0 {
			p = t.ExitPrice
		}
		st := stats[t.Signal]
		ret := 0.0
		if t.EntryPrice > 0 {
			ret = (p - t.EntryPrice) / t.EntryPrice * 100
		}
		out = append(out, runningTradeDTO{
			Market:     market,
			Asset:      t.Asset,
			Title:      run.titles[t.Asset],
			Signal:     t.Signal,
			Reason:     t.Reason,
			EntryTime:  t.EntryTime.Unix(),
			EntryPrice: t.EntryPrice,
			Price:      p,
			ReturnPct:  ret,
			Held:       t.Held,
			Hold:       hold,
			ExitAt:     exitAt(t).Unix(),
			TargetPct:  st.AvgPct,
			MedianPct:  st.MedianPct,
			WinRate:    st.WinRate,
			Samples:    st.Trades,
		})
	}
	return out, ""
}

func (s *Server) runningStocks(hold int) ([]runningTradeDTO, string) {
	return s.runningFor("stocks", "running", hold,
		func(name string) float64 {
			if bars, err := s.store.LatestBars(name, 1); err == nil && len(bars) > 0 {
				return bars[0].Close
			}
			return 0
		},
		func(t backtest.Trade) time.Time {
			return addTradingDays(t.EntryTime, hold).Add(setups.SessionLength)
		})
}

func (s *Server) StockPositions() ([]alert.Position, error) {
	if s.config.Perps != nil && s.config.Perps.Snapshot().UpdatedAt.IsZero() {
		return nil, errors.New("perps are still loading")
	}
	hold := max(s.config.StocksHold, 1)
	trades, errMsg := s.runningStocks(hold)
	if errMsg != "" {
		return nil, errors.New(errMsg)
	}
	out := make([]alert.Position, 0, len(trades))
	for _, t := range trades {
		out = append(out, alert.Position{
			Market:     t.Market,
			Asset:      t.Asset,
			Title:      t.Title,
			Signal:     t.Signal,
			Reason:     t.Reason,
			EntryClose: time.Unix(t.EntryTime, 0).Add(setups.SessionLength),
			EntryPrice: t.EntryPrice,
			Price:      t.Price,
			ReturnPct:  t.ReturnPct,
			Hold:       hold,
			HoldLabel:  holdLabel("stocks", hold),
			ExitAt:     time.Unix(t.ExitAt, 0),
			TargetPct:  t.TargetPct,
			MedianPct:  t.MedianPct,
			WinRate:    t.WinRate,
			Samples:    t.Samples,
		})
	}
	return out, nil
}

func (s *Server) handleRunning(w http.ResponseWriter, r *http.Request) {
	perpsHold := max(s.config.PerpsHold, 1)
	stocksHold := max(s.config.StocksHold, 1)
	resp := runningResponse{
		PerpsHold:  holdLabel("perps", perpsHold),
		StocksHold: holdLabel("stocks", stocksHold),
		Trades:     []runningTradeDTO{},
	}

	if s.config.Perps != nil {
		live := map[string]float64{}
		for _, a := range s.config.Perps.Snapshot().Assets {
			live[a.Name()] = a.Price
		}
		trades, err := s.runningFor("perps", "long", perpsHold,
			func(name string) float64 { return live[name] },
			func(t backtest.Trade) time.Time { return t.EntryTime.Add(time.Duration(perpsHold+1) * perps.Interval) })
		if err != "" {
			resp.Errors = append(resp.Errors, "Perps: "+err)
		}
		resp.Trades = append(resp.Trades, trades...)
	}

	trades, err := s.runningStocks(stocksHold)
	if err != "" {
		resp.Errors = append(resp.Errors, "Stocks: "+err)
	}
	resp.Trades = append(resp.Trades, trades...)

	sort.SliceStable(resp.Trades, func(i, j int) bool {
		a, b := resp.Trades[i], resp.Trades[j]
		if a.ExitAt != b.ExitAt {
			return a.ExitAt < b.ExitAt
		}
		return strings.Compare(a.Asset, b.Asset) < 0
	})
	writeJSON(w, "/api/running", resp)
}

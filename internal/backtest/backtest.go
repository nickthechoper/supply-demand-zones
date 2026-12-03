package backtest

import (
	"math"
	"sort"
	"time"

	"supplydemand/internal/rsi"
)

type Bar struct {
	Time  time.Time
	Close float64
}

type Trade struct {
	Asset      string    `json:"asset"`
	Side       rsi.Side  `json:"side"`
	EntryTime  time.Time `json:"entryTime"`
	EntryPrice float64   `json:"entryPrice"`
	ExitTime   time.Time `json:"exitTime"`
	ExitPrice  float64   `json:"exitPrice"`
	ReturnPct  float64   `json:"returnPct"`
	Open       bool      `json:"open"`
	RSI        float64   `json:"rsi"`
	Reason     string    `json:"reason"`
}

func Trades(asset string, bars []Bar, p rsi.Params, hold int, feePct float64) []Trade {
	hold = max(hold, 1)
	closes := make([]float64, len(bars))
	for i, b := range bars {
		closes[i] = b.Close
	}
	r := rsi.Compute(closes, p.Period)
	ma := rsi.SMA(r, p.MAPeriod)

	var trades []Trade
	var prev rsi.Side
	for i := range bars {
		sig := rsi.At(closes, r, ma, i, p)
		if sig.Side == rsi.Insufficient || sig.Side == prev {
			continue
		}
		prev = sig.Side
		if sig.Side != rsi.Long && sig.Side != rsi.Short {
			continue
		}
		exit := i + hold
		t := Trade{
			Asset:      asset,
			Side:       sig.Side,
			EntryTime:  bars[i].Time,
			EntryPrice: closes[i],
			RSI:        sig.RSI,
			Reason:     sig.Reason,
		}
		if exit >= len(bars) {
			exit = len(bars) - 1
			t.Open = true
		}
		t.ExitTime, t.ExitPrice = bars[exit].Time, closes[exit]
		t.ReturnPct = returnPct(t.Side, t.EntryPrice, t.ExitPrice) - 2*feePct
		trades = append(trades, t)
	}
	return trades
}

func returnPct(side rsi.Side, entry, exit float64) float64 {
	if entry == 0 {
		return 0
	}
	if side == rsi.Short {
		return (entry - exit) / entry * 100
	}
	return (exit - entry) / entry * 100
}

type Stats struct {
	Trades    int     `json:"trades"`
	Wins      int     `json:"wins"`
	WinRate   float64 `json:"winRate"`
	AvgPct    float64 `json:"avgPct"`
	MedianPct float64 `json:"medianPct"`
	BestPct   float64 `json:"bestPct"`
	WorstPct  float64 `json:"worstPct"`
	PnL       float64 `json:"pnl"`
}

type Point struct {
	Time   int64   `json:"time"`
	Equity float64 `json:"equity"`
}

type Summary struct {
	All         Stats   `json:"all"`
	Long        Stats   `json:"long"`
	Short       Stats   `json:"short"`
	MaxDrawdown float64 `json:"maxDrawdown"`
	OpenTrades  int     `json:"openTrades"`
	Equity      []Point `json:"equity"`
}

func stats(trades []Trade, stake float64) Stats {
	var s Stats
	if len(trades) == 0 {
		return s
	}
	returns := make([]float64, len(trades))
	s.BestPct, s.WorstPct = math.Inf(-1), math.Inf(1)
	sum := 0.0
	for i, t := range trades {
		returns[i] = t.ReturnPct
		sum += t.ReturnPct
		if t.ReturnPct > 0 {
			s.Wins++
		}
		s.BestPct = math.Max(s.BestPct, t.ReturnPct)
		s.WorstPct = math.Min(s.WorstPct, t.ReturnPct)
	}
	sort.Float64s(returns)
	n := len(returns)
	s.Trades = n
	s.WinRate = float64(s.Wins) / float64(n) * 100
	s.AvgPct = sum / float64(n)
	if n%2 == 1 {
		s.MedianPct = returns[n/2]
	} else {
		s.MedianPct = (returns[n/2-1] + returns[n/2]) / 2
	}
	s.PnL = sum / 100 * stake
	return s
}

func Summarize(trades []Trade, stake float64) Summary {
	var closed, long, short []Trade
	var sum Summary
	for _, t := range trades {
		if t.Open {
			sum.OpenTrades++
			continue
		}
		closed = append(closed, t)
		if t.Side == rsi.Long {
			long = append(long, t)
		} else {
			short = append(short, t)
		}
	}
	sum.All, sum.Long, sum.Short = stats(closed, stake), stats(long, stake), stats(short, stake)

	sort.SliceStable(closed, func(i, j int) bool { return closed[i].ExitTime.Before(closed[j].ExitTime) })
	equity, peak := 0.0, 0.0
	for _, t := range closed {
		equity += t.ReturnPct / 100 * stake
		peak = math.Max(peak, equity)
		sum.MaxDrawdown = math.Max(sum.MaxDrawdown, peak-equity)
		point := Point{Time: t.ExitTime.Unix(), Equity: equity}
		if n := len(sum.Equity); n > 0 && sum.Equity[n-1].Time == point.Time {
			sum.Equity[n-1] = point
		} else {
			sum.Equity = append(sum.Equity, point)
		}
	}
	return sum
}

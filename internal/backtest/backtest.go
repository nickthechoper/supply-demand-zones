package backtest

import (
	"cmp"
	"math"
	"sort"
	"time"

	"supplydemand/internal/rsi"
)

type Bar struct {
	Time   time.Time
	High   float64
	Low    float64
	Close  float64
	Volume float64
}

type Entry struct {
	I      int
	Side   rsi.Side
	Signal string
	Reason string
}

type Trade struct {
	Asset      string    `json:"asset"`
	Side       rsi.Side  `json:"side"`
	Signal     string    `json:"signal"`
	EntryTime  time.Time `json:"entryTime"`
	EntryPrice float64   `json:"entryPrice"`
	ExitTime   time.Time `json:"exitTime"`
	ExitPrice  float64   `json:"exitPrice"`
	ReturnPct  float64   `json:"returnPct"`
	Open       bool      `json:"open"`
	Held       int       `json:"held"`
	FundingPct float64   `json:"fundingPct"`
	Reason     string    `json:"reason"`
}

func Closes(bars []Bar) []float64 {
	closes := make([]float64, len(bars))
	for i, b := range bars {
		closes[i] = b.Close
	}
	return closes
}

func RSIEntries(closes []float64, p rsi.Params, shorts bool) []Entry {
	r := rsi.Compute(closes, p.Period)
	ma := rsi.SMA(r, p.MAPeriod)
	var out []Entry
	var prev rsi.Side
	for i := range closes {
		sig := rsi.At(closes, r, ma, i, p)
		if sig.Side == rsi.Insufficient || sig.Side == prev {
			continue
		}
		prev = sig.Side
		if sig.Side == rsi.Long || (shorts && sig.Side == rsi.Short) {
			out = append(out, Entry{I: i, Side: sig.Side, Reason: sig.Reason})
		}
	}
	return out
}

func EdgeEntries(cond []bool, reason func(i int) string) []Entry {
	var out []Entry
	for i, on := range cond {
		if on && (i == 0 || !cond[i-1]) {
			out = append(out, Entry{I: i, Side: rsi.Long, Reason: reason(i)})
		}
	}
	return out
}

func Run(asset, signal string, bars []Bar, entries []Entry, hold int, feePct float64, oneAtATime bool) []Trade {
	hold = max(hold, 1)
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].I < entries[j].I })
	var trades []Trade
	busyUntil := -1
	for _, e := range entries {
		if e.I < 0 || e.I >= len(bars) || (oneAtATime && e.I <= busyUntil) {
			continue
		}
		exit := e.I + hold
		t := Trade{
			Asset:      asset,
			Side:       e.Side,
			Signal:     cmp.Or(e.Signal, signal),
			EntryTime:  bars[e.I].Time,
			EntryPrice: bars[e.I].Close,
			Reason:     e.Reason,
		}
		if exit >= len(bars) {
			exit = len(bars) - 1
			t.Open = true
		}
		t.ExitTime, t.ExitPrice, t.Held = bars[exit].Time, bars[exit].Close, exit-e.I
		t.ReturnPct = returnPct(t.Side, t.EntryPrice, t.ExitPrice) - 2*feePct
		trades = append(trades, t)
		busyUntil = exit
	}
	return trades
}

func Trades(asset string, bars []Bar, p rsi.Params, hold int, feePct float64) []Trade {
	return Run(asset, "rsi", bars, RSIEntries(Closes(bars), p, true), hold, feePct, false)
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
		if t.Side == rsi.Short {
			short = append(short, t)
		} else {
			long = append(long, t)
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

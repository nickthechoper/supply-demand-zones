package backtest

import (
	"math"
	"math/rand"
	"sort"
	"time"

	"supplydemand/internal/rsi"
)

type Funding struct {
	times []int64
	cum   []float64
}

func NewFunding(times []time.Time, rates []float64) Funding {
	f := Funding{times: make([]int64, len(times)), cum: make([]float64, len(times)+1)}
	for i, t := range times {
		f.times[i] = t.UnixMilli()
		f.cum[i+1] = f.cum[i] + rates[i]
	}
	return f
}

func (f Funding) Sum(from, to time.Time) float64 {
	if len(f.times) == 0 || !to.After(from) {
		return 0
	}
	lo := sort.Search(len(f.times), func(i int) bool { return f.times[i] > from.UnixMilli() })
	hi := sort.Search(len(f.times), func(i int) bool { return f.times[i] > to.UnixMilli() })
	return f.cum[hi] - f.cum[lo]
}

func (f Funding) Covers(t time.Time) bool {
	return len(f.times) > 0 && f.times[0] <= t.UnixMilli()
}

type Forward struct {
	Price   []float64
	Funding []float64
}

func ForwardReturns(bars []Bar, hold int, funding Funding, interval time.Duration) Forward {
	var fw Forward
	for i := 0; i+hold < len(bars); i++ {
		if bars[i].Close == 0 {
			continue
		}
		fw.Price = append(fw.Price, (bars[i+hold].Close-bars[i].Close)/bars[i].Close*100)
		fw.Funding = append(fw.Funding, funding.Sum(bars[i].Time.Add(interval), bars[i+hold].Time.Add(interval))*100)
	}
	return fw
}

func (fw Forward) at(i int, side rsi.Side) float64 {
	if side == rsi.Short {
		return -fw.Price[i] + fw.Funding[i]
	}
	return fw.Price[i] - fw.Funding[i]
}

func (fw Forward) mean(side rsi.Side) float64 {
	if len(fw.Price) == 0 {
		return 0
	}
	sum := 0.0
	for i := range fw.Price {
		sum += fw.at(i, side)
	}
	return sum / float64(len(fw.Price))
}

type Half struct {
	Trades  int     `json:"trades"`
	AvgPct  float64 `json:"avgPct"`
	EdgePct float64 `json:"edgePct"`
	From    int64   `json:"from"`
	To      int64   `json:"to"`
}

type Neighbor struct {
	Hold   int     `json:"hold"`
	Label  string  `json:"label"`
	Trades int     `json:"trades"`
	AvgPct float64 `json:"avgPct"`
}

type Checks struct {
	Trades         int        `json:"trades"`
	MeanPct        float64    `json:"meanPct"`
	TStat          float64    `json:"tStat"`
	RandomMeanPct  float64    `json:"randomMeanPct"`
	EdgePct        float64    `json:"edgePct"`
	PValue         float64    `json:"pValue"`
	Iterations     int        `json:"iterations"`
	FundingPct     float64    `json:"fundingPct"`
	FundingCovered float64    `json:"fundingCoveredPct"`
	Halves         []Half     `json:"halves"`
	Neighbors      []Neighbor `json:"neighbors"`
	Verdict        string     `json:"verdict"`
	Reasons        []string   `json:"reasons"`
}

func Luck(trades []Trade, forward map[string]Forward, feePct float64, iterations int, seed int64) Checks {
	var closed []Trade
	for _, t := range trades {
		if !t.Open && len(forward[t.Asset].Price) > 0 {
			closed = append(closed, t)
		}
	}
	c := Checks{Trades: len(closed), Iterations: iterations}
	if len(closed) == 0 {
		return c
	}
	n := float64(len(closed))
	expected := make([]float64, len(closed))
	for i, t := range closed {
		c.MeanPct += t.ReturnPct
		c.FundingPct += t.FundingPct
		expected[i] = forward[t.Asset].mean(t.Side) - 2*feePct
		c.RandomMeanPct += expected[i]
	}
	c.MeanPct /= n
	c.FundingPct /= n
	c.RandomMeanPct /= n
	c.EdgePct = c.MeanPct - c.RandomMeanPct

	if len(closed) > 1 {
		ss := 0.0
		for _, t := range closed {
			ss += (t.ReturnPct - c.MeanPct) * (t.ReturnPct - c.MeanPct)
		}
		if sd := math.Sqrt(ss / (n - 1)); sd > 0 {
			c.TStat = c.MeanPct / (sd / math.Sqrt(n))
		}
	}

	rng := rand.New(rand.NewSource(seed))
	beats := 0
	for range iterations {
		sum := 0.0
		for _, t := range closed {
			fw := forward[t.Asset]
			sum += fw.at(rng.Intn(len(fw.Price)), t.Side) - 2*feePct
		}
		if sum/n >= c.MeanPct {
			beats++
		}
	}
	c.PValue = float64(beats+1) / float64(iterations+1)

	sort.SliceStable(closed, func(i, j int) bool { return closed[i].EntryTime.Before(closed[j].EntryTime) })
	mid := closed[0].EntryTime.Add(closed[len(closed)-1].EntryTime.Sub(closed[0].EntryTime) / 2)
	for h := range 2 {
		var half Half
		for i, t := range closed {
			if (h == 0) != t.EntryTime.Before(mid) {
				continue
			}
			if half.Trades == 0 {
				half.From = t.EntryTime.Unix()
			}
			half.To = t.EntryTime.Unix()
			half.Trades++
			half.AvgPct += t.ReturnPct
			half.EdgePct += t.ReturnPct - expected[i]
		}
		if half.Trades > 0 {
			half.AvgPct /= float64(half.Trades)
			half.EdgePct /= float64(half.Trades)
		}
		c.Halves = append(c.Halves, half)
	}
	return c
}

func (c *Checks) Judge() {
	c.Reasons = nil
	if c.Trades < 30 {
		c.Verdict = "Too few trades to tell"
		c.Reasons = append(c.Reasons, "fewer than 30 closed trades")
		return
	}
	bad := 0
	if c.PValue > 0.05 {
		c.Reasons = append(c.Reasons, "random entries on the same assets did as well too often")
		bad++
	}
	if c.MeanPct <= 0 {
		c.Reasons = append(c.Reasons, "average trade loses money after costs")
		bad++
	}
	for _, h := range c.Halves {
		if h.Trades > 0 && h.EdgePct <= 0 {
			c.Reasons = append(c.Reasons, "the edge over random entries disappears in one half of the period")
			bad++
			break
		}
	}
	losing := 0
	for _, nb := range c.Neighbors {
		if nb.Trades > 0 && nb.AvgPct <= 0 {
			losing++
		}
	}
	if losing > 0 {
		c.Reasons = append(c.Reasons, "a shorter or longer hold loses money, so the result depends on the exact hold")
		bad++
	}
	switch {
	case bad == 0:
		c.Verdict = "Promising"
	case c.PValue <= 0.2 && c.MeanPct > 0:
		c.Verdict = "Weak evidence"
	default:
		c.Verdict = "Looks like luck"
	}
}

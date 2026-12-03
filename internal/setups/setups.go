package setups

import (
	"math"
	"sort"
	"time"

	"supplydemand/internal/openinsider"
	"supplydemand/internal/zones"
)

const (
	ClusterWindow = 30 * 24 * time.Hour
	ClusterBuyers = 2
	zoneRecompute = 10
)

type Bar struct {
	Time   time.Time
	High   float64
	Low    float64
	Close  float64
	Volume float64
}

type ZoneParams struct {
	Lookback int
	Zones    zones.Params
	Depth    float64
}

func DeepDemand(bars []Bar, p ZoneParams) []bool {
	out := make([]bool, len(bars))
	if p.Lookback <= 0 {
		return out
	}
	var res zones.Result
	for i := range bars {
		if i+1 < p.Lookback {
			continue
		}
		if (i+1-p.Lookback)%zoneRecompute == 0 || i == len(bars)-1 {
			window := make([]zones.Bar, p.Lookback)
			for k := range window {
				b := bars[i+1-p.Lookback+k]
				window[k] = zones.Bar{High: b.High, Low: b.Low, Volume: b.Volume}
			}
			res = zones.Compute(window, p.Zones)
		}
		if res.DemandReached {
			out[i] = bars[i].Close <= res.DemandBtm+(res.DemandTop-res.DemandBtm)*p.Depth
		}
	}
	return out
}

type Buy struct {
	Filed   time.Time
	Insider string
	Value   float64
}

func Buys(trades []openinsider.Trade) []Buy {
	var out []Buy
	for _, t := range trades {
		if t.Code != "P" {
			continue
		}
		filed, err := time.Parse("2006-01-02", t.FilingDate)
		if err != nil {
			continue
		}
		v := 0.0
		if t.Value != nil {
			v = math.Abs(*t.Value)
		}
		out = append(out, Buy{Filed: filed, Insider: t.Insider, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Filed.Before(out[j].Filed) })
	return out
}

type Cluster struct {
	Buyers    int
	Value     float64
	LastFiled time.Time
	NewFiling bool
}

func ClusterOn(buys []Buy, day time.Time) Cluster {
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	end := day.Add(24 * time.Hour)
	start := end.Add(-ClusterWindow)
	who := map[string]bool{}
	var c Cluster
	for _, b := range buys {
		if b.Filed.Before(start) || !b.Filed.Before(end) {
			continue
		}
		who[b.Insider] = true
		c.Value += b.Value
		if b.Filed.After(c.LastFiled) {
			c.LastFiled = b.Filed
		}
		if !b.Filed.Before(day) {
			c.NewFiling = true
		}
	}
	c.Buyers = len(who)
	return c
}

func (c Cluster) Active() bool {
	return c.Buyers >= ClusterBuyers
}

func InsiderCluster(bars []Bar, buys []Buy) []bool {
	out := make([]bool, len(bars))
	if len(buys) == 0 {
		return out
	}
	for i, b := range bars {
		c := ClusterOn(buys, b.Time)
		out[i] = c.Active() && c.NewFiling
	}
	return out
}

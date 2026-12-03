package setups

import (
	"time"

	"supplydemand/internal/rsi"
	"supplydemand/internal/yahoo"
)

const SessionLength = 7 * time.Hour

func StockSignal(bars []yahoo.Bar, p rsi.Params, now time.Time) (rsi.Series, int) {
	closes := make([]float64, len(bars))
	for i, b := range bars {
		closes[i] = b.Close
	}
	closedCount := len(bars)
	if closedCount > 0 && now.Before(bars[closedCount-1].Time.Add(SessionLength)) {
		closedCount--
	}
	return rsi.EvaluateSeries(closes, closedCount, p), closedCount
}

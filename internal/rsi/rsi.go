package rsi

import "math"

type Params struct {
	Period   int
	MAPeriod int
	Low      float64
	High     float64
}

func DefaultParams() Params {
	return Params{Period: 14, MAPeriod: 14, Low: 17, High: 83}
}

func Compute(closes []float64, period int) []float64 {
	out := make([]float64, len(closes))
	for i := range out {
		out[i] = math.NaN()
	}
	if period <= 0 || len(closes) <= period {
		return out
	}
	var gain, loss float64
	for i := 1; i <= period; i++ {
		d := closes[i] - closes[i-1]
		if d > 0 {
			gain += d
		} else {
			loss -= d
		}
	}
	gain /= float64(period)
	loss /= float64(period)
	out[period] = value(gain, loss)
	for i := period + 1; i < len(closes); i++ {
		d := closes[i] - closes[i-1]
		g, l := 0.0, 0.0
		if d > 0 {
			g = d
		} else {
			l = -d
		}
		gain = (gain*float64(period-1) + g) / float64(period)
		loss = (loss*float64(period-1) + l) / float64(period)
		out[i] = value(gain, loss)
	}
	return out
}

func value(gain, loss float64) float64 {
	if loss == 0 {
		if gain == 0 {
			return 50
		}
		return 100
	}
	return 100 - 100/(1+gain/loss)
}

func SMA(values []float64, period int) []float64 {
	out := make([]float64, len(values))
	sum, n := 0.0, 0
	for i, v := range values {
		out[i] = math.NaN()
		if math.IsNaN(v) {
			sum, n = 0, 0
			continue
		}
		sum += v
		n++
		if n > period {
			sum -= values[i-period]
			n = period
		}
		if n == period {
			out[i] = sum / float64(period)
		}
	}
	return out
}

func Change(closes []float64, bars int) float64 {
	n := len(closes)
	if n <= bars || closes[n-1-bars] == 0 {
		return math.NaN()
	}
	return (closes[n-1]/closes[n-1-bars] - 1) * 100
}

type Series struct {
	RSI   []float64
	RSIMA []float64
}

func EvaluateSeries(closes []float64, p Params) Series {
	r := Compute(closes, p.Period)
	return Series{RSI: r, RSIMA: SMA(r, p.MAPeriod)}
}

func (s Series) Last() (r, ma float64) {
	if len(s.RSI) == 0 {
		return math.NaN(), math.NaN()
	}
	return s.RSI[len(s.RSI)-1], s.RSIMA[len(s.RSIMA)-1]
}

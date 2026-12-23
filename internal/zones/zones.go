package zones

import "math"

type Bar struct {
	High   float64
	Low    float64
	Volume float64
}

type Params struct {
	ThresholdPct float64
	Resolution   int
}

type Result struct {
	Max float64
	Min float64

	SupplyReached bool
	SupplyTop     float64
	SupplyBtm     float64
	SupplyAvg     float64

	DemandReached bool
	DemandTop     float64
	DemandBtm     float64
	DemandAvg     float64

	EquilibriumAvg float64
}

func Compute(bars []Bar, params Params) Result {
	var res Result
	if len(bars) == 0 || params.Resolution <= 0 {
		return res
	}

	max, min := bars[0].High, bars[0].Low
	var totalVolume float64
	for _, b := range bars {
		if b.High > max {
			max = b.High
		}
		if b.Low < min {
			min = b.Low
		}
		totalVolume += b.Volume
	}
	res.Max = max
	res.Min = min

	if max <= min || totalVolume <= 0 {
		return res
	}

	step := (max - min) / float64(params.Resolution)
	counted := bars[1:]
	supplyLevel, supplyPrev := max, max
	demandLevel, demandPrev := min, min
	var supplyVolume, demandVolume float64
	for range params.Resolution {
		supplyLevel -= step
		demandLevel += step

		for _, b := range counted {
			if !res.SupplyReached && above(b.High, supplyLevel) && above(supplyPrev, b.High) {
				supplyVolume += b.Volume
			}
			if !res.DemandReached && above(demandLevel, b.Low) && above(b.Low, demandPrev) {
				demandVolume += b.Volume
			}
		}

		if !res.SupplyReached && above(supplyVolume/totalVolume*100, params.ThresholdPct) {
			res.SupplyReached = true
			res.SupplyTop = max
			res.SupplyBtm = supplyLevel
			res.SupplyAvg = (max + supplyLevel) / 2
		}
		if !res.DemandReached && above(demandVolume/totalVolume*100, params.ThresholdPct) {
			res.DemandReached = true
			res.DemandBtm = min
			res.DemandTop = demandLevel
			res.DemandAvg = (min + demandLevel) / 2
		}
		if res.SupplyReached && res.DemandReached {
			break
		}
		supplyPrev, demandPrev = supplyLevel, demandLevel
	}

	if res.SupplyReached && res.DemandReached {
		res.EquilibriumAvg = (max + min) / 2
	}

	return res
}

func (r Result) Label(price float64) string {
	switch {
	case price <= 0:
		return "none"
	case r.SupplyReached && price >= r.SupplyBtm:
		return "supply"
	case r.DemandReached && price <= r.DemandTop:
		return "demand"
	}
	return "none"
}

func Position(low, high, price float64) float64 {
	if high <= low || price <= 0 {
		return math.NaN()
	}
	return min(max((price-low)/(high-low)*100, 0), 100)
}

func above(a, b float64) bool {
	return math.Round(a*1e9) > math.Round(b*1e9)
}

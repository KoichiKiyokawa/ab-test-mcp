package stats

import (
	"fmt"
	"math"
)

// OBrienFleming returns two-sided nominal p-value cutoffs for two looks
// at information fractions 1/2 and 1. The z boundaries are sqrt(2)*c and c.
// Each pair gets probability 0.05/pairs of crossing either boundary under H0.
// O'Brien and Fleming (1979) https://doi.org/10.2307/2530245
//
// The canonical joint normal model has correlation sqrt(1/2).
// https://pmc.ncbi.nlm.nih.gov/articles/PMC5898546/
func OBrienFleming(pairs int) (interim, final float64, err error) {
	return twoLookBounds(pairs, canonicalInterimOnly)
}

// WeightedBonferroni keeps the O’Brien–Fleming z-boundary ratio but
// budgets the full interim tail, without subtracting any overlap.
// The union bound therefore needs no model for dependence between looks.
func WeightedBonferroni(pairs int) (interim, final float64, err error) {
	return twoLookBounds(pairs, math.Erfc)
}

// WeightedBonferroniOneSided allocates a total one-sided alpha of 0.05/pairs
// across two looks while keeping the sqrt(2):1 z-boundary ratio.
func WeightedBonferroniOneSided(pairs int) (interim, final float64, err error) {
	if pairs <= 0 {
		return 0, 0, fmt.Errorf("pair count must be positive")
	}
	alpha := 0.05 / float64(pairs)
	lo, hi := 0.0, 10.0
	for range 60 {
		c := (lo + hi) / 2
		if c == lo || c == hi {
			break
		}
		final = 0.5 * math.Erfc(c/math.Sqrt2)
		if final+0.5*math.Erfc(c) > alpha {
			lo = c
		} else {
			hi = c
		}
	}
	return 0.5 * math.Erfc(hi), 0.5 * math.Erfc(hi/math.Sqrt2), nil
}

func twoLookBounds(pairs int, interimCost func(float64) float64) (interim, final float64, err error) {
	if pairs <= 0 {
		return 0, 0, fmt.Errorf("pair count must be positive")
	}
	alpha := 0.05 / float64(pairs)
	// At c=10 even the sum of both tails is below 0.05/MaxInt64.
	lo, hi := 0.0, 10.0
	for range 60 {
		c := (lo + hi) / 2
		if c == lo || c == hi {
			break
		}
		final = math.Erfc(c / math.Sqrt2)
		if final+interimCost(c) > alpha {
			lo = c
		} else {
			hi = c
		}
	}
	return math.Erfc(hi), math.Erfc(hi / math.Sqrt2), nil
}

// canonicalInterimOnly computes P(|Z1| >= sqrt(2)*c, |Z2| < c).
// Given Z2=y, sqrt(2)*Z1 is N(y,1). By symmetry the two interim
// tails contribute equally after integrating over -c < y < c.
func canonicalInterimOnly(c float64) float64 {
	integrand := func(y float64) float64 {
		return math.Exp(-y*y/2) * math.Erfc((2*c-y)/math.Sqrt2)
	}

	// Ten-point Gauss-Legendre on four equal subintervals of [-c,c].
	// Nodes and weights on [-1,1] https://dlmf.nist.gov/3.5.T2
	const panels = 4
	halfWidth := c / panels
	var sum float64
	for i := range panels {
		mid := -c + float64(2*i+1)*halfWidth
		for _, q := range [...]struct{ x, w float64 }{
			{0.14887433898163122, 0.29552422471475287},
			{0.4333953941292472, 0.26926671930999635},
			{0.6794095682990244, 0.21908636251598204},
			{0.8650633666889845, 0.1494513491505806},
			{0.9739065285171717, 0.06667134430868814},
		} {
			d := halfWidth * q.x
			sum += q.w * (integrand(mid-d) + integrand(mid+d))
		}
	}
	return sum * halfWidth / math.Sqrt(2*math.Pi)
}

package stats

import (
	"math"
	"testing"
)

func TestOBrienFleming(t *testing.T) {
	// Independent reference values computed with 70-digit decimal arithmetic.
	// At rho=0 use 1-(1-p1)(1-p2). For the canonical case subtract the
	// integral of 2*(phi_r(sqrt(2)*c,c)-phi_r(sqrt(2)*c,-c)) over
	// 0 <= r <= 1/sqrt(2) using 64-point quadrature. Here phi_r is the
	// bivariate normal density with correlation r (Plackett's identity).
	// https://doi.org/10.1093/biomet/41.3-4.351
	for _, tc := range []struct {
		pairs          int
		interim, final float64
	}{
		{1, 0.005165786327192367, 0.04799293736597768},
		{3, 0.0006880935438662417, 0.01638977608476206},
		{19900, 2.797453943009955e-11, 2.512550405028021e-6},
	} {
		interim, final, err := OBrienFleming(tc.pairs)
		if err != nil {
			t.Fatal(err)
		}
		if !Finite(interim) || !Finite(final) || math.Abs(interim/tc.interim-1) > 1e-13 || math.Abs(final/tc.final-1) > 1e-13 {
			t.Errorf("OBrienFleming(%d) = (%.17g, %.17g), want (%.17g, %.17g)",
				tc.pairs, interim, final, tc.interim, tc.final)
		}
	}
}

func TestOBrienFlemingInvalidPairs(t *testing.T) {
	for _, pairs := range []int{0, -1} {
		if _, _, err := OBrienFleming(pairs); err == nil {
			t.Errorf("expected error for %d pairs", pairs)
		}
	}
}

func TestWeightedBonferroni(t *testing.T) {
	for _, pairs := range []int{-1, 0} {
		if _, _, err := WeightedBonferroni(pairs); err == nil {
			t.Errorf("accepted %d pairs", pairs)
		}
	}
	for _, pairs := range []int{1, 2, 3, 9999, 19900} {
		a, b, err := WeightedBonferroni(pairs)
		budget := .05 / float64(pairs)
		if err != nil || !(a > 0 && a < b && a+b <= budget && a+b > budget*(1-1e-12)) {
			t.Fatalf("%d pairs: %g, %g: %v", pairs, a, b, err)
		}
		// The interim z cutoff must be sqrt(2) times the final one.
		want := math.Erfc(math.Sqrt2 * math.Erfcinv(b))
		if math.Abs(a/want-1) > 1e-8 {
			t.Errorf("%d pairs: got %g, want %g", pairs, a, want)
		}
	}
}

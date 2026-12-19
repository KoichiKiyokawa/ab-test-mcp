package stats

import (
	"math"
	"testing"
)

func closeTo(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > math.Max(1e-40, math.Abs(want)*1e-8) {
		t.Fatalf("got %.17g want %.17g", got, want)
	}
}

func TestScipyReference(t *testing.T) {
	for _, v := range [][3]float64{
		{2, 7, .08561932856297605},
		{3.5, 1.5, .10822595498965777},
		{0, 30, 1},
		{4, 100, .00012152364430076177},
		{12, 2000, 4.3657024952174695e-32},
	} {
		p, err := TP(v[0], v[1])
		if err != nil {
			t.Fatal(err)
		}
		closeTo(t, p, v[2])
	}
	for _, v := range [][3]float64{
		{2, 1, .15729920705028105},
		{10, 4, .04042768199451279},
		{22, 12, .037519814101927236},
		{900, 1000, .9892827619087102},
	} {
		p, err := GammaQ(v[1]/2, v[0]/2)
		if err != nil {
			t.Fatal(err)
		}
		closeTo(t, p, v[2])
	}
	var a, b Moments
	for i := 1; i <= 100; i++ {
		a.Add(float64(i))
	}
	for i := 1; i <= 120; i++ {
		b.Add(float64(i + 6))
	}
	r, err := Welch(a, b, .025)
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, r.P, .00025353459821551177)
	closeTo(t, r.Lower, 6.292318285919563)
	closeTo(t, r.Upper, 25.707681714080444)
}

func TestSpecialFunctionEdgeCases(t *testing.T) {
	// GammaQ edge cases
	if p, err := GammaQ(1, 0); err != nil || p != 1 {
		t.Fatalf("GammaQ(1,0) = %g, %v", p, err)
	}
	for _, args := range [][2]float64{{0, 1}, {-1, 1}, {1, -1}, {math.NaN(), 1}, {1, math.Inf(1)}} {
		if _, err := GammaQ(args[0], args[1]); err == nil {
			t.Fatalf("expected GammaQ error for %v", args)
		}
	}

	// betaI edge cases
	if v, err := betaI(1, 1, 0); err != nil || v != 0 {
		t.Fatalf("betaI(1,1,0) = %g, %v", v, err)
	}
	if v, err := betaI(1, 1, 1); err != nil || v != 1 {
		t.Fatalf("betaI(1,1,1) = %g, %v", v, err)
	}
	for _, args := range [][3]float64{{0, 1, 0.5}, {1, 0, 0.5}, {1, 1, -0.1}, {1, 1, 1.1}, {math.NaN(), 1, 0.5}} {
		if _, err := betaI(args[0], args[1], args[2]); err == nil {
			t.Fatalf("expected betaI error for %v", args)
		}
	}

	// TP edge cases: Inf and large df normal approximation
	if p, err := TP(math.Inf(1), 10); err != nil || p != 0 {
		t.Fatalf("TP(+Inf, 10) = %g, %v", p, err)
	}
	pLarge, err := TP(1.959963984540054, 1e8)
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, pLarge, 0.05)

	// Welch zero standard error
	var z1, z2 Moments
	for i := 0; i < 10; i++ {
		z1.Add(5)
		z2.Add(5)
	}
	if _, err := Welch(z1, z2, 0.05); err == nil {
		t.Fatal("expected error for zero standard error")
	}
}

func TestBivariateMomentsAndCUPEDVariance(t *testing.T) {
	var bm BivariateMoments
	xs := []float64{1, 2, 3, 4, 5}
	ys := []float64{2, 4, 5, 8, 11}
	for i := range xs {
		bm.Add(ys[i], xs[i])
	}
	closeTo(t, bm.VarianceX(), 2.5)
	closeTo(t, bm.Covariance(), 5.5)
	adjVar, theta, r2 := bm.CUPEDVariance()
	closeTo(t, theta, 5.5/2.5)
	if !(adjVar > 0 && adjVar < bm.VarianceY() && r2 > 0.95) {
		t.Fatalf("unexpected CUPEDVariance: adjVar=%g varY=%g r2=%g", adjVar, bm.VarianceY(), r2)
	}

	// Zero covariate variance fallback
	var constX BivariateMoments
	for _, y := range ys {
		constX.Add(y, 3.0)
	}
	v, th, r2Zero := constX.CUPEDVariance()
	closeTo(t, v, constX.VarianceY())
	if th != 0 || r2Zero != 0 {
		t.Fatalf("expected zero theta/r2, got %g %g", th, r2Zero)
	}
}

func TestCUPEDExactAgreementWithTwoPass(t *testing.T) {
	type pair struct{ y, x float64 }
	g0Data := make([]pair, 0, 200)
	g1Data := make([]pair, 0, 200)
	var b0, b1 BivariateMoments
	for i := 0; i < 200; i++ {
		x0 := float64(i%25) * 1.5
		noise0 := float64((i*7)%11-5) * 0.2
		y0 := 2.0*x0 + 10.0 + noise0
		g0Data = append(g0Data, pair{y0, x0})
		b0.Add(y0, x0)

		x1 := float64((i+3)%25) * 1.5
		noise1 := float64((i*13)%11-5) * 0.2
		y1 := 2.0*x1 + 11.2 + noise1
		g1Data = append(g1Data, pair{y1, x1})
		b1.Add(y1, x1)
	}

	res, err := ApplyCUPED([]BivariateMoments{b0, b1})
	if err != nil {
		t.Fatal(err)
	}

	meanX := func(ps []pair) float64 {
		s := 0.0
		for _, p := range ps {
			s += p.x
		}
		return s / float64(len(ps))
	}
	meanY := func(ps []pair) float64 {
		s := 0.0
		for _, p := range ps {
			s += p.y
		}
		return s / float64(len(ps))
	}
	mx0, my0 := meanX(g0Data), meanY(g0Data)
	mx1, my1 := meanX(g1Data), meanY(g1Data)
	grandX := (mx0*float64(len(g0Data)) + mx1*float64(len(g1Data))) / float64(len(g0Data)+len(g1Data))

	var sxx, sxy float64
	for _, p := range g0Data {
		sxx += (p.x - mx0) * (p.x - mx0)
		sxy += (p.x - mx0) * (p.y - my0)
	}
	for _, p := range g1Data {
		sxx += (p.x - mx1) * (p.x - mx1)
		sxy += (p.x - mx1) * (p.y - my1)
	}
	wantTheta := sxy / sxx
	closeTo(t, res.Theta, wantTheta)

	var ref0, ref1 Moments
	for _, p := range g0Data {
		ref0.Add(p.y - wantTheta*(p.x-grandX))
	}
	for _, p := range g1Data {
		ref1.Add(p.y - wantTheta*(p.x-grandX))
	}
	closeTo(t, res.Adjusted[0].Mean, ref0.Mean)
	closeTo(t, res.Adjusted[1].Mean, ref1.Mean)
	closeTo(t, res.Adjusted[0].Variance(), ref0.Variance())
	closeTo(t, res.Adjusted[1].Variance(), ref1.Variance())

	rawW, err := Welch(b0.Univariate(), b1.Univariate(), .025)
	if err != nil {
		t.Fatal(err)
	}
	cupedW, err := Welch(res.Adjusted[0], res.Adjusted[1], .025)
	if err != nil {
		t.Fatal(err)
	}
	if rawW.Significant {
		t.Fatalf("expected raw Welch to be non-significant, got p=%g", rawW.P)
	}
	if !cupedW.Significant {
		t.Fatalf("expected CUPED Welch to be significant, got p=%g", cupedW.P)
	}
	if res.VarianceReduction < 0.99 {
		t.Fatalf("expected high variance reduction, got %g", res.VarianceReduction)
	}
}

func TestCUPEDEdgeCases(t *testing.T) {
	// Constant covariate
	var b0, b1 BivariateMoments
	for i := 0; i < 50; i++ {
		b0.Add(float64(i%7), 5.0)
		b1.Add(float64(i%7)+2.0, 5.0)
	}
	res, err := ApplyCUPED([]BivariateMoments{b0, b1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Theta != 0 || res.VarianceReduction != 0 {
		t.Fatalf("expected zero theta and variance reduction, got %+v", res)
	}
	closeTo(t, res.Adjusted[0].Variance(), b0.VarianceY())
	closeTo(t, res.Adjusted[1].Variance(), b1.VarianceY())

	// Empty groups
	if _, err := ApplyCUPED(nil); err == nil {
		t.Fatal("expected error for empty CUPED groups")
	}

	// Nonfinite moments
	if _, err := ApplyCUPED([]BivariateMoments{{N: 10, MeanY: math.NaN()}}); err == nil {
		t.Fatal("expected error for nonfinite moments")
	}
}

func TestTOneSidedP(t *testing.T) {
	p0, err := TOneSidedP(0, 50)
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, p0, 0.5)

	p2, err := TP(2.0, 50)
	if err != nil {
		t.Fatal(err)
	}
	pPos, err := TOneSidedP(2.0, 50)
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, pPos, p2/2)

	pNeg, err := TOneSidedP(-2.0, 50)
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, pNeg, 1-p2/2)

	if pInf, err := TOneSidedP(math.Inf(1), 50); err != nil || pInf != 0 {
		t.Fatalf("+Inf: %v %v", pInf, err)
	}
	if pNInf, err := TOneSidedP(math.Inf(-1), 50); err != nil || pNInf != 1 {
		t.Fatalf("-Inf: %v %v", pNInf, err)
	}
	if _, err := TOneSidedP(math.NaN(), 50); err == nil {
		t.Fatal("expected error for NaN t")
	}
	if _, err := TOneSidedP(1.0, 0); err == nil {
		t.Fatal("expected error for non-positive df")
	}
}

func TestWelchNonInferiority(t *testing.T) {
	makeGroup := func(shift float64) Moments {
		var m Moments
		for i := range 200 {
			m.Add(float64(i%5) + shift)
		}
		return m
	}
	// Higher is better: identical means with margin 0.5 -> clearly non-inferior.
	a := makeGroup(0)
	bSame := makeGroup(0)
	res, err := WelchNonInferiority(a, bSame, 0.5, true, 0.025)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Significant || res.P > 0.025 || res.Lower <= -0.5 {
		t.Fatalf("expected non-inferior (higher): %+v", res)
	}

	// Higher is better: b is worse by exact margin (-0.5) -> p should be 0.5, not significant.
	bAtMargin := makeGroup(-0.5)
	res, err = WelchNonInferiority(a, bAtMargin, 0.5, true, 0.025)
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, res.P, 0.5)
	if res.Significant || res.Lower >= -0.5 {
		t.Fatalf("expected not non-inferior at boundary: %+v", res)
	}

	// Lower is better: identical means with margin 0.5 -> clearly non-inferior, Upper < 0.5.
	res, err = WelchNonInferiority(a, bSame, 0.5, false, 0.025)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Significant || res.P > 0.025 || res.Upper >= 0.5 {
		t.Fatalf("expected non-inferior (lower): %+v", res)
	}

	// Lower is better: b is worse by exact margin (+0.5) -> p should be 0.5, not significant.
	bWorseLower := makeGroup(0.5)
	res, err = WelchNonInferiority(a, bWorseLower, 0.5, false, 0.025)
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, res.P, 0.5)
	if res.Significant || res.Upper <= 0.5 {
		t.Fatalf("expected not non-inferior at boundary (lower): %+v", res)
	}

	// Confidence interval width matches two-sided (1 - 2*alpha) Welch interval.
	twoSided, err := Welch(a, bSame, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	ni, err := WelchNonInferiority(a, bSame, 0.5, true, 0.025)
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, ni.Lower, twoSided.Lower)
	closeTo(t, ni.Upper, twoSided.Upper)

	// Invalid arguments.
	for _, tc := range []struct {
		margin, alpha float64
	}{
		{0, 0.025},
		{-0.1, 0.025},
		{math.NaN(), 0.025},
		{0.5, 0},
		{0.5, 0.5},
		{0.5, 0.6},
		{0.5, math.NaN()},
	} {
		if _, err := WelchNonInferiority(a, bSame, tc.margin, true, tc.alpha); err == nil {
			t.Fatalf("expected error for margin=%v alpha=%v", tc.margin, tc.alpha)
		}
	}
}

func TestWeightedBonferroniOneSided(t *testing.T) {
	for _, pairs := range []int{1, 2, 5} {
		interim, final, err := WeightedBonferroniOneSided(pairs)
		if err != nil {
			t.Fatal(err)
		}
		closeTo(t, interim+final, 0.05/float64(pairs))
		z1 := math.Sqrt2 * math.Erfcinv(2*interim)
		z2 := math.Sqrt2 * math.Erfcinv(2*final)
		closeTo(t, z1/z2, math.Sqrt2)
	}
	if _, _, err := WeightedBonferroniOneSided(0); err == nil {
		t.Fatal("expected error for non-positive pairs")
	}
}

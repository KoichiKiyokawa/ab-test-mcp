package stats

import (
	"fmt"
	"math"
)

type Moments struct {
	N    int     `json:"n"`
	Mean float64 `json:"mean"`
	M2   float64 `json:"-"`
	Ones int     `json:"-"`
}

// Add updates the mean and centered sum of squares using Welford's recurrence.
// Welford (1962), Note on a Method for Calculating Corrected Sums of Squares and Products:
// https://doi.org/10.1080/00401706.1962.10490022
func (m *Moments) Add(x float64) {
	m.N++
	d := x - m.Mean
	m.Mean += d / float64(m.N)
	m.M2 += d * (x - m.Mean)
	if x == 1 {
		m.Ones++
	}
}

// Variance returns the sample variance with Bessel's correction, M2/(n-1).
// https://doi.org/10.1080/00401706.1962.10490022
func (m Moments) Variance() float64 {
	return m.M2 / float64(m.N-1)
}

// BivariateMoments tracks exact online moments for (y, x) where y is the
// experiment metric and x is the pre-experiment covariate (CUPED).
type BivariateMoments struct {
	N     int
	MeanY float64
	MeanX float64
	M2Y   float64
	M2X   float64
	CXY   float64
	Ones  int
}

// Add extends Welford's centered-sum recurrence to the cross-product CXY.
// https://doi.org/10.1080/00401706.1962.10490022
func (m *BivariateMoments) Add(y, x float64) {
	m.N++
	n := float64(m.N)
	dy := y - m.MeanY
	dx := x - m.MeanX
	m.MeanY += dy / n
	m.MeanX += dx / n
	dy2 := y - m.MeanY
	dx2 := x - m.MeanX
	m.M2Y += dy * dy2
	m.M2X += dx * dx2
	m.CXY += dx * dy2
	if y == 1 {
		m.Ones++
	}
}

func (m BivariateMoments) Univariate() Moments {
	return Moments{
		N:    m.N,
		Mean: m.MeanY,
		M2:   m.M2Y,
		Ones: m.Ones,
	}
}

// VarianceY, VarianceX and Covariance divide the centered sums by n-1.
// https://doi.org/10.1080/00401706.1962.10490022
func (m BivariateMoments) VarianceY() float64 {
	return m.M2Y / float64(m.N-1)
}

func (m BivariateMoments) VarianceX() float64 {
	return m.M2X / float64(m.N-1)
}

func (m BivariateMoments) Covariance() float64 {
	return m.CXY / float64(m.N-1)
}

// CUPEDVariance computes the single-sample CUPED-adjusted variance, theta, and R^2
// for planning MDE from historical (y, x) pairs.
// Deng et al. (2013), CUPED: theta = Cov(Y,X)/Var(X),
// Var(Y-theta*X) = Var(Y)*(1-rho^2). https://doi.org/10.1145/2433396.2433413
func (m BivariateMoments) CUPEDVariance() (variance, theta, r2 float64) {
	if m.M2X <= 0 || m.M2Y <= 0 {
		return m.VarianceY(), 0, 0
	}
	theta = m.CXY / m.M2X
	m2Adj := m.M2Y - theta*m.CXY
	if m2Adj < 0 {
		m2Adj = 0
	}
	r2 = Clamp(1 - m2Adj/m.M2Y)
	return m2Adj / float64(m.N-1), theta, r2
}

type CUPEDResult struct {
	Adjusted          []Moments
	Theta             float64
	PooledCorrelation float64
	VarianceReduction float64
}

// ApplyCUPED computes pooled within-group theta so treatment effects do not
// bias the covariate slope, then returns CUPED-adjusted group moments.
// CUPED adjustment: Deng et al. (2013), https://doi.org/10.1145/2433396.2433413
// The pooled within-group slope is the common-slope regression with group intercepts:
// https://online.stat.psu.edu/stat502/Lesson09
// The subsequent Welch test on adjusted moments treats the estimated slope as fixed;
// this is a plug-in approximation, not the full finite-sample ANCOVA inference.
func ApplyCUPED(groups []BivariateMoments) (CUPEDResult, error) {
	var totalN int
	var sumX, sxx, syy, sxy float64
	for _, g := range groups {
		if !Finite(g.MeanY) || !Finite(g.MeanX) || !Finite(g.M2Y) || !Finite(g.M2X) || !Finite(g.CXY) {
			return CUPEDResult{}, fmt.Errorf("nonfinite bivariate moments")
		}
		totalN += g.N
		sumX += float64(g.N) * g.MeanX
		sxx += g.M2X
		syy += g.M2Y
		sxy += g.CXY
	}
	if totalN == 0 {
		return CUPEDResult{}, fmt.Errorf("empty CUPED groups")
	}
	grandMeanX := sumX / float64(totalN)

	var theta, corr, r2 float64
	if sxx > 0 {
		theta = sxy / sxx
		if syy > 0 {
			corr = sxy / math.Sqrt(sxx*syy)
			if corr > 1 {
				corr = 1
			} else if corr < -1 {
				corr = -1
			}
			r2 = Clamp(corr * corr)
		}
	}
	if !Finite(theta) || !Finite(corr) || !Finite(r2) {
		return CUPEDResult{}, fmt.Errorf("nonfinite CUPED theta")
	}

	adjusted := make([]Moments, len(groups))
	for i, g := range groups {
		meanAdj := g.MeanY - theta*(g.MeanX-grandMeanX)
		m2Adj := g.M2Y - 2*theta*g.CXY + theta*theta*g.M2X
		if m2Adj < 0 && m2Adj > -1e-9*math.Max(1, g.M2Y) {
			m2Adj = 0
		}
		if !Finite(meanAdj) || !Finite(m2Adj) || m2Adj < 0 {
			return CUPEDResult{}, fmt.Errorf("invalid CUPED adjusted moments")
		}
		adjusted[i] = Moments{
			N:    g.N,
			Mean: meanAdj,
			M2:   m2Adj,
			Ones: g.Ones,
		}
	}

	return CUPEDResult{
		Adjusted:          adjusted,
		Theta:             theta,
		PooledCorrelation: corr,
		VarianceReduction: r2,
	}, nil
}

func Finite(x float64) bool   { return !math.IsNaN(x) && !math.IsInf(x, 0) }
func Clamp(x float64) float64 { return math.Max(0, math.Min(1, x)) }

// GammaQ computes the regularized upper incomplete gamma Q(a, x) via series or continued fraction.
// NIST DLMF: series (8.7), continued fraction (8.9), numerical methods (8.25).
// https://dlmf.nist.gov/8.7
// https://dlmf.nist.gov/8.9
// https://dlmf.nist.gov/8.25
// Modified Lentz-style evaluation: https://dlmf.nist.gov/3.10
// The branch cutoff, tolerance and iteration cap are implementation choices.
func GammaQ(a, x float64) (float64, error) {
	if a <= 0 || x < 0 || !Finite(a) || !Finite(x) {
		return 0, fmt.Errorf("invalid gamma arguments")
	}
	if x == 0 {
		return 1, nil
	}
	lg, _ := math.Lgamma(a)
	scale := math.Exp(a*math.Log(x) - x - lg)
	const eps = 2e-14
	const tiny = 1e-300
	if x < a+1 {
		ap := a
		term := 1 / a
		sum := term
		for i := 0; i < 100000; i++ {
			ap++
			term *= x / ap
			sum += term
			if math.Abs(term) < math.Abs(sum)*eps {
				return Clamp(1 - sum*scale), nil
			}
		}
	} else {
		b := x + 1 - a
		c := 1 / tiny
		d := 1 / b
		h := d
		for i := 1; i <= 100000; i++ {
			an := -float64(i) * (float64(i) - a)
			b += 2
			d = an*d + b
			if math.Abs(d) < tiny {
				d = tiny
			}
			c = b + an/c
			if math.Abs(c) < tiny {
				c = tiny
			}
			d = 1 / d
			del := d * c
			h *= del
			if math.Abs(del-1) < eps {
				return Clamp(h * scale), nil
			}
		}
	}
	return 0, fmt.Errorf("gamma convergence failed")
}

// betaCF evaluates the incomplete beta continued fraction (DLMF 8.17(v)).
// https://dlmf.nist.gov/8.17#v
// Modified Lentz-style evaluation: https://dlmf.nist.gov/3.10
func betaCF(a, b, x float64) (float64, error) {
	const tiny = 1e-300
	const eps = 2e-14
	qab := a + b
	qap := a + 1
	qam := a - 1
	c := 1.0
	d := 1 - qab*x/qap
	if math.Abs(d) < tiny {
		d = tiny
	}
	d = 1 / d
	h := d
	for m := 1; m <= 100000; m++ {
		f := float64(m)
		m2 := 2 * f
		aa := f * (b - f) * x / ((qam + m2) * (a + m2))
		d = 1 + aa*d
		if math.Abs(d) < tiny {
			d = tiny
		}
		c = 1 + aa/c
		if math.Abs(c) < tiny {
			c = tiny
		}
		d = 1 / d
		h *= d * c
		aa = -(a + f) * (qab + f) * x / ((a + m2) * (qap + m2))
		d = 1 + aa*d
		if math.Abs(d) < tiny {
			d = tiny
		}
		c = 1 + aa/c
		if math.Abs(c) < tiny {
			c = tiny
		}
		d = 1 / d
		del := d * c
		h *= del
		if math.Abs(del-1) < eps {
			return h, nil
		}
	}
	return 0, fmt.Errorf("beta convergence failed")
}

// betaI evaluates the regularized incomplete beta using symmetry and a continued fraction.
// DLMF 8.17.2, 8.17.4 and 8.17.22: https://dlmf.nist.gov/8.17
func betaI(a, b, x float64) (float64, error) {
	if a <= 0 || b <= 0 || x < 0 || x > 1 || !Finite(a) || !Finite(b) || !Finite(x) {
		return 0, fmt.Errorf("invalid beta arguments")
	}
	if x == 0 || x == 1 {
		return x, nil
	}
	l1, _ := math.Lgamma(a + b)
	l2, _ := math.Lgamma(a)
	l3, _ := math.Lgamma(b)
	s := math.Exp(l1 - l2 - l3 + a*math.Log(x) + b*math.Log1p(-x))
	if x < (a+1)/(a+b+2) {
		v, e := betaCF(a, b, x)
		return Clamp(s * v / a), e
	}
	v, e := betaCF(b, a, 1-x)
	return Clamp(1 - s*v/b), e
}

// TP computes the two-sided Student's t p-value for statistic t with df degrees of freedom.
// Student t CDF expressed using I_x(df/2, 1/2), x = df/(df+t^2):
// https://stat.ethz.ch/R-manual/R-patched/library/stats/html/TDist.html
// Normal-tail identity: https://dlmf.nist.gov/7.1
// The df > 1e7 switch is a local approximation threshold, not a cited theorem.
func TP(t, df float64) (float64, error) {
	if math.IsInf(t, 0) {
		return 0, nil
	}
	if df > 1e7 {
		return math.Erfc(math.Abs(t) / math.Sqrt2), nil
	}
	return betaI(df/2, .5, df/(df+t*t))
}

// TOneSidedP computes the upper-tail one-sided Student's t p-value P(T_df >= t).
func TOneSidedP(t, df float64) (float64, error) {
	if math.IsNaN(t) || !Finite(df) || df <= 0 {
		return 0, fmt.Errorf("invalid Student t arguments")
	}
	if math.IsInf(t, 1) {
		return 0, nil
	}
	if math.IsInf(t, -1) {
		return 1, nil
	}
	p2, err := TP(t, df)
	if err != nil {
		return 0, err
	}
	if t >= 0 {
		return Clamp(p2 / 2), nil
	}
	return Clamp(1 - p2/2), nil
}

// TCrit computes the two-sided Student's t critical value at significance level alpha.
// Invert the two-sided tail probability by bracketing and bisection.
// The target quantile is t_(1-alpha/2, df):
// https://www.itl.nist.gov/div898/software/dataplot/refman1/auxillar/diffmean.htm
func TCrit(alpha, df float64) (float64, error) {
	lo, hi := 0.0, 1.0
	for {
		p, e := TP(hi, df)
		if e != nil {
			return 0, e
		}
		if p <= alpha {
			break
		}
		hi *= 2
		if hi > 1e12 {
			return 0, fmt.Errorf("critical value overflow")
		}
	}
	for i := 0; i < 60; i++ {
		mid := (lo + hi) / 2
		p, e := TP(mid, df)
		if e != nil {
			return 0, e
		}
		if p > alpha {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2, nil
}

type WelchResult struct {
	Difference  float64
	P           float64
	Lower       float64
	Upper       float64
	Significant bool
}

// WelchStatistic includes the two-sided p value without inverting the t
// distribution for a confidence interval on every candidate assignment.
type WelchStatistic struct {
	Difference, SE, DF, T, P float64
}

// WelchTest tests independent group means using the unequal-variance standard error
// and Welch-Satterthwaite degrees of freedom. For binary or other nonnormal
// metrics this relies on a large-sample approximation.
// Test: https://itl.nist.gov/div898/handbook/eda/section3/eda353.htm
func WelchTest(a, b Moments) (WelchStatistic, error) {
	x, y := a.Variance()/float64(a.N), b.Variance()/float64(b.N)
	v := x + y
	d := b.Mean - a.Mean
	if v <= 0 || !Finite(v) || !Finite(d) {
		return WelchStatistic{}, fmt.Errorf("zero or nonfinite standard error")
	}
	df := v * v / (x*x/float64(a.N-1) + y*y/float64(b.N-1))
	if !Finite(df) || df <= 0 {
		return WelchStatistic{}, fmt.Errorf("invalid Welch df")
	}
	se := math.Sqrt(v)
	t := d / se
	p, e := TP(t, df)
	if e != nil {
		return WelchStatistic{}, e
	}
	return WelchStatistic{Difference: d, SE: se, DF: df, T: t, P: p}, nil
}

// Welch adds the confidence interval and threshold decision.
// https://itl.nist.gov/div898/software/dataplot/refman1/auxillar/diffmean.htm
func Welch(a, b Moments, alpha float64) (WelchResult, error) {
	w, e := WelchTest(a, b)
	if e != nil {
		return WelchResult{}, e
	}
	c, e := TCrit(alpha, w.DF)
	if e != nil {
		return WelchResult{}, e
	}
	r := WelchResult{
		Difference:  w.Difference,
		P:           w.P,
		Lower:       w.Difference - c*w.SE,
		Upper:       w.Difference + c*w.SE,
		Significant: w.P <= alpha,
	}
	if !Finite(r.Lower) || !Finite(r.Upper) || !Finite(w.P) {
		return WelchResult{}, fmt.Errorf("nonfinite result")
	}
	return r, nil
}

// WelchNonInferiority performs a one-sided Welch non-inferiority test of group b
// against control group a with positive non-inferiority margin and one-sided
// significance level alpha (< 0.5).
//
// When higherIsBetter is true, H0: (mean_b - mean_a) <= -margin vs H1: > -margin.
// When higherIsBetter is false, H0: (mean_b - mean_a) >= margin vs H1: < margin.
// The returned Lower and Upper form the corresponding two-sided (1 - 2*alpha)
// confidence interval so that rejecting H0 at one-sided alpha aligns with the
// confidence bound excluding the margin.
// FDA (2016) Non-Inferiority Clinical Trials to Establish Effectiveness:
// https://www.fda.gov/regulatory-information/search-fda-guidance-documents/non-inferiority-clinical-trials
func WelchNonInferiority(a, b Moments, margin float64, higherIsBetter bool, alpha float64) (WelchResult, error) {
	if !Finite(margin) || margin <= 0 {
		return WelchResult{}, fmt.Errorf("non-inferiority margin must be positive")
	}
	if !Finite(alpha) || alpha <= 0 || alpha >= 0.5 {
		return WelchResult{}, fmt.Errorf("one-sided alpha must be in (0, 0.5)")
	}
	w, err := WelchTest(a, b)
	if err != nil {
		return WelchResult{}, err
	}
	aligned := w.Difference
	if !higherIsBetter {
		aligned = -aligned
	}
	tNI := (aligned + margin) / w.SE
	p, err := TOneSidedP(tNI, w.DF)
	if err != nil {
		return WelchResult{}, err
	}
	c, err := TCrit(2*alpha, w.DF)
	if err != nil {
		return WelchResult{}, err
	}
	r := WelchResult{
		Difference:  w.Difference,
		P:           p,
		Lower:       w.Difference - c*w.SE,
		Upper:       w.Difference + c*w.SE,
		Significant: p <= alpha,
	}
	if !Finite(r.Lower) || !Finite(r.Upper) || !Finite(r.P) {
		return WelchResult{}, fmt.Errorf("nonfinite result")
	}
	return r, nil
}

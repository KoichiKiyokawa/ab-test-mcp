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

func (m *Moments) Add(x float64) {
	m.N++
	d := x - m.Mean
	m.Mean += d / float64(m.N)
	m.M2 += d * (x - m.Mean)
	if x == 1 {
		m.Ones++
	}
}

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
func TP(t, df float64) (float64, error) {
	if math.IsInf(t, 0) {
		return 0, nil
	}
	if df > 1e7 {
		return math.Erfc(math.Abs(t) / math.Sqrt2), nil
	}
	return betaI(df/2, .5, df/(df+t*t))
}

// TCrit computes the two-sided Student's t critical value at significance level alpha.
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

func Welch(a, b Moments, alpha float64) (WelchResult, error) {
	x, y := a.Variance()/float64(a.N), b.Variance()/float64(b.N)
	v := x + y
	d := b.Mean - a.Mean
	if v <= 0 || !Finite(v) || !Finite(d) {
		return WelchResult{}, fmt.Errorf("zero or nonfinite standard error")
	}
	df := v * v / (x*x/float64(a.N-1) + y*y/float64(b.N-1))
	if !Finite(df) || df <= 0 {
		return WelchResult{}, fmt.Errorf("invalid Welch df")
	}
	se := math.Sqrt(v)
	p, e := TP(d/se, df)
	if e != nil {
		return WelchResult{}, e
	}
	c, e := TCrit(alpha, df)
	if e != nil {
		return WelchResult{}, e
	}
	r := WelchResult{
		Difference:  d,
		P:           p,
		Lower:       d - c*se,
		Upper:       d + c*se,
		Significant: p <= alpha,
	}
	if !Finite(r.Lower) || !Finite(r.Upper) || !Finite(p) {
		return WelchResult{}, fmt.Errorf("nonfinite result")
	}
	return r, nil
}

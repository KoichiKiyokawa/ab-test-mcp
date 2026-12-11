package main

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
func (m Moments) Variance() float64 { return m.M2 / float64(m.N-1) }
func finite(x float64) bool         { return !math.IsNaN(x) && !math.IsInf(x, 0) }
func clamp(x float64) float64       { return math.Max(0, math.Min(1, x)) }

// Regularized upper incomplete gamma Q(a,x), series or continued fraction.
func gammaQ(a, x float64) (float64, error) {
	if a <= 0 || x < 0 || !finite(a) || !finite(x) {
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
				return clamp(1 - sum*scale), nil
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
				return clamp(h * scale), nil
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
	if a <= 0 || b <= 0 || x < 0 || x > 1 || !finite(a) || !finite(b) || !finite(x) {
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
		return clamp(s * v / a), e
	}
	v, e := betaCF(b, a, 1-x)
	return clamp(1 - s*v/b), e
}
func tP(t, df float64) (float64, error) {
	if math.IsInf(t, 0) {
		return 0, nil
	}
	if df > 1e7 {
		return math.Erfc(math.Abs(t) / math.Sqrt2), nil
	}
	return betaI(df/2, .5, df/(df+t*t))
}
func tCrit(alpha, df float64) (float64, error) {
	lo, hi := 0.0, 1.0
	for {
		p, e := tP(hi, df)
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
		p, e := tP(mid, df)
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

type Comparison struct {
	A           int     `json:"a"`
	B           int     `json:"b"`
	Difference  float64 `json:"difference_b_minus_a"`
	P           float64 `json:"p_value"`
	Lower       float64 `json:"ci_lower"`
	Upper       float64 `json:"ci_upper"`
	Significant bool    `json:"significant"`
}

func welch(a, b Moments, alpha float64) (Comparison, error) {
	x, y := a.Variance()/float64(a.N), b.Variance()/float64(b.N)
	v := x + y
	d := b.Mean - a.Mean
	if v <= 0 || !finite(v) || !finite(d) {
		return Comparison{}, fmt.Errorf("zero or nonfinite standard error")
	}
	df := v * v / (x*x/float64(a.N-1) + y*y/float64(b.N-1))
	if !finite(df) || df <= 0 {
		return Comparison{}, fmt.Errorf("invalid Welch df")
	}
	se := math.Sqrt(v)
	p, e := tP(d/se, df)
	if e != nil {
		return Comparison{}, e
	}
	c, e := tCrit(alpha, df)
	if e != nil {
		return Comparison{}, e
	}
	r := Comparison{Difference: d, P: p, Lower: d - c*se, Upper: d + c*se, Significant: p <= alpha}
	if !finite(r.Lower) || !finite(r.Upper) || !finite(p) {
		return Comparison{}, fmt.Errorf("nonfinite result")
	}
	return r, nil
}

package abflow

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"abflow/internal/stats"
)

// Percentage coordinates leave text and point sizes independent of the page width.
type dailyTick struct {
	Y     float64
	Label string
	Zero  bool
}
type dailyMark struct {
	Day                                int
	X, Y                               float64
	Date, A, B, Delta                  string
	HasValue, Label, Wide, Peak, Above bool
}
type dailyLine struct{ X1, Y1, X2, Y2 float64 }
type dailyPlot struct {
	Unit, Window, Commentary string
	Adjusted                 bool
	Ticks                    []dailyTick
	Days                     []dailyMark
	Lines                    []dailyLine
}

func dailyScale(lo, hi float64) (float64, float64, float64) {
	if lo == hi {
		return -1, 1, 1
	}
	width := (hi - lo) / 4
	base := math.Pow(10, math.Floor(math.Log10(width)))
	step := base * 10
	for _, factor := range []float64{1, 2, 2.5, 5} {
		if base*factor >= width {
			step = base * factor
			break
		}
	}
	return math.Floor(lo/step) * step, math.Ceil(hi/step) * step, step
}

func dayMean(d DailyPoint, group int, binary bool) string {
	n := d.Counts[group]
	if n == 0 {
		return "対象者なし"
	}
	if binary {
		return fmt.Sprintf("%.2f%%（%d人）", 100*d.Means[group], n)
	}
	return fmt.Sprintf("%.6g（%d人）", d.Means[group], n)
}

// dailyAxisLabels selects always-visible (narrow) and wide-only X-axis date ticks.
// Narrow ticks are a subset of wide ticks, and neither set places adjacent labels
// once the axis is crowded (days > 4 for narrow, days > 7 for wide).
func dailyAxisLabels(days int) (label, wide []bool) {
	label = make([]bool, days)
	wide = make([]bool, days)
	if days <= 4 {
		for i := range days {
			label[i] = true
		}
		return label, wide
	}
	var narrow []int
	if days <= 6 {
		narrow = []int{0, (days - 1) / 2, days - 1}
	} else {
		narrow = []int{
			0,
			int(math.Round(float64(days-1) / 3)),
			int(math.Round(2 * float64(days-1) / 3)),
			days - 1,
		}
	}
	for _, i := range narrow {
		label[i] = true
	}
	if days <= 7 {
		for i := range days {
			wide[i] = !label[i]
		}
		return label, wide
	}
	for j := range len(narrow) - 1 {
		if narrow[j+1]-narrow[j] >= 4 {
			mid := int(math.Round(float64(2*j+1) * float64(days-1) / 6))
			wide[mid] = true
		}
	}
	return label, wide
}

func buildDailyPlot(p Plan, r Report) (*dailyPlot, error) {
	if len(r.Daily) == 0 {
		return nil, nil
	}
	// Render only the saved aggregate observations, without trusting free-form commentary.
	analysis := analyzeDays(p, r)
	days := len(r.Daily)
	if analysis == nil || days != p.snapshotDays(r.Stage) || days < 2 || days > 21 {
		return nil, fmt.Errorf("日別の集計と計画した判定時点が一致しません")
	}
	b := p.MetricType == MetricBinary
	scale := 1.0
	plot := &dailyPlot{Commentary: analysis.Commentary, Adjusted: r.CUPED != nil, Unit: "B − A"}
	if b {
		scale = 100
		plot.Unit += "（ポイント）"
	}
	if plot.Adjusted {
		plot.Unit = "調整前の" + plot.Unit
	}
	plot.Window = fmt.Sprintf("開始時刻（%s）から24時間ごとに集計しています。", p.Start.Local().Format("15:04"))
	lo, hi := 0.0, 0.0
	for _, d := range analysis.Differences {
		if d != nil {
			lo = math.Min(lo, *d*scale)
			hi = math.Max(hi, *d*scale)
		}
	}
	lo, hi, step := dailyScale(lo, hi)
	if !stats.Finite(hi-lo) || !stats.Finite(step) || step <= 0 || hi <= lo {
		return nil, fmt.Errorf("日別の差を表示できる数値の範囲を超えています")
	}
	y := func(value float64) float64 { return 14 + 62*(hi-value)/(hi-lo) }
	for k := 0; k <= int(math.Round((hi-lo)/step)); k++ {
		value := lo + float64(k)*step
		zero := math.Abs(value) < step*1e-8
		if zero {
			value = 0
		}
		plot.Ticks = append(plot.Ticks, dailyTick{Y: y(value), Label: strconv.FormatFloat(value, 'g', 4, 64), Zero: zero})
	}
	labels, wide := dailyAxisLabels(days)
	for i, d := range r.Daily {
		date := p.Start.Add(time.Duration(i) * 24 * time.Hour).Local()
		m := dailyMark{
			Day: i + 1, Date: date.Format("1/2"), X: 6 + 88*float64(i)/float64(days-1),
			A: dayMean(d, 0, b), B: dayMean(d, 1, b), Delta: "—",
			Label: labels[i],
			Wide:  wide[i],
		}
		if d.Counts[0] < 0 || d.Counts[1] < 0 {
			return nil, fmt.Errorf("日別の対象者数が不正です")
		}
		if v := analysis.Differences[i]; v != nil {
			m.HasValue = true
			m.Delta = dailyValue(*v, b)
			m.Y = y(*v * scale)
			m.Above = m.Y > 48
			m.Peak = len(analysis.PeakDays) == 1 && analysis.PeakDays[0] == i+1
			if i > 0 && plot.Days[i-1].HasValue {
				prev := plot.Days[i-1]
				plot.Lines = append(plot.Lines, dailyLine{X1: prev.X, Y1: prev.Y, X2: m.X, Y2: m.Y})
			}
		}
		plot.Days = append(plot.Days, m)
	}
	return plot, nil
}

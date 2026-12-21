package abflow

import (
	"fmt"
	"math"
	"strings"
	"time"

	"abflow/internal/stats"
)

// DailyAnalysis describes the first planned contrast. These are raw descriptive
// differences. They never affect the test, the stopping rule or the decision.
type DailyAnalysis struct {
	Differences  []*float64 `json:"differences_b_minus_a"`
	PeakDays     []int      `json:"largest_absolute_difference_days,omitempty"`
	Higher       int        `json:"days_b_higher"`
	Lower        int        `json:"days_b_lower"`
	Equal        int        `json:"days_equal"`
	InfluenceDay int        `json:"most_influential_day,omitempty"`
	Without      *float64   `json:"difference_without_day,omitempty"`
	Commentary   string     `json:"commentary"`
}

func analyzeDays(p Plan, r Report) *DailyAnalysis {
	if len(r.Daily) == 0 || len(r.Means) < 2 || r.Stage == AnalysisAA || r.Outcome == OutcomeStopped {
		return nil
	}
	a := &DailyAnalysis{Differences: make([]*float64, len(r.Daily))}
	total := r.Means[1] - r.Means[0]
	var peak, influence float64
	for i, d := range r.Daily {
		if d.Day != i+1 || len(d.Counts) != p.Groups || len(d.Means) != p.Groups || len(d.Counts) < 2 {
			return nil
		}
		if d.Counts[0] == 0 || d.Counts[1] == 0 {
			continue
		}
		delta := d.Means[1] - d.Means[0]
		if sameMagnitude(d.Means[1], d.Means[0]) {
			delta = 0
		}
		if !stats.Finite(delta) {
			return nil
		}
		a.Differences[i] = &delta
		switch {
		case delta > 0:
			a.Higher++
		case delta < 0:
			a.Lower++
		default:
			a.Equal++
		}
		size := math.Abs(delta)
		if size > peak && !sameMagnitude(size, peak) {
			peak = size
			a.PeakDays = []int{d.Day}
		} else if peak > 0 && sameMagnitude(size, peak) {
			a.PeakDays = append(a.PeakDays, d.Day)
		}
		if len(d.Without) == p.Groups {
			without := d.Without[1] - d.Without[0]
			change := math.Abs(total - without)
			if stats.Finite(change) && change > influence && !sameMagnitude(change, influence) && !sameMagnitude(total, without) {
				influence = change
				a.InfluenceDay = d.Day
				a.Without = &without
			}
		}
	}
	a.Commentary = a.describe(p, total, r.CUPED != nil, len(r.Daily[0].Without) == p.Groups)
	return a
}

func sameMagnitude(x, y float64) bool {
	return math.Abs(x-y) <= 1e-12*math.Max(math.Abs(x), math.Abs(y))
}

func dailyValue(x float64, binary bool) string {
	if x == 0 {
		return "0"
	}
	if binary {
		x *= 100
	}
	if math.Abs(x) < .01 || math.Abs(x) >= 1e6 {
		return fmt.Sprintf("%+.3g", x)
	}
	return fmt.Sprintf("%+.2f", x)
}

func (a DailyAnalysis) describe(p Plan, total float64, adjusted, supported bool) string {
	var b strings.Builder
	n := a.Higher + a.Lower + a.Equal
	unit := ""
	if p.MetricType == MetricBinary {
		unit = "ポイント"
	}
	show := func(x float64) string { return dailyValue(x, p.MetricType == MetricBinary) + unit }
	switch {
	case n == 0:
		return "両群に対象者がいる日がなく、日別の差を比較できません。"
	case n == 1:
		return "両群に対象者がいるのは1日だけです。複数日にわたる傾向は判断できません。"
	case n == a.Equal:
		b.WriteString("比較できたすべての日で、AとBは同じ値でした。")
	case n == a.Lower:
		fmt.Fprintf(&b, "%d日ともBのほうが低い値でした。", n)
	case n == a.Higher:
		fmt.Fprintf(&b, "%d日ともBのほうが高い値でした。", n)
	default:
		fmt.Fprintf(&b, "Bのほうが高い日は%d日、低い日は%d日", a.Higher, a.Lower)
		if a.Equal > 0 {
			fmt.Fprintf(&b, "、同じ値の日は%d日", a.Equal)
		}
		b.WriteString("でした。")
	}
	if n < len(a.Differences) {
		fmt.Fprintf(&b, "片方または両方の群に対象者がいない%d日間は比較していません。", len(a.Differences)-n)
	}
	dayName := func(d int) string {
		name := fmt.Sprintf("%d日目", d)
		if d == 1 {
			name = "初日"
		}
		if p.Start.IsZero() {
			return name
		}
		date := p.Start.Add(time.Duration(d-1) * 24 * time.Hour).Local().Format("1/2")
		return fmt.Sprintf("%s（%s）", name, date)
	}
	switch {
	case len(a.PeakDays) == 1:
		day := a.PeakDays[0]
		fmt.Fprintf(&b, "差が最も大きかったのは%sです（%s）。", dayName(day), show(*a.Differences[day-1]))
	case len(a.PeakDays) > 1:
		fmt.Fprintf(&b, "差の絶対値が最大の日は%d日ありました。", len(a.PeakDays))
	}
	if a.Without != nil {
		label := "期間全体の差"
		if adjusted {
			label = "調整前の差"
		}
		fmt.Fprintf(&b, "対象者を変えずに%sの記録を除くと、", dayName(a.InfluenceDay))
		switch {
		case *a.Without == 0:
			fmt.Fprintf(&b, "%sはなくなります。", label)
		case adjusted:
			fmt.Fprintf(&b, "%sは%sから%sに変わります。", label, show(total), show(*a.Without))
		case total != 0 && math.Signbit(*a.Without) != math.Signbit(total):
			fmt.Fprintf(&b, "%sは%sとなり、差の向きが逆になります。", label, show(*a.Without))
		case math.Abs(*a.Without) < math.Abs(total):
			fmt.Fprintf(&b, "%sは%sに縮まります。", label, show(*a.Without))
		default:
			fmt.Fprintf(&b, "%sは%sになります。", label, show(*a.Without))
		}
	} else if !supported {
		b.WriteString("この指標では、特定の日を除いた期間全体の値を日別データから計算できません。")
	} else if len(a.PeakDays) > 0 {
		b.WriteString("どの日を1日除いても、期間全体の差は変わりません。")
	}
	return b.String()
}

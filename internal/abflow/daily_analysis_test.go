package abflow

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDailyEffectAndChart(t *testing.T) {
	p := sampleDraft(time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)).Plan()
	p.Groups, p.MetricType, p.Direction = 2, MetricBinary, DirectionLower
	p.Sequential = newSequentialDesign(1)
	p.Metric = "入力エラー率"
	r := Report{Stage: AnalysisLook1, Outcome: OutcomeComplete, Alpha: p.Sequential.InterimAlpha, Counts: []int{293, 307}, Means: []float64{53.0 / 293, 20.0 / 307}, BestGroup: new(GroupID(1)), Comparisons: []Comparison{{A: 0, B: 1, Difference: 20.0/307 - 53.0/293, Significant: true}}}
	for i, b := range []int{17, 0, 2, 1} {
		a := 3
		if i == 0 {
			a = 44
		}
		r.Daily = append(r.Daily, DailyPoint{Day: i + 1, Counts: r.Counts, Means: []float64{float64(a) / 293, float64(b) / 307}, Without: []float64{float64(53-a) / 293, float64(20-b) / 307}})
	}
	a := analyzeDays(p, r)
	if a.Lower != 4 || a.InfluenceDay != 1 || a.PeakDays[0] != 1 || math.Abs(*a.Without-(3.0/307-9.0/293)) > 1e-12 {
		t.Fatalf("unexpected commentary: %+v", a)
	}
	page, err := buildReport(State{Plan: p, Status: StatusComplete, Reports: []Report{r}}, true)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err = reportTemplate.Execute(&out, page); err != nil {
		t.Fatal(err)
	}
	body := out.String()
	if strings.Count(body, "<circle ") != 4 || strings.Count(body, `class="segment"`) != 3 || strings.Contains(body, "ZgotmplZ") {
		t.Fatal("expected exactly four observations and three connecting lines")
	}
	day1 := p.Start.Local().Format("1/2")
	for _, want := range []string{`class="zero"`, "-9.48", "-2.09", "考察", "初日（" + day1 + "）", "日別の差", "B − A（ポイント）"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	beforeDetails, _, ok := strings.Cut(body, "<summary>実験計画と検定の詳細</summary>")
	if !ok {
		t.Fatal("details summary missing")
	}
	_, dailyVisible, ok := strings.Cut(beforeDetails, "<h2>日別の差</h2>")
	if !ok {
		t.Fatal("daily section missing")
	}
	dailyVisible, _, ok = strings.Cut(dailyVisible, `<details class="daily-data">`)
	if !ok {
		t.Fatal("daily data details missing")
	}
	for _, want := range []string{"日別の差や特定の日を除いた値", "傾向の確認用", "追加の検定や勝敗判定には使いません"} {
		if !strings.Contains(dailyVisible, want) {
			t.Errorf("daily visible section missing %q: %s", want, dailyVisible)
		}
	}
	beforeFooter, footer, ok := strings.Cut(body, "<footer>")
	if !ok || strings.Contains(beforeFooter, "合成データ") || !strings.Contains(footer, "合成データ") {
		t.Fatal("合成データの注記は末尾のみに表示してください")
	}
	r.Daily[1].Counts = []int{0, 307}
	plot, err := buildDailyPlot(p, r)
	if err != nil || len(plot.Lines) != 1 || plot.Days[1].HasValue {
		t.Fatalf("connected across missing observation: %+v, %v", plot, err)
	}
	r.Daily = r.Daily[:3]
	if _, err = buildDailyPlot(p, r); err == nil {
		t.Error("accepted incomplete history")
	}
}

func TestDailyInfluenceIsSeparateFromLargestDailyRate(t *testing.T) {
	p := Plan{Groups: 2, MetricType: MetricBinary}
	r := Report{Stage: AnalysisLook2, Means: []float64{.2, .3}, Daily: []DailyPoint{
		{Day: 1, Counts: []int{1, 1}, Means: []float64{1, 0}, Without: []float64{.19, .3}},
		{Day: 2, Counts: []int{100, 100}, Means: []float64{.10, .29}, Without: []float64{.10, .01}},
	}}
	a := analyzeDays(p, r)
	if a.PeakDays[0] != 1 || a.InfluenceDay != 2 || !strings.Contains(a.Commentary, "逆") {
		t.Fatal(a)
	}
	if !strings.Contains(a.Commentary, "初日です（") || !strings.Contains(a.Commentary, "2日目の記録を除くと、") ||
		strings.Contains(a.Commentary, "初日（") || strings.Contains(a.Commentary, "2日目（") {
		t.Fatalf("unexpected date suffix for zero Start: %q", a.Commentary)
	}
	r.Daily[1].Means = []float64{0, 1}
	for i := range r.Daily {
		r.Daily[i].Without = nil
	}
	a = analyzeDays(p, r)
	if len(a.PeakDays) != 2 || a.Without != nil || !strings.Contains(a.Commentary, "計算できません") {
		t.Fatal(a)
	}
	r.Stage = AnalysisAA
	if analyzeDays(p, r) != nil {
		t.Error("historical data shown as treatment effect")
	}
}

func TestDailyPlotXAxisLabels(t *testing.T) {
	checkSpacing := func(t *testing.T, name string, marks []dailyMark, indices []int, allowAdjacent bool, minXGap float64) {
		t.Helper()
		if len(indices) < 2 {
			t.Fatalf("%s: expected at least 2 labels, got %v", name, indices)
		}
		if indices[0] != 0 || indices[len(indices)-1] != len(marks)-1 {
			t.Fatalf("%s: endpoints must be labeled, got %v", name, indices)
		}
		minGap, maxGap := len(marks), 0
		for k := 1; k < len(indices); k++ {
			gap := indices[k] - indices[k-1]
			if !allowAdjacent && gap < 2 {
				t.Errorf("%s: adjacent labels at indices %d and %d (%v)", name, indices[k-1], indices[k], indices)
			}
			if gap < minGap {
				minGap = gap
			}
			if gap > maxGap {
				maxGap = gap
			}
			dx := marks[indices[k]].X - marks[indices[k-1]].X
			if dx < minXGap {
				t.Errorf("%s: X gap %.2f%% between %d and %d is below %.2f%% (%v)", name, dx, indices[k-1], indices[k], minXGap, indices)
			}
		}
		if float64(maxGap)/float64(minGap) > 1.5 {
			t.Errorf("%s: uneven label gaps (min=%d, max=%d) in %v", name, minGap, maxGap, indices)
		}
	}

	start := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	for days := 2; days <= 21; days++ {
		t.Run(fmt.Sprintf("%ddays", days), func(t *testing.T) {
			p := sampleDraft(start).Plan()
			p.Groups, p.MetricType, p.Look1Days = 2, MetricBinary, days
			r := Report{Stage: AnalysisLook1, Outcome: OutcomeContinue, Counts: []int{100, 100}, Means: []float64{.2, .25}}
			for i := range days {
				r.Daily = append(r.Daily, DailyPoint{Day: i + 1, Counts: []int{100, 100}, Means: []float64{.2, .25}})
			}
			plot, err := buildDailyPlot(p, r)
			if err != nil {
				t.Fatalf("buildDailyPlot(%d): %v", days, err)
			}
			var narrow, wide []int
			for i, m := range plot.Days {
				if m.Label && m.Wide {
					t.Errorf("day %d: Label and Wide should not both be set", i)
				}
				if m.Label {
					narrow = append(narrow, i)
				}
				if m.Label || m.Wide {
					wide = append(wide, i)
				}
			}
			checkSpacing(t, "narrow", plot.Days, narrow, days <= 4, 22.0)
			checkSpacing(t, "wide", plot.Days, wide, days <= 7, 10.0)
			if days <= 4 && len(narrow) != days {
				t.Errorf("days=%d narrow: got %v, want all %d days", days, narrow, days)
			}
			if days >= 5 && days <= 6 && len(narrow) != 3 {
				t.Errorf("days=%d narrow: got %v, want 3 labels", days, narrow)
			}
			if days >= 7 && len(narrow) != 4 {
				t.Errorf("days=%d narrow: got %v, want 4 labels", days, narrow)
			}
			if days <= 7 && len(wide) != days {
				t.Errorf("days=%d wide: got %v, want all %d days", days, wide, days)
			}
			if days >= 8 && len(wide) > 7 {
				t.Errorf("days=%d wide: got %d labels (%v), want at most 7", days, len(wide), wide)
			}
		})
	}

	// Verify exact indices for key boundary and standard experiment durations.
	wantCases := []struct {
		days   int
		narrow []int
		wide   []int
	}{
		{4, []int{0, 1, 2, 3}, []int{0, 1, 2, 3}},
		{5, []int{0, 2, 4}, []int{0, 1, 2, 3, 4}},
		{6, []int{0, 2, 5}, []int{0, 1, 2, 3, 4, 5}},
		{7, []int{0, 2, 4, 6}, []int{0, 1, 2, 3, 4, 5, 6}},
		{8, []int{0, 2, 5, 7}, []int{0, 2, 5, 7}},
		{11, []int{0, 3, 7, 10}, []int{0, 3, 5, 7, 10}},
		{12, []int{0, 4, 7, 11}, []int{0, 2, 4, 7, 9, 11}},
		{14, []int{0, 4, 9, 13}, []int{0, 2, 4, 7, 9, 11, 13}},
		{21, []int{0, 7, 13, 20}, []int{0, 3, 7, 10, 13, 17, 20}},
	}
	for _, tc := range wantCases {
		p := sampleDraft(start).Plan()
		p.Groups, p.MetricType, p.Look1Days = 2, MetricBinary, tc.days
		r := Report{Stage: AnalysisLook1, Outcome: OutcomeContinue, Counts: []int{100, 100}, Means: []float64{.2, .25}}
		for i := range tc.days {
			r.Daily = append(r.Daily, DailyPoint{Day: i + 1, Counts: []int{100, 100}, Means: []float64{.2, .25}})
		}
		plot, err := buildDailyPlot(p, r)
		if err != nil {
			t.Fatalf("days=%d: %v", tc.days, err)
		}
		var narrow, wide []int
		for i, m := range plot.Days {
			if m.Label {
				narrow = append(narrow, i)
			}
			if m.Label || m.Wide {
				wide = append(wide, i)
			}
		}
		if !slices.Equal(narrow, tc.narrow) {
			t.Errorf("days=%d narrow: got %v, want %v", tc.days, narrow, tc.narrow)
		}
		if !slices.Equal(wide, tc.wide) {
			t.Errorf("days=%d wide: got %v, want %v", tc.days, wide, tc.wide)
		}
	}

	// Verify rendered HTML for 14 days (Issue #80) has 4 narrow and 3 wide-only X-axis date labels.
	p := sampleDraft(start).Plan()
	p.Groups, p.MetricType, p.Look2Days, p.Look1Days = 2, MetricBinary, Duration14, Duration14.Look1Days()
	p.Sequential = newSequentialDesign(1)
	r := Report{Stage: AnalysisLook2, Outcome: OutcomeComplete, Alpha: p.Sequential.FinalAlpha, Counts: []int{100, 100}, Means: []float64{.2, .25},
		Comparisons: []Comparison{{A: 0, B: 1, Difference: .05, P: .5, Lower: -.1, Upper: .2}}}
	for i := range 14 {
		r.Daily = append(r.Daily, DailyPoint{Day: i + 1, Counts: []int{100, 100}, Means: []float64{.2, .25}})
	}
	page, err := buildReport(State{Plan: p, Status: StatusComplete, Reports: []Report{r}}, true)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err = reportTemplate.Execute(&out, page); err != nil {
		t.Fatal(err)
	}
	body := out.String()
	if got := strings.Count(body, `y="92%" text-anchor="middle"`); got != 7 {
		t.Errorf("14-day SVG X-axis labels: got %d, want 7", got)
	}
	if got := strings.Count(body, `class="wide"`); got != 3 {
		t.Errorf("14-day SVG wide-only X-axis labels: got %d, want 3", got)
	}
}

func TestDailyCommentaryDates(t *testing.T) {
	p := sampleDraft(time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)).Plan()
	p.Groups, p.MetricType, p.Direction = 2, MetricBinary, DirectionHigher
	p.Sequential = newSequentialDesign(1)
	p.Metric = "購入率"

	dayDate := func(d int) string {
		return p.Start.Add(time.Duration(d-1) * 24 * time.Hour).Local().Format("1/2")
	}

	makeReport := func(peakDay int) Report {
		daily := []DailyPoint{
			{Day: 1, Counts: []int{10, 10}, Means: []float64{.2, .3}, Without: []float64{.2, .29}},
			{Day: 2, Counts: []int{100, 100}, Means: []float64{.10, .29}, Without: []float64{.10, .01}},
			{Day: 3, Counts: []int{10, 10}, Means: []float64{.2, .3}, Without: []float64{.2, .29}},
			{Day: 4, Counts: []int{10, 10}, Means: []float64{.2, .25}, Without: []float64{.2, .29}},
		}
		daily[peakDay-1].Means = []float64{1, 0}
		return Report{
			Stage:       AnalysisLook1,
			Outcome:     OutcomeComplete,
			Alpha:       p.Sequential.InterimAlpha,
			Counts:      []int{130, 130},
			Means:       []float64{.2, .3},
			BestGroup:   new(GroupID(1)),
			Comparisons: []Comparison{{A: 0, B: 1, Difference: .1, Significant: true}},
			Daily:       daily,
		}
	}

	for _, tc := range []struct {
		peakDay  int
		wantPeak string
	}{
		{peakDay: 1, wantPeak: "初日（" + dayDate(1) + "）"},
		{peakDay: 3, wantPeak: "3日目（" + dayDate(3) + "）"},
	} {
		r := makeReport(tc.peakDay)
		a := analyzeDays(p, r)
		wantInfluence := "2日目（" + dayDate(2) + "）"
		if a == nil || a.PeakDays[0] != tc.peakDay || a.InfluenceDay != 2 {
			t.Fatalf("peakDay=%d: unexpected analysis %+v", tc.peakDay, a)
		}
		for _, want := range []string{tc.wantPeak + "です（", wantInfluence + "の記録を除くと、"} {
			if !strings.Contains(a.Commentary, want) {
				t.Errorf("peakDay=%d: commentary %q missing %q", tc.peakDay, a.Commentary, want)
			}
		}

		page, err := buildReport(State{Plan: p, Status: StatusComplete, Reports: []Report{r}}, true)
		if err != nil {
			t.Fatal(err)
		}
		if page.Plot.Days[tc.peakDay-1].Date != dayDate(tc.peakDay) || page.Plot.Days[1].Date != dayDate(2) {
			t.Fatalf("plot dates mismatch: %+v", page.Plot.Days)
		}
		var out strings.Builder
		if err = reportTemplate.Execute(&out, page); err != nil {
			t.Fatal(err)
		}
		body := out.String()
		for _, want := range []string{tc.wantPeak + "です（", wantInfluence + "の記録を除くと、"} {
			if !strings.Contains(body, want) {
				t.Errorf("peakDay=%d: report.html missing %q", tc.peakDay, want)
			}
		}

		zeroPlan := p
		zeroPlan.Start = time.Time{}
		zeroAnalysis := analyzeDays(zeroPlan, r)
		wantZeroPeak := "初日"
		if tc.peakDay > 1 {
			wantZeroPeak = "3日目"
		}
		if !strings.Contains(zeroAnalysis.Commentary, wantZeroPeak+"です（") ||
			!strings.Contains(zeroAnalysis.Commentary, "2日目の記録を除くと、") ||
			strings.Contains(zeroAnalysis.Commentary, wantZeroPeak+"（") ||
			strings.Contains(zeroAnalysis.Commentary, "2日目（") {
			t.Errorf("peakDay=%d: unexpected zero-Start commentary %q", tc.peakDay, zeroAnalysis.Commentary)
		}
	}
}

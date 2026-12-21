package abflow

import (
	"math"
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
	for _, want := range []string{`class="zero"`, "-9.48", "-2.09", "考察", "初日", "日別の差", "B − A（ポイント）"} {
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

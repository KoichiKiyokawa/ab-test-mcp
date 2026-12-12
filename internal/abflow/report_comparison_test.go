package abflow

import (
	"html"
	"strings"
	"testing"
)

func TestReportComparisonInIsolation(t *testing.T) {
	const revisit = "継続率（開始時に割り付けた対象者のうち、割付後に別の訪問で再訪した割合）"
	const repurchase = "継続率（開始時に割り付けた購入経験者のうち、割付後に再購入した割合）"
	guard := &SalesGuardrail{MaxDeclinePercent: 2}
	p := Plan{Metric: revisit, MetricType: MetricBinary, Direction: DirectionHigher, Groups: 2,
		ComparisonMode: CompareControl, SalesGuardrail: guard, Sequential: newSequentialDesign(1)}
	r := Report{Stage: AnalysisLook2, Outcome: OutcomeComplete, Alpha: p.Sequential.FinalAlpha,
		Counts: []int{311, 289}, Means: []float64{89.0 / 311, 113.0 / 289}, SalesGuardrail: guard,
		Comparisons: []Comparison{{A: 0, B: 1, Difference: .10483, Lower: .0284, Upper: .1812, P: .0067297, Significant: true}}}
	check := func(status ExperimentStatus, want, avoid []string) {
		t.Helper()
		page, err := buildReport(State{Plan: p, Status: status, Reports: []Report{r}}, false)
		if err != nil {
			t.Fatal(err)
		}
		var buf strings.Builder
		if err := reportTemplate.Execute(&buf, page); err != nil {
			t.Fatal(err)
		}
		_, pair, ok := strings.Cut(buf.String(), `<div class="pair">`)
		if !ok {
			t.Fatal("comparison missing")
		}
		pair, _, _ = strings.Cut(pair, "</section>")
		pair = html.UnescapeString(pair)
		for _, s := range want {
			if !strings.Contains(pair, s) {
				t.Errorf("missing %q in %s", s, pair)
			}
		}
		for _, s := range append(avoid, "優れています") {
			if strings.Contains(pair, s) {
				t.Errorf("unexpected %q in %s", s, pair)
			}
		}
	}

	check(StatusComplete, []string{"B（変更版） − A（現行版）", "+10.48", "再訪率はB（変更版）のほうが有意に高い",
		"対象者1人あたりの売上", "現行版比で2%以内", "未確認", "採用判断は保留"}, []string{"再購入率"})

	p.Metric, p.SalesGuardrail = repurchase, nil
	r.SalesGuardrail = &SalesGuardrail{MaxDeclinePercent: 2.5}
	r.Stage, r.Alpha = AnalysisLook1, p.Sequential.InterimAlpha
	r.Means, r.Counts = []float64{.3, .1}, []int{200, 200}
	r.Comparisons = []Comparison{{A: 0, B: 1, Difference: -.2, Lower: -.309, Upper: -.091, P: .000003, Significant: true}}
	check(StatusComplete, []string{"再購入率はA（現行版）のほうが有意に高い", "2.5%以内", "採用判断は保留"}, []string{"再訪率"})

	p.Metric, p.Direction, r.SalesGuardrail = "入力エラー率（エラーを経験した人の割合）", DirectionLower, nil
	r.BestGroup = new(GroupID(1))
	check(StatusComplete, []string{"入力エラー率はB（変更版）のほうが有意に低い", "-20.00"}, []string{"売上", "保留"})

	p.Metric, p.Direction, p.SalesGuardrail = revisit, DirectionHigher, guard
	r.Stage, r.Alpha, r.BestGroup = AnalysisLook2, p.Sequential.FinalAlpha, nil
	r.Means = []float64{.3, .31}
	r.Comparisons = []Comparison{{A: 0, B: 1, Difference: .01, Lower: -.08, Upper: .10, P: .83}}
	check(StatusComplete, []string{"再訪率に有意差を確認できません", "2%以内", "採用判断は保留"}, []string{"のほうが"})

	p.Metric, p.SalesGuardrail = "購入率", nil
	r.Stage, r.Alpha, r.Outcome = AnalysisLook1, p.Sequential.InterimAlpha, OutcomeContinue
	check(StatusLook1Done, []string{"購入率に有意差を確認できません", "中間判定", "本分析まで実験を続けます"}, []string{"売上", "のほうが"})
}

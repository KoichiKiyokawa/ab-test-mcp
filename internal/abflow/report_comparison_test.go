package abflow

import (
	"html"
	"math"
	"strconv"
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
	check(StatusComplete, []string{"-30.90 〜 -9.10"}, []string{"売上", "保留", "優位"})

	p.Metric, p.Direction, p.SalesGuardrail = revisit, DirectionHigher, guard
	r.Stage, r.Alpha, r.BestGroup = AnalysisLook2, p.Sequential.FinalAlpha, nil
	r.Means = []float64{.3, .31}
	r.Comparisons = []Comparison{{A: 0, B: 1, Difference: .01, Lower: -.08, Upper: .10, P: .83}}
	check(StatusComplete, []string{"再訪率に有意差を確認できません", "2%以内", "採用判断は保留"}, []string{"のほうが"})

	p.Metric, p.SalesGuardrail = "購入率", nil
	r.Stage, r.Alpha, r.Outcome = AnalysisLook1, p.Sequential.InterimAlpha, OutcomeContinue
	check(StatusLook1Done, []string{"購入率に有意差を確認できません", "中間判定", "本分析まで実験を続けます"}, []string{"売上", "のほうが"})
}

func TestReportHeadlineAndObservedCounts(t *testing.T) {
	p := Plan{Metric: "郵便番号の入力エラー率（期間中に1回以上エラーを経験した人の割合）", MetricType: MetricBinary,
		Direction: DirectionLower, Groups: 2, ComparisonMode: CompareControl, Sequential: newSequentialDesign(1)}
	a, b := 53.0/293, 20.0/307
	r := Report{Stage: AnalysisLook1, Outcome: OutcomeComplete, Alpha: p.Sequential.InterimAlpha, BestGroup: new(GroupID(1)),
		Counts: []int{293, 307}, Means: []float64{a, b},
		Comparisons: []Comparison{{A: 0, B: 1, Difference: b - a, Lower: -.1904, Upper: -.0411, P: .000016221, Significant: true}}}
	build := func() reportPage {
		t.Helper()
		v, err := buildReport(State{Plan: p, Status: StatusComplete, Reports: []Report{r}}, false)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := build()
	if v.Title != "郵便番号の入力エラー率が改善　変更版で11.57ポイント低下" || v.Groups[0].Events != "53人" || v.Groups[1].Events != "20人" ||
		v.Groups[0].Observed != "18.09%" || v.Groups[1].Observed != "6.51%" {
		t.Fatalf("unexpected headline or observations: %+v", v)
	}
	r.Stage, r.Alpha, r.BestGroup = AnalysisLook2, p.Sequential.FinalAlpha, new(GroupID(0))
	r.Means, r.Counts = []float64{b, a}, []int{307, 293}
	r.Comparisons[0].Difference, r.Comparisons[0].Lower, r.Comparisons[0].Upper = a-b, .0411, .1904
	v = build()
	if v.Title != "郵便番号の入力エラー率が悪化　変更版で11.57ポイント上昇" || !strings.Contains(v.Pairs[0].Finding, "A（現行版）のほうが有意に低い") || v.Early {
		t.Fatalf("cannot distinguish improvement from change: %+v", v)
	}
	p.Metric, p.Direction = "購入率", DirectionHigher
	r.BestGroup = new(GroupID(1))
	if v := build(); v.Lead != "購入率が改善" {
		t.Fatal(v.Title)
	}
	r.Means, r.Counts, r.BestGroup = []float64{a, b}, []int{293, 307}, new(GroupID(0))
	r.Comparisons[0].Difference, r.Comparisons[0].Lower, r.Comparisons[0].Upper = b-a, -.1904, -.0411
	if v := build(); v.Lead != "購入率が悪化" {
		t.Fatal(v.Title)
	}
	p.Metric, p.MetricType, p.Direction = "注文額", MetricMean, DirectionHigher
	r.Means, r.BestGroup = []float64{220, 210}, new(GroupID(1))
	r.CUPED = &CUPEDReport{AdjustedMeans: []float64{208, 221}, VarianceReduction: .2}
	r.Comparisons = []Comparison{{A: 0, B: 1, Difference: 13, Lower: 9, Upper: 17, P: .00002, Significant: true}}
	v = build()
	if v.Title != "調整後の注文額が改善　変更版で13.00増加" || !strings.Contains(v.Pairs[0].Finding, "調整後の注文額") ||
		v.Groups[1].Observed != "210" || v.Groups[1].Adjusted != "221" {
		t.Fatalf("mixed observed and adjusted results: %+v", v)
	}
}

func TestReportMultipleGroupsAndPrecision(t *testing.T) {
	p := Plan{Metric: "購入率", MetricType: MetricBinary, Direction: DirectionHigher, Groups: 3,
		ComparisonMode: CompareControl, Sequential: newSequentialDesign(2)}
	alpha := p.Sequential.FinalAlpha
	r := Report{Stage: AnalysisLook2, Outcome: OutcomeComplete, Alpha: alpha, Means: []float64{.10, .12, .14},
		Comparisons: []Comparison{
			{A: 0, B: 1, Difference: .02, P: math.Nextafter(alpha, 1), Lower: -1e-15, Upper: .04},
			{A: 0, B: 2, Difference: .04, P: .00003, Significant: true, Lower: .02, Upper: .06},
		}}
	v, err := buildReport(State{Plan: p, Status: StatusComplete, Reports: []Report{r}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Pairs) != 2 || !strings.Contains(v.Title, "確定していません") || v.Groups[0].N != "記録なし" ||
		v.Groups[0].Events != "記録なし" || !strings.Contains(v.Pairs[1].Finding, "C（変更版）") {
		t.Fatalf("unexpected multi-group result: %+v", v)
	}
	gotP, errP := strconv.ParseFloat(v.Pairs[0].P, 64)
	gotAlpha, errAlpha := strconv.ParseFloat(v.Pairs[0].Alpha, 64)
	if errP != nil || errAlpha != nil || gotP <= gotAlpha {
		t.Fatalf("rounding obscured the decision: %+v", v.Pairs[0])
	}
}

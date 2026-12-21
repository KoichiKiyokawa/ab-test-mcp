package abflow

import (
	"bytes"
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHTMLReportUsesOnlySavedAggregates(t *testing.T) {
	p := sampleDraft(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)).Plan()
	p.ID = "not-for-display"
	p.Database = "/tmp/private-unpublished.duckdb"
	p.Salt = "0123456789abcdef0123456789abcdef"
	p.Goal = `入力の負担を下げる <img src="https://example.com/" onerror="alert(1)">`
	p.Population = "配送先の入力欄を開いた人"
	p.Metric = "入力エラー率"
	p.HistoricalTable = "private_history"
	p.ObservedTable = "private_observed"
	p.MetricType, p.Direction, p.Groups = MetricBinary, DirectionLower, 2
	p.Sequential = newSequentialDesign(1)
	aa := Report{Stage: AnalysisAA, Outcome: OutcomeAAPassed, Cutoff: p.HistoricalEnd}
	r := Report{Stage: AnalysisLook1, Outcome: OutcomeComplete, Cutoff: p.Cut(Look1), Alpha: p.Sequential.InterimAlpha,
		Counts: []int{200, 200}, Means: []float64{.30, .10}, BestGroup: new(GroupID(1)), DataSHA: "private-digest",
		Reason: "private-diagnostic", Comparisons: []Comparison{{A: 0, B: 1, Difference: -.2, Lower: -.309, Upper: -.091, P: .000003, Significant: true}}}
	s := Store{Dir: t.TempDir(), Query: func(_, _ string) ([]byte, error) { t.Fatal("export queried raw data"); return nil, nil }}
	st := State{Version: 1, Plan: p, PlanSHA: PlanHash(p), Status: StatusComplete, Reports: []Report{aa, r}}
	if err := s.Save(st); err != nil {
		t.Fatal(err)
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	stateFile, _ := s.path(p.ID)
	before := read(stateFile)
	result, err := s.ExportHTML(p.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != StatusComplete || !result.Synthetic || filepath.Dir(result.Path) != filepath.Join(s.Dir, "reports") {
		t.Fatal(result)
	}
	first := read(result.Path)
	source := string(first)
	for _, secret := range []string{p.ID.String(), p.Database, string(p.Salt), string(p.ObservedTable), string(p.HistoricalTable), r.Reason, r.DataSHA, st.PlanSHA, "<img", "<script", "ZgotmplZ", "<link ", "<iframe", `class="track"`, `class="bar"`, "100人あたり約"} {
		if strings.Contains(source, secret) {
			t.Errorf("unexpected private field or active content %q", secret)
		}
	}
	visible := html.UnescapeString(source)
	for _, want := range []string{"合成データ", p.Goal, p.Population, p.Metric, "低いほど良い", "中間判定で早期終了", `<h1>入力エラー率が改善</h1>`, `変更版では現行版に比べて<span class="change">20.00ポイント低下しました。</span>`,
		"<table", "対象者", "該当者", "割合", "200人", "60人", "20人", "30.00%", "10.00%", "-30.90 〜 -9.10",
		"信頼区間", "両側 p 値", "判定基準", "重み付き Bonferroni", "0.00464917", "早期終了のため実施しません", "default-src 'none'"} {
		if !strings.Contains(visible, want) {
			t.Errorf("missing %q", want)
		}
	}
	body, footer, ok := strings.Cut(visible, "<footer>")
	if !ok || strings.Contains(body, "合成データ") || !strings.Contains(footer, "合成データ") {
		t.Fatal("合成データの注記は末尾のみに表示してください")
	}
	if strings.Contains(visible, " → ") || strings.Contains(visible, "が優位です") || strings.Count(visible, "30.00%") != 1 || strings.Count(visible, "10.00%") != 1 {
		t.Fatal("結果の割合や結論を重複表示しています")
	}
	next, err := s.ExportHTML(p.ID, true)
	if err != nil || next != result || !bytes.Equal(read(next.Path), first) || !bytes.Equal(read(stateFile), before) {
		t.Fatalf("export changed stored data or content: %v", err)
	}
	if _, err := s.ExportHTML("../outside", false); err == nil {
		t.Fatal("accepted invalid ID")
	}
}

func TestReportPhasesAndGuardrail(t *testing.T) {
	p := sampleDraft(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)).Plan()
	p.Groups = 2
	p.Sequential = newSequentialDesign(1)
	p.SalesGuardrail = nil
	aa := Report{Stage: AnalysisAA, Outcome: OutcomeAAPassed}
	failed := Report{Stage: AnalysisAA, Outcome: OutcomeAAFailed}
	stopped := Report{Stage: AnalysisLook1, Outcome: OutcomeStopped}
	interim := Report{Stage: AnalysisLook1, Outcome: OutcomeContinue, Counts: []int{101, 99}, Means: []float64{200, 220},
		Alpha: p.Sequential.InterimAlpha, Comparisons: []Comparison{{A: 0, B: 1, Difference: 20, P: .2, Lower: -20, Upper: 60}}}
	last := interim
	last.Stage, last.Outcome, last.Alpha = AnalysisLook2, OutcomeComplete, p.Sequential.FinalAlpha
	last.CUPED = &CUPEDReport{AdjustedMeans: []float64{205, 218}, VarianceReduction: .1}
	last.Comparisons = []Comparison{{A: 0, B: 1, Difference: 13, P: .3, Lower: -17, Upper: 43}}
	for _, tc := range []struct {
		status  ExperimentStatus
		reports []Report
		want    string
		pairs   int
	}{
		{StatusRegistered, nil, "事前確認を予定", 0},
		{StatusAAPassed, []Report{aa}, "通過", 0},
		{StatusAAFailed, []Report{failed}, "偏り", 0},
		{StatusStopped, []Report{aa, stopped}, "比率", 0},
		{StatusLook1Done, []Report{aa, interim}, "続けます", 1},
		{StatusComplete, []Report{aa, interim, last}, "有意差を確認できませんでした", 1},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			page, err := buildReport(State{Plan: p, Status: tc.status, Reports: tc.reports}, false)
			if err != nil || !strings.Contains(page.Title, tc.want) || len(page.Pairs) != tc.pairs || page.Synthetic || page.Change != "" {
				t.Fatalf("page %+v err %v", page, err)
			}
			if tc.status == StatusComplete && (!page.Adjusted || page.Groups[1].Adjusted != "218" || page.Pairs[0].Difference != "+13.00") {
				t.Fatal("expected adjusted estimates")
			}
		})
	}
	p.SalesGuardrail = &SalesGuardrail{MaxDeclinePercent: 2}
	p.Sequential = nil
	page, err := buildReport(State{Plan: p, Status: StatusComplete, Reports: []Report{aa, interim, last}}, false)
	if err != nil || !strings.Contains(page.PairNote, "2%以内") || !strings.Contains(page.Title, "保留") || !strings.Contains(page.Method, "旧計画") {
		t.Fatal(page, err)
	}
	last.Comparisons[0].B = 3
	if _, err := buildReport(State{Plan: p, Status: StatusComplete, Reports: []Report{aa, interim, last}}, false); err == nil {
		t.Fatal("accepted invalid group")
	}
}

func TestReportPlannedDetectableEffect(t *testing.T) {
	p := sampleDraft(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)).Plan()
	p.Groups, p.Look2Days, p.Look1Days = 2, Duration14, Duration14.Look1Days()
	p.Sequential = newSequentialDesign(1)
	last := Report{Stage: AnalysisLook1, Outcome: OutcomeComplete, Counts: []int{500, 500}, Means: []float64{.2, .4},
		Alpha: p.Sequential.InterimAlpha, Comparisons: []Comparison{{A: 0, B: 1, Difference: .2, Significant: true}}}
	render := func() string {
		t.Helper()
		page, err := buildReport(State{Plan: p, Status: StatusComplete, Reports: []Report{last}}, false)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err := reportTemplate.Execute(&buf, page); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	p.Candidates = []Candidate{{Days: 7, MDE: .1}, {Days: 14, MDE: .0325}, {Days: 21, MDE: .02}}
	p.MetricType, p.TargetMDE = MetricBinary, 0
	report := render()
	_, details, _ := strings.Cut(report, "<summary>実験計画と検定の詳細</summary>")
	plan, _, _ := strings.Cut(details, "<h2>検定の詳細</h2>")
	for _, want := range []string{"検出できる差の目安", "14日間で約3.25ポイント", "約80%", "事前見積もり", "有意差の判定基準ではありません"} {
		if !strings.Contains(plan, want) {
			t.Errorf("missing %q: %s", want, plan)
		}
	}
	p.MetricType, p.TargetMDE, p.Candidates[1].MDE = MetricMean, 80, 125
	if !strings.Contains(render(), "14日間で約125。") {
		t.Fatal("expected the chosen estimate in metric units, regardless of the target")
	}
	p.Sequential = nil
	for _, candidates := range [][]Candidate{nil, {{Days: 7, MDE: 1}}, {{Days: 14}}} {
		p.Candidates = candidates
		if strings.Contains(render(), "検出できる差の目安") {
			t.Fatal("unexpected estimate without saved MDE for the planned duration")
		}
	}
}

func TestReportResultsDataLabels(t *testing.T) {
	base := sampleDraft(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)).Plan()
	base.Groups = 2
	base.Sequential = newSequentialDesign(1)

	cases := []struct {
		name         string
		metricType   MetricType
		means        []float64
		cuped        *CUPEDReport
		wantHeader   string
		wantLabel    string
		wantAdjusted string
		avoidLabel   string
	}{
		{
			name:         "mean_with_cuped",
			metricType:   MetricMean,
			means:        []float64{200, 220},
			cuped:        &CUPEDReport{AdjustedMeans: []float64{205, 218}, VarianceReduction: .1},
			wantHeader:   `<th scope="col">調整前の平均</th>`,
			wantLabel:    `<td data-label="調整前の平均">`,
			wantAdjusted: `<td data-label="調整後の平均">`,
			avoidLabel:   `<td data-label="平均">`,
		},
		{
			name:         "binary_with_cuped",
			metricType:   MetricBinary,
			means:        []float64{.20, .25},
			cuped:        &CUPEDReport{AdjustedMeans: []float64{.21, .26}, VarianceReduction: .1},
			wantHeader:   `<th scope="col">調整前の割合</th>`,
			wantLabel:    `<td data-label="調整前の割合">`,
			wantAdjusted: `<td data-label="調整後の割合">`,
			avoidLabel:   `<td data-label="割合">`,
		},
		{
			name:       "mean_without_cuped",
			metricType: MetricMean,
			means:      []float64{200, 220},
			wantHeader: `<th scope="col">平均</th>`,
			wantLabel:  `<td data-label="平均">`,
			avoidLabel: `<td data-label="調整前の平均">`,
		},
		{
			name:       "binary_without_cuped",
			metricType: MetricBinary,
			means:      []float64{.20, .25},
			wantHeader: `<th scope="col">割合</th>`,
			wantLabel:  `<td data-label="割合">`,
			avoidLabel: `<td data-label="調整前の割合">`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			p.MetricType = tc.metricType
			r := Report{
				Stage:       AnalysisLook2,
				Outcome:     OutcomeComplete,
				Counts:      []int{100, 100},
				Means:       tc.means,
				CUPED:       tc.cuped,
				Alpha:       p.Sequential.FinalAlpha,
				Comparisons: []Comparison{{A: 0, B: 1, Difference: tc.means[1] - tc.means[0], P: .2, Lower: -1, Upper: 1}},
			}
			page, err := buildReport(State{Plan: p, Status: StatusComplete, Reports: []Report{r}}, false)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := reportTemplate.Execute(&buf, page); err != nil {
				t.Fatal(err)
			}
			out := buf.String()
			_, table, ok := strings.Cut(out, `<table class="results`)
			if !ok {
				t.Fatal("results table missing")
			}
			table, _, _ = strings.Cut(table, "</table>")
			if !strings.Contains(table, tc.wantHeader) {
				t.Errorf("missing header %q in:\n%s", tc.wantHeader, table)
			}
			if got := strings.Count(table, tc.wantLabel); got != len(r.Counts) {
				t.Errorf("got %d occurrences of %q, want %d in:\n%s", got, tc.wantLabel, len(r.Counts), table)
			}
			if tc.wantAdjusted != "" {
				if got := strings.Count(table, tc.wantAdjusted); got != len(r.Counts) {
					t.Errorf("got %d occurrences of %q, want %d in:\n%s", got, tc.wantAdjusted, len(r.Counts), table)
				}
			}
			if strings.Contains(table, tc.avoidLabel) {
				t.Errorf("unexpected %q in:\n%s", tc.avoidLabel, table)
			}
		})
	}
}

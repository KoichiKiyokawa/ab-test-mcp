package abflow

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"abflow/internal/stats"
)

func TestAAFailureGuidanceAndLegacyExport(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	draft := sampleDraft(now)
	draft.Groups, draft.Metric, draft.MetricType = 2, "再購入率", MetricBinary
	draft.SalesGuardrail = &SalesGuardrail{MaxDeclinePercent: 2}
	p := draft.Plan()
	p.Salt = "0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		name, legacy           string
		counts, events         [2]int
		guidance, html, absent []string
	}{
		{
			name: "historical metric", legacy: "historical A/A detected a difference; no reseeding",
			counts: [2]int{285, 315}, events: [2]int{36, 60},
			guidance: []string{"有意差", "0.0309179", "0.05 以下", "割付比率の異常は検出されませんでした", "0.22067", "集計期間", "値が 0 の人"},
			html:     []string{"285人", "315人", "12.63%", "19.05%"},
		},
		{
			name: "allocation", legacy: "SRM p < 0.001; no effect test performed",
			counts: [2]int{600, 0}, events: [2]int{100, 0},
			guidance: []string{"割付比率の異常を検出", "主指標の差は検定していません", "ユーザー ID", "重複や欠落"},
			html:     []string{"600人", "0人", "50.00%"},
			absent:   []string{"両側 p 値", "0.05 以下", "16.67%", "有意差"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := Dataset{Groups: make([]stats.BivariateMoments, 2), IDs: make([]string, 600)}
			for g, n := range tc.counts {
				for i := range n {
					y := 0.0
					if i < tc.events[g] {
						y = 1
					}
					d.Groups[g].Add(y, 0)
				}
			}
			r, err := Analyze(p, d, AnalysisAA, p.HistoricalEnd, now)
			if err != nil || r.Outcome != OutcomeAAFailed {
				t.Fatalf("unexpected result: %+v %v", r, err)
			}
			original := r.Reason
			r.Reason = tc.legacy
			st := State{Version: 1, Plan: p, PlanSHA: PlanHash(p), Status: StatusAAFailed, Reports: []Report{r}}
			if _, _, err := st.Next(now); err == nil {
				t.Fatal("allowed another test after a failed A/A")
			}
			s := Store{Dir: t.TempDir(), Query: func(_, _ string) ([]byte, error) {
				t.Fatal("unexpected query for a saved result")
				return nil, nil
			}}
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
			path, _ := s.path(p.ID)
			before := read(path)
			status, err := s.PublicStatus(p.ID)
			if err != nil || status.Reports[0].Reason != original {
				t.Fatalf("status did not regenerate the guidance: %+v %v", status, err)
			}
			result, err := s.ExportHTML(p.ID, false)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, read(path)) {
				t.Fatal("rewrote saved result")
			}
			html := string(read(result.Path))
			for _, want := range append(tc.html, p.Metric, reportPValue(r.SRMP)) {
				if !strings.Contains(html, want) {
					t.Errorf("HTML missing %q", want)
				}
			}
			for _, text := range []string{html, original} {
				for _, want := range append(tc.guidance, "過去データ", "A/A", "A/B", "効果は検定していません", "中間判定と本分析は実施しません", "0.001 未満", "再抽選") {
					if !strings.Contains(text, want) {
						t.Errorf("missing %q in %q", want, original)
					}
				}
				for _, avoid := range append(tc.absent, tc.legacy, "勝者", "変更版", "採用", "売上", "中間判定を行います", "本分析の予定", "O’Brien") {
					if strings.Contains(text, avoid) {
						t.Errorf("unexpected %q", avoid)
					}
				}
			}
		})
	}
}

func TestAAFailureMultipleGroupsAndCUPED(t *testing.T) {
	p := sampleDraft(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)).Plan()
	p.UseCUPED = true
	r := Report{
		Stage: AnalysisAA, Outcome: OutcomeAAFailed, Counts: []int{100, 100, 100},
		Means: []float64{42, 64, 41}, CUPED: &CUPEDReport{AdjustedMeans: []float64{43, 62, 42}},
		Alpha: p.alpha(AnalysisAA), SRMP: .99,
		Comparisons: []Comparison{
			{A: 0, B: 1, Significant: true, P: .011},
			{A: 0, B: 2, P: .04},
			{A: 1, B: 2, Significant: true, P: .012},
		},
	}
	page, err := buildReport(State{Status: StatusAAFailed, Plan: p, Reports: []Report{r}}, false)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := reportTemplate.Execute(&b, page); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"0.0166667 以下", "0.011", "0.012", "CUPED", "調整後 62", "計画 33.34%", "計画 33.33%"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(b.String(), "グループ0とグループ2") || !strings.Contains(r.aaFailure(p).reason(), "ほかに1通り") {
		t.Fatal("expected only the two significant comparisons as evidence for stopping")
	}
}

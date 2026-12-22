package abflow

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"abflow/internal/stats"
)

func TestNonInferiorityValidationAndAlpha(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	d := sampleDraft(now)
	d.Groups = 2
	d.ComparisonMode = CompareControl
	d.NonInferiorityMargin = 0.25
	p := d.Plan()
	if err := p.Validate(); err != nil {
		t.Fatalf("valid non-inferiority plan failed: %v", err)
	}
	closeTo(t, p.alpha(AnalysisAA), 0.05)
	closeTo(t, p.alpha(AnalysisLook1), p.Sequential.InterimAlpha)
	closeTo(t, p.alpha(AnalysisLook2), p.Sequential.FinalAlpha)
	closeTo(t, p.Sequential.InterimAlpha+p.Sequential.FinalAlpha, 0.05)

	// One-sided 5% non-inferiority planning MDE is smaller than two-sided 5% superiority MDE.
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}
	niCandidates, err := s.Candidates(d)
	if err != nil {
		t.Fatal(err)
	}
	supDraft := d
	supDraft.NonInferiorityMargin = 0
	supCandidates, err := s.Candidates(supDraft)
	if err != nil {
		t.Fatal(err)
	}
	if !(niCandidates[0].MDE < supCandidates[0].MDE) {
		t.Fatalf("expected one-sided 5%% NI MDE (%v) < two-sided 5%% superiority MDE (%v)", niCandidates[0].MDE, supCandidates[0].MDE)
	}

	// Negative or nonfinite margin is rejected.
	for _, badMargin := range []float64{-0.1, math.NaN(), math.Inf(1)} {
		bad := d.Plan()
		bad.NonInferiorityMargin = badMargin
		if bad.Validate() == nil {
			t.Fatalf("accepted invalid margin %v", badMargin)
		}
	}

	// Binary metric requires margin < 1.
	bin := d
	bin.MetricType = MetricBinary
	bin.NonInferiorityMargin = 1.0
	if bin.Plan().Validate() == nil {
		t.Fatal("accepted binary margin >= 1")
	}
	bin.NonInferiorityMargin = 0.02
	if err := bin.Plan().Validate(); err != nil {
		t.Fatalf("valid binary non-inferiority plan failed: %v", err)
	}

	// CompareAll is rejected for non-inferiority.
	all := d
	all.Groups = 3
	all.ComparisonMode = CompareAll
	if all.Plan().Validate() == nil {
		t.Fatal("accepted CompareAll with non-inferiority margin")
	}
	all.ComparisonMode = CompareControl
	if err := all.Plan().Validate(); err != nil {
		t.Fatalf("valid 3-group control non-inferiority plan failed: %v", err)
	}
}

func TestNonInferiorityDecisionsAndAA(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	makeBinaryDataset := func(events []int) Dataset {
		d := Dataset{Groups: make([]stats.BivariateMoments, len(events)), IDs: make([]string, 200*len(events))}
		for g, ev := range events {
			for i := range 200 {
				y := 0.0
				if i < ev {
					y = 1
				}
				d.Groups[g].Add(y, 0)
			}
		}
		return d
	}

	// 2-group higher-is-better: identical 50% vs 50% with 20pt margin -> non-inferior at look1 (early stop).
	draft := sampleDraft(now)
	draft.MetricType = MetricBinary
	draft.Direction = DirectionHigher
	draft.Groups = 2
	draft.ComparisonMode = CompareControl
	draft.NonInferiorityMargin = 0.20
	p := draft.Plan()

	r1, err := Analyze(p, makeBinaryDataset([]int{100, 100}), AnalysisLook1, p.Cut(Look1), p.Cut(Look1))
	if err != nil {
		t.Fatal(err)
	}
	if r1.Outcome != OutcomeComplete || r1.BestGroup != nil || len(r1.NonInferiorToControl) != 1 || r1.NonInferiorToControl[0] != 1 {
		t.Fatalf("expected early non-inferiority completion: %+v", r1)
	}
	if !strings.Contains(r1.Reason, "早期終了") || !strings.Contains(r1.Reason, "非劣性") {
		t.Fatalf("unexpected reason: %s", r1.Reason)
	}

	// 2-group higher-is-better: small margin (2pt) at look1 -> CONTINUE, then look2 -> not non-inferior.
	draft.NonInferiorityMargin = 0.02
	p = draft.Plan()
	r1, err = Analyze(p, makeBinaryDataset([]int{100, 96}), AnalysisLook1, p.Cut(Look1), p.Cut(Look1))
	if err != nil {
		t.Fatal(err)
	}
	if r1.Outcome != OutcomeContinue || len(r1.NonInferiorToControl) != 0 {
		t.Fatalf("expected CONTINUE at look1: %+v", r1)
	}
	if !strings.Contains(r1.Reason, "非劣性を確認できませんでした") {
		t.Fatalf("unexpected continuation reason: %s", r1.Reason)
	}
	r2, err := Analyze(p, makeBinaryDataset([]int{100, 96}), AnalysisLook2, p.Cut(Look2), p.Cut(Look2))
	if err != nil {
		t.Fatal(err)
	}
	if r2.Outcome != OutcomeComplete || r2.BestGroup != nil || len(r2.NonInferiorToControl) != 0 {
		t.Fatalf("expected inconclusive look2: %+v", r2)
	}
	if !strings.Contains(r2.Reason, "非劣性") || !strings.Contains(r2.Reason, "確認できませんでした") {
		t.Fatalf("unexpected look2 reason: %s", r2.Reason)
	}

	// 2-group lower-is-better: b has slightly lower (better) rate -> non-inferior at look2.
	draft.Direction = DirectionLower
	draft.NonInferiorityMargin = 0.15
	p = draft.Plan()
	rLower, err := Analyze(p, makeBinaryDataset([]int{100, 95}), AnalysisLook2, p.Cut(Look2), p.Cut(Look2))
	if err != nil {
		t.Fatal(err)
	}
	if rLower.Outcome != OutcomeComplete || rLower.BestGroup != nil || len(rLower.NonInferiorToControl) != 1 || rLower.Comparisons[0].Upper >= 0.15 {
		t.Fatalf("expected non-inferior for lower-is-better: %+v", rLower)
	}

	// 3-group CompareControl: one variant non-inferior, one worse -> look1 CONTINUE, look2 partial.
	draft.Direction = DirectionHigher
	draft.Groups = 3
	draft.ComparisonMode = CompareControl
	draft.NonInferiorityMargin = 0.20
	p = draft.Plan()
	ds3 := makeBinaryDataset([]int{100, 100, 40})
	r3Look1, err := Analyze(p, ds3, AnalysisLook1, p.Cut(Look1), p.Cut(Look1))
	if err != nil {
		t.Fatal(err)
	}
	if r3Look1.Outcome != OutcomeContinue || len(r3Look1.NonInferiorToControl) != 1 || r3Look1.NonInferiorToControl[0] != 1 {
		t.Fatalf("expected 3-group look1 CONTINUE with partial NI: %+v", r3Look1)
	}
	r3Look2, err := Analyze(p, ds3, AnalysisLook2, p.Cut(Look2), p.Cut(Look2))
	if err != nil {
		t.Fatal(err)
	}
	if r3Look2.Outcome != OutcomeComplete || len(r3Look2.NonInferiorToControl) != 1 || !strings.Contains(r3Look2.Reason, "一部") {
		t.Fatalf("expected 3-group look2 partial NI: %+v", r3Look2)
	}

	// A/A check remains a two-sided test (ignores non-inferiority margin).
	draft.Groups = 2
	draft.NonInferiorityMargin = 0.50
	p = draft.Plan()
	aa, err := Analyze(p, makeBinaryDataset([]int{100, 140}), AnalysisAA, p.HistoricalEnd, p.HistoricalEnd)
	if err != nil {
		t.Fatal(err)
	}
	if aa.Outcome != OutcomeAAFailed {
		t.Fatalf("expected AA to fail under two-sided test, got %+v", aa)
	}
}

func TestNonInferiorityHTMLReport(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	draft := sampleDraft(now)
	draft.MetricType = MetricBinary
	draft.Metric = "購入率（期間中に1回以上購入した割合）"
	draft.Groups = 2
	draft.ComparisonMode = CompareControl
	draft.NonInferiorityMargin = 0.02
	p := draft.Plan()
	p.Salt = "0123456789abcdef0123456789abcdef"
	p.Candidates = []Candidate{{Days: p.Look2Days, MDE: 0.015}}

	r := Report{
		Stage:                AnalysisLook2,
		Outcome:              OutcomeComplete,
		Cutoff:               p.Cut(Look2),
		Executed:             p.Cut(Look2),
		Counts:               []int{5000, 5000},
		Means:                []float64{0.20, 0.198},
		Alpha:                p.alpha(AnalysisLook2),
		Comparisons:          []Comparison{{A: 0, B: 1, Difference: -0.002, P: 0.004, Lower: -0.015, Upper: 0.011, Significant: true}},
		NonInferiorToControl: []GroupID{1},
	}
	st := State{
		Version: 1,
		Plan:    p,
		PlanSHA: PlanHash(p),
		Status:  StatusComplete,
		Reports: []Report{
			{Stage: AnalysisAA, Outcome: OutcomeAAPassed, Cutoff: p.HistoricalEnd},
			{Stage: AnalysisLook1, Outcome: OutcomeContinue, Cutoff: p.Cut(Look1), Comparisons: []Comparison{{A: 0, B: 1, P: 0.01}}},
			r,
		},
	}
	s := Store{Dir: t.TempDir()}
	if err := s.Save(st); err != nil {
		t.Fatal(err)
	}
	out, err := s.ExportHTML(p.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out.Path)
	if err != nil {
		t.Fatal(err)
	}
	html := string(raw)
	wantCI := fmt.Sprintf("%.6g%%信頼区間", 100*(1-2*p.alpha(AnalysisLook2)))
	for _, want := range []string{
		"購入率の非劣性を確認しました",
		"現行版より優れていること（優越性）は意味しません。",
		"許容する悪化幅",
		"2ポイント（非劣性検定）",
		"非劣性を確認できる目安",
		"片側 p 値",
		wantCI,
		"片側の有意水準の合計が5%以内",
		"片側2.5%ではなく合計5%",
		"(1 − 2α)",
		"約91.5%相当",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in HTML report", want)
		}
	}
}

func TestNonInferiorityReportDisclosures(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	makeState := func(groups int, comps []Comparison, ni []GroupID) State {
		draft := sampleDraft(now)
		draft.MetricType = MetricBinary
		draft.Metric = "購入率（期間中に1回以上購入した割合）"
		draft.Groups = groups
		draft.ComparisonMode = CompareControl
		draft.NonInferiorityMargin = 0.05
		p := draft.Plan()
		p.Salt = "0123456789abcdef0123456789abcdef"

		counts := make([]int, groups)
		means := make([]float64, groups)
		for i := range groups {
			counts[i] = 1000
			means[i] = 0.20
		}
		r := Report{
			Stage:                AnalysisLook2,
			Outcome:              OutcomeComplete,
			Cutoff:               p.Cut(Look2),
			Executed:             p.Cut(Look2),
			Counts:               counts,
			Means:                means,
			Alpha:                p.alpha(AnalysisLook2),
			Comparisons:          comps,
			NonInferiorToControl: ni,
		}
		return State{
			Version: 1,
			Plan:    p,
			PlanSHA: PlanHash(p),
			Status:  StatusComplete,
			Reports: []Report{
				{Stage: AnalysisAA, Outcome: OutcomeAAPassed, Cutoff: p.HistoricalEnd},
				r,
			},
		}
	}

	cases := []struct {
		name      string
		groups    int
		comps     []Comparison
		ni        []GroupID
		wantTitle string
		wantExp   []string
		forbidExp []string
	}{
		{
			name:      "2-group confirmed",
			groups:    2,
			comps:     []Comparison{{A: 0, B: 1, Difference: -0.005, P: 0.01, Lower: -0.03, Upper: 0.02, Significant: true}},
			ni:        []GroupID{1},
			wantTitle: "購入率の非劣性を確認しました",
			wantExp:   []string{"現行版より優れていること（優越性）は意味しません。"},
			forbidExp: []string{"必ずしも現行版より劣っているとは限りません。"},
		},
		{
			name:      "2-group not confirmed",
			groups:    2,
			comps:     []Comparison{{A: 0, B: 1, Difference: -0.03, P: 0.20, Lower: -0.06, Upper: 0.00, Significant: false}},
			ni:        nil,
			wantTitle: "購入率の非劣性を確認できませんでした",
			wantExp:   []string{"必ずしも現行版より劣っているとは限りません。"},
			forbidExp: []string{"現行版より優れていること（優越性）は意味しません。"},
		},
		{
			name:   "3-group all confirmed",
			groups: 3,
			comps: []Comparison{
				{A: 0, B: 1, Difference: -0.005, P: 0.005, Lower: -0.03, Upper: 0.02, Significant: true},
				{A: 0, B: 2, Difference: 0.002, P: 0.003, Lower: -0.02, Upper: 0.03, Significant: true},
			},
			ni:        []GroupID{1, 2},
			wantTitle: "すべての変更版で非劣性を確認しました",
			wantExp:   []string{"現行版より優れていること（優越性）は意味しません。"},
			forbidExp: []string{"必ずしも現行版より劣っているとは限りません。"},
		},
		{
			name:   "3-group partial confirmed",
			groups: 3,
			comps: []Comparison{
				{A: 0, B: 1, Difference: -0.005, P: 0.005, Lower: -0.03, Upper: 0.02, Significant: true},
				{A: 0, B: 2, Difference: -0.04, P: 0.30, Lower: -0.07, Upper: -0.01, Significant: false},
			},
			ni:        []GroupID{1},
			wantTitle: "一部の変更版で非劣性を確認しました",
			wantExp: []string{
				"現行版より優れていること（優越性）は意味しません。",
				"必ずしも現行版より劣っているとは限りません。",
			},
		},
		{
			name:   "3-group none confirmed",
			groups: 3,
			comps: []Comparison{
				{A: 0, B: 1, Difference: -0.04, P: 0.30, Lower: -0.07, Upper: -0.01, Significant: false},
				{A: 0, B: 2, Difference: -0.05, P: 0.50, Lower: -0.08, Upper: -0.02, Significant: false},
			},
			ni:        nil,
			wantTitle: "購入率の非劣性を確認できませんでした",
			wantExp:   []string{"必ずしも現行版より劣っているとは限りません。"},
			forbidExp: []string{"現行版より優れていること（優越性）は意味しません。"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, err := buildReport(makeState(tc.groups, tc.comps, tc.ni), false)
			if err != nil {
				t.Fatal(err)
			}
			if page.Title != tc.wantTitle {
				t.Errorf("Title = %q, want %q", page.Title, tc.wantTitle)
			}
			for _, want := range tc.wantExp {
				if !strings.Contains(page.Explanation, want) {
					t.Errorf("Explanation missing %q: %s", want, page.Explanation)
				}
			}
			for _, forbid := range tc.forbidExp {
				if strings.Contains(page.Explanation, forbid) {
					t.Errorf("Explanation unexpectedly contains %q: %s", forbid, page.Explanation)
				}
			}
			for _, want := range []string{
				"片側2.5%ではなく合計5%",
				"(1 − 2α)",
				"約91.5%相当",
			} {
				if !strings.Contains(page.Design, want) {
					t.Errorf("Design missing %q: %s", want, page.Design)
				}
			}
		})
	}
}

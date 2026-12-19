package abflow

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/cryptotest"
	"time"

	"abflow/internal/stats"
)

func TestSequentialPlanAndMDE(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	d := sampleDraft(now)
	d.Groups = 2
	p := d.Plan()
	if p.Sequential == nil || p.Sequential.Method != "weighted_bonferroni" {
		t.Fatalf("missing sequential design: %+v", p.Sequential)
	}
	closeTo(t, p.Sequential.InterimAlpha, 0.0046491733330965524)
	closeTo(t, p.Sequential.FinalAlpha, 0.045350826666903404)
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}
	cs, err := s.Candidates(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cs {
		z := math.Sqrt2 * math.Erfcinv(p.Sequential.FinalAlpha)
		want := (z + 0.8416212335729143) * c.SD * math.Sqrt(4/float64(c.HistoricalN))
		closeTo(t, c.MDE, want)
	}
	for _, change := range []func(*SequentialDesign){
		func(d *SequentialDesign) { d.Method = "unknown" },
		func(d *SequentialDesign) { d.InterimAlpha = .025 },
		func(d *SequentialDesign) { d.FinalAlpha = math.NaN() },
		func(d *SequentialDesign) { d.FinalAlpha = .05 },
	} {
		bad := d.Plan()
		change(bad.Sequential)
		if bad.Validate() == nil {
			t.Fatalf("accepted invalid design %+v", bad.Sequential)
		}
		if _, err := Analyze(bad, Dataset{}, AnalysisLook1, now, now); err == nil {
			t.Fatalf("analyzed invalid design %+v", bad.Sequential)
		}
	}
	p.Groups = 3
	if p.Validate() == nil {
		t.Fatal("accepted thresholds for a different number of comparisons")
	}
}

func TestSequentialWelchBoundaries(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	draft := sampleDraft(now)
	draft.Groups = 2
	p := draft.Plan()
	d := Dataset{Groups: make([]stats.BivariateMoments, 2), IDs: make([]string, 200)}
	for i := range 100 {
		d.Groups[0].Add(float64(i%2), 0)
		d.Groups[1].Add(float64(i%2)+.15, 0)
	}
	// The same two-sided p-value is above the interim threshold but below
	// the final one. The corresponding intervals must agree with each test.
	for _, tc := range []struct {
		stage       AnalysisStage
		alpha       float64
		outcome     ReportOutcome
		significant bool
	}{
		{AnalysisAA, .05, OutcomeAAFailed, true},
		{AnalysisLook1, p.Sequential.InterimAlpha, OutcomeContinue, false},
		{AnalysisLook2, p.Sequential.FinalAlpha, OutcomeComplete, true},
	} {
		r, err := Analyze(p, d, tc.stage, now, now)
		if err != nil || r.Outcome != tc.outcome || len(r.Comparisons) != 1 {
			t.Fatalf("%s: %+v %v", tc.stage, r, err)
		}
		closeTo(t, r.Alpha, tc.alpha)
		c := r.Comparisons[0]
		if c.P <= .025 || c.P >= p.Sequential.FinalAlpha || c.Significant != tc.significant ||
			(c.Lower > 0) != tc.significant || c.Upper <= 0 {
			t.Fatalf("%s: unexpected comparison %+v", tc.stage, c)
		}
	}
}

func TestSequentialInterimDecisions(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		events    []int
		mode      ComparisonMode
		direction Direction
		guardrail bool
		outcome   ReportOutcome
		best      GroupID
		reason    string
	}{
		{"no difference", []int{30, 31}, CompareControl, DirectionHigher, false, OutcomeContinue, -1, "有意差"},
		{"variant worse", []int{80, 20}, CompareControl, DirectionHigher, false, OutcomeComplete, 0, "現行版"},
		{"lower is better", []int{80, 20}, CompareControl, DirectionLower, false, OutcomeComplete, 1, "変更版"},
		{"unique best", []int{20, 20, 80}, CompareAll, DirectionHigher, false, OutcomeComplete, 2, "グループ2"},
		{"tied leaders", []int{20, 80, 80}, CompareAll, DirectionHigher, false, OutcomeContinue, -1, "他のすべて"},
		{"all versus control", []int{50, 20, 80}, CompareControl, DirectionHigher, false, OutcomeComplete, -1, "変更版同士"},
		{"control wins all", []int{80, 20, 20}, CompareControl, DirectionHigher, false, OutcomeComplete, -1, "勝者を確定できません"},
		{"one undecided", []int{50, 20, 51}, CompareControl, DirectionHigher, false, OutcomeContinue, -1, "現行版との比較"},
		{"pending sales review", []int{20, 80}, CompareControl, DirectionHigher, true, OutcomeComplete, -1, "売上ガードレールの確認待ち"},
		{"guarded all pairs", []int{80, 80, 20}, CompareAll, DirectionLower, true, OutcomeComplete, -1, "売上ガードレールの確認待ち"},
		{"guarded tie", []int{80, 80, 20}, CompareAll, DirectionHigher, true, OutcomeContinue, -1, "他のすべて"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := sampleDraft(now)
			draft.MetricType, draft.Groups = MetricBinary, len(tc.events)
			draft.Direction, draft.ComparisonMode = tc.direction, tc.mode
			if tc.guardrail {
				draft.SalesGuardrail = &SalesGuardrail{MaxDeclinePercent: 2.5}
			}
			p := draft.Plan()
			d := Dataset{Groups: make([]stats.BivariateMoments, p.Groups), IDs: make([]string, 100*p.Groups)}
			for g, events := range tc.events {
				for i := range 100 {
					y := 0.0
					if i < events {
						y = 1
					}
					d.Groups[g].Add(y, 0)
				}
			}
			cut := p.Cut(Look1)
			r, err := Analyze(p, d, AnalysisLook1, cut, cut)
			best := GroupID(-1)
			if r.BestGroup != nil {
				best = *r.BestGroup
			}
			if err != nil || r.Outcome != tc.outcome || best != tc.best || len(r.Comparisons) != p.Pairs() {
				t.Fatalf("unexpected interim decision: %+v %v", r, err)
			}
			want := []string{"中間判定", tc.reason}
			if tc.outcome == OutcomeContinue {
				want = append(want, "継続", "累積", DisplayTime(p.Cut(Look2)))
			} else {
				want = append(want, "早期終了", "本分析は行いません")
				if tc.guardrail {
					want = append(want, "保留")
					if r.SalesGuardrail == nil || r.SalesGuardrail.MaxDeclinePercent != 2.5 {
						t.Fatal("missing sales review")
					}
				}
			}
			for _, part := range want {
				if !strings.Contains(r.Reason, part) {
					t.Errorf("expected %q in %q", part, r.Reason)
				}
			}
		})
	}
}

func TestSequentialCompletionAndLegacyPlan(t *testing.T) {
	cryptotest.SetGlobalRandom(t, 51)
	// This byte sequence predates Sequential and participates in PlanSHA.
	const legacy = `{"id":"test","metric":"revenue","population":"all assigned users","metric_type":"mean","direction":"higher","groups":2,"min_n_per_group":30,"start":"2027-01-02T00:00:00Z","look1_days":4,"look2_days":7,"salt":"00000000000000000000000000000000","comparison_mode":"control","database":"/tmp/test.duckdb","historical_table":"hist","historical_end":"2026-12-31T00:00:00Z","observed_table":"observed","target_mde":0.5}`
	for _, old := range []bool{true, false} {
		t.Run(fmt.Sprintf("legacy=%t", old), func(t *testing.T) {
			var p Plan
			if err := json.Unmarshal([]byte(legacy), &p); err != nil {
				t.Fatal(err)
			}
			now := p.Start.Add(-time.Hour)
			s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }}
			st := State{Version: 1, Plan: p, PlanSHA: Digest([]byte(legacy)), Status: StatusRegistered}
			if !old {
				// Direct registration must also opt into sequential testing.
				s.Query = mockQuery
				d := sampleDraft(now)
				d.Groups, d.ComparisonMode = p.Groups, p.ComparisonMode
				cs, err := s.Candidates(d)
				if err != nil {
					t.Fatal(err)
				}
				p.Candidates, p.HistoricalSHA = cs, cs[0].DataSHA
				st, err = s.Register(p)
				if err != nil || st.Plan.Sequential == nil || !st.Plan.DailyValuesRequired {
					t.Fatalf("registration: %+v %v", st.Plan, err)
				}
				p = st.Plan
			}
			if err := s.Save(st); err != nil {
				t.Fatal(err)
			}
			aa, err := s.Run(p.ID, AnalysisAA, p.HistoricalEnd, hist(7000))
			if err != nil || aa.Outcome != OutcomeAAPassed {
				t.Fatalf("AA: %+v %v", aa, err)
			}
			var observed strings.Builder
			observed.WriteString("user_id,metric,actual_group")
			if !old {
				observed.WriteString(",daily_values")
			}
			observed.WriteByte('\n')
			for i := range 1000 {
				id := UserID(fmt.Sprintf("u%d", i))
				g, _ := Group(p.Salt, StageAB, id, p.Groups)
				value := i%2 + int(g)
				fmt.Fprintf(&observed, "%s,%d,%d", id, value, g)
				if !old {
					fmt.Fprintf(&observed, ",%s", singleDayCSV(st.Plan, AnalysisLook1, false, float64(value)))
				}
				observed.WriteByte('\n')
			}
			s.Query = func(_, _ string) ([]byte, error) { return []byte(observed.String()), nil }
			now = p.Cut(Look1)
			r, err := s.RunDuck(p.ID, AnalysisLook1, now)
			if err != nil || len(r.Comparisons) != 1 || !r.Comparisons[0].Significant {
				t.Fatalf("look1: %+v %v", r, err)
			}
			now = p.Cut(Look2)
			if old {
				if r.Outcome != OutcomeContinue || r.Alpha != .025 || len(r.Daily) != 0 {
					t.Fatalf("legacy look1: %+v", r)
				}
				r, err = s.RunDuck(p.ID, AnalysisLook2, now)
				if err != nil || r.Outcome != OutcomeComplete || r.Alpha != .025 {
					t.Fatalf("legacy look2: %+v %v", r, err)
				}
				return
			}
			if r.Outcome != OutcomeComplete || r.BestGroup == nil || *r.BestGroup != 1 || len(r.Daily) != p.Look1Days {
				t.Fatalf("early result: %+v", r)
			}
			s.Query = func(_, _ string) ([]byte, error) {
				t.Fatal("queried the database after early completion")
				return nil, nil
			}
			saved, err := s.Load(p.ID)
			if err != nil || saved.Status != StatusComplete || len(saved.Reports) != 2 || len(saved.FirstIDs) != 0 {
				t.Fatalf("saved result: %+v %v", saved, err)
			}
			if _, _, err := saved.Next(now); err == nil {
				t.Fatal("early completion offered another look")
			}
			for _, stage := range []AnalysisStage{AnalysisLook1, AnalysisLook2} {
				if _, err := s.RunDuck(p.ID, stage, now); err == nil {
					t.Fatalf("allowed %s after completion", stage)
				}
			}
			saved.Reports[1].Reason = ""
			if err := s.Save(saved); err != nil {
				t.Fatal(err)
			}
			pub, err := s.PublicStatus(p.ID)
			if err != nil || len(pub.Reports) != 2 || pub.Reports[1].Reason != r.Reason {
				t.Fatalf("public result: %+v %v", pub, err)
			}
			saved.Reports = append(saved.Reports, Report{Stage: AnalysisLook2, Outcome: OutcomeComplete})
			if saved.ValidateState() == nil {
				t.Fatal("allowed a final look after early completion")
			}
		})
	}
}

func TestStoredCanonicalDesign(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	d := sampleDraft(now)
	d.Groups = 2
	p := d.Plan()
	current := p.Sequential
	p.Sequential = &SequentialDesign{Method: "obrien_fleming", InterimAlpha: 0.005165786327192367, FinalAlpha: 0.04799293736597768}
	p.Salt = "0123456789abcdef0123456789abcdef"
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }}
	if _, err := s.Register(p); err == nil || !strings.Contains(err.Error(), "新規登録") {
		t.Fatalf("accepted old method or unexpected error: %v", err)
	}
	st := State{Version: 1, Plan: p, PlanSHA: PlanHash(p), Status: StatusRegistered}
	if err := s.Save(st); err != nil {
		t.Fatal(err)
	}
	saved, err := s.Load(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.PlanSHA != st.PlanSHA || saved.Plan.alpha(AnalysisLook1) != p.Sequential.InterimAlpha || saved.Plan.alpha(AnalysisLook2) != p.Sequential.FinalAlpha {
		t.Fatal("changed a saved threshold")
	}
	v, err := buildReport(saved, false)
	if err != nil || !strings.Contains(v.Method, "O’Brien") || !strings.Contains(v.Design, "独立増分") {
		t.Fatalf("legacy report: %s %s %v", v.Method, v.Design, err)
	}
	p.Sequential.Method = current.Method
	if p.Validate() == nil {
		t.Fatal("accepted canonical thresholds for weighted Bonferroni")
	}
	current.Method = "obrien_fleming"
	p.Sequential = current
	if p.Validate() == nil {
		t.Fatal("accepted weighted thresholds for canonical OBF")
	}
}

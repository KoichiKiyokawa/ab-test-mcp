package abflow

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"abflow/internal/stats"
)

func closeTo(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > math.Max(1e-40, math.Abs(want)*1e-8) {
		t.Fatalf("got %.17g want %.17g", got, want)
	}
}

func TestDomainTypes(t *testing.T) {
	if id, err := ParseExperimentID("exp_1-ok"); err != nil || id.String() != "exp_1-ok" {
		t.Fatalf("ParseExperimentID valid: %q %v", id, err)
	}
	if _, err := ParseExperimentID("bad/id"); err == nil {
		t.Fatal("expected invalid ExperimentID")
	}

	if tbl, err := ParseTableName("main.hist_1"); err != nil || tbl.String() != "main.hist_1" {
		t.Fatalf("ParseTableName valid: %q %v", tbl, err)
	} else if q, err := tbl.Quoted(); err != nil || q != `"main"."hist_1"` {
		t.Fatalf("Quoted: %q %v", q, err)
	}
	if _, err := ParseTableName("1bad"); err == nil {
		t.Fatal("expected invalid TableName")
	}

	if _, err := ParseUserID("   "); err == nil {
		t.Fatal("expected empty UserID error")
	}
	if !GroupID(0).Valid(2) || GroupID(2).Valid(2) || GroupID(-1).Valid(2) {
		t.Fatal("GroupID.Valid failed")
	}

	if Salt("nothex").Valid() || Salt("0011").Valid() {
		t.Fatal("invalid salt accepted")
	}
	if _, err := Salt("00000000000000000000000000000000").ForStage(AssignmentStage("bad")); err == nil {
		t.Fatal("invalid stage accepted")
	}

	if !DirectionHigher.IsBetter(1) || DirectionHigher.IsBetter(-1) {
		t.Fatal("DirectionHigher.IsBetter failed")
	}
	if !DirectionLower.IsBetter(-1) || DirectionLower.IsBetter(1) {
		t.Fatal("DirectionLower.IsBetter failed")
	}

	if AnalysisAA.SnapshotStage() != SnapshotAA || AnalysisLook1.SnapshotStage() != SnapshotLook1 || AnalysisLook2.SnapshotStage() != SnapshotLook2 || AnalysisStage("x").SnapshotStage() != "" {
		t.Fatal("AnalysisStage.SnapshotStage failed")
	}
	if !SnapshotPlanning.Valid() || !SnapshotAA.Valid() || !SnapshotLook1.Valid() || !SnapshotLook2.Valid() || SnapshotStage("x").Valid() {
		t.Fatal("SnapshotStage.Valid failed")
	}

	for _, tc := range []struct {
		s    string
		want DurationDays
	}{{"7", Duration7}, {"14", Duration14}, {"21", Duration21}} {
		if got, err := ParseDurationDays(tc.s); err != nil || got != tc.want {
			t.Fatalf("ParseDurationDays(%q) = %v, %v", tc.s, got, err)
		}
	}
	if _, err := ParseDurationDays("10"); err == nil {
		t.Fatal("invalid duration accepted")
	}
	if st, err := ParseAssignmentStage("aa"); err != nil || st != StageAA {
		t.Fatalf("ParseAssignmentStage(aa) = %q, %v", st, err)
	}
	if _, err := ParseAssignmentStage("look1"); err == nil {
		t.Fatal("invalid assignment stage accepted")
	}
}

func TestGroupAndSQLValidation(t *testing.T) {
	salt := Salt("00000000000000000000000000000000")
	if _, err := Group(salt, StageAB, "  ", 2); err == nil {
		t.Fatal("empty user accepted")
	}
	if _, err := Group(salt, StageAB, "u1", 1); err == nil {
		t.Fatal("groups < 2 accepted")
	}
	if _, err := Group(salt, AssignmentStage("bad"), "u1", 2); err == nil {
		t.Fatal("bad stage accepted")
	}
	p := sampleDraft(time.Now()).Plan()
	p.Salt = salt
	if _, err := GroupSQL(p, AssignmentStage("bad")); err == nil {
		t.Fatal("GroupSQL accepted bad stage")
	}
	if q, err := AssignmentSQL(p, "users", StageAB); err != nil || !strings.Contains(q, `FROM "users"`) {
		t.Fatalf("AssignmentSQL failed: %q %v", q, err)
	}
	if _, err := AssignmentSQL(p, "users", AssignmentStage("bad")); err == nil {
		t.Fatal("AssignmentSQL accepted bad stage")
	}
	if _, err := AssignmentSQL(p, TableName("foo; DROP TABLE hist"), StageAB); err == nil {
		t.Fatal("SQL injection")
	}
}

func TestGroupWeights(t *testing.T) {
	for _, n := range []int{2, 3, 7, 100, 9999, 10000} {
		counts := make([]int, n)
		for b := 0; b < 10000; b++ {
			counts[b*n/10000]++
		}
		for g, c := range counts {
			closeTo(t, GroupWeight(GroupID(g), n), float64(c)/10000)
		}
	}
	if GroupWithSalt("salt", "user", 3) != GroupWithSalt("salt", "user", 3) {
		t.Fatal("unstable")
	}
}

func hist(n int) []byte {
	var b strings.Builder
	b.WriteString("user_id,metric\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "u%06d,%d\n", i, i%19)
	}
	return []byte(b.String())
}

func histCUPED(n int) []byte {
	var b strings.Builder
	b.WriteString("user_id,metric,pre_metric\n")
	for i := 0; i < n; i++ {
		x := float64(i % 19)
		noise := float64((i*7)%5-2) * 0.25
		y := 1.5*x + 2.0 + noise
		fmt.Fprintf(&b, "u%06d,%.4f,%.4f\n", i, y, x)
	}
	return []byte(b.String())
}

func sampleDraft(now time.Time) Draft {
	return Draft{
		ID:              "test",
		Metric:          "revenue",
		Population:      "all assigned users",
		MetricType:      MetricMean,
		Direction:       DirectionHigher,
		Groups:          3,
		Start:           now.Add(24 * time.Hour),
		ComparisonMode:  CompareAll,
		Database:        "/tmp/test.duckdb",
		HistoricalTable: "hist",
		HistoricalEnd:   now.Add(-24 * time.Hour),
		ObservedTable:   "observed",
		TargetMDE:       .5,
	}
}

func mockQuery(_ string, q string) ([]byte, error) {
	if strings.Contains(q, "duration_days = 7 ") {
		return hist(7000), nil
	}
	if strings.Contains(q, "duration_days = 14 ") {
		return hist(14000), nil
	}
	if strings.Contains(q, "duration_days = 21 ") {
		return hist(21000), nil
	}
	return nil, fmt.Errorf("unexpected query: %s", q)
}

func mockCUPEDQuery(_ string, q string) ([]byte, error) {
	if !strings.Contains(q, "pre_metric") {
		return nil, fmt.Errorf("expected pre_metric in CUPED query: %s", q)
	}
	if strings.Contains(q, "duration_days = 7 ") {
		return histCUPED(7000), nil
	}
	if strings.Contains(q, "duration_days = 14 ") {
		return histCUPED(14000), nil
	}
	if strings.Contains(q, "duration_days = 21 ") {
		return histCUPED(21000), nil
	}
	return nil, fmt.Errorf("unexpected query: %s", q)
}

func TestPlanValidationBranches(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	base := sampleDraft(now).Plan()

	mutate := func(name string, fn func(*Plan)) {
		t.Helper()
		p := base
		fn(&p)
		if err := p.Validate(); err == nil {
			t.Fatalf("expected Plan.Validate error for %s", name)
		}
	}
	mutate("empty metric", func(p *Plan) { p.Metric = "   " })
	mutate("bad id", func(p *Plan) { p.ID = "a/b" })
	mutate("groups < 2", func(p *Plan) { p.Groups = 1 })
	mutate("minN < 30", func(p *Plan) { p.MinN = 10 })
	mutate("bad metric_type", func(p *Plan) { p.MetricType = "ratio" })
	mutate("bad direction", func(p *Plan) { p.Direction = "sideways" })
	mutate("bad comparison_mode", func(p *Plan) { p.ComparisonMode = "pair" })
	mutate("all > 200", func(p *Plan) { p.ComparisonMode = CompareAll; p.Groups = 201 })
	mutate("bad look schedule", func(p *Plan) { p.Look1Days = 1 })
	mutate("relative db", func(p *Plan) { p.Database = "rel.duckdb" })
	mutate("same tables", func(p *Plan) { p.ObservedTable = p.HistoricalTable })
	mutate("historical_end after start", func(p *Plan) { p.HistoricalEnd = p.Start })
	mutate("negative target_mde", func(p *Plan) { p.TargetMDE = -1 })
}

func TestDuckHelpers(t *testing.T) {
	dir := t.TempDir()
	if err := validateDB("relative.duckdb"); err == nil {
		t.Fatal("relative db accepted")
	}
	if err := validateDB(filepath.Join(dir, "missing.duckdb")); err == nil {
		t.Fatal("missing db accepted")
	}
	if err := validateDB(dir); err == nil {
		t.Fatal("directory db accepted")
	}
	regFile := filepath.Join(dir, "ok.duckdb")
	if err := os.WriteFile(regFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateDB(regFile); err != nil {
		t.Fatalf("regular file rejected: %v", err)
	}

	buf := limitedBuffer{limit: 4}
	if _, err := buf.Write([]byte("ab")); err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Write([]byte("cde")); err == nil {
		t.Fatal("limitedBuffer did not enforce limit")
	}

	p := sampleDraft(time.Now()).Plan()
	p.Salt = "00000000000000000000000000000000"
	if _, err := SnapshotSQL(p, SnapshotStage("bad"), 7); err == nil {
		t.Fatal("bad snapshot stage accepted")
	}
	q, err := SnapshotSQL(p, SnapshotLook1, 4)
	if err != nil || !strings.Contains(q, "actual_group") || !strings.Contains(q, "expected_group") {
		t.Fatalf("unexpected look1 SQL: %q %v", q, err)
	}

	// historicalMoments error branches
	for _, csvData := range []string{
		"bad,header\nu1,1\n",
		"user_id,metric\n ,1\n",
		"user_id,metric\nu1,1\nu1,2\n",
		"user_id,metric\nu1,NaN\n",
		"user_id,metric\nu1,5\nu2,5\n",
	} {
		if _, err := historicalMoments([]byte(csvData), MetricMean, false); err == nil {
			t.Fatalf("bad historical CSV accepted: %q", csvData)
		}
	}
	if _, err := historicalMoments([]byte("user_id,metric\nu1,2\nu2,0\n"), MetricBinary, false); err == nil {
		t.Fatal("non-binary historical metric accepted")
	}
	if _, err := historicalMoments([]byte("user_id,metric,pre_metric\nu1,1,NaN\nu2,2,1\n"), MetricMean, true); err == nil {
		t.Fatal("invalid pre_metric accepted")
	}
}

func TestCandidatesAndRegisterErrors(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}

	dFutureHist := sampleDraft(now)
	dFutureHist.HistoricalEnd = now.Add(time.Hour)
	if _, err := s.Candidates(dFutureHist); err == nil {
		t.Fatal("future historical_end accepted")
	}

	dPastStart := sampleDraft(now)
	dPastStart.Start = now.Add(-time.Hour)
	dPastStart.HistoricalEnd = now.Add(-48 * time.Hour)
	if _, err := s.Candidates(dPastStart); err == nil {
		t.Fatal("past start accepted")
	}

	// Small sample -> RegisterDraft rejects min expected < 30
	sSmall := Store{
		Dir: t.TempDir(),
		Now: func() time.Time { return now },
		Query: func(_, _ string) ([]byte, error) {
			return hist(30), nil // 30 / 3 groups = 10 < 30
		},
	}
	d := sampleDraft(now)
	cs, err := sSmall.Candidates(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sSmall.RegisterDraft(d, cs, Duration7, true); err == nil {
		t.Fatal("expected rejection when projected group size < 30")
	}
	if _, err := sSmall.RegisterDraft(d, cs, DurationDays(10), true); err == nil {
		t.Fatal("expected rejection for invalid duration")
	}

	// Perfect linear correlation -> zero CUPED variance rejected
	sZeroVar := Store{
		Dir: t.TempDir(),
		Now: func() time.Time { return now },
		Query: func(_, _ string) ([]byte, error) {
			return []byte("user_id,metric,pre_metric\nu1,2,1\nu2,4,2\nu3,6,3\nu4,8,4\nu5,10,5\nu6,12,6\n"), nil
		},
	}
	dCUPED := sampleDraft(now)
	dCUPED.UseCUPED = true
	if _, err := sZeroVar.Candidates(dCUPED); err == nil {
		t.Fatal("zero CUPED-adjusted variance accepted")
	}
}

func TestPlanAndWorkflow(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}
	d := sampleDraft(now)
	d.Start = d.Start.Add(30 * time.Second)
	cs, err := s.Candidates(d)
	if err != nil {
		t.Fatal(err)
	}
	if !(cs[0].MDE > cs[1].MDE && cs[1].MDE > cs[2].MDE) {
		t.Fatal(cs)
	}
	if _, err = s.RegisterDraft(d, cs, Duration14, false); err == nil {
		t.Fatal("registered without consent")
	}
	st, err := s.RegisterDraft(d, cs, Duration14, true)
	if err != nil {
		t.Fatal(err)
	}
	if st.Plan.Look1Days != 7 || st.Plan.Look2Days != Duration14 || !st.Plan.DailyValuesRequired {
		t.Fatal(st.Plan)
	}
	if _, err = s.RegisterDraft(d, cs, Duration14, true); err == nil {
		t.Fatal("duplicate registration")
	}
	st.Plan.Salt = "00000000000000000000000000000000"
	st.PlanSHA = PlanHash(st.Plan)
	if err = s.Save(st); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Run(st.Plan.ID, AnalysisLook1, st.Plan.Cut(Look1), hist(14000)); err == nil {
		t.Fatal("AA bypass")
	}
	r, err := s.RunDuck(st.Plan.ID, AnalysisAA, st.Plan.HistoricalEnd)
	if err != nil || r.Outcome != OutcomeAAPassed || r.Daily != nil || r.DailyAnalysis != nil {
		t.Fatalf("AA: %+v %v", r, err)
	}
	// AA after start rejected on fresh registered state
	if _, _, err = st.Next(st.Plan.Start); err == nil {
		t.Fatal("AA allowed after start")
	}
	checkEarly := func(st State, look LookNumber, label string) {
		t.Helper()
		cut := st.Plan.Cut(look)
		_, _, err := st.Next(cut.Add(-time.Second))
		want := cut.Local().Format("2006年1月2日 15:04:05 (UTC-07:00)")
		if err == nil || !strings.Contains(err.Error(), label) || !strings.Contains(err.Error(), want) {
			t.Errorf("early call should name %s and time %s: %v", label, want, err)
		}
	}
	fresh, _ := s.Load(st.Plan.ID)
	checkEarly(fresh, Look1, "中間判定")
	// Missed look1 window
	if _, _, err = fresh.Next(st.Plan.Cut(Look2)); err == nil {
		t.Fatal("missed look1 window allowed")
	}
	observed := func(n int, stage AnalysisStage) []byte {
		var b strings.Builder
		b.WriteString("user_id,metric,actual_group,expected_group,daily_values\n")
		for i := 0; i < n; i++ {
			id := UserID(fmt.Sprintf("u%06d", i))
			g, _ := Group(st.Plan.Salt, StageAB, id, 3)
			value := i % 19
			if i >= 7000 {
				value += int(g) * 5
			}
			fmt.Fprintf(&b, "%s,%d,%d,%d,%s\n", id, value, g, g, singleDayCSV(st.Plan, stage, i >= 7000, float64(value)))
		}
		return []byte(b.String())
	}
	now = st.Plan.Cut(Look1)
	r, err = s.Run(st.Plan.ID, AnalysisLook1, now, observed(7000, AnalysisLook1))
	if err != nil || r.Outcome != OutcomeContinue || r.BestGroup != nil || len(r.Daily) != 7 {
		t.Fatalf("look1: %+v %v", r, err)
	}
	// PublicStatus strips FirstIDs
	pub, err := s.PublicStatus(st.Plan.ID)
	if err != nil || len(pub.FirstIDs) != 0 || pub.FirstDailySHA != "" {
		t.Fatalf("PublicStatus leaked FirstIDs: %+v %v", pub.FirstIDs, err)
	}
	// Early look2 rejected
	fresh, _ = s.Load(st.Plan.ID)
	checkEarly(fresh, Look2, "最終判定")
	fresh.FirstDailySHA = ""
	if fresh.ValidateState() == nil {
		t.Fatal("missing first-look daily digest accepted")
	}
	if _, err = s.Run(st.Plan.ID, AnalysisLook1, now, observed(7000, AnalysisLook1)); err == nil {
		t.Fatal("repeated first look")
	}
	now = st.Plan.Cut(Look2)
	if _, err = s.Run(st.Plan.ID, AnalysisLook2, now, observed(6000, AnalysisLook2)); err == nil {
		t.Fatal("missing cumulative users")
	}
	full := observed(14000, AnalysisLook2)
	changed := strings.Replace(string(full), `"[1,0,`, `"[0,1,`, 1)
	if _, err = s.Run(st.Plan.ID, AnalysisLook2, now, []byte(changed)); err == nil || !strings.Contains(err.Error(), "中間判定") {
		t.Fatalf("expected an error for rewritten daily history: %v", err)
	}
	r, err = s.Run(st.Plan.ID, AnalysisLook2, now, full)
	if err != nil || r.Outcome != OutcomeComplete || r.BestGroup == nil || *r.BestGroup != 2 || len(r.Daily) != 14 {
		t.Fatalf("look2: %+v %v", r, err)
	}
	if _, err = s.Run(st.Plan.ID, AnalysisLook2, now, full); err == nil {
		t.Fatal("third look")
	}
	fresh, err = s.Load(st.Plan.ID)
	if err != nil || len(fresh.Reports) != 3 || fresh.FirstDailySHA != "" {
		t.Fatal(err)
	}
	closeTo(t, fresh.Reports[1].Alpha, st.Plan.Sequential.InterimAlpha)
	closeTo(t, fresh.Reports[2].Alpha, st.Plan.Sequential.FinalAlpha)
}

func TestStateIntegrityAndValidation(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	if s.NowUTC().IsZero() {
		t.Fatal("NowUTC returned zero")
	}

	// Tampered state JSON
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	sNow := Store{Dir: dir, Now: func() time.Time { return now }, Query: mockQuery}
	d := sampleDraft(now)
	cs, _ := sNow.Candidates(d)
	st, err := sNow.RegisterDraft(d, cs, Duration7, true)
	if err != nil {
		t.Fatal(err)
	}
	st.PlanSHA = "tampered"
	raw, _ := json.Marshal(st)
	if err := os.WriteFile(filepath.Join(dir, "test.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := sNow.Load("test"); err == nil {
		t.Fatal("tampered PlanSHA accepted")
	}

	// ValidateState inconsistent & bad order
	bad := State{Status: StatusAAFailed, Reports: []Report{{Stage: AnalysisAA, Outcome: OutcomeAAFailed}}}
	if err := bad.ValidateState(); err != nil {
		t.Fatalf("valid AA_FAILED rejected: %v", err)
	}
	stopped := State{Status: StatusStopped, Reports: []Report{{Stage: AnalysisAA, Outcome: OutcomeAAPassed}, {Stage: AnalysisLook1, Outcome: OutcomeStopped}}}
	if err := stopped.ValidateState(); err != nil {
		t.Fatalf("valid STOPPED rejected: %v", err)
	}
	badOrder := State{Status: StatusStopped, Reports: []Report{{Stage: AnalysisLook1, Outcome: OutcomeAAPassed}, {Stage: AnalysisAA, Outcome: OutcomeStopped}}}
	if err := badOrder.ValidateState(); err == nil {
		t.Fatal("bad report order accepted")
	}
	inconsistent := State{Status: StatusRegistered, Reports: []Report{{Stage: AnalysisAA, Outcome: OutcomeAAPassed}}}
	if err := inconsistent.ValidateState(); err == nil {
		t.Fatal("inconsistent state accepted")
	}
}

func TestLegacyInterimDecisionWaitsForFinalLook(t *testing.T) {
	p := sampleDraft(time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)).Plan()
	p.Groups = 2
	p.Sequential = nil
	cut := p.Cut(Look1)
	final := p.Cut(Look2).Local().Format("2006年1月2日 15:04 (UTC-07:00)")
	for _, delta := range []float64{0, 1} {
		d := Dataset{Groups: make([]stats.BivariateMoments, 2), IDs: make([]string, 200)}
		for i := 0; i < 100; i++ {
			d.Groups[0].Add(float64(i%2), 0)
			d.Groups[1].Add(float64(i%2)+delta, 0)
		}
		r, err := Analyze(p, d, AnalysisLook1, cut, cut)
		closeTo(t, r.Alpha, .025)
		if err != nil || r.Outcome != OutcomeContinue || r.BestGroup != nil || len(r.Comparisons) != 1 ||
			r.Comparisons[0].Significant != (delta > 0) || slices.Contains(r.BetterThanControl, GroupID(1)) != (delta > 0) {
			t.Fatalf("delta=%g: %+v %v", delta, r, err)
		}
		for _, want := range []string{"中間判定", "途中まで", "採用", "保留", "継続", "最終判定", final} {
			if !strings.Contains(r.Reason, want) {
				t.Errorf("delta=%g: expected %q in %q", delta, want, r.Reason)
				break
			}
		}
	}
}

func TestFinalDecision(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		events    []int
		direction Direction
		best      GroupID
		want      []string
	}{
		{"inconclusive", []int{20, 21}, DirectionHigher, -1, []string{"有意差", "勝者を確定できません", "同等とは限りません"}},
		{"control wins", []int{20, 70}, DirectionLower, 0, []string{"勝者はグループ0", "現行版"}},
		{"variant wins", []int{20, 70}, DirectionHigher, 1, []string{"勝者はグループ1", "変更版"}},
		{"two groups beat control", []int{20, 70, 70}, DirectionHigher, -1, []string{"他のすべて", "勝者を確定できません", "同等とは限りません"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := sampleDraft(now)
			draft.Groups, draft.MetricType, draft.Direction = len(tc.events), MetricBinary, tc.direction
			p := draft.Plan()
			d := Dataset{Groups: make([]stats.BivariateMoments, p.Groups), IDs: make([]string, 100*p.Groups)}
			for g, n := range tc.events {
				for i := 0; i < 100; i++ {
					y := 0.0
					if i < n {
						y = 1
					}
					d.Groups[g].Add(y, 0)
				}
			}
			r, err := Analyze(p, d, AnalysisLook2, now, now)
			best := GroupID(-1)
			if r.BestGroup != nil {
				best = *r.BestGroup
			}
			if err != nil || r.Outcome != OutcomeComplete || best != tc.best {
				t.Fatalf("unexpected final result: %+v %v", r, err)
			}
			for _, want := range tc.want {
				if !strings.Contains(r.Reason, want) {
					t.Errorf("expected %q in %q", want, r.Reason)
				}
			}
		})
	}
}

func TestAnalyzeRetentionWithSalesGuardrail(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	draft := sampleDraft(now)
	draft.Groups = 2
	p := draft.Plan()
	p.MetricType = MetricBinary
	p.Direction = DirectionHigher
	p.SalesGuardrail = &SalesGuardrail{MaxDeclinePercent: 2.5}
	d := Dataset{Groups: make([]stats.BivariateMoments, 2), IDs: make([]string, 200)}
	for i := 0; i < 100; i++ {
		x, y := 0.0, 0.0
		if i < 20 {
			x = 1
		}
		if i < 70 {
			y = 1
		}
		d.Groups[0].Add(x, 0)
		d.Groups[1].Add(y, 0)
	}
	r, err := Analyze(p, d, AnalysisLook2, now, now)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.BetterThanControl, []GroupID{1}) || r.BestGroup != nil ||
		r.SalesGuardrail == nil || r.SalesGuardrail.MaxDeclinePercent != 2.5 ||
		!strings.Contains(r.Reason, "売上ガードレールの確認待ち") || !strings.Contains(r.Reason, "保留") {
		t.Fatalf("retain the primary result and defer the adoption decision: %+v", r)
	}
}

func TestAnalyzeBinaryControlDirectionAndAAFail(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	draft := sampleDraft(now)
	draft.ComparisonMode = CompareControl
	p := draft.Plan()
	p.Direction = DirectionLower

	// Control mode with 3 groups: group 1 better (lower), group 2 worse (higher), no BestGroup
	d := Dataset{Groups: make([]stats.BivariateMoments, 3), IDs: make([]string, 300)}
	for i := 0; i < 100; i++ {
		d.Groups[0].Add(10+float64(i%3), 0)
		d.Groups[1].Add(5+float64(i%3), 0)
		d.Groups[2].Add(15+float64(i%3), 0)
	}
	r, err := Analyze(p, d, AnalysisLook2, now, now)
	if err != nil || r.Outcome != OutcomeComplete || r.BestGroup != nil {
		t.Fatalf("control mode look2: %+v %v", r, err)
	}
	if len(r.BetterThanControl) != 1 || r.BetterThanControl[0] != 1 || len(r.WorseThanControl) != 1 || r.WorseThanControl[0] != 2 {
		t.Fatalf("unexpected control results: better=%v worse=%v", r.BetterThanControl, r.WorseThanControl)
	}

	if !strings.Contains(r.Reason, "現行版と各変更版") || !strings.Contains(r.Reason, "勝者を確定できません") {
		t.Errorf("expected an explanation of the control-only comparisons: %q", r.Reason)
	}

	// AA with significant difference -> AA_FAILED
	rAA, err := Analyze(p, d, AnalysisAA, now, now)
	if err != nil || rAA.Outcome != OutcomeAAFailed {
		t.Fatalf("expected AA_FAILED, got %+v %v", rAA, err)
	}

	// Binary metric with < 10 events rejected
	pBin := p
	pBin.MetricType = MetricBinary
	dBin := Dataset{Groups: make([]stats.BivariateMoments, 3), IDs: make([]string, 150)}
	for i := 0; i < 50; i++ {
		v := 0.0
		if i < 5 {
			v = 1.0
		}
		dBin.Groups[0].Add(v, 0)
		dBin.Groups[1].Add(v, 0)
		dBin.Groups[2].Add(v, 0)
	}
	if _, err := Analyze(pBin, dBin, AnalysisLook1, now, now); err == nil {
		t.Fatal("binary with < 10 events accepted")
	}

	// Sample size below MinN rejected
	dSmall := Dataset{Groups: make([]stats.BivariateMoments, 3), IDs: make([]string, 30)}
	for i := 0; i < 10; i++ {
		dSmall.Groups[0].Add(float64(i), 0)
		dSmall.Groups[1].Add(float64(i), 0)
		dSmall.Groups[2].Add(float64(i), 0)
	}
	if _, err := Analyze(p, dSmall, AnalysisLook1, now, now); err == nil {
		t.Fatal("sample size < MinN accepted")
	}

	// Expected count < 5 rejected
	dTiny := Dataset{Groups: make([]stats.BivariateMoments, 3), IDs: make([]string, 9)}
	if _, err := Analyze(p, dTiny, AnalysisLook1, now, now); err == nil {
		t.Fatal("expected count < 5 accepted")
	}
}

func TestCUPEDWorkflowEndToEnd(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockCUPEDQuery}
	d := sampleDraft(now)
	d.ID = "cuped-exp"
	d.Groups = 2
	d.ComparisonMode = CompareControl
	d.UseCUPED = true

	cs, err := s.Candidates(d)
	if err != nil {
		t.Fatal(err)
	}
	if cs[0].CUPEDVarianceReduction == nil || *cs[0].CUPEDVarianceReduction < 90 {
		t.Fatalf("expected high CUPED variance reduction in planning, got %+v", cs[0])
	}

	dNoCUPED := d
	dNoCUPED.ID = "plain-exp"
	dNoCUPED.UseCUPED = false
	sPlain := Store{
		Dir: t.TempDir(),
		Now: func() time.Time { return now },
		Query: func(db, q string) ([]byte, error) {
			raw, err := mockCUPEDQuery(db, q+" pre_metric")
			if err != nil {
				return nil, err
			}
			var out strings.Builder
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				parts := strings.Split(line, ",")
				out.WriteString(parts[0] + "," + parts[1] + "\n")
			}
			return []byte(out.String()), nil
		},
	}
	csPlain, err := sPlain.Candidates(dNoCUPED)
	if err != nil {
		t.Fatal(err)
	}
	if !(cs[0].MDE < csPlain[0].MDE*0.3) {
		t.Fatalf("expected CUPED MDE (%g) << plain MDE (%g)", cs[0].MDE, csPlain[0].MDE)
	}

	st, err := s.RegisterDraft(d, cs, Duration7, true)
	if err != nil {
		t.Fatal(err)
	}
	st.Plan.Salt = "00000000000000000000000000000000"
	st.PlanSHA = PlanHash(st.Plan)
	if err = s.Save(st); err != nil {
		t.Fatal(err)
	}

	r, err := s.RunDuck(st.Plan.ID, AnalysisAA, st.Plan.HistoricalEnd)
	if err != nil || r.Outcome != OutcomeAAPassed || r.CUPED == nil {
		t.Fatalf("CUPED AA: %+v %v", r, err)
	}
	if r.CUPED.VarianceReduction < 0.9 {
		t.Fatalf("expected AA variance reduction > 0.9, got %+v", r.CUPED)
	}

	observed := func(n int, stage AnalysisStage) []byte {
		var b strings.Builder
		b.WriteString("user_id,metric,pre_metric,actual_group,expected_group,daily_values\n")
		for i := 0; i < n; i++ {
			id := UserID(fmt.Sprintf("u%06d", i))
			g, _ := Group(st.Plan.Salt, StageAB, id, 2)
			x := float64(i % 19)
			noise := float64((i*7)%5-2) * 0.25
			y := 1.5*x + 2.0 + noise
			if i >= 3500 {
				y += float64(g) * 0.25
			}
			fmt.Fprintf(&b, "%s,%.4f,%.4f,%d,%d,%s\n", id, y, x, g, g, singleDayCSV(st.Plan, stage, i >= 3500, y))
		}
		return []byte(b.String())
	}

	now = st.Plan.Cut(Look1)
	s.Query = func(_, _ string) ([]byte, error) { return observed(3500, AnalysisLook1), nil }
	r, err = s.RunDuck(st.Plan.ID, AnalysisLook1, now)
	if err != nil || r.Outcome != OutcomeContinue || r.CUPED == nil {
		t.Fatalf("CUPED look1: %+v %v", r, err)
	}
	if len(r.Daily) != st.Plan.Look1Days || !slices.Equal(r.Means, r.Daily[0].Means) {
		t.Fatalf("daily values must be unadjusted: %+v", r.Daily)
	}

	now = st.Plan.Cut(Look2)
	s.Query = func(_, _ string) ([]byte, error) { return observed(7000, AnalysisLook2), nil }
	r, err = s.RunDuck(st.Plan.ID, AnalysisLook2, now)
	if err != nil || r.Outcome != OutcomeComplete || r.CUPED == nil || r.BestGroup == nil || *r.BestGroup != 1 {
		t.Fatalf("CUPED look2: %+v %v", r, err)
	}
	if len(r.CUPED.AdjustedMeans) != 2 {
		t.Fatalf("expected 2 adjusted means, got %+v", r.CUPED.AdjustedMeans)
	}
	closeTo(t, r.Comparisons[0].Difference, r.CUPED.AdjustedMeans[1]-r.CUPED.AdjustedMeans[0])
	for _, want := range []string{"勝者はグループ1", "CUPED", "調整後", "cuped.adjusted_means", "difference_b_minus_a", "variance_reduction", "0.03", "3%"} {
		if !strings.Contains(r.Reason, want) {
			t.Errorf("expected %q in %q", want, r.Reason)
		}
	}
	if math.Abs(r.CUPED.Theta-1.5) > 1e-3 {
		t.Fatalf("expected theta near 1.5, got %g", r.CUPED.Theta)
	}
}

func TestDataValidation(t *testing.T) {
	p := sampleDraft(time.Now()).Plan()
	p.Salt = "00000000000000000000000000000000"
	g, _ := Group(p.Salt, StageAB, "u", p.Groups)
	for _, b := range []string{
		string([]byte{0xff, 0xfe}),
		"wrong,col\nu,1\n",
		"user_id,metric,bogus\nu,1,0\n",
		"user_id,metric\n",
		"user_id,metric\nu,NaN\n",
		"user_id,metric\nu,1\nu,2\n",
	} {
		if _, err := ReadData([]byte(b), p, AnalysisAA); err == nil {
			t.Fatalf("bad data accepted: %q", b)
		}
	}
	if _, err := ReadData([]byte("user_id,metric\nu,1\n"), p, AnalysisStage("bad")); err == nil {
		t.Fatal("bad stage accepted")
	}
	b := fmt.Sprintf("user_id,metric,actual_group\nu,1,%d\n", (int(g)+1)%3)
	if _, err := ReadData([]byte(b), p, AnalysisLook1); err == nil {
		t.Fatal("assignment mismatch accepted")
	}
	bExp := fmt.Sprintf("user_id,metric,actual_group,expected_group\nu,1,%d,%d\n", g, (int(g)+1)%3)
	if _, err := ReadData([]byte(bExp), p, AnalysisLook1); err == nil {
		t.Fatal("SQL/Go expected_group mismatch accepted")
	}
	pCUPED := p
	pCUPED.UseCUPED = true
	if _, err := ReadData([]byte("user_id,metric,pre_metric\nu,1,NaN\n"), pCUPED, AnalysisAA); err == nil {
		t.Fatal("invalid pre_metric accepted")
	}
}

func TestSRMStopsBeforeEffect(t *testing.T) {
	p := sampleDraft(time.Now()).Plan()
	d := Dataset{Groups: make([]stats.BivariateMoments, 3), IDs: make([]string, 1000)}
	d.Daily = []DailyPoint{{Day: 1, Counts: []int{1000, 0, 0}, Means: []float64{.5, 0, 0}}}
	for i := 0; i < 1000; i++ {
		d.Groups[0].Add(float64(i%2), 0)
	}
	r, err := Analyze(p, d, AnalysisLook1, time.Now(), time.Now())
	if err != nil || r.Outcome != OutcomeStopped || len(r.Comparisons) != 0 || len(r.Daily) != 0 || r.DailyAnalysis != nil || !strings.Contains(r.Reason, "SRM") || strings.Contains(r.Reason, "継続") {
		t.Fatalf("%+v %v", r, err)
	}
	rAA, err := Analyze(p, d, AnalysisAA, time.Now(), time.Now())
	if err != nil || rAA.Outcome != OutcomeAAFailed {
		t.Fatalf("AA SRM: %+v %v", rAA, err)
	}
}

func TestDuckDBIntegration(t *testing.T) {
	cli, err := exec.LookPath("duckdb")
	if err != nil {
		t.Skip("DuckDB CLI not installed")
	}
	db := filepath.Join(t.TempDir(), "test.duckdb")
	cmd := exec.Command(cli, db, "-c", `CREATE TABLE users AS SELECT 'u'||i::VARCHAR AS user_id FROM range(1000) t(i);`)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v", b, err)
	}
	p := sampleDraft(time.Now()).Plan()
	p.Salt = "00000000000000000000000000000000"
	for _, stage := range []AssignmentStage{StageAA, StageAB} {
		q, err := AssignmentSQL(p, TableName("users"), stage)
		if err != nil {
			t.Fatal(err)
		}
		b, err := DuckQuery(db, q)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(lines) != 1001 {
			t.Fatalf("wrong result count %d", len(lines))
		}
		for _, line := range lines[1:] {
			fields := strings.Split(line, ",")
			want, _ := Group(p.Salt, stage, UserID(fields[0]), 3)
			if len(fields) != 2 || fields[1] != fmt.Sprint(want) {
				t.Fatal(line)
			}
		}
	}
}

func TestHistoricalChangeRejected(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}
	d := sampleDraft(now)
	cs, err := s.Candidates(d)
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.RegisterDraft(d, cs, Duration7, true)
	if err != nil {
		t.Fatal(err)
	}
	s.Query = func(_, _ string) ([]byte, error) { return hist(7001), nil }
	if _, err = s.RunDuck(st.Plan.ID, AnalysisAA, st.Plan.HistoricalEnd); err == nil {
		t.Fatal("changed historical snapshot accepted")
	}
}

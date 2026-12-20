package abflow

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/cryptotest"
	"time"

	"abflow/internal/stats"
)

const testBaseSalt Salt = "0123456789abcdef0123456789abcdef"

func TestSeedfinderFreezesProductionAssignment(t *testing.T) {
	cryptotest.SetGlobalRandom(t, 51)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	d := sampleDraft(now)
	d.UseCUPED = true
	history := histCUPED(600)
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now },
		Query: func(_, _ string) ([]byte, error) { return history, nil }}
	cs, err := s.Candidates(d)
	if err != nil {
		t.Fatal(err)
	}
	queries := 0
	s.Query = func(db, query string) ([]byte, error) {
		queries++
		want, _ := SnapshotSQL(d.Plan(), SnapshotPlanning, 14)
		if db != d.Database || query != want {
			t.Fatalf("unexpected snapshot %s", query)
		}
		return history, nil
	}
	if _, err := s.RegisterDraft(d, cs, Duration14, false); err == nil || queries != 0 {
		t.Fatal("searched before confirmation")
	}
	var prepared Plan
	st, err := s.registerDraft(d, cs, Duration14, true, func(p Plan) error {
		prepared = p
		return p.Validate()
	})
	if err != nil {
		t.Fatal(err)
	}
	p := st.Plan
	selection := p.SeedFinder
	legacy := p
	old := *selection
	old.Method = seedMethod
	legacy.SeedFinder = &old
	if err := legacy.Validate(); err != nil {
		t.Fatalf("legacy CUPED plan: %v", err)
	}
	invalid := p
	invalid.UseCUPED = false
	if invalid.validateSeedSelection() == nil {
		t.Fatal("accepted covariate ranking without CUPED")
	}
	if queries != 1 || st.Status != StatusRegistered || len(st.Reports) != 0 || prepared.SeedFinder == nil || PlanHash(prepared) != st.PlanSHA {
		t.Fatalf("selection was not frozen before preparation: %+v (%d queries)", st, queries)
	}
	if selection.Candidates != 200 || selection.Eligible < 1 || selection.Selected < 1 || p.Salt != selection.salt() {
		t.Fatalf("missing selection: %+v", selection)
	}
	if _, err := s.RegisterDraft(d, cs, Duration14, true); err == nil || queries != 1 {
		t.Fatal("re-ran selection for an existing experiment")
	}
	again, err := selectSeed(p, history, selection.BaseSalt)
	if err != nil || *again != *selection {
		t.Fatalf("non-reproducible selection: %+v vs %+v, %v", again, selection, err)
	}

	aaSQL, err := AssignmentSQL(p, "users", StageAA)
	if err != nil {
		t.Fatal(err)
	}
	abSQL, err := AssignmentSQL(p, "users", StageAB)
	if err != nil || aaSQL != abSQL || !strings.Contains(aaSQL, string(p.Salt)+":") {
		t.Fatalf("SQL salt changed between stages: %s / %s / %v", aaSQL, abSQL, err)
	}
	counts := make([]int, p.Groups)
	for i := range 600 {
		id := UserID(fmt.Sprintf("u%06d", i))
		g, err := p.Group(StageAA, id)
		if err != nil {
			t.Fatal(err)
		}
		ab, err := p.Group(StageAB, id)
		if err != nil || ab != g {
			t.Fatalf("%s assigned to %d vs %d: %v", id, g, ab, err)
		}
		counts[ab]++
	}
	if _, err := s.Run(p.ID, AnalysisAA, p.HistoricalEnd, histCUPED(601)); err == nil {
		t.Fatal("changed historical CSV accepted")
	}
	r, err := s.RunDuck(p.ID, AnalysisAA, p.HistoricalEnd)
	if err != nil || r.Outcome != OutcomeAAPassed || queries != 2 || !slices.Equal(r.Counts, counts) || r.CUPED == nil || r.DataSHA != p.HistoricalSHA {
		t.Fatalf("historical check: %+v, %v", r, err)
	}
	saved, err := s.Load(p.ID)
	if err != nil || saved.PlanSHA != st.PlanSHA || *saved.Plan.SeedFinder != *selection || saved.Plan.Salt != p.Salt {
		t.Fatalf("changed selection: %+v, %v", saved, err)
	}
	if _, err := s.RunDuck(p.ID, AnalysisAA, p.HistoricalEnd); err == nil || queries != 2 {
		t.Fatal("re-ran historical check")
	}

	// Even with a recomputed checksum, a substitute salt must not load.
	saved.Plan.Salt = testBaseSalt
	saved.PlanSHA = PlanHash(saved.Plan)
	if err := s.Save(saved); err == nil {
		t.Fatal("allowed an assignment change after registration")
	}
	path, _ := s.path(p.ID)
	if err := saveStateFile(path, saved); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(p.ID); err == nil {
		t.Fatal("accepted a replacement salt")
	}
}

func TestSeedfinderRejectsUnusableSnapshots(t *testing.T) {
	cryptotest.SetGlobalRandom(t, 51)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	var flat strings.Builder
	flat.WriteString("user_id,metric\n")
	for i := range 600 {
		fmt.Fprintf(&flat, "u%d,1\n", i)
	}
	for _, tc := range []struct {
		name     string
		data     []byte
		expected string
	}{
		{"changed", hist(601), "changed since planning"},
		{"duplicate", append(hist(600), []byte("u000001,2\n")...), "duplicate user_id"},
		{"invalid", append(hist(600), []byte("bad,NaN\n")...), "invalid metric"},
		{"zero variance", []byte(flat.String()), "分散"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Store{
				Dir: t.TempDir(), Now: func() time.Time { return now },
				Query: func(_, _ string) ([]byte, error) { return hist(600), nil },
			}
			d := sampleDraft(now)
			cs, err := s.Candidates(d)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name != "changed" {
				cs[0].DataSHA = Digest(tc.data)
			}
			calls := 0
			s.Query = func(_, _ string) ([]byte, error) {
				calls++
				return tc.data, nil
			}
			_, err = s.registerDraft(d, cs, Duration7, true, func(Plan) error {
				t.Fatal("prepared invalid experiment")
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), tc.expected) || calls != 1 {
				t.Fatalf("invalid snapshot: calls=%d, err=%v", calls, err)
			}
			if tc.name == "zero variance" && (!strings.Contains(err.Error(), "200件") || !strings.Contains(err.Error(), "再抽選は行いません")) {
				t.Fatal(err)
			}
			if _, err := s.Load(d.ID); !os.IsNotExist(err) {
				t.Fatalf("unexpected state: %v", err)
			}
		})
	}
}

func TestSeedfinderRanking(t *testing.T) {
	best := SeedSelection{Selected: 8, AllocationChiSquare: 2, MaxAbsT: 1}
	for _, worse := range []SeedSelection{
		{Selected: 1, SignificantPairs: 1},
		{Selected: 1, AllocationChiSquare: 5},
		{Selected: 1, MaxAbsT: 1.5},
		{Selected: 9, AllocationChiSquare: 2, MaxAbsT: 1},
	} {
		if !best.betterThan(worse, 3) || worse.betterThan(best, 3) {
			t.Fatalf("incorrect preference: %+v vs %+v", best, worse)
		}
	}
}

func TestSeedfinderKnownSelection(t *testing.T) {
	// Independent reference: hash the first 15 hexadecimal digits, use
	// probabilities (0.3334, 0.3333, 0.3333), and compute the three t values
	// directly from sample means and variances. Candidate 150 wins with group
	// sizes (198, 204, 198). The next score is 0.31600824851518666.
	p := sampleDraft(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)).Plan()
	got, err := selectSeed(p, hist(600), testBaseSalt)
	if err != nil {
		t.Fatal(err)
	}
	if got.Selected != 150 || got.Eligible != 200 || got.SignificantPairs != 0 || got.salt() != "8e339785414882da6a33c64689bd66b0" {
		t.Fatalf("unexpected selection: %+v", got)
	}
	closeTo(t, got.AllocationChiSquare, 0.12121788063629402)
	closeTo(t, got.MaxAbsT, 0.4810158421316351)
	closeTo(t, got.score(p.Groups), 0.2919851806997531)
}

func TestSeedfinderEligibilityAndResidualDifference(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	d := sampleDraft(now)
	d.Groups, d.MetricType = 2, MetricBinary
	p := d.Plan()
	for _, tc := range []struct {
		n, events [2]int
		want      error
	}{
		{[2]int{180, 20}, [2]int{90, 10}, errSRM},
		{[2]int{31, 29}, [2]int{15, 15}, errMinimumN},
		{[2]int{100, 100}, [2]int{9, 50}, errBinaryCount},
		{[2]int{100, 100}, [2]int{50, 91}, errBinaryCount},
		{[2]int{100, 100}, [2]int{10, 90}, nil},
	} {
		trial := SeedSelection{Selected: 1, BaseSalt: testBaseSalt}
		data := Dataset{Groups: make([]stats.BivariateMoments, 2), IDs: make([]string, tc.n[0]+tc.n[1])}
		var rows []metricRow
		for i := 0; len(rows) < len(data.IDs); i++ {
			id := UserID(fmt.Sprintf("person-%d", i))
			g := GroupWithSalt(string(trial.salt()), id, p.Groups)
			m := &data.Groups[g]
			if m.N == tc.n[g] {
				continue
			}
			var value float64
			if m.N < tc.events[g] {
				value = 1
			}
			rows = append(rows, metricRow{id: id, y: value})
			m.Add(value, 0)
		}
		if err := trial.evaluate(p, rows); err != tc.want {
			t.Fatalf("eligibility: %v, expected %v", err, tc.want)
		}
		if tc.want != nil {
			continue
		}
		if trial.SignificantPairs != 1 || trial.MaxAbsT < 2 {
			t.Fatalf("lost metric imbalance: %+v", trial)
		}
		legacy, err := Analyze(p, data, AnalysisAA, now, now)
		if err != nil || legacy.Outcome != OutcomeAAFailed {
			t.Fatalf("legacy rule changed: %+v %v", legacy, err)
		}
		p.SeedFinder = &trial
		r, err := Analyze(p, data, AnalysisAA, now, now)
		if err != nil || r.Outcome != OutcomeAAPassed || !strings.Contains(r.Reason, "選定") || !strings.Contains(r.Reason, "独立") {
			t.Fatalf("selection used as independent test: %+v %v", r, err)
		}
		out, _ := json.Marshal(r)
		for _, word := range []string{"comparisons", "per_comparison_alpha", "best_group", "better_than_control", "worse_than_control", "勝者", "有意差"} {
			if strings.Contains(string(out), word) {
				t.Errorf("reported %q: %s", word, out)
			}
		}
		ab, err := Analyze(p, data, AnalysisLook1, now, now)
		if err != nil || ab.Outcome != OutcomeComplete || ab.BestGroup == nil || *ab.BestGroup != 1 || ab.Alpha != p.Sequential.InterimAlpha {
			t.Fatalf("changed interim decision: %+v %v", ab, err)
		}
	}
}

func TestSeedfinderMetadataValidation(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: func(_, _ string) ([]byte, error) { return hist(600), nil }}
	d := sampleDraft(now)
	cs, err := s.Candidates(d)
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.RegisterDraft(d, cs, Duration7, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*SeedSelection){
		func(s *SeedSelection) { s.BaseSalt = "invalid" },
		func(s *SeedSelection) { s.Candidates++ },
		func(s *SeedSelection) { s.Eligible = 0 },
		func(s *SeedSelection) { s.Eligible = s.Candidates + 1 },
		func(s *SeedSelection) { s.Selected = 0 },
		func(s *SeedSelection) { s.Selected = s.Candidates + 1 },
		func(s *SeedSelection) { s.SignificantPairs = st.Plan.Pairs() + 1 },
		func(s *SeedSelection) { s.AllocationChiSquare = -1 },
		func(s *SeedSelection) { s.AllocationChiSquare = math.Inf(1) },
		func(s *SeedSelection) { s.AllocationChiSquare = 1000 },
		func(s *SeedSelection) { s.MaxAbsT = math.NaN() },
		func(s *SeedSelection) { s.Method = "unknown" },
		func(s *SeedSelection) { s.TieBreak = "last" },
	} {
		p := st.Plan
		selection := *p.SeedFinder
		change(&selection)
		p.SeedFinder = &selection
		if err := p.Validate(); err == nil || PlanHash(p) == st.PlanSHA {
			t.Fatalf("invalid metadata: %+v", selection)
		}
	}
	p := st.Plan
	p.HistoricalSHA = Digest(hist(601))
	if err := p.Validate(); err == nil {
		t.Fatal("accepted changed planning snapshot")
	}
	p = st.Plan
	p.ID = "other"
	if _, err := s.Register(p); err == nil {
		t.Fatal("accepted preselected seed")
	}
}

func TestSeedfinderBalancesCUPEDCovariate(t *testing.T) {
	d := sampleDraft(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	d.UseCUPED = true
	got, err := selectSeed(d.Plan(), histCUPED(600), testBaseSalt)
	if err != nil {
		t.Fatal(err)
	}
	// histCUPED has the same X as hist's Y, but a different residual.
	if got.Method != seedCovariateMethod || got.Selected != 150 || got.Eligible != 200 {
		t.Fatalf("unexpected selection: %+v", got)
	}
	closeTo(t, got.MaxAbsT, 0.4810158421316351)
}

func TestSeedfinderSmallBinaryRegistration(t *testing.T) {
	cryptotest.SetGlobalRandom(t, 76)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	d := sampleDraft(now)
	d.Metric, d.MetricType, d.Groups, d.UseCUPED = "purchase", MetricBinary, 2, true
	d.TargetMDE = 0
	var history strings.Builder
	history.WriteString("user_id,metric,pre_metric\n")
	for i := range 80 {
		fmt.Fprintf(&history, "u%03d,%d,%d\n", i, i%2, i/2%2)
	}
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now },
		Query: func(_, _ string) ([]byte, error) { return []byte(history.String()), nil }}
	cs, err := s.Candidates(d)
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.RegisterDraft(d, cs, Duration14, true)
	if err != nil {
		t.Fatal(err)
	}
	selection := st.Plan.SeedFinder
	if selection == nil || selection.Method != seedCovariateMethod || selection.Candidates != 200 || st.Plan.Salt != selection.salt() {
		t.Fatalf("unexpected small-sample allocation: %+v", selection)
	}
	r, err := s.RunDuck(d.ID, AnalysisAA, d.HistoricalEnd)
	if err != nil || r.Outcome != OutcomeAAPassed || r.CUPED == nil {
		t.Fatalf("precheck: %+v, %v", r, err)
	}
}

package abflow

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestAutoCUPEDWithDuckDB(t *testing.T) {
	if _, err := exec.LookPath("duckdb"); err != nil {
		t.Skip("DuckDB CLI not installed")
	}
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	d := sampleDraft(now)
	d.Database = filepath.Join(t.TempDir(), "test.duckdb")
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }}
	apply := func(sql string) {
		t.Helper()
		if _, err := runDuck(d.Database, sql); err != nil {
			t.Fatal(err)
		}
	}
	apply(`CREATE TABLE hist AS SELECT d AS duration_days, TIMESTAMPTZ '2026-12-31 00:00:00+00' AS cutoff_at,
 'u'||i AS user_id, i%19 AS metric,
 CASE d WHEN 7 THEN NULL WHEN 14 THEN i%7 ELSE 1 END AS pre_metric
 FROM (VALUES(7),(14),(21)) t(d) CROSS JOIN range(600) u(i);
 CREATE TABLE obs AS SELECT *,0 AS actual_group FROM hist WHERE false;`)
	check := func(want ...bool) []Candidate {
		t.Helper()
		h, o, pre, err := s.SnapshotTables(d.Database)
		if err != nil || len(h) != 1 || len(o) != 1 {
			t.Fatalf("%v %v %v", h, o, err)
		}
		d.HistoricalTable, d.ObservedTable = h[0], o[0]
		cs, err := s.AutoCandidates(d, pre[h[0]] && pre[o[0]])
		if err != nil || len(cs) != len(want) {
			t.Fatalf("%v %v", cs, err)
		}
		for i, c := range cs {
			if (c.CUPEDVarianceReduction != nil) != want[i] {
				t.Fatalf("day %d: %+v", c.Days, c)
			}
		}
		return cs
	}
	cs := check(false, true, false)
	for i, c := range cs {
		d.ID = ExperimentID("test-" + string(rune('a'+i)))
		d.UseCUPED = c.CUPEDVarianceReduction != nil
		st, err := s.RegisterDraft(d, cs, c.Days, true)
		if err != nil {
			t.Fatal(err)
		}
		if st.Plan.UseCUPED != d.UseCUPED || (st.Plan.SeedFinder.Method == seedCovariateMethod) != d.UseCUPED {
			t.Fatal("incorrect assignment")
		}
	}
	apply("UPDATE hist SET pre_metric=metric WHERE duration_days=7")
	check(false, true, false)
	apply("ALTER TABLE obs DROP COLUMN pre_metric")
	check(false, false, false)
	st, err := s.Load("test-b")
	if err != nil || !st.Plan.UseCUPED {
		t.Fatal("registration changed after schema change", err)
	}
	apply("ALTER TABLE hist DROP COLUMN pre_metric")
	if _, err := s.RunDuck(st.Plan.ID, AnalysisAA, st.Plan.HistoricalEnd); err == nil {
		t.Fatal("silently dropped CUPED")
	}
	check(false, false, false)
}

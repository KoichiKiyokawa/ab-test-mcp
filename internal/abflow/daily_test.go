package abflow

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func singleDayCSV(p Plan, stage AnalysisStage, late bool, value float64) string {
	first := 0
	if late {
		first = p.Look1Days
	}
	return fmt.Sprintf(`"[%s%g%s]"`, strings.Repeat("null,", first), value, strings.Repeat(",0", p.snapshotDays(stage)-first-1))
}

func dailyTestPlan() Plan {
	d := sampleDraft(time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC))
	d.Groups = 2
	d.Metric = PurchaseKPI + "（期間中に注文を確定した対象ユーザーの割合）"
	d.MetricType = MetricBinary
	p := d.Plan()
	p.Salt = "00000000000000000000000000000000"
	p.DailyValuesRequired = true
	return p
}

const dailyHeader = "user_id,metric,actual_group,expected_group,daily_values\n"

func dailyRow(p Plan, name string, group GroupID, metric float64, values string) string {
	for i := 0; ; i++ {
		id := UserID(fmt.Sprintf("%s%d", name, i))
		if g, _ := Group(p.Salt, StageAB, id, p.Groups); g == group {
			return fmt.Sprintf("%s,%g,%d,%d,\"%s\"\n", id, metric, g, g, strings.ReplaceAll(values, `"`, `""`))
		}
	}
}

func TestDailyBinaryIncludesLateAssignmentsAndRepeatPurchases(t *testing.T) {
	p := dailyTestPlan()
	b := []byte(dailyHeader +
		dailyRow(p, "repeat", 0, 1, "[1,1,0,0]") +
		dailyRow(p, "single", 0, 1, "[null,1,0,0]") +
		dailyRow(p, "none", 0, 0, "[null,null,0,0]") +
		dailyRow(p, "late", 1, 1, "[null,null,1,0]"))
	d, err := ReadData(b, p, AnalysisLook1)
	if err != nil || len(d.Daily) != 4 || d.SHA != Digest(b) {
		t.Fatalf("daily snapshot: %+v %v", d, err)
	}
	for i, want := range []DailyPoint{
		{1, []int{1, 0}, []float64{1, 0}, []float64{2.0 / 3, 1}},
		{2, []int{2, 0}, []float64{1, 0}, []float64{1.0 / 3, 1}},
		{3, []int{3, 1}, []float64{0, 1}, []float64{2.0 / 3, 0}},
		{4, []int{3, 1}, []float64{0, 0}, []float64{2.0 / 3, 1}},
	} {
		got := d.Daily[i]
		if got.Day != want.Day || !slices.Equal(got.Counts, want.Counts) || !slices.Equal(got.Means, want.Means) || len(got.Without) != p.Groups {
			t.Fatalf("day %d: got %+v, want %+v", i+1, got, want)
		}
		for group, m := range want.Without {
			closeTo(t, got.Without[group], m)
		}
	}
}

func TestDailySalesAllowsFloatingPointRounding(t *testing.T) {
	p := dailyTestPlan()
	p.MetricType, p.Metric = MetricMean, SalesKPI+"（期間中の対象ユーザーごとの売上額）"
	b := []byte(dailyHeader +
		dailyRow(p, "first", 0, .3, "[0.1,0.2,0,0]") +
		dailyRow(p, "second", 0, 3, "[null,0,1,2]"))
	d, err := ReadData(b, p, AnalysisLook1)
	if err != nil || len(d.Daily) != 4 {
		t.Fatalf("daily snapshot: %+v %v", d, err)
	}
	for i, want := range []float64{.1, .1, .5, 1} {
		closeTo(t, d.Daily[i].Means[0], want)
		closeTo(t, d.Daily[i].Without[0], []float64{1.6, 1.55, 1.15, .65}[i])
	}
}

func TestDailyBinaryRatesIgnoreInputOrder(t *testing.T) {
	p := dailyTestPlan()
	var b strings.Builder
	b.WriteString(dailyHeader)
	for g := range p.Groups {
		for i := range 100 {
			event := 0
			if g == 0 && i < 30 || g == 1 && i >= 70 {
				event = 1
			}
			b.WriteString(dailyRow(p, fmt.Sprintf("g%d-u%d-", g, i), GroupID(g), float64(event), fmt.Sprintf("[%d,0,0,0]", event)))
		}
	}
	d, err := ReadData([]byte(b.String()), p, AnalysisLook1)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Analyze(p, d, AnalysisLook1, p.Cut(Look1), p.Cut(Look1))
	if err != nil || r.DailyAnalysis == nil || r.DailyAnalysis.Equal != 4 || r.DailyAnalysis.InfluenceDay != 0 {
		t.Fatalf("equal rates must produce no apparent daily differences: %+v %v", r.DailyAnalysis, err)
	}
	for g := range p.Groups {
		if r.Daily[0].Means[g] != .3 || r.Daily[1].Without[g] != .3 {
			t.Fatalf("expected exactly 30 out of 100 for group %d: %+v", g, r.Daily)
		}
	}
}

func TestDailyCustomKPIWithoutAdditivity(t *testing.T) {
	p := dailyTestPlan()
	for _, tc := range []struct {
		name   string
		kind   MetricType
		metric float64
		values string
	}{
		{"売上の最大値", MetricMean, 1, "[1,1,0,0]"},
		{"2日以上使った人の割合", MetricBinary, 0, "[1,0,0,0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p.MetricType, p.Metric = tc.kind, tc.name
			b := []byte(dailyHeader +
				dailyRow(p, "first", 0, 0, "[0,0,0,0]") +
				dailyRow(p, "second", 1, tc.metric, tc.values))
			d, err := ReadData(b, p, AnalysisLook1)
			if err != nil || len(d.Daily) != 4 || d.Daily[0].Means[1] != 1 {
				t.Fatalf("custom KPI: %+v %v", d.Daily, err)
			}
			for _, day := range d.Daily {
				if day.Without != nil {
					t.Fatalf("unexpected exclusion means: %+v", day)
				}
			}
		})
	}
}

func TestDailyValuesValidation(t *testing.T) {
	p := dailyTestPlan()
	if _, err := ReadData([]byte("user_id,metric,actual_group,expected_group\n"), p, AnalysisLook1); err == nil || !strings.Contains(err.Error(), "daily_values 列") {
		t.Fatalf("missing daily_values column: %v", err)
	}
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"", "4日分"}, {"null", "4日分"}, {"[]", "4日分"},
		{"[0,1,0]", "4日分"}, {"[1,0,0,0,0]", "4日分"},
		{"[false,1,0,0]", "4日分"}, {`["1",0,0,0]`, "4日分"},
		{"[NaN,0,0,0]", "4日分"}, {"[Infinity,1,0,0]", "4日分"},
		{"[1e999,1,0,0]", "4日分"},
		{"[null,null,null,null]", "割付日以降"},
		{"[null,1,null,0]", "3日目"}, {"[0,1,0,null]", "4日目"},
		{"[-1,1,0,0]", "1日目"}, {"[0,0.5,1,0]", "2日目"},
		{"[0,0,0,0]", "metric"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			_, err := ReadData([]byte(dailyHeader+dailyRow(p, "private", 0, 1, tc.raw)), p, AnalysisLook1)
			if err == nil || !strings.Contains(err.Error(), "2行目の daily_values") || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
				t.Fatalf("expected %q without user identifiers: %v", tc.want, err)
			}
		})
	}
	for _, kpi := range builtInKPIs() {
		p.Metric, p.MetricType = kpi.Name+"（"+kpi.Definition+"）", kpi.MetricType
		_, err := ReadData([]byte(dailyHeader+dailyRow(p, "private", 0, 0, "[0,1,0,0]")), p, AnalysisLook1)
		if err == nil || !strings.Contains(err.Error(), "metric") {
			t.Fatalf("%s: expected metric mismatch: %v", kpi.Name, err)
		}
	}
}

func TestDailyFirstLookConsistency(t *testing.T) {
	p := dailyTestPlan()
	read := func(stage AnalysisStage, rows string) string {
		t.Helper()
		d, err := ReadData([]byte(dailyHeader+rows), p, stage)
		if err != nil {
			t.Fatal(err)
		}
		return d.firstDailySHA
	}
	want := read(AnalysisLook1,
		dailyRow(p, "first", 0, 1, "[0,1,0,0]")+
			dailyRow(p, "second", 0, 1, "[1,0,0,0]"))
	// Orders and numeric spelling may change, and later assignments are not
	// present in the first snapshot.
	newUser := dailyRow(p, "late", 1, 1, "[null,null,null,null,0,1,0]")
	valid := dailyRow(p, "second", 0, 1, "[1.0,-0.0,0,0,0,0,1]") +
		dailyRow(p, "first", 0, 1, "[0,1,0,0,1,0,0]")
	if got := read(AnalysisLook2, newUser+valid); got != want {
		t.Fatalf("same first look: got %q, want %q", got, want)
	}
	swapped := dailyRow(p, "first", 0, 1, "[1,0,0,0,0,0,1]") +
		dailyRow(p, "second", 0, 1, "[0,1,0,0,1,0,0]")
	if read(AnalysisLook2, newUser+swapped) == want {
		t.Fatal("accepted swapped user histories with identical group means")
	}
	if read(AnalysisLook2, valid+dailyRow(p, "late", 1, 1, "[null,null,null,0,0,1,0]")) == want {
		t.Fatal("accepted backfilled assignment")
	}
}

func TestDailySnapshotSQL(t *testing.T) {
	p := dailyTestPlan()
	for _, stage := range []SnapshotStage{SnapshotPlanning, SnapshotAA, SnapshotLook1, SnapshotLook2} {
		for _, required := range []bool{true, false} {
			p.DailyValuesRequired = required
			q, err := SnapshotSQL(p, stage, 7)
			want := required && stage.IsObserved()
			if err != nil || strings.Contains(q, "daily_values") != want ||
				want && !strings.Contains(q, "AS expected_group, to_json(daily_values) AS daily_values FROM") {
				t.Errorf("%s required=%t: SQL %q: %v", stage, required, q, err)
			}
		}
	}
}

func TestReadDailySnapshotDuckDB(t *testing.T) {
	if _, err := exec.LookPath("duckdb"); err != nil {
		t.Skip("DuckDB CLI not installed")
	}
	p := dailyTestPlan()
	p.Database = filepath.Join(t.TempDir(), "test.duckdb")
	g, _ := Group(p.Salt, StageAB, "daily", p.Groups)
	_, err := runDuck(p.Database, fmt.Sprintf(`CREATE TABLE observed AS SELECT
		4 AS duration_days, TIMESTAMPTZ '%s' AS cutoff_at, 'daily' AS user_id, 1 AS metric, %d AS actual_group,
		[NULL,1,0,1]::DOUBLE[] AS daily_values`, p.Cut(Look1).Format(time.RFC3339), g))
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	s := Store{Query: func(db, q string) ([]byte, error) {
		reads++
		return DuckQuery(db, q)
	}}
	b, err := s.readSnapshot(p, AnalysisLook1)
	if err != nil || reads != 1 {
		t.Fatalf("one snapshot query expected, got %d: %v", reads, err)
	}
	d, err := ReadData(b, p, AnalysisLook1)
	if err != nil || len(d.Daily) != 4 || d.Daily[0].Counts[g] != 0 || d.Daily[1].Means[g] != 1 || d.Daily[1].Without[g] != 1 {
		t.Fatalf("DuckDB snapshot: %+v %v", d, err)
	}
	if _, err = runDuck(p.Database, `ALTER TABLE observed DROP COLUMN daily_values`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.readSnapshot(p, AnalysisLook1); reads != 2 || err == nil || !strings.Contains(err.Error(), "daily_values 列") || !strings.Contains(err.Error(), "4日分") {
		t.Fatalf("missing column: %v (reads=%d)", err, reads)
	}
}

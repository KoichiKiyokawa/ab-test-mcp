package abflow

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestSyntheticDailyValues(t *testing.T) {
	if _, err := exec.LookPath("duckdb"); err != nil {
		t.Skip("DuckDB CLI not installed")
	}
	p := Plan{
		Start:     time.Date(2027, 3, 12, 16, 30, 0, 0, time.UTC),
		Look1Days: 4, Look2Days: Duration7, Groups: 2, Salt: "0123456789abcdef0123456789abcdef",
		Database: filepath.Join(t.TempDir(), "seed.duckdb"),
	}
	seed := func(args ...string) {
		t.Helper()
		cmd := exec.Command("bash", append([]string{"../../scripts/seed.sh"}, args...)...)
		cmd.Env = append(cmd.Environ(), "TZ=America/New_York")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("seed %v: %v\n%s", args, err, out)
		}
	}
	seed("init", "--out", p.Database, "--users", "1024")
	// Both new tables have daily_values. Simulate an older database for one metric.
	if _, err := runDuck(p.Database, `SELECT daily_values FROM observed;
		ALTER TABLE observed_cvr DROP COLUMN daily_values;`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ kind, table string }{{"mean", "observed"}, {"binary", "observed_cvr"}} {
		t.Run(tc.kind, func(t *testing.T) {
			seed("observed", "--out", p.Database, "--users", "1024", "--days", "7",
				"--start", p.Start.Format(time.RFC3339), "--salt", string(p.Salt),
				"--metric-type", tc.kind, "--table", tc.table)
			checkSyntheticDailyValues(t, p, tc.table, tc.kind, 1024)
		})
	}
	t.Run("sample", func(t *testing.T) {
		p.Database = filepath.Join(t.TempDir(), "sample.duckdb")
		if err := seedSampleObservations(p); err != nil {
			t.Fatal(err)
		}
		checkSyntheticDailyValues(t, p, "observed_cvr", "binary", 7*8000)
	})
}

func checkSyntheticDailyValues(t *testing.T, p Plan, table, kind string, users int) {
	t.Helper()
	group, err := GroupSQL(p, StageAB)
	if err != nil {
		t.Fatal(err)
	}
	invalidMetric := "round(list_sum(daily_values), 2) IS DISTINCT FROM metric"
	if kind == "binary" {
		invalidMetric = `list_max(daily_values) IS DISTINCT FROM metric
			OR len(list_filter(daily_values, lambda x: x NOT IN (0, 1))) > 0`
	}
	_, err = runDuck(p.Database, fmt.Sprintf(`
		CREATE TEMP VIEW snapshots AS
		SELECT *, list_count(daily_values) AS active_days FROM %s;
		SELECT error('invalid daily values for ' || user_id) FROM snapshots
		WHERE typeof(daily_values) <> 'DOUBLE[]' OR len(daily_values) IS DISTINCT FROM duration_days
		   OR active_days = 0 OR list_count(daily_values[-active_days:]) <> active_days
		   OR cutoff_at <> TIMESTAMPTZ '%s' + duration_days * INTERVAL '24 hours'
		   OR actual_group <> %s OR %s;

		CREATE TEMP VIEW interim AS SELECT * FROM snapshots WHERE duration_days = 4;
		CREATE TEMP VIEW complete AS SELECT * FROM snapshots WHERE duration_days = 7;
		SELECT error('inconsistent snapshots for ' || user_id)
		FROM interim i FULL JOIN complete c USING (user_id)
		WHERE c.user_id IS NULL OR (i.user_id IS NULL) <> (list_count(c.daily_values[:4]) = 0)
		   OR (i.user_id IS NOT NULL AND i.daily_values IS DISTINCT FROM c.daily_values[:4]);
		SELECT error('expected late arrivals and repeat purchases') FROM complete
		HAVING count(*) <> %d OR count_if(active_days <= 3) = 0
		    OR count_if(len(list_filter(daily_values, lambda x: x > 0)) > 1) = 0;
	`, table, p.Start.Format(time.RFC3339), group, invalidMetric, users))
	if err != nil {
		t.Fatal(err)
	}
}

package abflow

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func (s Store) RegisterSample(start time.Time) (State, error) {
	if !start.After(s.NowUTC()) {
		return State{}, fmt.Errorf("サンプルの開始時刻を過ぎました。もう一度お試しください")
	}
	dir, err := filepath.Abs(s.Dir)
	if err != nil {
		return State{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return State{}, err
	}
	dir, err = os.MkdirTemp(dir, "sample-")
	if err != nil {
		return State{}, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()

	d := Draft{
		ID:              ExperimentID(filepath.Base(dir)),
		Goal:            "合成データで現行版と変更版の購入率を比べる",
		Metric:          "購入率（期間中に1回以上購入したユーザーの割合）",
		Population:      "シードで生成した対象ユーザー全員（未購入者を含む）",
		MetricType:      MetricBinary,
		Direction:       DirectionHigher,
		Groups:          2,
		Start:           start,
		ComparisonMode:  CompareControl,
		Database:        filepath.Join(dir, "sample.duckdb"),
		HistoricalTable: "historical_cvr",
		HistoricalEnd:   s.NowUTC().Truncate(24 * time.Hour),
		ObservedTable:   "observed_cvr",
	}
	if _, err := runDuck(d.Database, fmt.Sprintf(`CREATE TABLE historical_cvr AS
		SELECT days::INTEGER AS duration_days, TIMESTAMPTZ '%s' AS cutoff_at,
		       'h' || i AS user_id, (hash('sample history', i) %% 1000 < 100)::DOUBLE AS metric
		FROM (VALUES (7), (14), (21)) AS d(days)
		CROSS JOIN range(days * 8000) AS users(i)`, d.HistoricalEnd.Format(time.RFC3339))); err != nil {
		return State{}, err
	}
	candidates, err := s.Candidates(d)
	if err != nil {
		return State{}, err
	}
	st, err := s.registerDraft(d, candidates, Duration7, true, seedSampleObservations)
	keep = err == nil
	return st, err
}

func seedSampleObservations(p Plan) error {
	group, err := GroupSQL(p, StageAB)
	if err != nil {
		return err
	}
	_, err = runDuck(p.Database, fmt.Sprintf(`CREATE TABLE observed_cvr AS
		WITH users AS (
		    SELECT i, 'o' || i AS user_id, i // 8000 AS first_seen_day
		    FROM range(%d * 8000) AS r(i)
		), assigned AS (
		    SELECT *, %s AS actual_group FROM users
		), purchases AS (
		    SELECT *, (hash('sample purchase', i) %% 1000 < 100 + 10 * actual_group)::DOUBLE AS metric
		    FROM assigned
		)
		SELECT days::INTEGER AS duration_days, cutoff_at, user_id, metric, actual_group,
		       -- Buyers convert on arrival and may buy again on subsequent days.
		       list_transform(range(days), lambda day: CASE
		           WHEN day < first_seen_day THEN NULL
		           WHEN day = first_seen_day OR hash('sample repeat', i, day) %% 10 = 0 THEN metric
		           ELSE 0.0 END) AS daily_values
		FROM purchases JOIN (VALUES (%d, TIMESTAMPTZ '%s'), (%d, TIMESTAMPTZ '%s')) AS cuts(days, cutoff_at)
		ON first_seen_day < days`, p.Look2Days, group,
		p.Look1Days, p.Cut(Look1).Format(time.RFC3339Nano), p.Look2Days, p.Cut(Look2).Format(time.RFC3339Nano)))
	return err
}

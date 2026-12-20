package abflow

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"abflow/internal/stats"
)

type Candidate struct {
	Days                   DurationDays `json:"days"`
	FirstDay               int          `json:"first_day"`
	HistoricalN            int          `json:"historical_n"`
	HistoricalEvents       *int         `json:"historical_events,omitempty"`
	MinExpectedN           int          `json:"min_expected_n_per_group"`
	Mean                   float64      `json:"historical_mean"`
	SD                     float64      `json:"historical_sd"`
	MDE                    float64      `json:"mde_absolute"`
	Relative               *float64     `json:"mde_relative_percent,omitempty"`
	CUPEDVarianceReduction *float64     `json:"cuped_variance_reduction_percent,omitempty"`
	DataSHA                string       `json:"data_sha256"`
}

// CheckDuration rejects impossible allocations. The A/A still checks each actual group.
func (p Plan) CheckDuration(c Candidate) error {
	if p.MetricType == MetricBinary {
		if c.HistoricalEvents == nil {
			return fmt.Errorf("事前データの発生人数を確認できません。")
		}
		events := *c.HistoricalEvents
		required := minBinaryCount * p.Groups
		if events < required || c.HistoricalN-events < required {
			return fmt.Errorf("事前データは発生%d人、非発生%d人です。事前A/Aには各群でそれぞれ%d人以上、%d群の合計でそれぞれ%d人以上が必要です。", events, c.HistoricalN-events, minBinaryCount, p.Groups, required)
		}
	}
	if c.MinExpectedN < p.MinN {
		return fmt.Errorf("各群の見込み人数が%d人以上必要です。", p.MinN)
	}
	return nil
}

type Draft struct {
	ID                   ExperimentID   `json:"id"`
	Goal                 string         `json:"goal,omitempty"`
	Metric               string         `json:"metric"`
	Population           string         `json:"population"`
	MetricType           MetricType     `json:"metric_type"`
	Direction            Direction      `json:"direction"`
	Groups               int            `json:"groups"`
	Start                time.Time      `json:"start"`
	ComparisonMode       ComparisonMode `json:"comparison_mode"`
	Database             string         `json:"database"`
	HistoricalTable      TableName      `json:"historical_table"`
	HistoricalEnd        time.Time      `json:"historical_end"`
	ObservedTable        TableName      `json:"observed_table"`
	TargetMDE            float64        `json:"target_mde"`
	NonInferiorityMargin float64        `json:"non_inferiority_margin,omitempty"`
	UseCUPED             bool           `json:"use_cuped,omitempty"`

	SalesGuardrail *SalesGuardrail `json:"sales_guardrail,omitempty"`
}

func (d Draft) Plan() Plan {
	return Plan{
		ID:                   d.ID,
		Goal:                 d.Goal,
		Metric:               d.Metric,
		Population:           d.Population,
		MetricType:           d.MetricType,
		Direction:            d.Direction,
		Groups:               d.Groups,
		Start:                d.Start,
		ComparisonMode:       d.ComparisonMode,
		MinN:                 30,
		Look1Days:            Duration7.Look1Days(),
		Look2Days:            Duration7,
		Database:             d.Database,
		HistoricalTable:      d.HistoricalTable,
		HistoricalEnd:        d.HistoricalEnd,
		ObservedTable:        d.ObservedTable,
		TargetMDE:            d.TargetMDE,
		NonInferiorityMargin: d.NonInferiorityMargin,
		UseCUPED:             d.UseCUPED,
		SalesGuardrail:       d.SalesGuardrail,
		Sequential:           newSequentialDesignFor(d.ComparisonMode.Pairs(d.Groups), d.NonInferiorityMargin > 0),
	}
}

func validateDB(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("database must be an absolute path")
	}
	i, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !i.Mode().IsRegular() {
		return fmt.Errorf("database must be a regular file")
	}
	return nil
}

// Fixed SELECT statements only; no SQL from model/user. DuckDB is an external executable.
type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, fmt.Errorf("DuckDB output exceeds limit")
	}
	return b.Buffer.Write(p)
}

func DuckQuery(database, sql string) ([]byte, error) {
	if err := validateDB(database); err != nil {
		return nil, err
	}
	return runDuck(database, sql, "-readonly")
}

func runDuck(database, sql string, options ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	args := append([]string{"-batch", "-bail", "-csv", "-header", "-init", os.DevNull}, options...)
	cmd := exec.CommandContext(ctx, "duckdb", append(args, database, "-c", sql)...)
	out := limitedBuffer{limit: 512 << 20}
	errs := limitedBuffer{limit: 1 << 20}
	cmd.Stdout = &out
	cmd.Stderr = &errs
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("DuckDB query failed: %w: %s", err, strings.TrimSpace(errs.String()))
	}
	return out.Bytes(), nil
}

func SnapshotSQL(p Plan, stage SnapshotStage, days int) (string, error) {
	if !stage.Valid() {
		return "", fmt.Errorf("invalid snapshot stage %q", stage)
	}
	table := p.ObservedTable
	if stage.IsHistorical() {
		table = p.HistoricalTable
	}
	source, err := table.Quoted()
	if err != nil {
		return "", err
	}
	metric := "CAST(metric AS DOUBLE)"
	if stage.IsHistorical() && p.MetricType == MetricBinary {
		// Validate failed conversions as NULL without echoing the value in a DuckDB error.
		metric = "TRY_CAST(metric AS DOUBLE)"
	}
	fields := "CAST(user_id AS VARCHAR) AS user_id, " + metric + " AS metric"
	if p.UseCUPED {
		if stage.IsHistorical() {
			fields += ", TRY_CAST(pre_metric AS DOUBLE) AS pre_metric"
		} else {
			fields += ", CAST(pre_metric AS DOUBLE) AS pre_metric"
		}
	}
	if stage.IsObserved() {
		g, err := GroupSQL(p, StageAB)
		if err != nil {
			return "", err
		}
		fields += ", actual_group, " + g + " AS expected_group"
		if p.DailyValuesRequired {
			fields += ", to_json(daily_values) AS daily_values"
		}
	}
	cut := p.Start.Add(time.Duration(days) * 24 * time.Hour)
	if stage.IsHistorical() {
		cut = p.HistoricalEnd
	}
	return fmt.Sprintf("SELECT %s FROM %s WHERE duration_days = %d AND cutoff_at = TIMESTAMPTZ '%s' ORDER BY user_id;", fields, source, days, cut.UTC().Format(time.RFC3339Nano)), nil
}

func (s Store) query(database, sql string) ([]byte, error) {
	if s.Query != nil {
		return s.Query(database, sql)
	}
	return DuckQuery(database, sql)
}

var errInvalidPreMetric = fmt.Errorf("invalid historical pre_metric")

func historicalMoments(b []byte, metricType MetricType, useCUPED bool) (stats.BivariateMoments, error) {
	var m stats.BivariateMoments
	r := csv.NewReader(bytes.NewReader(b))
	h, err := r.Read()
	wantCols := []string{"user_id", "metric"}
	if useCUPED {
		wantCols = append(wantCols, "pre_metric")
	}
	if err != nil || len(h) != len(wantCols) {
		return m, fmt.Errorf("historical data must have %s", strings.Join(wantCols, ","))
	}
	for i, col := range wantCols {
		if h[i] != col {
			return m, fmt.Errorf("historical data must have %s", strings.Join(wantCols, ","))
		}
	}
	seen := map[UserID]bool{}
	for {
		v, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return m, err
		}
		uid, err := ParseUserID(v[0])
		if err != nil || seen[uid] {
			return m, fmt.Errorf("empty or duplicate historical user_id")
		}
		seen[uid] = true
		y, err := strconv.ParseFloat(v[1], 64)
		if metricType == MetricBinary && (err != nil || (y != 0 && y != 1)) {
			return m, fmt.Errorf("割合を測るには、metric 列に 0 または 1 が必要です。条件を満たしたユーザーには 1、それ以外のユーザーには 0 を記録してください。")
		}
		if err != nil || !stats.Finite(y) {
			return m, fmt.Errorf("invalid historical metric")
		}
		var x float64
		if useCUPED {
			x, err = strconv.ParseFloat(v[2], 64)
			if err != nil || !stats.Finite(x) {
				return m, errInvalidPreMetric
			}
		}
		m.Add(y, x)
	}
	// A constant binary snapshot is an unavailable duration, not a reason to discard the others.
	if metricType != MetricBinary && (m.N < 2 || !stats.Finite(m.VarianceY()) || m.VarianceY() <= 0) {
		return m, fmt.Errorf("historical variance must be positive")
	}
	return m, nil
}

func (s Store) Candidates(d Draft) ([]Candidate, error) {
	return s.candidates(d, false)
}

// AutoCandidates uses CUPED only for durations with usable pre-experiment data.
// The presence of a variance reduction estimate records that choice, even at 0%.
func (s Store) AutoCandidates(d Draft, hasPreMetric bool) ([]Candidate, error) {
	d.UseCUPED = hasPreMetric
	return s.candidates(d, hasPreMetric)
}

func (s Store) planningData(p Plan, days DurationDays, auto bool) ([]byte, stats.BivariateMoments, bool, error) {
	q, err := SnapshotSQL(p, SnapshotPlanning, int(days))
	if err != nil {
		return nil, stats.BivariateMoments{}, false, err
	}

	b, err := s.query(p.Database, q)
	if err != nil {
		return nil, stats.BivariateMoments{}, false, err
	}
	m, err := historicalMoments(b, p.MetricType, p.UseCUPED)
	if auto && (err == nil || err == errInvalidPreMetric) {
		adj, _, _ := m.CUPEDVariance()
		if err != nil || m.M2X <= 0 || !stats.Finite(m.M2X) || !stats.Finite(adj) || adj <= 0 {
			p.UseCUPED = false
			return s.planningData(p, days, false)
		}
	}
	if err != nil {
		return nil, m, false, fmt.Errorf("事前データ「%s」（%d日分）\n%w", p.HistoricalTable, days, err)
	}
	return b, m, p.UseCUPED, nil
}

func (s Store) candidates(d Draft, auto bool) ([]Candidate, error) {
	p := d.Plan()
	if err := p.validateDesign(); err != nil {
		return nil, err
	}
	if p.HistoricalEnd.After(s.NowUTC()) {
		return nil, fmt.Errorf("historical_end is in the future")
	}
	if !p.Start.IsZero() && !p.Start.After(s.NowUTC()) {
		return nil, fmt.Errorf("start must be in the future")
	}
	cs := []Candidate{}
	for _, days := range AllDurations() {
		b, m, useCUPED, err := s.planningData(p, days, auto)
		if err != nil {
			return nil, err
		}
		// Conservative worst pair: two smallest bucket allocations.
		w1, w2 := 1.0, 1.0
		for g := GroupID(0); int(g) < p.Groups; g++ {
			w := GroupWeight(g, p.Groups)
			if w < w1 {
				w2 = w1
				w1 = w
			} else if w < w2 {
				w2 = w
			}
		}
		n1, n2 := math.Floor(float64(m.N)*w1), math.Floor(float64(m.N)*w2)
		c := Candidate{
			Days:         days,
			FirstDay:     days.Look1Days(),
			HistoricalN:  m.N,
			MinExpectedN: int(n1),
			Mean:         m.MeanY,
			DataSHA:      Digest(b),
		}
		if p.MetricType == MetricBinary {
			events := m.Ones
			c.HistoricalEvents = &events
			if p.CheckDuration(c) != nil {
				cs = append(cs, c)
				continue
			}
		}
		if n1 < 2 {
			return nil, fmt.Errorf("day %d: projected group size below 2", days)
		}
		varForMDE := m.VarianceY()
		var cupedPct *float64
		if useCUPED {
			adjVar, _, r2 := m.CUPEDVariance()
			if !stats.Finite(adjVar) || adjVar <= 0 {
				return nil, fmt.Errorf("day %d: CUPED-adjusted variance must be positive", days)
			}
			varForMDE = adjVar
			pct := 100 * r2
			cupedPct = &pct
		}
		// MDE = (z_(1-alpha/2) + z_(1-beta))*sigma*sqrt(1/n1+1/n2).
		// For one-sided non-inferiority at final alpha, z_(1-alpha) = sqrt(2)*erfcinv(2*alpha).
		// Two independent means, common variance, normal approximation:
		// https://doi.org/10.1111/1475-5890.70005
		// Normal quantile via erfc inverse: https://dlmf.nist.gov/7.1
		// Approximate 80% marginal power at the planned final boundary.
		// This does not estimate the probability of stopping at either look.
		alphaForZ := p.Sequential.FinalAlpha
		if p.IsNonInferiority() {
			alphaForZ = 2 * p.Sequential.FinalAlpha
		}
		z := math.Sqrt2 * math.Erfcinv(alphaForZ)
		zp := math.Sqrt2 * math.Erfcinv(.4)
		mde := (z + zp) * math.Sqrt(varForMDE*(1/n1+1/n2))
		c.SD = math.Sqrt(varForMDE)
		c.MDE = mde
		c.CUPEDVarianceReduction = cupedPct
		if m.MeanY != 0 {
			rel := 100 * mde / math.Abs(m.MeanY)
			if stats.Finite(rel) {
				c.Relative = &rel
			}
		}
		if !stats.Finite(mde) {
			return nil, fmt.Errorf("nonfinite MDE")
		}
		cs = append(cs, c)
	}
	return cs, nil
}

func (s Store) RegisterDraft(d Draft, cs []Candidate, days DurationDays, confirm bool) (State, error) {
	return s.registerDraft(d, cs, days, confirm, nil)
}

func (s Store) registerDraft(d Draft, cs []Candidate, days DurationDays, confirm bool, prepare func(Plan) error) (State, error) {
	if !confirm {
		return State{}, fmt.Errorf("plan not confirmed")
	}
	p := d.Plan()
	for _, c := range cs {
		if c.Days == days {
			p.Look1Days = c.FirstDay
			p.Look2Days = c.Days
			p.Candidates = cs
			p.HistoricalSHA = c.DataSHA
			return s.register(p, prepare)
		}
	}
	return State{}, fmt.Errorf("select 7, 14 or 21 days")
}

func (s Store) RunDuck(id ExperimentID, stage AnalysisStage, cut time.Time) (Report, error) {
	return s.run(id, stage, cut, s.readSnapshot)
}

func (s Store) readSnapshot(p Plan, stage AnalysisStage) ([]byte, error) {
	q, err := SnapshotSQL(p, stage.SnapshotStage(), p.snapshotDays(stage))
	if err != nil {
		return nil, err
	}
	b, err := s.query(p.Database, q)
	if err != nil {
		// Later lines can quote the SQL, including daily_values, even if
		// another column caused the failure.
		message, _, _ := strings.Cut(err.Error(), "\n")
		if p.DailyValuesRequired && !stage.IsHistorical() && strings.Contains(message, "daily_values") {
			return nil, missingDailyValues(p, stage)
		}
		return nil, err
	}
	if stage == AnalysisAA && Digest(b) != p.HistoricalSHA {
		return nil, fmt.Errorf("historical snapshot changed since planning")
	}
	return b, nil
}

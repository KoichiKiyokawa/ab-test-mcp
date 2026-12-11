package main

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
)

type Candidate struct {
	Days         int      `json:"days"`
	FirstDay     int      `json:"first_day"`
	HistoricalN  int      `json:"historical_n"`
	MinExpectedN int      `json:"min_expected_n_per_group"`
	Mean         float64  `json:"historical_mean"`
	SD           float64  `json:"historical_sd"`
	MDE          float64  `json:"mde_absolute"`
	Relative     *float64 `json:"mde_relative_percent,omitempty"`
	DataSHA      string   `json:"data_sha256"`
}
type Draft struct {
	ID              string    `json:"id"`
	Metric          string    `json:"metric"`
	Population      string    `json:"population"`
	MetricType      string    `json:"metric_type"`
	Direction       string    `json:"direction"`
	Groups          int       `json:"groups"`
	Start           time.Time `json:"start"`
	ComparisonMode  string    `json:"comparison_mode"`
	Database        string    `json:"database"`
	HistoricalTable string    `json:"historical_table"`
	HistoricalEnd   time.Time `json:"historical_end"`
	ObservedTable   string    `json:"observed_table"`
	TargetMDE       float64   `json:"target_mde"`
}

func (d Draft) plan() Plan {
	return Plan{ID: d.ID, Metric: d.Metric, Population: d.Population, MetricType: d.MetricType, Direction: d.Direction, Groups: d.Groups, Start: d.Start, ComparisonMode: d.ComparisonMode, MinN: 30, Look1Days: 4, Look2Days: 7, Database: d.Database, HistoricalTable: d.HistoricalTable, HistoricalEnd: d.HistoricalEnd, ObservedTable: d.ObservedTable, TargetMDE: d.TargetMDE}
}
func validateDB(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("database must be an absolute path")
	}
	i, e := os.Stat(path)
	if e != nil {
		return e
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
func duckQuery(database, sql string) ([]byte, error) {
	if e := validateDB(database); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "duckdb", "-batch", "-bail", "-readonly", "-csv", "-header", "-init", os.DevNull, database, "-c", sql)
	out := limitedBuffer{limit: 512 << 20}
	errs := limitedBuffer{limit: 1 << 20}
	cmd.Stdout = &out
	cmd.Stderr = &errs
	if e := cmd.Run(); e != nil {
		return nil, fmt.Errorf("DuckDB query failed: %w: %s", e, strings.TrimSpace(errs.String()))
	}
	return out.Bytes(), nil
}
func snapshotSQL(p Plan, stage string, days int) (string, error) {
	table := p.ObservedTable
	if stage == "aa" || stage == "planning" {
		table = p.HistoricalTable
	}
	source, e := quoteTable(table)
	if e != nil {
		return "", e
	}
	fields := "CAST(user_id AS VARCHAR) AS user_id, CAST(metric AS DOUBLE) AS metric"
	if stage == "look1" || stage == "look2" {
		g, e := groupSQL(p, "ab")
		if e != nil {
			return "", e
		}
		fields += ", actual_group, " + g + " AS expected_group"
	}
	cut := p.Start.Add(time.Duration(days) * 24 * time.Hour)
	if stage == "aa" || stage == "planning" {
		cut = p.HistoricalEnd
	}
	return fmt.Sprintf("SELECT %s FROM %s WHERE duration_days = %d AND cutoff_at = TIMESTAMPTZ '%s' ORDER BY user_id;", fields, source, days, cut.UTC().Format(time.RFC3339Nano)), nil
}
func (s Store) query(database, sql string) ([]byte, error) {
	if s.Query != nil {
		return s.Query(database, sql)
	}
	return duckQuery(database, sql)
}
func historicalMoments(b []byte, metricType string) (Moments, error) {
	var m Moments
	r := csv.NewReader(bytes.NewReader(b))
	h, e := r.Read()
	if e != nil || len(h) != 2 || h[0] != "user_id" || h[1] != "metric" {
		return m, fmt.Errorf("historical data must have user_id,metric")
	}
	seen := map[string]bool{}
	for {
		v, e := r.Read()
		if e == io.EOF {
			break
		}
		if e != nil {
			return m, e
		}
		if strings.TrimSpace(v[0]) == "" || seen[v[0]] {
			return m, fmt.Errorf("empty or duplicate historical user_id")
		}
		seen[v[0]] = true
		x, e := strconv.ParseFloat(v[1], 64)
		if e != nil || !finite(x) || (metricType == "binary" && x != 0 && x != 1) {
			return m, fmt.Errorf("invalid historical metric")
		}
		m.Add(x)
	}
	if m.N < 2 || !finite(m.Variance()) || m.Variance() <= 0 {
		return m, fmt.Errorf("historical variance must be positive")
	}
	return m, nil
}
func (s Store) candidates(d Draft) ([]Candidate, error) {
	p := d.plan()
	if e := p.validate(); e != nil {
		return nil, e
	}
	if p.HistoricalEnd.After(s.now()) {
		return nil, fmt.Errorf("historical_end is in the future")
	}
	if !p.Start.After(s.now()) {
		return nil, fmt.Errorf("start must be in the future")
	}
	cs := []Candidate{}
	for _, days := range []int{7, 14, 21} {
		q, e := snapshotSQL(p, "planning", days)
		if e != nil {
			return nil, e
		}
		b, e := s.query(p.Database, q)
		if e != nil {
			return nil, e
		}
		m, e := historicalMoments(b, p.MetricType)
		if e != nil {
			return nil, fmt.Errorf("day %d: %w", days, e)
		}
		// Conservative worst pair: two smallest bucket allocations.
		w1, w2 := 1.0, 1.0
		for g := 0; g < p.Groups; g++ {
			w := groupWeight(g, p.Groups)
			if w < w1 {
				w2 = w1
				w1 = w
			} else if w < w2 {
				w2 = w
			}
		}
		n1, n2 := math.Floor(float64(m.N)*w1), math.Floor(float64(m.N)*w2)
		if n1 < 2 {
			return nil, fmt.Errorf("day %d: projected group size below 2", days)
		}
		// Two-sided normal approximation at each look, 80% marginal power; no independence assumption between looks.
		z := math.Sqrt2 * math.Erfcinv(.025/float64(p.pairs()))
		zp := math.Sqrt2 * math.Erfcinv(.4)
		mde := (z + zp) * math.Sqrt(m.Variance()*(1/n1+1/n2))
		c := Candidate{Days: days, FirstDay: (days + 1) / 2, HistoricalN: m.N, MinExpectedN: int(n1), Mean: m.Mean, SD: math.Sqrt(m.Variance()), MDE: mde, DataSHA: digest(b)}
		if m.Mean != 0 {
			rel := 100 * mde / math.Abs(m.Mean)
			if finite(rel) {
				c.Relative = &rel
			}
		}
		if !finite(mde) {
			return nil, fmt.Errorf("nonfinite MDE")
		}
		cs = append(cs, c)
	}
	return cs, nil
}
func (s Store) registerDraft(d Draft, cs []Candidate, days int, confirm bool) (State, error) {
	if !confirm {
		return State{}, fmt.Errorf("plan not confirmed")
	}
	p := d.plan()
	for _, c := range cs {
		if c.Days == days {
			if c.MinExpectedN < 30 {
				return State{}, fmt.Errorf("projected final group size below 30")
			}
			p.Look1Days = c.FirstDay
			p.Look2Days = c.Days
			p.Candidates = cs
			p.HistoricalSHA = c.DataSHA
			return s.register(p)
		}
	}
	return State{}, fmt.Errorf("select 7, 14 or 21 days")
}
func (s Store) runDuck(id, stage string, cut time.Time) (Report, error) {
	st, e := s.load(id)
	if e != nil {
		return Report{}, e
	}
	days := st.Plan.Look2Days
	if stage == "look1" {
		days = st.Plan.Look1Days
	}
	q, e := snapshotSQL(st.Plan, stage, days)
	if e != nil {
		return Report{}, e
	}
	b, e := s.query(st.Plan.Database, q)
	if e != nil {
		return Report{}, e
	}
	if stage == "aa" && digest(b) != st.Plan.HistoricalSHA {
		return Report{}, fmt.Errorf("historical snapshot changed since planning")
	}
	return s.run(id, stage, cut, b)
}

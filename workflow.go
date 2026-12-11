package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Plan struct {
	ID              string      `json:"id"`
	Metric          string      `json:"metric"`
	Population      string      `json:"population"`
	MetricType      string      `json:"metric_type"`
	Direction       string      `json:"direction"`
	Groups          int         `json:"groups"`
	MinN            int         `json:"min_n_per_group"`
	Start           time.Time   `json:"start"`
	Look1Days       int         `json:"look1_days"`
	Look2Days       int         `json:"look2_days"`
	Salt            string      `json:"salt"`
	ComparisonMode  string      `json:"comparison_mode"`
	Database        string      `json:"database"`
	HistoricalTable string      `json:"historical_table"`
	HistoricalEnd   time.Time   `json:"historical_end"`
	ObservedTable   string      `json:"observed_table"`
	TargetMDE       float64     `json:"target_mde"`
	Candidates      []Candidate `json:"candidates,omitempty"`
	HistoricalSHA   string      `json:"historical_sha256,omitempty"`
}

func (p Plan) cut(look int) time.Time {
	d := p.Look1Days
	if look == 2 {
		d = p.Look2Days
	}
	return p.Start.Add(time.Duration(d) * 24 * time.Hour)
}
func (p Plan) pairs() int {
	if p.ComparisonMode == "all" {
		return p.Groups * (p.Groups - 1) / 2
	}
	return p.Groups - 1
}
func (p Plan) validate() error {
	if !safeID.MatchString(p.ID) || strings.TrimSpace(p.Metric) == "" || strings.TrimSpace(p.Population) == "" {
		return fmt.Errorf("invalid id, metric or population")
	}
	if p.Groups < 2 || p.Groups > buckets || p.MinN < 30 {
		return fmt.Errorf("groups 2..10000; min_n_per_group >=30 required")
	}
	if p.MetricType != "mean" && p.MetricType != "binary" {
		return fmt.Errorf("metric_type: mean or binary")
	}
	if p.Direction != "higher" && p.Direction != "lower" {
		return fmt.Errorf("direction: higher or lower")
	}
	if p.ComparisonMode != "control" && p.ComparisonMode != "all" {
		return fmt.Errorf("comparison_mode: control or all")
	}
	if p.ComparisonMode == "all" && p.Groups > 200 {
		return fmt.Errorf("all pairs limited to 200 groups; control mode supports 10000")
	}
	if p.Start.IsZero() || (p.Look2Days != 7 && p.Look2Days != 14 && p.Look2Days != 21) || p.Look1Days != (p.Look2Days+1)/2 {
		return fmt.Errorf("invalid look schedule")
	}
	if !filepath.IsAbs(p.Database) || !safeTable.MatchString(p.HistoricalTable) || !safeTable.MatchString(p.ObservedTable) || p.HistoricalTable == p.ObservedTable {
		return fmt.Errorf("invalid DuckDB source")
	}
	if p.HistoricalEnd.IsZero() || !p.HistoricalEnd.Before(p.Start) {
		return fmt.Errorf("historical_end must precede start")
	}
	if !finite(p.TargetMDE) || p.TargetMDE <= 0 {
		return fmt.Errorf("target_mde must be positive")
	}
	return nil
}
func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func planHash(p Plan) string { b, _ := json.Marshal(p); return digest(b) }

type Report struct {
	Stage             string       `json:"stage"`
	Outcome           string       `json:"outcome"`
	Cutoff            time.Time    `json:"cutoff"`
	Executed          time.Time    `json:"executed"`
	DataSHA           string       `json:"data_sha256"`
	Counts            []int        `json:"counts"`
	Means             []float64    `json:"means"`
	SRMP              float64      `json:"srm_p_value"`
	Alpha             float64      `json:"per_comparison_alpha"`
	Comparisons       []Comparison `json:"comparisons,omitempty"`
	BetterThanControl []int        `json:"better_than_control,omitempty"`
	WorseThanControl  []int        `json:"worse_than_control,omitempty"`
	BestGroup         *int         `json:"best_group,omitempty"`
	Reason            string       `json:"reason,omitempty"`
}
type State struct {
	Version  int      `json:"version"`
	Plan     Plan     `json:"plan"`
	PlanSHA  string   `json:"plan_sha256"`
	Status   string   `json:"status"`
	Reports  []Report `json:"reports"`
	FirstIDs []string `json:"first_look_id_sha256,omitempty"`
}
type Store struct {
	Dir   string
	Now   func() time.Time
	Query func(string, string) ([]byte, error)
}

func (s Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
func (s Store) path(id string) (string, error) {
	if !safeID.MatchString(id) {
		return "", fmt.Errorf("invalid id")
	}
	return filepath.Join(s.Dir, id+".json"), nil
}
func (s Store) lock(id string) (func(), error) {
	p, e := s.path(id)
	if e != nil {
		return nil, e
	}
	if e = os.MkdirAll(s.Dir, 0700); e != nil {
		return nil, e
	}
	l := p + ".lock"
	if e = os.Mkdir(l, 0700); e != nil {
		return nil, fmt.Errorf("state locked or inaccessible: %w", e)
	}
	return func() { _ = os.Remove(l) }, nil
}
func (s Store) load(id string) (State, error) {
	var st State
	p, e := s.path(id)
	if e != nil {
		return st, e
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return st, e
	}
	if e = json.Unmarshal(b, &st); e != nil {
		return st, e
	}
	if st.Version != 1 || st.Plan.ID != id || st.PlanSHA != planHash(st.Plan) {
		return st, fmt.Errorf("state integrity check failed")
	}
	if e = st.Plan.validate(); e != nil {
		return st, e
	}
	if raw, e := hex.DecodeString(st.Plan.Salt); e != nil || len(raw) != 16 {
		return st, fmt.Errorf("invalid salt")
	}
	if e = st.validateState(); e != nil {
		return st, e
	}
	return st, nil
}
func (st State) validateState() error {
	r := st.Reports
	n := len(r)
	ok := false
	switch st.Status {
	case "REGISTERED":
		ok = n == 0
	case "AA_PASSED":
		ok = n == 1 && r[0].Outcome == "AA_PASSED"
	case "AA_FAILED":
		ok = n == 1 && r[0].Outcome == "AA_FAILED"
	case "LOOK1_DONE":
		ok = n == 2 && r[0].Outcome == "AA_PASSED" && r[1].Outcome == "CONTINUE" && len(st.FirstIDs) > 0
	case "STOPPED":
		ok = n >= 2 && n <= 3 && r[0].Outcome == "AA_PASSED" && r[n-1].Outcome == "STOPPED"
	case "COMPLETE":
		ok = n == 3 && r[0].Outcome == "AA_PASSED" && r[1].Outcome == "CONTINUE" && r[2].Outcome == "COMPLETE"
	}
	if !ok {
		return fmt.Errorf("inconsistent state")
	}
	for i, v := range r {
		if v.Stage != []string{"aa", "look1", "look2"}[i] {
			return fmt.Errorf("invalid report order")
		}
	}
	return nil
}
func (s Store) save(st State) error {
	p, e := s.path(st.Plan.ID)
	if e != nil {
		return e
	}
	b, e := json.MarshalIndent(st, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(s.Dir, ".state-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), p); e != nil {
		return e
	}
	return nil
}
func (s Store) register(p Plan) (State, error) {
	var st State
	if e := p.validate(); e != nil {
		return st, e
	}
	if len(p.Candidates) != 3 || p.HistoricalSHA == "" {
		return st, fmt.Errorf("MDE candidates and selected snapshot required")
	}
	if !p.Start.After(s.now()) {
		return st, fmt.Errorf("start must be in the future")
	}
	unlock, e := s.lock(p.ID)
	if e != nil {
		return st, e
	}
	defer unlock()
	path, _ := s.path(p.ID)
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		return st, fmt.Errorf("experiment already exists or inaccessible")
	}
	var salt [16]byte
	if _, e = rand.Read(salt[:]); e != nil {
		return st, e
	}
	p.Salt = hex.EncodeToString(salt[:])
	p.Start = p.Start.UTC()
	st = State{Version: 1, Plan: p, PlanSHA: planHash(p), Status: "REGISTERED", Reports: []Report{}}
	return st, s.save(st)
}
func (st State) next(now time.Time) (string, time.Time, error) {
	p := st.Plan
	switch st.Status {
	case "REGISTERED":
		if !now.Before(p.Start) {
			return "", time.Time{}, fmt.Errorf("AA must finish before experiment start")
		}
		return "aa", p.HistoricalEnd, nil
	case "AA_PASSED":
		if now.Before(p.cut(1)) {
			return "", time.Time{}, fmt.Errorf("look1 not yet allowed: %s", p.cut(1).Format(time.RFC3339))
		}
		if !now.Before(p.cut(2)) {
			return "", time.Time{}, fmt.Errorf("look1 window missed; cannot backfill after look2 cutoff")
		}
		return "look1", p.cut(1), nil
	case "LOOK1_DONE":
		if now.Before(p.cut(2)) {
			return "", time.Time{}, fmt.Errorf("look2 not yet allowed: %s", p.cut(2).Format(time.RFC3339))
		}
		return "look2", p.cut(2), nil
	default:
		return "", time.Time{}, fmt.Errorf("terminal state %s", st.Status)
	}
}

type Dataset struct {
	Groups []Moments
	IDs    []string
	SHA    string
}

func readData(b []byte, p Plan, stage string) (Dataset, error) {
	d := Dataset{Groups: make([]Moments, p.Groups), SHA: digest(b)}
	if !utf8.Valid(b) {
		return d, fmt.Errorf("CSV must be UTF-8")
	}
	r := csv.NewReader(bytes.NewReader(b))
	h, e := r.Read()
	if e != nil {
		return d, e
	}
	want := []string{"user_id", "metric"}
	if stage != "aa" {
		want = append(want, "actual_group")
	}
	if len(h) != len(want) && len(h) != len(want)+1 {
		return d, fmt.Errorf("expected columns %v and optional expected_group", want)
	}
	for i, k := range want {
		if h[i] != k {
			return d, fmt.Errorf("expected columns %v", want)
		}
	}
	hasExpected := len(h) > len(want)
	if hasExpected && h[len(want)] != "expected_group" {
		return d, fmt.Errorf("unexpected extra column")
	}
	salt := p.Salt
	if stage == "aa" {
		salt += "-aa"
	}
	seen := map[string]bool{}
	for row := 2; ; row++ {
		v, e := r.Read()
		if e == io.EOF {
			break
		}
		if e != nil {
			return d, e
		}
		id := v[0]
		if strings.TrimSpace(id) == "" || seen[id] {
			return d, fmt.Errorf("empty or duplicate user_id at row %d", row)
		}
		seen[id] = true
		g := group(salt, id, p.Groups)
		if stage != "aa" {
			a, e := strconv.Atoi(v[2])
			if e != nil || a != g {
				return d, fmt.Errorf("actual_group differs from SHA-256 assignment at row %d", row)
			}
		}
		if hasExpected {
			x, e := strconv.Atoi(v[len(want)])
			if e != nil || x != g {
				return d, fmt.Errorf("SQL/Go assignment mismatch at row %d", row)
			}
		}
		x, e := strconv.ParseFloat(v[1], 64)
		if e != nil || !finite(x) || (p.MetricType == "binary" && x != 0 && x != 1) {
			return d, fmt.Errorf("invalid metric at row %d", row)
		}
		d.Groups[g].Add(x)
		d.IDs = append(d.IDs, digest([]byte(p.Salt+":id:"+id)))
	}
	if len(d.IDs) == 0 {
		return d, fmt.Errorf("empty dataset")
	}
	sort.Strings(d.IDs)
	return d, nil
}
func containsAll(haystack, needles []string) bool {
	i := 0
	for _, h := range haystack {
		if i < len(needles) && h == needles[i] {
			i++
		}
	}
	return i == len(needles)
}
func analyze(p Plan, d Dataset, stage string, cut, now time.Time) (Report, error) {
	r := Report{Stage: stage, Cutoff: cut, Executed: now, DataSHA: d.SHA, Alpha: .025 / float64(p.pairs())}
	if stage == "aa" {
		r.Alpha = .05 / float64(p.pairs())
	}
	total := len(d.IDs)
	chi := 0.0
	for i, m := range d.Groups {
		r.Counts = append(r.Counts, m.N)
		r.Means = append(r.Means, m.Mean)
		expected := float64(total) * groupWeight(i, p.Groups)
		if expected < 5 {
			return r, fmt.Errorf("SRM requires expected count >=5 for every group")
		}
		delta := float64(m.N) - expected
		chi += delta * delta / expected
		if !finite(m.Mean) || !finite(m.M2) {
			return r, fmt.Errorf("metric moments overflow")
		}
	}
	var e error
	r.SRMP, e = gammaQ(float64(p.Groups-1)/2, chi/2)
	if e != nil {
		return r, e
	}
	if r.SRMP < .001 {
		r.Outcome = "STOPPED"
		if stage == "aa" {
			r.Outcome = "AA_FAILED"
		}
		r.Reason = "SRM p < 0.001; no effect test performed"
		r.Means = nil
		return r, nil
	}
	for _, m := range d.Groups {
		if m.N < p.MinN {
			return r, fmt.Errorf("minimum sample size not reached; no effect test performed")
		}
		if p.MetricType == "binary" && (m.Ones < 10 || m.N-m.Ones < 10) {
			return r, fmt.Errorf("binary metric requires >=10 events and non-events per group")
		}
	}
	wins := make([]int, p.Groups)
	anySig := false
	for i := 0; i < p.Groups-1; i++ {
		if p.ComparisonMode == "control" && i > 0 {
			break
		}
		for j := i + 1; j < p.Groups; j++ {
			c, e := welch(d.Groups[i], d.Groups[j], r.Alpha)
			if e != nil {
				return r, e
			}
			c.A = i
			c.B = j
			r.Comparisons = append(r.Comparisons, c)
			if c.Significant {
				anySig = true
				better := c.Difference > 0
				if p.Direction == "lower" {
					better = !better
				}
				if better {
					wins[j]++
					if i == 0 {
						r.BetterThanControl = append(r.BetterThanControl, j)
					}
				} else {
					wins[i]++
					if i == 0 {
						r.WorseThanControl = append(r.WorseThanControl, j)
					}
				}
			}
		}
	}
	if stage == "aa" {
		r.Outcome = "AA_PASSED"
		if anySig {
			r.Outcome = "AA_FAILED"
			r.Reason = "historical A/A detected a difference; no reseeding"
		}
		r.BetterThanControl = nil
		r.WorseThanControl = nil
		return r, nil
	}
	if stage == "look2" && (p.ComparisonMode == "all" || p.Groups == 2) {
		for i, n := range wins {
			if n == p.Groups-1 {
				v := i
				r.BestGroup = &v
			}
		}
	}
	r.Outcome = "CONTINUE"
	if stage == "look2" {
		r.Outcome = "COMPLETE"
	}
	return r, nil
}
func (s Store) run(id, stage string, cut time.Time, b []byte) (Report, error) {
	var r Report
	unlock, e := s.lock(id)
	if e != nil {
		return r, e
	}
	defer unlock()
	st, e := s.load(id)
	if e != nil {
		return r, e
	}
	now := s.now()
	actual, c, e := st.next(now)
	if e != nil {
		return r, e
	}
	if stage != actual || !cut.Equal(c) {
		return r, fmt.Errorf("stage or cutoff changed; re-confirm")
	}
	d, e := readData(b, st.Plan, stage)
	if e != nil {
		return r, e
	}
	if stage == "look2" && !containsAll(d.IDs, st.FirstIDs) {
		return r, fmt.Errorf("look2 must contain every look1 user")
	}
	r, e = analyze(st.Plan, d, stage, cut, now)
	if e != nil {
		return Report{}, e
	}
	st.Reports = append(st.Reports, r)
	switch r.Outcome {
	case "CONTINUE":
		st.Status = "LOOK1_DONE"
		st.FirstIDs = d.IDs
	default:
		st.Status = r.Outcome
		st.FirstIDs = nil
	}
	if e = s.save(st); e != nil {
		return Report{}, e
	}
	return r, nil
}
func (s Store) publicStatus(id string) (State, error) {
	st, e := s.load(id)
	st.FirstIDs = nil
	return st, e
}

package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"abflow/internal/abflow"
)

func seedExperiment(t *testing.T, dir string, groups int) abflow.State {
	t.Helper()
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	store := abflow.Store{Dir: dir, Now: func() time.Time { return now }}
	p := abflow.Plan{
		ID:              "exp1",
		Metric:          "revenue",
		Population:      "all",
		MetricType:      abflow.MetricMean,
		Direction:       abflow.DirectionHigher,
		Groups:          groups,
		MinN:            30,
		Start:           now.Add(24 * time.Hour),
		Look1Days:       4,
		Look2Days:       abflow.Duration7,
		ComparisonMode:  abflow.CompareControl,
		Database:        "/tmp/demo.duckdb",
		HistoricalTable: "hist",
		HistoricalEnd:   now.Add(-24 * time.Hour),
		ObservedTable:   "obs",
		TargetMDE:       0.5,
		Candidates:      make([]abflow.Candidate, 3),
		HistoricalSHA:   "abc",
	}
	p.Salt = "00000000000000000000000000000000"
	st := abflow.State{Version: 1, Plan: p, PlanSHA: abflow.PlanHash(p), Status: abflow.StatusRegistered}
	if err := store.Save(st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestCLISubcommands(t *testing.T) {
	dir := t.TempDir()
	st := seedExperiment(t, dir, 3)

	// status
	var out bytes.Buffer
	if err := run([]string{"-state", dir, "status", "exp1"}, dir, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	var got abflow.State
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Plan.ID != "exp1" {
		t.Fatalf("unexpected status output: %s %v", out.String(), err)
	}

	// sql
	out.Reset()
	if err := run([]string{"-state", dir, "sql", "exp1", "users", "ab"}, dir, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `FROM "users"`) || !strings.Contains(out.String(), string(st.Plan.Salt)) {
		t.Fatalf("unexpected sql output: %s", out.String())
	}

	// assign (aa & ab)
	for _, stage := range []string{"aa", "ab"} {
		out.Reset()
		if err := run([]string{"-state", dir, "assign", "exp1", stage, "u0001"}, dir, strings.NewReader(""), &out); err != nil {
			t.Fatal(err)
		}
		g := strings.TrimSpace(out.String())
		if g != "0" && g != "1" && g != "2" {
			t.Fatalf("unexpected group %q", g)
		}
	}

	// serve
	out.Reset()
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n")
	if err := run([]string{"-state", dir, "serve"}, dir, in, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"result":{}`) {
		t.Fatalf("unexpected serve output: %s", out.String())
	}
}

func TestCLIReport(t *testing.T) {
	dir := t.TempDir()
	st := seedExperiment(t, dir, 3)
	for _, synthetic := range []bool{false, true} {
		args := []string{"-state", dir, "report", st.Plan.ID.String()}
		if synthetic {
			args = append(args, "--synthetic")
		}
		var out bytes.Buffer
		if err := run(args, t.TempDir(), strings.NewReader(""), &out); err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got) != 3 || got["status"] != string(st.Status) || got["synthetic"] != synthetic {
			t.Fatalf("unexpected report output: %s %v", out.String(), err)
		}
		path, _ := got["path"].(string)
		if file, err := os.Stat(path); err != nil || !file.Mode().IsRegular() || file.Size() == 0 || filepath.Ext(path) != ".html" {
			t.Fatalf("expected an HTML file at %q: %v", path, err)
		}
	}
}

func TestCLIReportImages(t *testing.T) {
	dir := t.TempDir()
	seedExperiment(t, dir, 2)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "screen capture.png")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"report", "exp1", "--synthetic", "--image-a", path, "--image-b", path}
	var out bytes.Buffer
	if err := run(args, dir, nil, &out); err != nil {
		t.Fatal(err)
	}
	var result abflow.HTMLReport
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || !result.Synthetic {
		t.Fatalf("unexpected report: %s %v", out.String(), err)
	}
	if data, err := os.ReadFile(result.Path); err != nil || bytes.Count(data, []byte("data:image/png;base64,")) != 2 {
		t.Fatalf("missing embedded images: %v", err)
	}
	other := t.TempDir()
	seedExperiment(t, other, 3)
	if err := run(args, other, nil, &out); err == nil {
		t.Fatal("accepted two images for three groups")
	}
}

func TestCLIErrors(t *testing.T) {
	dir := t.TempDir()
	seedExperiment(t, dir, 3)

	cases := [][]string{
		{},
		{"-unknown"},
		{"serve", "extra"},
		{"status"},
		{"status", "bad/id"},
		{"status", "missing"},
		{"report"},
		{"report", "bad/id"},
		{"report", "missing"},
		{"report", "exp1", "other.html"},
		{"report", "exp1", "--image-a"},
		{"report", "exp1", "--image-a", "", "--image-b", ""},
		{"report", "exp1", "--image-a", "/tmp/a.png"},
		{"report", "exp1", "--image-b", "/tmp/b.png"},
		{"report", "exp1", "--image-c", "/tmp/c.png"},
		{"report", "exp1", "--synthetic", "other.html"},
		{"sql", "exp1"},
		{"sql", "bad/id", "users", "ab"},
		{"sql", "exp1", "bad;table", "ab"},
		{"sql", "exp1", "users", "look1"},
		{"sql", "missing", "users", "ab"},
		{"assign", "exp1"},
		{"assign", "bad/id", "ab", "u1"},
		{"assign", "exp1", "look1", "u1"},
		{"assign", "exp1", "ab", "   "},
		{"assign", "missing", "ab", "u1"},
		{"bogus"},
	}
	for _, args := range cases {
		var out bytes.Buffer
		if err := run(args, dir, strings.NewReader(""), &out); err == nil {
			t.Fatalf("expected error for args %v", args)
		}
	}
}

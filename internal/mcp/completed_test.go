package mcp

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

func TestCompletedExperiment(t *testing.T) {
	s := abflow.Store{Dir: t.TempDir(), Query: func(_, _ string) ([]byte, error) {
		t.Error("queried DuckDB after completion")
		return nil, nil
	}}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	p := abflow.Draft{
		ID: "checkout", Metric: "購入率", Population: "全員", MetricType: abflow.MetricBinary,
		Direction: abflow.DirectionHigher, Groups: 2, ComparisonMode: abflow.CompareControl,
		Start: start, HistoricalEnd: start.Add(-time.Hour),
		Database: "/tmp/test.duckdb", HistoricalTable: "hist", ObservedTable: "observed",
	}.Plan()
	p.Salt = "00000000000000000000000000000000"
	// Earlier versions saved completed reports without a reason.
	p.Sequential = nil
	st := abflow.State{Version: 1, Plan: p, PlanSHA: abflow.PlanHash(p), Status: abflow.StatusComplete, Reports: []abflow.Report{
		{Stage: abflow.AnalysisAA, Outcome: abflow.OutcomeAAPassed},
		{Stage: abflow.AnalysisLook1, Outcome: abflow.OutcomeContinue},
		{Stage: abflow.AnalysisLook2, Outcome: abflow.OutcomeComplete, Means: []float64{.2, .21},
			Comparisons: []abflow.Comparison{{A: 0, B: 1, Difference: .01, Significant: false}}},
	}}
	if err := s.Save(st); err != nil {
		t.Fatal(err)
	}
	send, recv, cleanup := startServer(t, s)
	defer cleanup()
	send(obj{"id": 1, "method": "initialize", "params": obj{"capabilities": obj{"elicitation": obj{}}}})
	recv()
	send(obj{"method": "notifications/initialized"})
	send(obj{"id": 2, "method": "tools/call", "params": obj{"name": "ab_next", "arguments": obj{"id": p.ID}}})
	v := recv()
	if v["method"] != nil {
		t.Fatalf("unexpected confirmation: %v", v)
	}
	msg := v["result"].(obj)["content"].([]any)[0].(obj)["text"].(string)
	if !strings.Contains(msg, "終了") || !strings.Contains(msg, "再計算") || !strings.Contains(msg, "ab_status") || !strings.Contains(msg, p.ID.String()) {
		t.Errorf("expected instructions to review saved results: %q", msg)
	}
	send(obj{"id": 3, "method": "tools/call", "params": obj{"name": "ab_status", "arguments": obj{"id": p.ID}}})
	raw := recv()["result"].(obj)["content"].([]any)[0].(obj)["text"].(string)
	var status abflow.State
	if err := json.Unmarshal([]byte(raw), &status); err != nil || len(status.Reports) != 3 || !strings.Contains(status.Reports[2].Reason, "勝者を確定できません") {
		t.Errorf("expected a conclusion for a previously completed experiment: %s %v", raw, err)
	}
	send(obj{"id": 4, "method": "tools/call", "params": obj{"name": "ab_report", "arguments": obj{"id": p.ID, "synthetic": true}}})
	raw = recv()["result"].(obj)["content"].([]any)[0].(obj)["text"].(string)
	var report abflow.HTMLReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil || report.Status != abflow.StatusComplete || !report.Synthetic {
		t.Fatalf("unexpected HTML report: %s %v", raw, err)
	}
	if data, err := os.ReadFile(report.Path); err != nil || !strings.Contains(string(data), p.Metric) {
		t.Fatalf("expected %q in %q: %v", p.Metric, report.Path, err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Dir, "screen.png")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	send(obj{"id": 5, "method": "tools/call", "params": obj{"name": "ab_report", "arguments": obj{"id": p.ID, "image_a": path, "image_b": path}}})
	raw = recv()["result"].(obj)["content"].([]any)[0].(obj)["text"].(string)
	if err := json.Unmarshal([]byte(raw), &report); err != nil || report.Status != abflow.StatusComplete || report.Synthetic {
		t.Fatalf("unexpected report with images: %s %v", raw, err)
	}
	if data, err := os.ReadFile(report.Path); err != nil || bytes.Count(data, []byte("data:image/png;base64,")) != 2 {
		t.Fatalf("missing embedded images: %v", err)
	}
	for i, args := range []obj{
		{}, {"id": "bad/id"}, {"id": "missing"},
		{"id": p.ID, "path": "other.html"},
		{"id": p.ID, "synthetic": "true"},
		{"id": p.ID, "synthetic": nil},
		{"id": p.ID, "image_a": path},
		{"id": p.ID, "image_b": path},
		{"id": p.ID, "image_a": nil},
		{"id": p.ID, "image_a": "", "image_b": ""},
		{"id": p.ID, "image_b": true},
		{"id": p.ID, "image_a": path, "image_b": "https://example.org/image.png"},
	} {
		send(obj{"id": 6 + i, "method": "tools/call", "params": obj{"name": "ab_report", "arguments": args}})
		if result := recv()["result"].(obj); result["isError"] != true {
			t.Fatalf("ab_report accepted invalid arguments %v: %v", args, result)
		}
	}
	saved, err := s.Load(p.ID)
	if err != nil || saved.Reports[2].Reason != "" {
		t.Errorf("saved report changed: %+v %v", saved, err)
	}
}

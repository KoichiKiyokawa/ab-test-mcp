package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"abflow/internal/abflow"
)

func hist(n int) []byte {
	var b strings.Builder
	b.WriteString("user_id,metric\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "u%06d,%d\n", i, i%19)
	}
	return []byte(b.String())
}

func histCUPED(n int) []byte {
	var b strings.Builder
	b.WriteString("user_id,metric,pre_metric\n")
	for i := 0; i < n; i++ {
		x := float64(i % 19)
		y := 1.5*x + float64((i*7)%5)
		fmt.Fprintf(&b, "u%06d,%.4f,%.4f\n", i, y, x)
	}
	return []byte(b.String())
}

func sampleDraft(now time.Time) abflow.Draft {
	return abflow.Draft{
		ID:              "test",
		Metric:          "revenue",
		Population:      "all assigned users",
		MetricType:      abflow.MetricMean,
		Direction:       abflow.DirectionHigher,
		Groups:          3,
		Start:           now.Add(24 * time.Hour),
		ComparisonMode:  abflow.CompareAll,
		Database:        "/tmp/test.duckdb",
		HistoricalTable: "hist",
		HistoricalEnd:   now.Add(-24 * time.Hour),
		ObservedTable:   "observed",
		TargetMDE:       .5,
	}
}

func mockQuery(_ string, q string) ([]byte, error) {
	useCUPED := strings.Contains(q, "pre_metric")
	gen := hist
	if useCUPED {
		gen = histCUPED
	}
	if strings.Contains(q, "duration_days = 7 ") {
		return gen(7000), nil
	}
	if strings.Contains(q, "duration_days = 14 ") {
		return gen(14000), nil
	}
	if strings.Contains(q, "duration_days = 21 ") {
		return gen(21000), nil
	}
	return nil, fmt.Errorf("unexpected query: %s", q)
}

func startServer(t *testing.T, s abflow.Store) (func(obj), func() obj, func()) {
	t.Helper()
	serverIn, clientOut := io.Pipe()
	clientIn, serverOut := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Serve(s, serverIn, serverOut); serverOut.Close() }()
	enc := json.NewEncoder(clientOut)
	dec := bufio.NewReader(clientIn)
	send := func(v obj) {
		t.Helper()
		v["jsonrpc"] = "2.0"
		if err := enc.Encode(v); err != nil {
			t.Fatal(err)
		}
	}
	recv := func() obj {
		t.Helper()
		line, err := dec.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var v obj
		if err = json.Unmarshal(line, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	cleanup := func() {
		clientOut.Close()
		clientIn.Close()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	return send, recv, cleanup
}

func TestMCPRegistrationAndTools(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := abflow.Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}
	send, recv, cleanup := startServer(t, s)
	defer cleanup()

	// Pre-init calls must fail
	send(obj{"id": 1, "method": "tools/list"})
	if recv()["error"] == nil {
		t.Fatal("tools/list succeeded before initialize")
	}
	send(obj{"id": 2, "method": "tools/call", "params": obj{"name": "ab_status", "arguments": obj{"id": "test"}}})
	if recv()["error"] == nil {
		t.Fatal("tools/call succeeded before initialize")
	}

	// Initialize with 2025-06-18
	send(obj{"id": 3, "method": "initialize", "params": obj{"protocolVersion": "2025-06-18", "capabilities": obj{"elicitation": obj{"form": obj{}}}}})
	initResp := recv()
	if initResp["result"].(map[string]any)["protocolVersion"] != "2025-06-18" {
		t.Fatalf("unexpected protocolVersion: %v", initResp)
	}
	// Duplicate initialize fails
	send(obj{"id": 4, "method": "initialize", "params": obj{"protocolVersion": "2025-11-25", "capabilities": obj{}}})
	if recv()["error"] == nil {
		t.Fatal("duplicate initialize succeeded")
	}
	send(obj{"method": "notifications/initialized"})

	// Ping & tools/list
	send(obj{"id": 5, "method": "ping"})
	if recv()["result"] == nil {
		t.Fatal("ping failed")
	}
	send(obj{"id": 6, "method": "tools/list"})
	listResp := recv()
	if len(listResp["result"].(map[string]any)["tools"].([]any)) != 4 {
		t.Fatalf("expected 4 tools, got %v", listResp)
	}

	// Register with CUPED
	send(obj{"id": 7, "method": "tools/call", "params": obj{"name": "ab_register", "arguments": obj{}}})
	v := recv()
	if v["method"] != "elicitation/create" {
		t.Fatal(v)
	}
	// Concurrent tool call while pending form is active
	send(obj{"id": 8, "method": "tools/call", "params": obj{"name": "ab_status", "arguments": obj{"id": "test"}}})
	if !recv()["result"].(map[string]any)["isError"].(bool) {
		t.Fatal("concurrent tool call succeeded while form pending")
	}

	d := sampleDraft(now)
	d.UseCUPED = true
	send(obj{"id": v["id"], "result": obj{"action": "accept", "content": d}})
	v = recv()
	if v["method"] != "elicitation/create" {
		t.Fatal(v)
	}
	msg := v["params"].(map[string]any)["message"].(string)
	for _, x := range []string{"7日:", "14日:", "21日:", "MDE=", "CUPED分散削減="} {
		if !strings.Contains(msg, x) {
			t.Fatal(msg)
		}
	}
	if _, err := s.Load("test"); !os.IsNotExist(err) {
		t.Fatal("registered before user approval", err)
	}
	send(obj{"id": v["id"], "result": obj{"action": "accept", "content": obj{"days": "14", "confirm": true}}})
	recv()
	if st, err := s.Load("test"); err != nil || st.Plan.Look2Days != abflow.Duration14 || !st.Plan.UseCUPED {
		t.Fatal(st, err)
	}

	// ab_status & ab_sql
	send(obj{"id": 9, "method": "tools/call", "params": obj{"name": "ab_status", "arguments": obj{"id": "test"}}})
	if recv()["result"].(map[string]any)["isError"] != nil {
		t.Fatal("ab_status failed")
	}
	send(obj{"id": 10, "method": "tools/call", "params": obj{"name": "ab_sql", "arguments": obj{"id": "test", "table": "users", "stage": "ab"}}})
	if recv()["result"].(map[string]any)["isError"] != nil {
		t.Fatal("ab_sql failed")
	}

	// ab_next -> decline first, then confirm=false, then accept=true (runs AA)
	send(obj{"id": 11, "method": "tools/call", "params": obj{"name": "ab_next", "arguments": obj{"id": "test"}}})
	v = recv()
	send(obj{"id": v["id"], "result": obj{"action": "decline"}})
	if !recv()["result"].(map[string]any)["isError"].(bool) {
		t.Fatal("decline did not return error")
	}

	send(obj{"id": 12, "method": "tools/call", "params": obj{"name": "ab_next", "arguments": obj{"id": "test"}}})
	v = recv()
	send(obj{"id": v["id"], "result": obj{"action": "accept", "content": obj{"confirm": false}}})
	if !recv()["result"].(map[string]any)["isError"].(bool) {
		t.Fatal("confirm=false did not return error")
	}

	send(obj{"id": 13, "method": "tools/call", "params": obj{"name": "ab_next", "arguments": obj{"id": "test"}}})
	v = recv()
	send(obj{"id": v["id"], "result": obj{"action": "accept", "content": obj{"confirm": true}}})
	aaResp := recv()
	if aaResp["result"].(map[string]any)["isError"] != nil {
		t.Fatalf("AA failed: %v", aaResp)
	}

	// Unknown tool & unknown method
	send(obj{"id": 14, "method": "tools/call", "params": obj{"name": "ab_unknown", "arguments": obj{}}})
	if !recv()["result"].(map[string]any)["isError"].(bool) {
		t.Fatal("unknown tool succeeded")
	}
	send(obj{"id": 15, "method": "unknown/method"})
	if recv()["error"] == nil {
		t.Fatal("unknown method succeeded")
	}
}

func TestMCPCancellationAndProtocolErrors(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := abflow.Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}
	send, recv, cleanup := startServer(t, s)
	defer cleanup()

	send(obj{"id": 1, "method": "initialize", "params": obj{"protocolVersion": "2025-11-25", "capabilities": obj{"elicitation": obj{}}}})
	recv()
	send(obj{"method": "notifications/initialized"})

	// Start ab_register then cancel it
	send(obj{"id": 2, "method": "tools/call", "params": obj{"name": "ab_register", "arguments": obj{}}})
	recv() // elicitation/create
	send(obj{"method": "notifications/cancelled", "params": obj{"requestId": 2}})
	cancelResp := recv()
	if cancelResp["error"] == nil {
		t.Fatalf("expected cancellation error, got %v", cancelResp)
	}

	// Elicitation error response from client
	send(obj{"id": 3, "method": "tools/call", "params": obj{"name": "ab_register", "arguments": obj{}}})
	v := recv()
	send(obj{"id": v["id"], "error": obj{"code": -32000, "message": "ui failed"}})
	if !recv()["result"].(map[string]any)["isError"].(bool) {
		t.Fatal("elicitation error did not fail tool call")
	}
}

func TestMCPInvalidJSONAndStrict(t *testing.T) {
	s := abflow.Store{Dir: t.TempDir()}
	input := strings.NewReader("{bad json\n{\"jsonrpc\":\"1.0\",\"id\":1,\"method\":\"ping\"}\n")
	var out strings.Builder
	if err := Serve(s, input, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "-32700") || !strings.Contains(out.String(), "-32600") {
		t.Fatalf("expected parse & version errors, got %s", out.String())
	}

	var dst struct{ A int }
	if err := strict([]byte(`{"A":1} {"A":2}`), &dst); err == nil {
		t.Fatal("trailing JSON accepted")
	}
	if err := strict([]byte(`{"B":1}`), &dst); err == nil {
		t.Fatal("unknown field accepted")
	}
	if hasForm(map[string]json.RawMessage{"elicitation": json.RawMessage(`null`)}) {
		t.Fatal("null elicitation accepted")
	}
}

func TestNoElicitationNoRegistration(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := abflow.Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}
	input := strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"protocolVersion\":\"2025-11-25\",\"capabilities\":{}}}\n{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"ab_register\",\"arguments\":{}}}\n")
	var out strings.Builder
	if err := Serve(s, input, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "refusing to proceed") || strings.Contains(out.String(), "elicitation/create") {
		t.Fatal(out.String())
	}
}

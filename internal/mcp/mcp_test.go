package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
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

func mockQuery(_ string, q string) ([]byte, error) {
	if strings.Contains(q, "information_schema.columns") {
		return []byte("table_schema,table_name,has_group\nmain,hist,0\nmain,observed,1\n"), nil
	}
	if strings.Contains(q, "epoch_us(max(cutoff_at))") {
		return []byte("cutoff_us\n1780272000000000\n"), nil
	}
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
	t.Setenv("ABFLOW_DATABASE", "/tmp/test.duckdb")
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

	properties := func() obj {
		t.Helper()
		if v["method"] != "elicitation/create" {
			t.Fatal(v)
		}
		return v["params"].(obj)["requestedSchema"].(obj)["properties"].(obj)
	}
	answer := func(a obj) {
		t.Helper()
		send(obj{"id": v["id"], "result": obj{"action": "accept", "content": a}})
		v = recv()
	}
	if props := properties(); len(props) != 1 || props["goal"] == nil {
		t.Fatal(props)
	}
	answer(obj{"goal": "新しい案内でユーザーの売上を増やす"})
	if enum := properties()["kind"].(obj)["enum"].([]any); enum[1] != "売上や時間など、1人あたりの平均" {
		t.Fatal(enum)
	}
	answer(obj{"metric": "平均売上", "kind": "売上や時間など、1人あたりの平均", "direction": "高いほど良い"})
	if props := properties(); len(props) != 1 || props["duration"] == nil {
		t.Fatal(props)
	}
	msg := v["params"].(obj)["message"].(string)
	for _, x := range []string{"7日間なら約", "14日間なら約", "21日間なら約"} {
		if !strings.Contains(msg, x) {
			t.Fatal(msg)
		}
	}
	answer(obj{"duration": "詳細設定を変更する"})
	answer(obj{"cuped": true})
	answer(obj{"duration": "14日"})
	if files, err := os.ReadDir(s.Dir); err != nil || len(files) != 0 {
		t.Fatal("registered before user approval", files, err)
	}
	answer(obj{"action": "開始日時を変更する"})
	answer(obj{"start": "2027-01-05T09:00:00+09:00"})
	answer(obj{"action": "この内容で登録する"})
	result := v["result"].(obj)
	var registered abflow.State
	if result["isError"] != nil {
		t.Fatal(result)
	}
	if err := json.Unmarshal([]byte(result["content"].([]any)[0].(obj)["text"].(string)), &registered); err != nil {
		t.Fatal(err)
	}
	id := registered.Plan.ID
	if st, err := s.Load(id); err != nil || st.Plan.Look2Days != abflow.Duration14 || !st.Plan.UseCUPED || st.Plan.TargetMDE != 0 || st.Plan.Start.Format(time.RFC3339) != "2027-01-05T00:00:00Z" {
		t.Fatal(st, err)
	}

	// ab_status & ab_sql
	send(obj{"id": 9, "method": "tools/call", "params": obj{"name": "ab_status", "arguments": obj{"id": id}}})
	if recv()["result"].(map[string]any)["isError"] != nil {
		t.Fatal("ab_status failed")
	}
	send(obj{"id": 10, "method": "tools/call", "params": obj{"name": "ab_sql", "arguments": obj{"id": id, "table": "users", "stage": "ab"}}})
	if recv()["result"].(map[string]any)["isError"] != nil {
		t.Fatal("ab_sql failed")
	}

	// ab_next -> decline first, then confirm=false, then accept=true (runs AA)
	send(obj{"id": 11, "method": "tools/call", "params": obj{"name": "ab_next", "arguments": obj{"id": id}}})
	v = recv()
	send(obj{"id": v["id"], "result": obj{"action": "decline"}})
	if !recv()["result"].(map[string]any)["isError"].(bool) {
		t.Fatal("decline did not return error")
	}

	send(obj{"id": 12, "method": "tools/call", "params": obj{"name": "ab_next", "arguments": obj{"id": id}}})
	v = recv()
	send(obj{"id": v["id"], "result": obj{"action": "accept", "content": obj{"confirm": false}}})
	if !recv()["result"].(map[string]any)["isError"].(bool) {
		t.Fatal("confirm=false did not return error")
	}

	send(obj{"id": 13, "method": "tools/call", "params": obj{"name": "ab_next", "arguments": obj{"id": id}}})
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

func TestMCPSampleRegistration(t *testing.T) {
	if _, err := exec.LookPath("duckdb"); err != nil {
		t.Skip("DuckDB CLI is not installed")
	}
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := abflow.Store{Dir: t.TempDir(), Now: func() time.Time { return now }}
	send, recv, cleanup := startServer(t, s)
	defer cleanup()
	send(obj{"id": 1, "method": "initialize", "params": obj{"capabilities": obj{"elicitation": obj{}}}})
	recv()
	send(obj{"method": "notifications/initialized"})
	request := func(id int) obj {
		t.Helper()
		send(obj{"id": id, "method": "tools/call", "params": obj{"name": "ab_register", "arguments": obj{"sample": true}}})
		v := recv()
		props := v["params"].(obj)["requestedSchema"].(obj)["properties"].(obj)
		if len(props) != 1 || props["action"].(obj)["enum"].([]any)[0] != "この内容で登録する" {
			t.Fatal(props)
		}
		return v
	}
	v := request(2)
	send(obj{"id": v["id"], "result": obj{"action": "accept", "content": obj{"action": "いったんやめる"}}})
	if recv()["result"].(obj)["isError"] == nil {
		t.Fatal("cancelled sample registered")
	}
	if files, err := os.ReadDir(s.Dir); err != nil || len(files) != 0 {
		t.Fatal("sample created before approval", files, err)
	}

	v = request(3)
	send(obj{"id": v["id"], "result": obj{"action": "accept", "content": obj{"action": "この内容で登録する"}}})
	result := recv()["result"].(obj)
	if result["isError"] != nil {
		t.Fatal(result)
	}
	var registered abflow.State
	if err := json.Unmarshal([]byte(result["content"].([]any)[0].(obj)["text"].(string)), &registered); err != nil {
		t.Fatal(err)
	}
	st, err := s.Load(registered.Plan.ID)
	if err != nil || st.Plan.Look2Days != abflow.Duration7 || st.Plan.MetricType != abflow.MetricBinary {
		t.Fatal(st, err)
	}
	for _, tt := range []struct {
		stage abflow.SnapshotStage
		days  int
		want  int
	}{{abflow.SnapshotLook1, 4, 32000}, {abflow.SnapshotLook2, 7, 56000}} {
		q, err := abflow.SnapshotSQL(st.Plan, tt.stage, tt.days)
		if err != nil {
			t.Fatal(err)
		}
		q = fmt.Sprintf("SELECT count(*) AS total, count(*) FILTER (WHERE actual_group <> expected_group) AS mismatches FROM (%s)", strings.TrimSuffix(q, ";"))
		data, err := abflow.DuckQuery(st.Plan.Database, q)
		if err != nil || strings.TrimSpace(string(data)) != fmt.Sprintf("total,mismatches\n%d,0", tt.want) {
			t.Fatalf("%d days: %s %v", tt.days, data, err)
		}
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

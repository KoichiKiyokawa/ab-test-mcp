package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
		return []byte("table_schema,table_name,has_group,has_pre_metric\nmain,hist,0,0\nmain,observed,1,0\n"), nil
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

func mockCovariateQuery(db, q string) ([]byte, error) {
	if strings.Contains(q, "information_schema.columns") {
		return []byte("table_schema,table_name,has_group,has_pre_metric\nmain,hist,0,1\nmain,observed,1,1\n"), nil
	}
	return mockQuery(db, q)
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
	s := abflow.Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockCovariateQuery}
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
	if instructions := initResp["result"].(obj)["instructions"].(string); !strings.Contains(instructions, "ab_report") {
		t.Fatalf("missing HTML report guidance: %s", instructions)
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
	tools := listResp["result"].(obj)["tools"].([]any)
	if len(tools) != 6 {
		t.Fatalf("expected 6 tools, got %v", listResp)
	}
	i := slices.IndexFunc(tools, func(v any) bool { return v.(obj)["name"] == "ab_report" })
	if i < 0 {
		t.Fatal("ab_report missing from tools/list")
	}
	reportSchema := tools[i].(obj)["inputSchema"].(obj)
	fields := reportSchema["properties"].(obj)
	if len(fields) != 4 || fields["id"].(obj)["type"] != "string" || fields["synthetic"].(obj)["type"] != "boolean" ||
		fields["image_a"].(obj)["type"] != "string" || fields["image_b"].(obj)["type"] != "string" ||
		!slices.Equal(reportSchema["required"].([]any), []any{"id"}) || reportSchema["additionalProperties"] != false {
		t.Fatalf("unexpected ab_report schema: %v", reportSchema)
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
	if props := properties(); len(props) != 2 || props["goal"] == nil || props["test_type"] == nil {
		t.Fatal(props)
	}
	answer(obj{"goal": "新しい案内でユーザーの売上を増やす"})
	props := properties()
	if len(props) != 1 || props["metric"].(obj)["default"] != "売上（対象ユーザー1人あたり）" {
		t.Fatal(props)
	}
	answer(obj{"metric": "店舗の来店率"})
	if props := properties(); len(props) != 1 || props["metric"] == nil {
		t.Fatal(props)
	}
	answer(obj{"metric": "売上（対象ユーザー1人あたり）"})
	if props := properties(); len(props) != 1 || props["duration"] == nil {
		t.Fatal(props)
	}
	msg := v["params"].(obj)["message"].(string)
	for _, x := range []string{
		"7日間なら約", "14日間なら約", "21日間なら約",
		"対象者は合計7000人、売上（対象ユーザー1人あたり）の平均は15.491）", "CUPEDを自動適用",
	} {
		if !strings.Contains(msg, x) {
			t.Fatal(msg)
		}
	}
	answer(obj{"duration": "詳細設定を変更する"})
	if properties()["cuped"] != nil {
		t.Fatal("manual CUPED toggle")
	}
	answer(obj{"groups": 2})
	if msg := v["params"].(obj)["message"].(string); !strings.Contains(msg, "対象者は合計7000人、売上（対象ユーザー1人あたり）の平均は15.491）") {
		t.Fatal(msg)
	}
	answer(obj{"duration": "14日"})
	if summary := v["params"].(obj)["message"].(string); !strings.Contains(summary, "pre_metric") || strings.Contains(summary, selectionSummary) {
		t.Fatal(summary)
	}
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

func testMetricDatabase(t *testing.T) string {
	t.Helper()
	duckdb, err := exec.LookPath("duckdb")
	if err != nil {
		t.Skip("DuckDB CLI is not installed")
	}
	db := filepath.Join(t.TempDir(), "metric.duckdb")
	cmd := exec.Command(duckdb, "-batch", "-bail", db, "-c", `
CREATE TABLE hist AS
SELECT d AS duration_days, TIMESTAMPTZ '2026-12-01T00:00:00Z' AS cutoff_at,
       i::VARCHAR AS user_id, (i % 2)::DOUBLE AS metric
FROM (VALUES (7), (14), (21)) AS durations(d) CROSS JOIN range(120) AS users(i);
CREATE TABLE observed (duration_days INTEGER, cutoff_at TIMESTAMPTZ, user_id VARCHAR, metric DOUBLE, actual_group INTEGER);
`)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, output)
	}

	return db
}

func TestMCPDatabaseRecovery(t *testing.T) {
	s := abflow.Store{Dir: t.TempDir(), Now: func() time.Time {
		return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	}}
	path := filepath.Join(t.TempDir(), "sample.duckdb")
	send, recv, cleanup := startServer(t, s)
	defer cleanup()
	send(obj{"id": 1, "method": "initialize", "params": obj{"capabilities": obj{"elicitation": obj{}}}})
	recv()
	send(obj{"method": "notifications/initialized"})
	send(obj{"id": 2, "method": "tools/call", "params": obj{"name": "ab_register", "arguments": obj{
		"goal": "購入率を上げる", "database": path,
	}}})
	form := recv()
	answer := func(content obj, field string, hints ...string) {
		t.Helper()
		send(obj{"id": form["id"], "result": obj{"action": "accept", "content": content}})
		form = recv()
		if form["method"] != "elicitation/create" {
			t.Fatal(form)
		}
		params := form["params"].(obj)
		if params["requestedSchema"].(obj)["properties"].(obj)[field] == nil {
			t.Fatalf("missing %s field: %v", field, params)
		}
		msg := params["message"].(string)
		for _, hint := range hints {
			if !strings.Contains(msg, hint) {
				t.Errorf("missing %q in %q", hint, msg)
			}
		}
		for _, raw := range []string{"no such file", "DuckDB query failed", "not a valid", "SELECT"} {
			if strings.Contains(msg, raw) {
				t.Errorf("raw error in %q", msg)
			}
		}
	}
	answer(obj{"metric": "購入率"}, "database", path, "見つかりません", "ファイル名")
	db := testMetricDatabase(t)
	if err := os.WriteFile(path, []byte("plain text"), 0600); err != nil {
		t.Fatal(err)
	}
	answer(obj{"database": path}, "database", path, "DuckDB 形式", "読み取り権限")
	answer(obj{"database": db}, "duration")
}

func TestDatabaseUnknownError(t *testing.T) {
	s := abflow.Store{Query: func(_, sql string) ([]byte, error) {
		return nil, fmt.Errorf("%s: %w", sql, &os.PathError{Op: "open", Path: "private-file", Err: os.ErrNotExist})
	}}
	var r registration
	form, err := r.selectDatabase(s, "sample.duckdb")
	if err != nil {
		t.Fatal(err)
	}
	msg := form["message"].(string)
	if strings.Contains(msg, "見つかりません") || strings.Contains(msg, "SELECT") || strings.Contains(msg, "private-file") {
		t.Fatalf("misleading or unsafe guidance: %s", msg)
	}
}

func TestDatabaseMissingCLI(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	path := filepath.Join(t.TempDir(), "sample.duckdb")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var r registration
	form, err := r.selectDatabase(abflow.Store{}, path)
	if form != nil || err == nil || !strings.Contains(err.Error(), "DuckDB CLI") ||
		!strings.Contains(err.Error(), "PATH") || strings.Contains(err.Error(), "exec:") {
		t.Fatalf("expected CLI setup guidance without a path prompt, got %v, %v", form, err)
	}
}

func TestMCPInvalidBinaryHistoryGuidance(t *testing.T) {
	for _, value := range []string{"2.5", "NULL", "'private-value'"} {
		t.Run(value, func(t *testing.T) {
			db := testMetricDatabase(t)
			cmd := exec.Command("duckdb", "-batch", "-bail", db, "-c", `
				ALTER TABLE hist ALTER metric TYPE VARCHAR;
				UPDATE hist SET user_id = 'private-id', metric = `+value+`
				WHERE duration_days = 14 AND user_id = '0';`)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("fixture: %v: %s", err, out)
			}
			s := abflow.Store{Dir: t.TempDir(), Now: func() time.Time {
				return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
			}}
			send, recv, cleanup := startServer(t, s)
			defer cleanup()
			send(obj{"id": 1, "method": "initialize", "params": obj{"capabilities": obj{"elicitation": obj{}}}})
			recv()
			send(obj{"method": "notifications/initialized"})
			send(obj{"id": 2, "method": "tools/call", "params": obj{"name": "ab_register", "arguments": obj{
				"goal": "購入率を上げる", "database": db,
			}}})
			form := recv()
			send(obj{"id": form["id"], "result": obj{"action": "accept", "content": obj{"metric": "購入率"}}})
			reply := recv()
			result, ok := reply["result"].(obj)
			if !ok || result["isError"] != true {
				t.Fatalf("invalid metric accepted: %v", reply)
			}
			msg := result["content"].([]any)[0].(obj)["text"].(string)
			for _, want := range []string{"main.hist", "14日分", "metric", "条件を満たした", " 1", " 0"} {
				if !strings.Contains(msg, want) {
					t.Errorf("missing %q in %q", want, msg)
				}
			}
			if strings.Contains(msg, "private-") || strings.Contains(msg, "2.5") {
				t.Fatalf("error contains a data value: %s", msg)
			}
		})
	}
}

func TestMCPRetentionRegistration(t *testing.T) {
	db := testMetricDatabase(t)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := abflow.Store{Dir: t.TempDir(), Now: func() time.Time { return now }}
	send, recv, cleanup := startServer(t, s)
	defer cleanup()
	send(obj{"id": 1, "method": "initialize", "params": obj{"capabilities": obj{"elicitation": obj{}}}})
	recv()
	send(obj{"method": "notifications/initialized"})
	send(obj{"id": 2, "method": "tools/call", "params": obj{"name": "ab_register", "arguments": obj{
		"goal": "注文履歴から同じ商品を買いやすくする", "metric": "再購入率", "database": db,
	}}})
	v := recv()
	params := func() obj {
		t.Helper()
		if v["method"] != "elicitation/create" {
			t.Fatal(v)
		}
		return v["params"].(obj)
	}
	properties := func() obj {
		return params()["requestedSchema"].(obj)["properties"].(obj)
	}
	answer := func(content obj) {
		t.Helper()
		send(obj{"id": v["id"], "result": obj{"action": "accept", "content": content}})
		v = recv()
	}
	if props := properties(); len(props) != 1 || props["metric"].(obj)["default"] != "継続率" {
		t.Fatal(props)
	}
	answer(obj{"metric": "継続率"})
	if props := properties(); len(props) != 2 || props["event"].(obj)["default"] != "再購入する" {
		t.Fatal(props)
	}
	answer(obj{"event": "再購入する"})
	if !strings.Contains(params()["message"].(string), "許容する売上の減少率") {
		t.Fatal(v)
	}
	answer(obj{"event": "再購入する", "max_sales_decline_percent": 2.5})
	if msg := params()["message"].(string); !strings.Contains(msg, "最終観測期間") || !strings.Contains(msg, "対象者は合計120人、継続率は50%") {
		t.Fatal(v)
	}
	answer(obj{"duration": "14日"})
	summary := params()["message"].(string)
	for _, want := range []string{"割付後に再購入", "14日間", "売上ガードレール", "2.5%", "別途確認"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary missing %s: %s", want, summary)
		}
	}
	answer(obj{"action": "この内容で登録する"})
	result := v["result"].(obj)
	if result["isError"] != nil {
		t.Fatal(result)
	}
	var registered abflow.State
	if err := json.Unmarshal([]byte(result["content"].([]any)[0].(obj)["text"].(string)), &registered); err != nil {
		t.Fatal(err)
	}
	plan := registered.Plan
	if plan.MetricType != abflow.MetricBinary || plan.Direction != abflow.DirectionHigher ||
		plan.Look2Days != abflow.Duration14 || plan.SalesGuardrail == nil || plan.SalesGuardrail.MaxDeclinePercent != 2.5 {
		t.Fatalf("unexpected retention plan: %+v", plan)
	}
	if _, err := s.Load(plan.ID); err != nil {
		t.Fatal(err)
	}
}

func TestMCPAddAndReuseTeamKPI(t *testing.T) {
	db := testMetricDatabase(t)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	open := func(t *testing.T) (func(obj), func() obj) {
		t.Helper()
		s := abflow.Store{Dir: dir, Now: func() time.Time { return now }}
		send, recv, cleanup := startServer(t, s)
		t.Cleanup(cleanup)
		send(obj{"id": 1, "method": "initialize", "params": obj{"capabilities": obj{"elicitation": obj{}}}})
		recv()
		send(obj{"method": "notifications/initialized"})
		return send, recv
	}
	add := obj{
		"user_description": "返品したユーザーの割合を減らしたい",
		"name":             "返品率", "definition": "期間中に返品した対象ユーザーは1、それ以外は0",
		"metric_type": "binary", "direction": "lower",
	}

	t.Run("one question before drafting", func(t *testing.T) {
		send, recv := open(t)
		question := func(id int, args obj) string {
			t.Helper()
			send(obj{"id": id, "method": "tools/call", "params": obj{"name": "ab_kpi_add", "arguments": args}})
			v := recv()
			if v["method"] != nil {
				t.Fatal(v)
			}
			var result struct{ Question string }
			if err := json.Unmarshal([]byte(v["result"].(obj)["content"].([]any)[0].(obj)["text"].(string)), &result); err != nil {
				t.Fatal(err)
			}
			return result.Question
		}
		if q := question(2, obj{}); q != "何を測りたいですか？ たとえば「返品したユーザーの割合を減らしたい」です。" {
			t.Fatal(q)
		}
		if q := question(3, obj{
			"user_description": "返品率を見たい", "name": "返品率",
			"definition": "期間中に返品した対象ユーザーは1、それ以外は0", "metric_type": "binary",
		}); q != "「返品率」は、高いほど良いですか？ それとも低いほど良いですか？" {
			t.Fatal(q)
		}
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatal(files, err)
		}
	})

	t.Run("confirm before storing", func(t *testing.T) {
		send, recv := open(t)
		define := func(id int) obj {
			t.Helper()
			send(obj{"id": id, "method": "tools/call", "params": obj{"name": "ab_kpi_add", "arguments": add}})
			v := recv()
			if v["method"] != "elicitation/create" {
				t.Fatal(v)
			}
			params := v["params"].(obj)
			props := params["requestedSchema"].(obj)["properties"].(obj)
			msg := params["message"].(string)
			if len(props) != 1 || props["action"] == nil || !strings.Contains(msg, "返品率") || !strings.Contains(msg, "低いほど良い") {
				t.Fatal(v)
			}
			return v
		}
		v := define(2)
		send(obj{"id": v["id"], "result": obj{"action": "decline"}})
		if recv()["result"].(obj)["isError"] == nil {
			t.Fatal("declined KPI succeeded")
		}
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatal("declined KPI was persisted", files, err)
		}
		v = define(3)
		send(obj{"id": v["id"], "result": obj{"action": "accept", "content": obj{"action": "この内容でKPIを保存する"}}})
		if result := recv()["result"].(obj); result["isError"] != nil {
			t.Fatal(result)
		}
		v = define(4)
		send(obj{"id": v["id"], "result": obj{"action": "accept", "content": obj{"action": "この内容でKPIを保存する"}}})
		if result := recv()["result"].(obj); result["isError"] != true || !strings.Contains(result["content"].([]any)[0].(obj)["text"].(string), "すでに") {
			t.Fatal(result)
		}
	})

	t.Run("select saved KPI in a new session", func(t *testing.T) {
		send, recv := open(t)
		send(obj{"id": 2, "method": "tools/call", "params": obj{"name": "ab_register", "arguments": obj{
			"goal": "サイズ説明を明確にして返品を減らす", "metric": "返品率", "database": db,
		}}})
		v := recv()
		choice := v["params"].(obj)["requestedSchema"].(obj)["properties"].(obj)["metric"].(obj)
		if choice["default"] != "返品率" || !slices.Contains(choice["enum"].([]any), any("返品率")) {
			t.Fatal(choice)
		}
		answer := func(content obj) obj {
			t.Helper()
			send(obj{"id": v["id"], "result": obj{"action": "accept", "content": content}})
			v = recv()
			return v
		}
		answer(obj{"metric": "返品率"})
		answer(obj{"duration": "14日"})
		if msg := v["params"].(obj)["message"].(string); !strings.Contains(msg, "期間中に返品した対象ユーザーは1") || !strings.Contains(msg, "低いほど良い") {
			t.Fatal(msg)
		}
		result := answer(obj{"action": "この内容で登録する"})["result"].(obj)
		if result["isError"] != nil {
			t.Fatal(result)
		}
		var registered abflow.State
		if err := json.Unmarshal([]byte(result["content"].([]any)[0].(obj)["text"].(string)), &registered); err != nil {
			t.Fatal(err)
		}
		plan := registered.Plan
		if plan.Metric != "返品率（期間中に返品した対象ユーザーは1、それ以外は0）" ||
			plan.MetricType != abflow.MetricBinary || plan.Direction != abflow.DirectionLower || plan.SalesGuardrail != nil {
			t.Fatalf("unexpected plan: %+v", plan)
		}
	})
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
	if err != nil || st.Plan.Look2Days != abflow.Duration7 || st.Plan.MetricType != abflow.MetricBinary || st.Plan.SeedFinder == nil {
		t.Fatal(st, err)
	}
	send(obj{"id": 4, "method": "tools/call", "params": obj{"name": "ab_report", "arguments": obj{"id": st.Plan.ID}}})
	raw := recv()["result"].(obj)["content"].([]any)[0].(obj)["text"].(string)
	var report abflow.HTMLReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil || !report.Synthetic || report.Status != abflow.StatusRegistered {
		t.Fatalf("expected synthetic sample report: %s %v", raw, err)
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

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func closeTo(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > math.Max(1e-40, math.Abs(want)*1e-8) {
		t.Fatalf("got %.17g want %.17g", got, want)
	}
}
func TestScipyReference(t *testing.T) {
	for _, v := range [][3]float64{{2, 7, .08561932856297605}, {3.5, 1.5, .10822595498965777}, {0, 30, 1}, {4, 100, .00012152364430076177}, {12, 2000, 4.3657024952174695e-32}} {
		p, e := tP(v[0], v[1])
		if e != nil {
			t.Fatal(e)
		}
		closeTo(t, p, v[2])
	}
	for _, v := range [][3]float64{{2, 1, .15729920705028105}, {10, 4, .04042768199451279}, {22, 12, .037519814101927236}, {900, 1000, .9892827619087102}} {
		p, e := gammaQ(v[1]/2, v[0]/2)
		if e != nil {
			t.Fatal(e)
		}
		closeTo(t, p, v[2])
	}
	var a, b Moments
	for i := 1; i <= 100; i++ {
		a.Add(float64(i))
	}
	for i := 1; i <= 120; i++ {
		b.Add(float64(i + 6))
	}
	r, e := welch(a, b, .025)
	if e != nil {
		t.Fatal(e)
	}
	closeTo(t, r.P, .00025353459821551177)
	closeTo(t, r.Lower, 6.292318285919563)
	closeTo(t, r.Upper, 25.707681714080444)
}
func TestGroupWeights(t *testing.T) {
	for _, n := range []int{2, 3, 7, 100, 9999, 10000} {
		counts := make([]int, n)
		for b := 0; b < 10000; b++ {
			counts[b*n/10000]++
		}
		for g, c := range counts {
			closeTo(t, groupWeight(g, n), float64(c)/10000)
		}
	}
	if group("salt", "user", 3) != group("salt", "user", 3) {
		t.Fatal("unstable")
	}
}
func hist(n int) []byte {
	var b strings.Builder
	b.WriteString("user_id,metric\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "u%06d,%d\n", i, i%19)
	}
	return []byte(b.String())
}
func draft(now time.Time) Draft {
	return Draft{ID: "test", Metric: "revenue", Population: "all assigned users", MetricType: "mean", Direction: "higher", Groups: 3, Start: now.Add(24 * time.Hour), ComparisonMode: "all", Database: "/tmp/test.duckdb", HistoricalTable: "hist", HistoricalEnd: now.Add(-24 * time.Hour), ObservedTable: "observed", TargetMDE: .5}
}
func mockQuery(_ string, q string) ([]byte, error) {
	if strings.Contains(q, "duration_days = 7 ") {
		return hist(7000), nil
	}
	if strings.Contains(q, "duration_days = 14 ") {
		return hist(14000), nil
	}
	if strings.Contains(q, "duration_days = 21 ") {
		return hist(21000), nil
	}
	return nil, fmt.Errorf("unexpected query: %s", q)
}
func TestPlanAndWorkflow(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}
	d := draft(now)
	cs, e := s.candidates(d)
	if e != nil {
		t.Fatal(e)
	}
	if !(cs[0].MDE > cs[1].MDE && cs[1].MDE > cs[2].MDE) {
		t.Fatal(cs)
	}
	if _, e = s.registerDraft(d, cs, 14, false); e == nil {
		t.Fatal("registered without consent")
	}
	st, e := s.registerDraft(d, cs, 14, true)
	if e != nil {
		t.Fatal(e)
	}
	if st.Plan.Look1Days != 7 || st.Plan.Look2Days != 14 {
		t.Fatal(st.Plan)
	}
	if _, e = s.registerDraft(d, cs, 14, true); e == nil {
		t.Fatal("duplicate registration")
	}
	// fixed salt for reproducible state-machine fixture, never exposed through MCP.
	st.Plan.Salt = "00000000000000000000000000000000"
	st.PlanSHA = planHash(st.Plan)
	if e = s.save(st); e != nil {
		t.Fatal(e)
	}
	if _, e = s.run(st.Plan.ID, "look1", st.Plan.cut(1), hist(14000)); e == nil {
		t.Fatal("AA bypass")
	}
	r, e := s.runDuck(st.Plan.ID, "aa", st.Plan.HistoricalEnd)
	if e != nil || r.Outcome != "AA_PASSED" {
		t.Fatalf("AA: %+v %v", r, e)
	}
	if _, _, e = st.next(now); e != nil {
		t.Fatal(e)
	} // old state remains registered
	now = st.Plan.cut(1).Add(-time.Second)
	fresh, _ := s.load(st.Plan.ID)
	if _, _, e = fresh.next(now); e == nil {
		t.Fatal("early look")
	}
	observed := func(n int) []byte {
		var b strings.Builder
		b.WriteString("user_id,metric,actual_group,expected_group\n")
		for i := 0; i < n; i++ {
			id := fmt.Sprintf("u%06d", i)
			g := group(st.Plan.Salt, id, 3)
			fmt.Fprintf(&b, "%s,%d,%d,%d\n", id, i%19+g*5, g, g)
		}
		return []byte(b.String())
	}
	now = st.Plan.cut(1)
	r, e = s.run(st.Plan.ID, "look1", now, observed(7000))
	if e != nil || r.Outcome != "CONTINUE" || r.BestGroup != nil {
		t.Fatalf("look1: %+v %v", r, e)
	}
	if _, e = s.run(st.Plan.ID, "look1", now, observed(7000)); e == nil {
		t.Fatal("repeated first look")
	}
	now = st.Plan.cut(2)
	if _, e = s.run(st.Plan.ID, "look2", now, observed(6000)); e == nil {
		t.Fatal("missing cumulative users")
	}
	r, e = s.run(st.Plan.ID, "look2", now, observed(14000))
	if e != nil || r.Outcome != "COMPLETE" || r.BestGroup == nil || *r.BestGroup != 2 {
		t.Fatalf("look2: %+v %v", r, e)
	}
	if _, e = s.run(st.Plan.ID, "look2", now, observed(14000)); e == nil {
		t.Fatal("third look")
	}
	fresh, e = s.load(st.Plan.ID)
	if e != nil || len(fresh.Reports) != 3 {
		t.Fatal(e)
	}
	closeTo(t, fresh.Reports[1].Alpha, .025/3)
}
func TestDataValidation(t *testing.T) {
	p := draft(time.Now()).plan()
	p.Salt = "00000000000000000000000000000000"
	g := group(p.Salt, "u", p.Groups)
	for _, b := range []string{"user_id,metric\nu,NaN\n", "user_id,metric\nu,1\nu,2\n"} {
		if _, e := readData([]byte(b), p, "aa"); e == nil {
			t.Fatal("bad data accepted")
		}
	}
	b := fmt.Sprintf("user_id,metric,actual_group\nu,1,%d\n", (g+1)%3)
	if _, e := readData([]byte(b), p, "look1"); e == nil {
		t.Fatal("assignment mismatch accepted")
	}
	if _, e := assignmentSQL(p, "foo; DROP TABLE hist", "ab"); e == nil {
		t.Fatal("SQL injection")
	}
}
func TestSRMStopsBeforeEffect(t *testing.T) {
	p := draft(time.Now()).plan()
	d := Dataset{Groups: make([]Moments, 3), IDs: make([]string, 1000)}
	for i := 0; i < 1000; i++ {
		d.Groups[0].Add(float64(i % 2))
	}
	r, e := analyze(p, d, "look1", time.Now(), time.Now())
	if e != nil || r.Outcome != "STOPPED" || len(r.Comparisons) != 0 {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestMCPRegistration(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}
	serverIn, clientOut := io.Pipe()
	clientIn, serverOut := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- serve(s, serverIn, serverOut); serverOut.Close() }()
	defer func() { clientOut.Close(); clientIn.Close() }()
	enc := json.NewEncoder(clientOut)
	dec := bufio.NewReader(clientIn)
	send := func(v obj) {
		t.Helper()
		v["jsonrpc"] = "2.0"
		if e := enc.Encode(v); e != nil {
			t.Fatal(e)
		}
	}
	recv := func() obj {
		t.Helper()
		line, e := dec.ReadBytes('\n')
		if e != nil {
			t.Fatal(e)
		}
		var v obj
		if e = json.Unmarshal(line, &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	send(obj{"id": 1, "method": "initialize", "params": obj{"protocolVersion": "2025-11-25", "capabilities": obj{"elicitation": obj{"form": obj{}}}}})
	recv()
	send(obj{"method": "notifications/initialized"})
	send(obj{"id": 2, "method": "tools/call", "params": obj{"name": "ab_register", "arguments": obj{}}})
	v := recv()
	if v["method"] != "elicitation/create" {
		t.Fatal(v)
	}
	send(obj{"id": v["id"], "result": obj{"action": "accept", "content": draft(now)}})
	v = recv()
	if v["method"] != "elicitation/create" {
		t.Fatal(v)
	}
	msg := v["params"].(map[string]any)["message"].(string)
	for _, x := range []string{"7日:", "14日:", "21日:", "MDE="} {
		if !strings.Contains(msg, x) {
			t.Fatal(msg)
		}
	}
	if _, e := s.load("test"); !os.IsNotExist(e) {
		t.Fatal("registered before user approval", e)
	}
	send(obj{"id": v["id"], "result": obj{"action": "accept", "content": obj{"days": "14", "confirm": true}}})
	recv()
	if st, e := s.load("test"); e != nil || st.Plan.Look2Days != 14 {
		t.Fatal(st, e)
	}
	clientOut.Close()
	if e := <-done; e != nil {
		t.Fatal(e)
	}
}
func TestDuckDBIntegration(t *testing.T) {
	cli, e := exec.LookPath("duckdb")
	if e != nil {
		t.Skip("DuckDB CLI not installed")
	}
	db := filepath.Join(t.TempDir(), "test.duckdb")
	cmd := exec.Command(cli, db, "-c", `CREATE TABLE users AS SELECT 'u'||i::VARCHAR AS user_id FROM range(1000) t(i);`)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("%s %v", b, e)
	}
	p := draft(time.Now()).plan()
	p.Salt = "00000000000000000000000000000000"
	for _, stage := range []string{"aa", "ab"} {
		q, e := assignmentSQL(p, "users", stage)
		if e != nil {
			t.Fatal(e)
		}
		b, e := duckQuery(db, q)
		if e != nil {
			t.Fatal(e)
		}
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(lines) != 1001 {
			t.Fatalf("wrong result count %d", len(lines))
		}
		salt := p.Salt
		if stage == "aa" {
			salt += "-aa"
		}
		for _, line := range lines[1:] {
			fields := strings.Split(line, ",")
			if len(fields) != 2 || fields[1] != fmt.Sprint(group(salt, fields[0], 3)) {
				t.Fatal(line)
			}
		}
	}
}

func TestHistoricalChangeRejected(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}
	d := draft(now)
	cs, e := s.candidates(d)
	if e != nil {
		t.Fatal(e)
	}
	st, e := s.registerDraft(d, cs, 7, true)
	if e != nil {
		t.Fatal(e)
	}
	s.Query = func(_, q string) ([]byte, error) { return hist(7001), nil }
	if _, e = s.runDuck(st.Plan.ID, "aa", st.Plan.HistoricalEnd); e == nil {
		t.Fatal("changed historical snapshot accepted")
	}
}
func TestNoElicitationNoRegistration(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}
	input := strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"protocolVersion\":\"2025-11-25\",\"capabilities\":{}}}\n{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"ab_register\",\"arguments\":{}}}\n")
	var out strings.Builder
	if e := serve(s, input, &out); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "refusing to proceed") || strings.Contains(out.String(), "elicitation/create") {
		t.Fatal(out.String())
	}
}

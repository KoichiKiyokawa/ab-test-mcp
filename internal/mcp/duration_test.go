package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"abflow/internal/abflow"
)

func TestDurationAfterChangingSettings(t *testing.T) {
	s := abflow.Store{Dir: t.TempDir(), Query: mockCovariateQuery, Now: func() time.Time {
		return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	}}
	var r registration
	if _, err := r.start(s, registerArgs{Goal: "売上を増やす", Database: "/tmp/test.duckdb"}); err != nil {
		t.Fatal(err)
	}
	answer := func(input string) string {
		t.Helper()
		form, err := r.collect(s, json.RawMessage(input))
		if err != nil {
			t.Fatal(err)
		}
		return form["message"].(string)
	}
	msg := answer(`{"metric":"売上（対象ユーザー1人あたり）"}`)
	if !strings.Contains(msg, "CUPED") || !strings.Contains(msg, "分散低減率") || strings.Count(msg, "事前平均比") != 3 {
		t.Error(msg)
	}
	answer(`{"duration":"詳細設定を変更する"}`)
	msg = answer(`{"population":"商品が入った状態で購入手続きを開いたゲストと会員"}`)
	for _, want := range []string{"CUPEDを自動適用", "商品が入った状態で購入手続きを開いたゲストと会員", "計画に記録", "テーブルを自動で絞り込みません"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q: %s", want, msg)
		}
	}
	if strings.Count(msg, "事前データでの分散低減率") != 3 || strings.Count(msg, "事前平均比") != 3 {
		t.Error(msg)
	}
}

func TestDurationEstimatePercentages(t *testing.T) {
	r := registration{
		draft:        abflow.Draft{MetricType: abflow.MetricMean, Groups: 2, UseCUPED: true},
		metricChoice: "売上",
		candidates: []abflow.Candidate{
			{Days: 7, HistoricalN: 600, MinExpectedN: 300, Mean: 10000, MDE: 425, Relative: new(4.25), CUPEDVarianceReduction: new(2.75)},
			{Days: 14, HistoricalN: 600, MinExpectedN: 300, Mean: 0, MDE: 420, CUPEDVarianceReduction: new(0.0)},
			{Days: 21, HistoricalN: 600, MinExpectedN: 300, Mean: -100, MDE: 5, Relative: new(5.0), CUPEDVarianceReduction: new(12.0)},
		},
	}
	msg := r.durationForm()["message"].(string)
	if !strings.Contains(msg, "7日間なら約425の差") || !strings.Contains(msg, "事前平均比 約4.25%") || strings.Count(msg, "事前平均比") != 1 ||
		!strings.Contains(msg, "分散低減率 2.75%") || !strings.Contains(msg, "分散低減率 0%") {
		t.Error(msg)
	}

	r.draft.MetricType = abflow.MetricBinary
	r.metricChoice = "購入率"
	r.candidates = []abflow.Candidate{
		{Days: 7, HistoricalN: 600, HistoricalEvents: new(0), MinExpectedN: 300},
		{Days: 14, HistoricalN: 600, HistoricalEvents: new(120), MinExpectedN: 300, Mean: 0.2, MDE: 0.04, Relative: new(20.0), CUPEDVarianceReduction: new(3.5)},
	}
	msg = r.durationForm()["message"].(string)
	if !strings.Contains(msg, "7日間は選べません") || !strings.Contains(msg, "14日間なら約4ポイントの差") ||
		strings.Contains(msg, "事前平均比") || strings.Contains(msg, "割合が50%") || strings.Count(msg, "分散低減率") != 1 || !strings.Contains(msg, "分散低減率 3.5%") {
		t.Error(msg)
	}
}

func TestDurationSampleSizeForTarget(t *testing.T) {
	r := registration{
		draft:        abflow.Draft{MetricType: abflow.MetricMean, Groups: 3, UseCUPED: true, TargetMDE: 4},
		metricChoice: "売上",
		candidates: []abflow.Candidate{
			{Days: 7, HistoricalN: 601, MinExpectedN: 200, MDE: 5, CUPEDVarianceReduction: new(25.0)},
			{Days: 14, HistoricalN: 900, MinExpectedN: 299, MDE: 4},
			{Days: 21, HistoricalN: 1200, MinExpectedN: 399, MDE: 2},
		},
	}
	form := r.durationForm()
	msg := form["message"].(string)
	for _, want := range []string{"見込み人数は合計601人、必要人数は約940人", "見込み人数は合計900人、必要人数は約900人", "見込み人数は合計1200人、必要人数は約300人"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q: %s", want, msg)
		}
	}
	if strings.Count(msg, "人数が足りない") != 1 || form["requestedSchema"].(obj)["properties"].(obj)["duration"].(obj)["default"] != "14日" {
		t.Error(msg)
	}
	r.draft.MetricType, r.draft.TargetMDE = abflow.MetricBinary, .02
	r.candidates = []abflow.Candidate{
		{Days: 7, HistoricalN: 600, HistoricalEvents: new(0), MinExpectedN: 199},
		{Days: 14, HistoricalN: 600, HistoricalEvents: new(120), MinExpectedN: 199, Mean: .2, MDE: .04},
	}
	msg = r.durationForm()["message"].(string)
	if !strings.Contains(msg, "希望する差は2ポイント") || !strings.Contains(msg, "見込み人数は合計600人、必要人数は約2400人") || strings.Count(msg, "見込み人数は合計") != 1 {
		t.Error(msg)
	}
	r.draft.TargetMDE = 0
	if msg = r.durationForm()["message"].(string); strings.Contains(msg, "必要人数") {
		t.Error(msg)
	}
	for _, target := range []float64{1e-15, 1e-300, 1e300} {
		r.draft.TargetMDE = target
		msg = r.durationForm()["message"].(string)
		if !strings.Contains(msg, "必要人数は見積もれません") || strings.Contains(msg, "Inf") || strings.Contains(msg, "NaN") {
			t.Error(msg)
		}
	}
}

func TestCUPEDTracksSelectedDuration(t *testing.T) {
	s := abflow.Store{Dir: t.TempDir(), Now: func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }, Query: func(db, sql string) ([]byte, error) {
		if strings.Contains(sql, "duration_days = 7 ") && strings.Contains(sql, "pre_metric") {
			return []byte("user_id,metric,pre_metric\nu,1,\n"), nil
		}
		return mockCovariateQuery(db, sql)
	}}
	var r registration
	if _, err := r.start(s, registerArgs{Goal: "売上を増やす", Database: "/tmp/test.duckdb"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.collect(s, json.RawMessage(`{"metric":"売上（対象ユーザー1人あたり）"}`)); err != nil {
		t.Fatal(err)
	}
	for _, days := range []string{"14日", "7日", "21日"} {
		form, err := r.collect(s, json.RawMessage(`{"duration":"`+days+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		adjusted := days != "7日"
		if r.draft.UseCUPED != adjusted || strings.Contains(form["message"].(string), "CUPEDを自動適用") != adjusted {
			t.Fatal(form)
		}
		if _, _, err := r.decide(s, json.RawMessage(`{"action":"期間を変更する"}`)); err != nil {
			t.Fatal(err)
		}
	}
}

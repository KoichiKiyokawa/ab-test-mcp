package mcp

import (
	"strings"
	"testing"
	"time"

	"abflow/internal/abflow"
)

func TestNextMetricConfirmation(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, metric := range []struct {
		name, definition string
		kind             abflow.MetricType
		direction        abflow.Direction
	}{
		{"商品詳細閲覧率", "商品詳細を閲覧した対象者の割合", abflow.MetricBinary, abflow.DirectionHigher},
		{"郵便番号の検証エラー率", "郵便番号の検証エラーが発生した対象者の割合", abflow.MetricBinary, abflow.DirectionLower},
		{abflow.SalesKPI, "期間中の対象ユーザーごとの売上額（購入しなかったユーザーは0）", abflow.MetricMean, abflow.DirectionHigher},
	} {
		p := abflow.Draft{
			ID: "checkout", Metric: metric.name + "（" + metric.definition + "）", Population: "全員",
			MetricType: metric.kind, Direction: metric.direction, Groups: 2, ComparisonMode: abflow.CompareControl,
			Start: start, HistoricalEnd: start.Add(-time.Hour),
			Database: "/tmp/test.duckdb", HistoricalTable: "hist", ObservedTable: "observed",
		}.Plan()
		p.Salt = "00000000000000000000000000000000"
		aa := abflow.Report{Stage: abflow.AnalysisAA, Outcome: abflow.OutcomeAAPassed}
		interim := abflow.Report{Stage: abflow.AnalysisLook1, Outcome: abflow.OutcomeContinue}
		for _, stage := range []struct {
			label   string
			cut     time.Time
			status  abflow.ExperimentStatus
			reports []abflow.Report
			ids     []string
		}{
			{"開始前の確認（A/Aテスト）", p.HistoricalEnd, abflow.StatusRegistered, nil, nil},
			{"中間判定", p.Cut(abflow.Look1), abflow.StatusAAPassed, []abflow.Report{aa}, nil},
			{"本分析（最終判定）", p.Cut(abflow.Look2), abflow.StatusLook1Done, []abflow.Report{aa, interim}, []string{"user-hash"}},
		} {
			t.Run(metric.name+"/"+stage.label, func(t *testing.T) {
				s := abflow.Store{Dir: t.TempDir(), Now: func() time.Time { return stage.cut }}
				if err := s.Save(abflow.State{
					Version: 1, Plan: p, PlanSHA: abflow.PlanHash(p),
					Status: stage.status, Reports: stage.reports, FirstIDs: stage.ids,
				}); err != nil {
					t.Fatal(err)
				}
				send, recv, cleanup := startServer(t, s)
				defer cleanup()
				send(obj{"id": 1, "method": "initialize", "params": obj{"capabilities": obj{"elicitation": obj{}}}})
				recv()
				send(obj{"method": "notifications/initialized"})
				send(obj{"id": 2, "method": "tools/call", "params": obj{"name": "ab_next", "arguments": obj{"id": p.ID}}})
				v := recv()
				if v["method"] != "elicitation/create" {
					t.Fatal(v)
				}
				params := v["params"].(obj)
				msg := params["message"].(string)
				source := "実際の割付ログを含めてください"
				if stage.status == abflow.StatusRegistered {
					source = "開始前の登録済み履歴スナップショット"
				}
				for _, want := range []string{
					stage.label + "を実行しますか", "指標：" + p.Metric, "集計終了日時：" + abflow.DisplayTime(stage.cut),
					source, "値が0の人も必ず含めてください", "登録条件と一致するDuckDBテーブル",
				} {
					if !strings.Contains(msg, want) {
						t.Errorf("missing %q in %s", want, msg)
					}
				}
				if strings.Contains(msg, "未購入") || strings.Contains(msg, "未発生") {
					t.Errorf("unexpected purchase or event assumption: %s", msg)
				}
				binary := "登録した指標の条件を満たす人は1、それ以外の対象者は0です"
				if strings.Contains(msg, binary) != (metric.kind == abflow.MetricBinary) {
					t.Errorf("incorrect guidance for %s: %s", metric.kind, msg)
				}
				schema := params["requestedSchema"].(obj)
				props := schema["properties"].(obj)
				required := schema["required"].([]any)
				if len(props) != 1 || props["confirm"].(obj)["title"] != "データが登録条件と対象期間に一致することを確認しました" ||
					len(required) != 1 || required[0] != "confirm" {
					t.Errorf("unexpected confirmation: %v", schema)
				}
			})
		}
	}
}

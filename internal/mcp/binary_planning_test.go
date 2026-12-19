package mcp

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"abflow/internal/abflow"
)

func TestBinaryDurationChoices(t *testing.T) {
	for _, tc := range []struct {
		name        string
		counts      [3]int
		offered     []string
		wantDefault string
		wantMessage []string
	}{
		{"same total, different rates", [3]int{150, 180, 210}, []string{"7日", "14日", "21日"}, "7日", []string{
			"対象人数が同じ場合、割合が50%に近いほど小さな差を見つけにくくなります",
			"7日間なら約10.1ポイントの差（事前データの対象者は合計600人、カート追加率は25%）",
			"14日間なら約10.6ポイントの差（事前データの対象者は合計600人、カート追加率は30%）",
			"21日間なら約11.1ポイントの差（事前データの対象者は合計600人、カート追加率は35%）",
			"対象ユーザーと除外条件は「詳細設定を変更する」で指定できます",
		}},
		{"too few events", [3]int{12, 50, 90}, []string{"14日", "21日"}, "14日", []string{
			"7日間は選べません（事前データの対象者は合計600人、カート追加率は2%）",
			"発生12人", "非発生588人", "20人",
		}},
		{"constant durations", [3]int{0, 50, 600}, []string{"14日"}, "14日", []string{"発生0人", "非発生0人", "20人"}},
		{"all unavailable", [3]int{0, 12, 18}, nil, "", []string{"選べる期間がありません", "発生18人"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testMetricDatabase(t)
			sql := fmt.Sprintf(`DELETE FROM hist;
              INSERT INTO hist
              SELECT days, TIMESTAMPTZ '2026-12-01T00:00:00Z', i::VARCHAR, (i < events)::DOUBLE
              FROM (VALUES (7, %d), (14, %d), (21, %d)) AS periods(days, events)
              CROSS JOIN range(600) AS users(i)`, tc.counts[0], tc.counts[1], tc.counts[2])
			if out, err := exec.Command("duckdb", "-batch", "-bail", db, "-c", sql).CombinedOutput(); err != nil {
				t.Fatalf("fixture: %v: %s", err, out)
			}
			s := abflow.Store{
				Dir: t.TempDir(),
				Now: func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) },
			}
			var r registration
			if _, err := r.start(s, registerArgs{Goal: "商品の送料を示す", Database: db}); err != nil {
				t.Fatal(err)
			}
			form, err := r.collect(s, json.RawMessage(`{"metric":"カート追加率"}`))
			if err != nil {
				t.Fatal(err)
			}
			field := form["requestedSchema"].(obj)["properties"].(obj)["duration"].(obj)
			options := field["enum"].([]string)
			for _, day := range []string{"7日", "14日", "21日"} {
				if slices.Contains(options, day) != slices.Contains(tc.offered, day) {
					t.Errorf("unexpected durations %v", options)
					break
				}
			}
			if def, _ := field["default"].(string); def != tc.wantDefault {
				t.Errorf("default=%q, want %q", def, tc.wantDefault)
			}
			msg := form["message"].(string)
			for _, want := range tc.wantMessage {
				if !strings.Contains(msg, want) {
					t.Errorf("missing %q: %s", want, msg)
					break
				}
			}
			if !slices.Contains(tc.offered, "7日") {
				if _, err := r.collect(s, json.RawMessage(`{"duration":"7日"}`)); err == nil {
					t.Error("accepted disabled duration")
				}
			}
			if len(tc.offered) == 0 {
				if !slices.Contains(options, cancelPlan) {
					t.Fatalf("no exit offered: %v", options)
				}
				if _, err := r.collect(s, json.RawMessage(`{"duration":"いったんやめる"}`)); err == nil || !strings.Contains(err.Error(), "登録されませんでした") {
					t.Fatal(err)
				}
				return
			}
			if _, err := r.collect(s, json.RawMessage(`{"duration":"14日"}`)); err != nil || r.step != confirmPlan {
				t.Fatalf("14 days unavailable: %v", err)
			}
			if _, _, err := r.decide(s, json.RawMessage(`{"action":"この内容で登録する"}`)); err != nil {
				t.Fatal(err)
			}
			st, err := s.Load(r.draft.ID)
			if err != nil || st.Plan.Look2Days != abflow.Duration14 {
				t.Fatalf("14-day plan was not saved: %v", err)
			}
		})
	}
}

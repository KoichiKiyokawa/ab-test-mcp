package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"abflow/internal/abflow"
)

func TestRegistrationSchedule(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	s := abflow.Store{Dir: t.TempDir(), Now: func() time.Time { return now }, Query: mockQuery}
	check := func(form obj, start time.Time, interim, final int) {
		t.Helper()
		msg := form["message"].(string)
		if strings.Contains(msg, "日目") {
			t.Errorf("ambiguous day number in %q", msg)
		}
		for _, want := range []string{
			"開始：" + abflow.DisplayTime(start),
			fmt.Sprintf("中間判定：%sから（開始の%d日後）", abflow.DisplayTime(start.Add(time.Duration(interim)*24*time.Hour)), interim),
			fmt.Sprintf("本分析（継続時のみ）：%sから（開始の%d日後）", abflow.DisplayTime(start.Add(time.Duration(final)*24*time.Hour)), final),
			"O’Brien–Fleming", "早期終了", "0.00516579", "0.0479929",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("missing %q in %q", want, msg)
			}
		}
	}
	start := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	var sample registration
	form, err := sample.start(s, registerArgs{Sample: true})
	if err != nil {
		t.Fatal(err)
	}
	check(form, start, 4, 7)

	var r registration
	if _, err := r.start(s, registerArgs{Goal: "売上を増やす", Database: "/tmp/test.duckdb"}); err != nil {
		t.Fatal(err)
	}
	answer := func(content string) obj {
		t.Helper()
		next, _, err := r.advance(s, json.RawMessage(content))
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	answer(`{"metric":"売上（対象ユーザー1人あたり）"}`)
	check(answer(`{"duration":"7日"}`), start, 4, 7)
	answer(`{"action":"期間を変更する"}`)
	check(answer(`{"duration":"21日"}`), start, 11, 21)
	answer(`{"action":"開始日時を変更する"}`)
	start = time.Date(2027, 3, 12, 16, 30, 15, 0, time.UTC)
	check(answer(`{"start":"2027-03-13T01:30:15+09:00"}`), start, 11, 21)
	answer(`{"action":"期間を変更する"}`)
	check(answer(`{"duration":"14日"}`), start, 7, 14)
	answer(`{"action":"期間を変更する"}`)
	settings := answer(`{"duration":"詳細設定を変更する"}`)
	props := settings["requestedSchema"].(obj)["properties"].(obj)
	if _, present := props["canonical_increments"]; present || strings.Contains(settings["message"].(string), "相関") {
		t.Fatal("the user should not have to choose a correlation model")
	}
	answer(`{"groups":3,"comparison":"すべての組み合わせを比較"}`)
	all := answer(`{"duration":"14日"}`)["message"].(string)
	for _, want := range []string{"比較は3通り", "他の全グループ", "0.000688094", "0.0163898"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in %q", want, all)
		}
	}
	answer(`{"action":"期間を変更する"}`)
	answer(`{"duration":"詳細設定を変更する"}`)
	answer(`{"comparison":"現行版と各変更版を比較"}`)
	control := answer(`{"duration":"14日"}`)["message"].(string)
	if !strings.Contains(control, "比較は2通り") || !strings.Contains(control, "現行版との全比較") {
		t.Error(control)
	}
}

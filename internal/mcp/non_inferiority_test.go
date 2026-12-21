package mcp

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"abflow/internal/abflow"
)

func TestRegistrationNonInferiorityFlow(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := abflow.Store{Dir: t.TempDir(), Query: mockQuery, Now: func() time.Time { return now }}

	var r registration
	if _, err := r.start(s, registerArgs{Goal: "決済基盤を移行しても売上を悪化させない", Database: "/tmp/test.duckdb"}); err != nil {
		t.Fatal(err)
	}
	answer := func(input string) obj {
		t.Helper()
		form, err := r.collect(s, json.RawMessage(input))
		if err != nil {
			t.Fatal(err)
		}
		return form
	}

	answer(`{"metric":"売上（対象ユーザー1人あたり）"}`)
	settings := answer(`{"duration":"詳細設定を変更する"}`)
	props := settings["requestedSchema"].(obj)["properties"].(obj)
	if _, ok := props["non_inferiority_margin"]; !ok {
		t.Fatalf("missing non_inferiority_margin in settings form: %+v", props)
	}

	// Reject CompareAll combined with non-inferiority margin.
	bad := answer(`{"groups":3,"comparison":"すべての組み合わせを比較","non_inferiority_margin":0.5}`)
	if !strings.Contains(bad["message"].(string), "現行版と各変更版を比較") {
		t.Fatalf("expected CompareAll rejection message, got: %s", bad["message"])
	}

	// Valid non-inferiority setting returns duration form with non-inferiority wording.
	dur := answer(`{"non_inferiority_margin":0.5}`)
	durMsg := dur["message"].(string)
	for _, want := range []string{
		"非劣性を確認できる許容悪化幅の目安",
		"許容する悪化幅（非劣性マージン）は0.5です",
		"見込み人数は合計",
		"必要人数",
	} {
		if !strings.Contains(durMsg, want) {
			t.Errorf("missing %q in duration message: %s", want, durMsg)
		}
	}

	// Choose duration -> plan confirmation shows non-inferiority and one-sided 5% disclosures.
	planForm := answer(`{"duration":"7日"}`)
	planMsg := planForm["message"].(string)
	for _, want := range []string{
		"非劣性検定（許容する悪化幅：0.5）",
		"全体で片側5%",
		"片側 p 値の上限",
		"中間で非劣性が有意なら",
		"片側2.5%ではなく合計5%",
		"(1 − 2α)",
		"約91.5%相当",
	} {
		if !strings.Contains(planMsg, want) {
			t.Errorf("missing %q in plan message: %s", want, planMsg)
		}
	}

	// Approve plan and verify persisted non_inferiority_margin.
	_, res, err := r.advance(s, json.RawMessage(`{"action":"この内容で登録する"}`))
	if err != nil {
		t.Fatal(err)
	}
	st := res.(abflow.State)
	if st.Plan.NonInferiorityMargin != 0.5 || !st.Plan.IsNonInferiority() {
		t.Fatalf("expected saved non_inferiority_margin=0.5, got %+v", st.Plan)
	}
}

func TestRegistrationBinaryNonInferiorityMarginPoints(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	db := testMetricDatabase(t)
	sql := `DELETE FROM hist;
		INSERT INTO hist
		SELECT days, TIMESTAMPTZ '2026-12-01T00:00:00Z', i::VARCHAR, (i < 150)::DOUBLE
		FROM (VALUES (7), (14), (21)) AS periods(days)
		CROSS JOIN range(600) AS users(i)`
	if out, err := exec.Command("duckdb", "-batch", "-bail", db, "-c", sql).CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
	s := abflow.Store{Dir: t.TempDir(), Now: func() time.Time { return now }}

	var r registration
	if _, err := r.start(s, registerArgs{Goal: "ボタン刷新で購入率を下げない", Database: db}); err != nil {
		t.Fatal(err)
	}
	answer := func(input string) obj {
		t.Helper()
		form, err := r.collect(s, json.RawMessage(input))
		if err != nil {
			t.Fatal(err)
		}
		return form
	}

	answer(`{"metric":"購入率"}`)
	answer(`{"duration":"詳細設定を変更する"}`)

	// Margin >= 100 points is rejected for binary metrics.
	bad := answer(`{"non_inferiority_margin":100}`)
	if !strings.Contains(bad["message"].(string), "100ポイント未満") {
		t.Fatalf("expected binary margin validation message, got: %s", bad["message"])
	}

	// 2 points is stored as 0.02.
	dur := answer(`{"non_inferiority_margin":2}`)
	if r.draft.NonInferiorityMargin != 0.02 {
		t.Fatalf("expected margin 0.02, got %v", r.draft.NonInferiorityMargin)
	}
	if !strings.Contains(dur["message"].(string), "2ポイント") {
		t.Fatalf("expected 2ポイント in duration message: %s", dur["message"])
	}
}

func TestRegistrationNonInferiorityFromStart(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := abflow.Store{Dir: t.TempDir(), Query: mockQuery, Now: func() time.Time { return now }}

	// Case 1: Select non-inferiority in the first goal form.
	var r registration
	firstForm, err := r.start(s, registerArgs{Database: "/tmp/test.duckdb"})
	if err != nil {
		t.Fatal(err)
	}
	firstProps := firstForm["requestedSchema"].(obj)["properties"].(obj)
	if _, ok := firstProps["test_type"]; !ok {
		t.Fatalf("missing test_type in first goal form: %+v", firstProps)
	}
	answer := func(input string) obj {
		t.Helper()
		form, err := r.collect(s, json.RawMessage(input))
		if err != nil {
			t.Fatal(err)
		}
		return form
	}
	answer(`{"goal":"基盤移行で売上を下げない","test_type":"悪化していないことを確認する（非劣性検定）"}`)
	marginForm := answer(`{"metric":"売上（対象ユーザー1人あたり）"}`)
	if !strings.Contains(marginForm["message"].(string), "片側有意水準5%") {
		t.Fatalf("expected non-inferiority margin form immediately after metric: %s", marginForm["message"])
	}
	durForm := answer(`{"non_inferiority_margin":0.5}`)
	if !strings.Contains(durForm["message"].(string), "非劣性を確認できる許容悪化幅の目安") {
		t.Fatalf("expected non-inferiority duration form directly: %s", durForm["message"])
	}

	// Case 2: Pass non_inferiority=true directly in ab_register args.
	var r2 registration
	if _, err := r2.start(s, registerArgs{Goal: "基盤移行で売上を下げない", Database: "/tmp/test.duckdb", NonInferiority: true}); err != nil {
		t.Fatal(err)
	}
	marginForm2, err := r2.collect(s, json.RawMessage(`{"metric":"売上（対象ユーザー1人あたり）"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(marginForm2["message"].(string), "非劣性マージン") {
		t.Fatalf("expected margin prompt when non_inferiority arg is true: %s", marginForm2["message"])
	}
}

func TestRegistrationNonInferiorityDisclosures(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s := abflow.Store{Dir: t.TempDir(), Query: mockQuery, Now: func() time.Time { return now }}

	// Mean metric margin form discloses unit, one-sided 5% (not 2.5%), and CI level.
	var rMean registration
	if _, err := rMean.start(s, registerArgs{Goal: "基盤移行で売上を下げない", Database: "/tmp/test.duckdb", NonInferiority: true}); err != nil {
		t.Fatal(err)
	}
	meanForm, err := rMean.collect(s, json.RawMessage(`{"metric":"売上（対象ユーザー1人あたり）"}`))
	if err != nil {
		t.Fatal(err)
	}
	meanMsg := meanForm["message"].(string)
	for _, want := range []string{
		"指標と同じ単位",
		"片側2.5%ではなく合計5%",
		"(1 − 2α)",
		"約91.5%相当",
	} {
		if !strings.Contains(meanMsg, want) {
			t.Errorf("missing %q in mean margin form: %s", want, meanMsg)
		}
	}
	if strings.Contains(meanMsg, "ポイント（絶対差") {
		t.Errorf("unexpected binary unit guidance in mean margin form: %s", meanMsg)
	}

	// Binary metric margin form discloses percentage-point (absolute difference) unit,
	// one-sided 5% (not 2.5%), and CI level.
	var rBin registration
	if _, err := rBin.start(s, registerArgs{Goal: "UI刷新で購入率を下げない", Database: "/tmp/test.duckdb", NonInferiority: true}); err != nil {
		t.Fatal(err)
	}
	binForm, err := rBin.collect(s, json.RawMessage(`{"metric":"購入率"}`))
	if err != nil {
		t.Fatal(err)
	}
	binMsg := binForm["message"].(string)
	for _, want := range []string{
		"ポイント（絶対差",
		"22%→17%",
		"片側2.5%ではなく合計5%",
		"(1 − 2α)",
		"約91.5%相当",
	} {
		if !strings.Contains(binMsg, want) {
			t.Errorf("missing %q in binary margin form: %s", want, binMsg)
		}
	}
	if strings.Contains(binMsg, "指標と同じ単位") {
		t.Errorf("unexpected mean unit guidance in binary margin form: %s", binMsg)
	}

	// 3-group non-inferiority confirmation screen also shows consistent disclosure.
	answer := func(r *registration, input string) obj {
		t.Helper()
		form, err := r.collect(s, json.RawMessage(input))
		if err != nil {
			t.Fatal(err)
		}
		return form
	}
	answer(&rMean, `{"non_inferiority_margin":0.5}`)
	answer(&rMean, `{"duration":"詳細設定を変更する"}`)
	answer(&rMean, `{"groups":3,"comparison":"現行版と各変更版を比較","non_inferiority_margin":0.5}`)
	plan3 := answer(&rMean, `{"duration":"7日"}`)
	plan3Msg := plan3["message"].(string)
	for _, want := range []string{
		"比較は2通り",
		"片側2.5%ではなく合計5%",
		"(1 − 2α)",
		"約91.5%相当",
	} {
		if !strings.Contains(plan3Msg, want) {
			t.Errorf("missing %q in 3-group plan confirmation: %s", want, plan3Msg)
		}
	}
}

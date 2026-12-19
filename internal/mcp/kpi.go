package mcp

import (
	"encoding/json"
	"fmt"
	"strings"

	"abflow/internal/abflow"
)

const (
	higherIsBetter = "高いほど良い"
	lowerIsBetter  = "低いほど良い"
	saveKPI        = "この内容でKPIを保存する"
	askKPIMeasure  = "何を測りたいですか？ たとえば「返品したユーザーの割合を減らしたい」です。"
)

type kpiDraftArgs struct {
	UserDescription string            `json:"user_description"`
	Name            string            `json:"name"`
	Definition      string            `json:"definition"`
	MetricType      abflow.MetricType `json:"metric_type"`
	Direction       abflow.Direction  `json:"direction"`
}

func kpiDraftSchema() obj {
	return schema(obj{
		"user_description": str("The user's own description of what they want to measure"),
		"name":             str("Short Japanese KPI name derived from the description"),
		"definition":       str("Plain Japanese definition for the per-user value, based on the conversation"),
		"metric_type":      en("binary for the share of users meeting a condition, or mean for an average per-user value", string(abflow.MetricBinary), string(abflow.MetricMean)),
		"direction":        en("How the user wants the KPI to move", string(abflow.DirectionHigher), string(abflow.DirectionLower)),
	})
}

func (a kpiDraftArgs) draft() (abflow.KPI, string, error) {
	k := abflow.KPI{
		Name: strings.TrimSpace(a.Name), Definition: strings.TrimSpace(a.Definition),
		MetricType: a.MetricType, Direction: a.Direction,
	}
	switch {
	case strings.TrimSpace(a.UserDescription) == "" || k.Name == "" || k.Definition == "":
		return k, askKPIMeasure, nil
	case k.MetricType == "":
		return k, "その指標では、条件を満たした人の割合と、1人あたりの平均のどちらを比べたいですか？", nil
	case k.Direction == "":
		return k, fmt.Sprintf("「%s」は、高いほど良いですか？ それとも低いほど良いですか？", k.Name), nil
	default:
		return k, "", k.Validate()
	}
}

func directionLabel(d abflow.Direction) string {
	if d == abflow.DirectionLower {
		return lowerIsBetter
	}
	return higherIsBetter
}

func kpiConfirmForm(k abflow.KPI) obj {
	value := "対象ユーザー1人あたりの平均"
	if k.MetricType == abflow.MetricBinary {
		value = "条件を満たしたユーザーの割合"
	}
	return obj{
		"message": fmt.Sprintf("「%s」をチームのKPIに追加しますか？\n測り方：%s\n比べ方：%s（%s）",
			k.Name, k.Definition, value, directionLabel(k.Direction)),
		"requestedSchema": formSchema(obj{"action": en("追加の確認", saveKPI, cancelPlan)}, "action"),
	}
}

func confirmKPI(s abflow.Store, k abflow.KPI, content json.RawMessage) (abflow.KPI, error) {
	var a struct{ Action string }
	if err := strict(content, &a); err != nil {
		return abflow.KPI{}, err
	}
	if a.Action != saveKPI {
		return abflow.KPI{}, fmt.Errorf("KPIの追加を取り消しました")
	}
	return k, s.AddKPI(k)
}

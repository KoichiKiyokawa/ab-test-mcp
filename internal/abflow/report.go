package abflow

import (
	"bytes"
	"cmp"
	_ "embed"
	"fmt"
	"html/template"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

//go:embed report.html
var reportSource string

var reportTemplate = template.Must(template.New("report").Parse(reportSource))

type HTMLReport struct {
	Path      string           `json:"path"`
	Status    ExperimentStatus `json:"status"`
	Synthetic bool             `json:"synthetic"`
}

// ExportHTML uses only the saved snapshot. There is no database access and
// the caller cannot choose a path or inject a template.
func (s Store) ExportHTML(id ExperimentID, synthetic bool) (HTMLReport, error) {
	var result HTMLReport
	st, err := s.PublicStatus(id)
	if err != nil {
		return result, err
	}
	synthetic = synthetic || strings.HasPrefix(id.String(), "sample-")
	page, err := buildReport(st, synthetic)
	if err != nil {
		return result, err
	}
	var buf bytes.Buffer
	if err := reportTemplate.Execute(&buf, page); err != nil {
		return result, err
	}
	dir, err := filepath.Abs(filepath.Join(s.Dir, "reports"))
	if err != nil {
		return result, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return result, err
	}
	name := id.String()
	if synthetic {
		name += ".synthetic"
	}
	path := filepath.Join(dir, name+".html")
	if err := writeAtomic(path, buf.Bytes()); err != nil {
		return result, err
	}
	return HTMLReport{Path: path, Status: st.Status, Synthetic: synthetic}, nil
}

// Deliberately exclude IDs, raw reports, free-form internal diagnostics,
// database metadata, salts and hashes from the template's view of the state.
type reportPage struct {
	Goal, Population, Metric, Direction, Method, Design string
	Phase, Title, Explanation, Guardrail                string
	Start, Cutoff, End, Schedule                        string
	Alpha, Confidence, Adjustment                       string
	PairNote                                            string
	Synthetic, Binary, Adjusted, Early                  bool
	Groups                                              []groupRow
	Pairs                                               []pairRow
	Steps                                               []reportStep
	AA                                                  *aaDiagnostic
	HistoricalGroups                                    []groupRow
}
type groupRow struct {
	Label, N, Observed, Adjusted string
	Width                        float64
}
type pairRow struct{ Contrast, Difference, Interval, P, Finding string }
type reportStep struct{ Stage, Time, Result string }

func groupName(g GroupID) string {
	if g == 0 {
		return "A（現行版）"
	}
	if g < 26 {
		return string(rune('A'+g)) + "（変更版）"
	}
	return fmt.Sprintf("グループ%d（変更版）", g)
}

func (v *reportPage) describe(st State, r Report) {
	p := st.Plan
	switch st.Status {
	case StatusRegistered:
		v.Phase, v.Title = "実験計画", "事前確認を予定しています"
		v.Explanation = "比較の結果はまだありません。開始前に過去のデータを使い、グループ間に偏りがないかを確認します。"
	case StatusAAPassed:
		v.Phase, v.Title = "事前確認済み", "事前の確認を通過しました"
		v.Explanation = "過去のデータを使った確認が完了しました。変更の効果は中間判定で初めて調べます。"
	case StatusAAFailed:
		d := r.aaFailure(p)
		v.AA = &d
		v.Phase, v.Title, v.Explanation = "開始前に停止", d.Title, aaScope
		v.Method, v.Design = "事前確認（A/A）", aaNoRetry
		v.Guardrail = ""
		v.HistoricalGroups = r.historicalGroups(p)
	case StatusStopped:
		v.Phase, v.Title = "検定を停止", "割り付けた人数の比率が計画と異なります"
		v.Explanation = "この時点では効果を検定していません。割り付けと計測の記録を確認してください。"
	case StatusLook1Done:
		v.Phase, v.Title = "中間判定", "本分析まで実験を続けます"
		v.Explanation = "早期終了の条件を満たしていません。中間の結果だけで優劣や同等性は判断できません。"
		if p.Sequential == nil {
			v.Explanation = "登録時の計画に従って本分析で結論を出します。"
		}
	case StatusComplete:
		v.Early = r.Stage == AnalysisLook1
		v.Phase = "本分析が完了"
		if v.Early {
			v.Phase = "中間判定で早期終了"
		}
		switch {
		case p.SalesGuardrail != nil || r.SalesGuardrail != nil:
			v.Title = "売上を確認するまで採用判断を保留します"
			v.Explanation = "主指標の検定は完了しました。採用の判断には、対象者1人あたりの売上の比較も必要です。"
		case r.BestGroup != nil && r.BestGroup.Valid(p.Groups):
			v.Title = groupName(*r.BestGroup) + "が優位です"
			v.Explanation = "主指標が他のすべてのグループより有意に優れていました。"
			if p.Groups == 2 {
				v.Explanation = "主指標の差が、事前に決めた判定基準を満たしました。"
				if v.Binary && r.CUPED == nil && len(r.Comparisons) == 1 {
					diff := r.Comparisons[0].Difference
					change := "多く"
					if diff < 0 {
						change = "少なく"
					}
					if math.Abs(diff) >= .001 {
						v.Explanation = fmt.Sprintf("条件に該当した人は、変更版では現行版より100人あたり約%.1f人%sなりました。", math.Abs(diff)*100, change) + v.Explanation
					}
				}
			}
		case p.Groups > 2 && p.ComparisonMode == CompareControl:
			v.Title = "全体の勝者は確定していません"
			v.Explanation = "現行版と各変更版を比較しました。変更版同士の優劣はこの実験では判断できません。"
		default:
			v.Title = "勝者は確定していません"
			v.Explanation = "他のすべてのグループに有意に勝る案はありませんでした。各案が同等とは限りません。"
			if p.Groups == 2 {
				v.Explanation = "主指標に有意差を確認できませんでした。両案が同等とは限りません。"
			}
		}
		if v.Early {
			v.Explanation += " 結果は中間時点までのもので、本分析は行いません。"
		}
	}
}

func reportPValue(p float64) string {
	if p == 0 {
		return "丸めにより0"
	}
	if p < .0001 && p >= 1e-9 {
		return strconv.FormatFloat(p, 'f', 4-int(math.Floor(math.Log10(p))), 64)
	}
	return fmt.Sprintf("%.5g", p)
}

func comparisonMetric(metric string) string {
	if metric == SalesKPI || strings.HasPrefix(metric, SalesKPI+"（") {
		return SalesKPI
	}
	name, definition, _ := strings.Cut(metric, "（")
	if name == RetentionKPI {
		switch {
		case strings.HasSuffix(definition, "再訪した割合）"):
			return "再訪率"
		case strings.HasSuffix(definition, "再購入した割合）"):
			return "再購入率"
		}
	}
	return cmp.Or(name, metric)
}

func (v *reportPage) addResults(p Plan, r Report) error {
	if len(r.Means) != p.Groups || len(r.Comparisons) != p.Pairs() || (r.CUPED != nil && len(r.CUPED.AdjustedMeans) != p.Groups) {
		return fmt.Errorf("保存されたグループ数と比較結果が計画に一致しません")
	}
	v.Adjusted = r.CUPED != nil
	if v.Adjusted {
		v.Adjustment = fmt.Sprintf("実験前の指標を使ってばらつきを調整しました（CUPED）。比較には調整後の値を使い、分散は約%.2f%%減りました。", r.CUPED.VarianceReduction*100)
	}
	if r.Alpha > 0 && r.Alpha < 1 {
		v.Alpha = fmt.Sprintf("%.6g", r.Alpha)
		v.Confidence = fmt.Sprintf("%.6g%%", 100*(1-r.Alpha))
	}
	display := func(x float64) string {
		if v.Binary {
			return fmt.Sprintf("%.2f%%", x*100)
		}
		return fmt.Sprintf("%.6g", x)
	}
	for i, m := range r.Means {
		row := groupRow{Label: groupName(GroupID(i)), Observed: display(m)}
		if i < len(r.Counts) && r.Counts[i] > 0 {
			n := r.Counts[i]
			row.N = fmt.Sprintf("%d人", n)
			if v.Binary {
				events := m * float64(n)
				if m >= 0 && m <= 1 && math.Abs(math.Round(events)-events) < 1e-6 {
					row.N = fmt.Sprintf("%d人中%d人が該当", n, int(math.Round(events)))
				}
			}
		}
		if v.Binary {
			row.Width = math.Min(100, math.Max(0, m*100))
		}
		if v.Adjusted {
			row.Adjusted = display(r.CUPED.AdjustedMeans[i])
		}
		v.Groups = append(v.Groups, row)
	}
	delta := func(x float64) string {
		if x == 0 {
			return "0"
		}
		if v.Binary {
			x *= 100
		}
		if math.Abs(x) < .01 || math.Abs(x) >= 1e6 {
			return fmt.Sprintf("%+.4g", x)
		}
		return fmt.Sprintf("%+.2f", x)
	}
	metric := comparisonMetric(p.Metric)
	for _, c := range r.Comparisons {
		if !c.A.Valid(p.Groups) || !c.B.Valid(p.Groups) || c.A >= c.B {
			return fmt.Errorf("保存された比較対象が不正です")
		}
		a, b := v.Groups[c.A].Label, v.Groups[c.B].Label
		row := pairRow{Contrast: b + " − " + a, Difference: delta(c.Difference), P: reportPValue(c.P), Finding: metric + "に有意差を確認できませんでした。"}
		if c.Significant {
			group, direction := a, "高い"
			if p.Direction.IsBetter(c.Difference) {
				group = b
			}
			if p.Direction == DirectionLower {
				direction = "低い"
			}
			row.Finding = metric + "は" + group + "のほうが有意に" + direction + "です。"
		}
		if r.Alpha > 0 {
			row.Interval = delta(c.Lower) + " 〜 " + delta(c.Upper)
		}
		v.Pairs = append(v.Pairs, row)
	}
	return nil
}

func buildReport(st State, synthetic bool) (reportPage, error) {
	p := st.Plan
	v := reportPage{Goal: p.Goal, Metric: p.Metric, Population: p.Population, Binary: p.MetricType == MetricBinary,
		Synthetic: synthetic, Direction: "高いほど良い", Start: DisplayTime(p.Start), End: DisplayTime(p.Cut(Look2)),
		Schedule: fmt.Sprintf("最長%d日間。開始%d日後に中間判定を行います。", p.Look2Days, p.Look1Days)}
	if p.Direction == DirectionLower {
		v.Direction = "低いほど良い"
	}
	if p.Sequential != nil {
		v.Method = "O’Brien–Fleming 型群逐次検定"
		v.Design = fmt.Sprintf("各比較の両側 p 値の上限は、中間で約%.6g、本分析で約%.6gです。計画情報量を中間で半分とし、独立増分を仮定しています。", p.Sequential.InterimAlpha, p.Sequential.FinalAlpha)
	} else {
		v.Method = "旧計画の2回判定"
		v.Design = fmt.Sprintf("各比較の両側 p 値の上限は各回約%.6gです。中間では早期終了せず、本分析で判定する計画です。", .025/float64(p.Pairs()))
	}
	if p.Groups > 2 {
		v.Design += fmt.Sprintf(" 計画した%d通りの比較による多重性を補正しています。", p.Pairs())
	}
	if p.SalesGuardrail != nil {
		v.Guardrail = fmt.Sprintf("現行版と比べた対象者1人あたりの売上の減少率が%g%%以内か、採用前に別途確認してください。", p.SalesGuardrail.MaxDeclinePercent)
	}
	var last Report
	for _, r := range st.Reports {
		last = r
		step := reportStep{Time: DisplayTime(r.Cutoff)}
		switch r.Stage {
		case AnalysisAA:
			step.Stage = "事前確認（A/A）"
		case AnalysisLook1:
			step.Stage = "中間判定"
		case AnalysisLook2:
			step.Stage = "本分析"
		}
		if r.Cutoff.IsZero() {
			step.Time = "記録なし"
		}
		switch r.Outcome {
		case OutcomeAAPassed:
			step.Result = "通過"
		case OutcomeAAFailed:
			step.Result = "開始前に停止"
		case OutcomeStopped:
			step.Result = "割り付け比率の異常で停止"
		case OutcomeContinue:
			step.Result = "本分析へ継続"
		case OutcomeComplete:
			step.Result = "検定終了"
			if r.Stage == AnalysisLook1 {
				step.Result = "早期終了"
			}
		}
		if len(r.Comparisons) == 1 && (r.Outcome == OutcomeContinue || r.Outcome == OutcomeComplete) {
			step.Result += "（p 値 " + reportPValue(r.Comparisons[0].P) + "）"
		}
		v.Steps = append(v.Steps, step)
	}
	v.describe(st, last)
	if st.Status == StatusComplete || st.Status == StatusLook1Done {
		if st.Status == StatusLook1Done {
			v.PairNote = "中間判定の結果です。本分析まで実験を続けます。"
		} else if g := cmp.Or(p.SalesGuardrail, last.SalesGuardrail); g != nil {
			v.PairNote = fmt.Sprintf("対象者1人あたりの売上の減少率が現行版比で%g%%以内かは未確認です。採用判断は保留です。", g.MaxDeclinePercent)
		}
		if !last.Cutoff.IsZero() {
			v.Cutoff = DisplayTime(last.Cutoff)
		}
		if err := v.addResults(p, last); err != nil {
			return reportPage{}, err
		}
	}
	return v, nil
}

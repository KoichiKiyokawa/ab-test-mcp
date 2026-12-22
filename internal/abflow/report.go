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
	return s.ExportHTMLWithImages(id, synthetic, "", "")
}

// ExportHTMLWithImages optionally embeds the supplied A and B examples.
// The images do not participate in the analysis or the saved state.
func (s Store) ExportHTMLWithImages(id ExperimentID, synthetic bool, imageA, imageB string) (HTMLReport, error) {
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
	if imageA != "" || imageB != "" {
		if imageA == "" || imageB == "" {
			return result, fmt.Errorf("A と B の画像を両方指定してください")
		}
		if st.Plan.Groups != 2 {
			return result, fmt.Errorf("画像を指定できるのは 2 群の実験だけです")
		}
		if page.ImageA, err = reportImage(imageA); err != nil {
			return result, fmt.Errorf("A の画像: %w", err)
		}
		if page.ImageB, err = reportImage(imageB); err != nil {
			return result, fmt.Errorf("B の画像: %w", err)
		}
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
	ImageA, ImageB                                      template.URL
	Plot                                                *dailyPlot
	Goal, Population, Metric, Direction, Method, Design string
	Phase, Title, Explanation, Guardrail                string
	Start, Cutoff, End, Schedule                        string
	Confidence, Adjustment, DetectableEffect            string
	NonInferiorityMargin, SalesGuardrail                string
	Lead, Change, PairNote                              string
	Synthetic, Binary, Adjusted, Early, NonInferiority  bool
	Groups                                              []groupRow
	Pairs                                               []pairRow
	Steps                                               []reportStep
	AA                                                  *aaDiagnostic
	HistoricalGroups                                    []groupRow
}
type groupRow struct{ Label, N, Events, Observed, Adjusted string }
type pairRow struct{ Contrast, Difference, Interval, P, Alpha, Finding string }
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
			v.Explanation = strings.TrimSuffix(v.PairNote, "採用判断は保留です。")
			if len(v.Pairs) == 1 {
				v.Explanation = v.Pairs[0].Finding + v.Explanation
			}
		case p.IsNonInferiority():
			v.describeNonInferiority(p, r)
		case p.Groups == 2 && !r.Comparisons[0].Significant:
			v.Title = v.comparisonLabel() + "に有意差を確認できませんでした"
			v.Explanation = "どちらの案が優れているかは判断できません。両案が同等とは限りません。"
		case r.BestGroup != nil && r.BestGroup.Valid(p.Groups):
			if p.Groups == 2 {
				v.describeChange(r.Comparisons[0], *r.BestGroup)
			} else {
				v.Title = groupName(*r.BestGroup) + "が優位です"
				v.Explanation = "主指標が他のすべてのグループより有意に優れていました。"
			}
		case p.Groups > 2 && p.ComparisonMode == CompareControl:
			v.Title = "全体の勝者は確定していません"
			v.Explanation = "現行版と各変更版を比較しました。変更版同士の優劣はこの実験では判断できません。"
		default:
			v.Title = "勝者は確定していません"
			v.Explanation = "他のすべてのグループに有意に勝る案はありませんでした。各案が同等とは限りません。"
			if p.Groups == 2 {
				v.Explanation = "主指標には有意差がありましたが、どちらの案が優位かは記録されていません。"
			}
		}
	}
}

func (v *reportPage) describeNonInferiority(p Plan, r Report) {
	switch {
	case p.Groups == 2 && r.Comparisons[0].Significant:
		v.Title = v.comparisonLabel() + "の非劣性を確認しました"
		v.Explanation = fmt.Sprintf("変更版は現行版に比べて許容する悪化幅（%s）を超えて悪化していないと判定しました。現行版より優れていること（優越性）は意味しません。", v.NonInferiorityMargin)
	case p.Groups == 2:
		v.Title = v.comparisonLabel() + "の非劣性を確認できませんでした"
		v.Explanation = fmt.Sprintf("変更版が現行版に比べて許容する悪化幅（%s）を超えて悪化していないとは言えませんでした。必ずしも現行版より劣っているとは限りません。", v.NonInferiorityMargin)
	case len(r.NonInferiorToControl) == p.Groups-1:
		v.Title = "すべての変更版で非劣性を確認しました"
		v.Explanation = fmt.Sprintf("すべての変更版について、現行版に比べて許容する悪化幅（%s）を超えて悪化していないと判定しました。現行版より優れていること（優越性）は意味しません。", v.NonInferiorityMargin)
	case len(r.NonInferiorToControl) > 0:
		v.Title = "一部の変更版で非劣性を確認しました"
		v.Explanation = fmt.Sprintf("現行版との比較で許容する悪化幅（%s）を超えないと判定できた変更版と、確認できなかった変更版があります。各比較の結果を確認してください。非劣性を確認しても現行版より優れていること（優越性）は意味しません。また、確認できなかった変更版も必ずしも現行版より劣っているとは限りません。", v.NonInferiorityMargin)
	default:
		v.Title = v.comparisonLabel() + "の非劣性を確認できませんでした"
		v.Explanation = fmt.Sprintf("どの変更版も、現行版に比べて許容する悪化幅（%s）を超えて悪化していないとは言えませんでした。必ずしも現行版より劣っているとは限りません。", v.NonInferiorityMargin)
	}
}

func (v *reportPage) describeChange(c Comparison, winner GroupID) {
	// The sign always describes B minus A, even for metrics where lower is better.
	change := "増加"
	switch {
	case v.Binary && c.Difference < 0:
		change = "ポイント低下"
	case v.Binary:
		change = "ポイント上昇"
	case c.Difference < 0:
		change = "減少"
	}
	// The recorded winner already accounts for the planned metric direction.
	outcome := "悪化"
	if winner == c.B {
		outcome = "改善"
	}
	v.Lead = v.comparisonLabel() + "が" + outcome
	v.Change = strings.TrimPrefix(v.delta(math.Abs(c.Difference)), "+") + change
	v.Title = v.Lead + "　変更版で" + v.Change
}

func reportPValue(p float64) string {
	if p == 0 {
		return "丸めにより0"
	}
	if p < .0001 && p >= 1e-9 {
		return strconv.FormatFloat(p, 'f', 5-int(math.Floor(math.Log10(p))), 64)
	}
	return fmt.Sprintf("%.6g", p)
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

func (v *reportPage) comparisonLabel() string {
	name := comparisonMetric(v.Metric)
	if v.Adjusted {
		return "調整後の" + name
	}
	return name
}

func (m MetricType) FormatPlanningEffect(value float64) string {
	if m == MetricBinary {
		return fmt.Sprintf("%.3gポイント", value*100)
	}
	return fmt.Sprintf("%.3g", value)
}

func (v *reportPage) delta(x float64) string {
	if x == 0 {
		return "0"
	}
	if v.Binary {
		x *= 100
	}
	if math.Abs(x) < .01 || math.Abs(x) >= 1e6 {
		return fmt.Sprintf("%+.6g", x)
	}
	return fmt.Sprintf("%+.2f", x)
}

func (v *reportPage) addResults(p Plan, r Report) error {
	if len(r.Means) != p.Groups || len(r.Comparisons) != p.Pairs() || (r.CUPED != nil && len(r.CUPED.AdjustedMeans) != p.Groups) {
		return fmt.Errorf("保存されたグループ数と比較結果が計画に一致しません")
	}
	v.Adjusted = r.CUPED != nil
	if v.Adjusted {
		v.Adjustment = fmt.Sprintf("実験前の指標を使ってばらつきを調整し、調整後の値で比較しました（CUPED）。分散の低減率は%.2f%%です。", r.CUPED.VarianceReduction*100)
	}
	alphaForCI := r.Alpha
	if p.IsNonInferiority() {
		alphaForCI = 2 * r.Alpha
	}
	if alphaForCI > 0 && alphaForCI < 1 {
		v.Confidence = fmt.Sprintf("%.6g%%", 100*(1-alphaForCI))
		if v.Confidence == "100%" {
			v.Confidence = strconv.FormatFloat(100*(1-alphaForCI), 'f', -1, 64) + "%"
		}
	}
	display := func(x float64) string {
		if v.Binary {
			return fmt.Sprintf("%.2f%%", x*100)
		}
		return fmt.Sprintf("%.6g", x)
	}
	for i, m := range r.Means {
		row := groupRow{Label: groupName(GroupID(i)), Observed: display(m), N: "記録なし", Events: "記録なし"}
		if i < len(r.Counts) && r.Counts[i] > 0 {
			n := r.Counts[i]
			row.N = fmt.Sprintf("%d人", n)
			if v.Binary {
				events := m * float64(n)
				if m >= 0 && m <= 1 && math.Abs(math.Round(events)-events) < 1e-6 {
					row.Events = fmt.Sprintf("%d人", int(math.Round(events)))
				}
			}
		}
		if v.Adjusted {
			row.Adjusted = display(r.CUPED.AdjustedMeans[i])
		}
		v.Groups = append(v.Groups, row)
	}
	metric := v.comparisonLabel()
	for _, c := range r.Comparisons {
		if !c.A.Valid(p.Groups) || !c.B.Valid(p.Groups) || c.A >= c.B {
			return fmt.Errorf("保存された比較対象が不正です")
		}
		a, b := v.Groups[c.A].Label, v.Groups[c.B].Label
		row := pairRow{Contrast: b + " − " + a, Difference: v.delta(c.Difference), P: reportPValue(c.P), Finding: metric + "に有意差を確認できませんでした。"}
		if p.IsNonInferiority() {
			if c.Significant {
				row.Finding = fmt.Sprintf("%sは%sが%sに対して非劣性です（許容する悪化幅 %s を超えない）。", metric, b, a, v.NonInferiorityMargin)
			} else {
				row.Finding = fmt.Sprintf("%sは%sが%sに対して非劣性とは確認できませんでした。", metric, b, a)
			}
		} else if c.Significant {
			group, direction := a, "高い"
			if p.Direction.IsBetter(c.Difference) {
				group = b
			}
			if p.Direction == DirectionLower {
				direction = "低い"
			}
			row.Finding = metric + "は" + group + "のほうが有意に" + direction + "です。"
		}
		if v.Confidence != "" {
			row.Interval = v.delta(c.Lower) + " 〜 " + v.delta(c.Upper)
			row.Alpha = reportPValue(r.Alpha)
			// Keep a close call distinguishable from an exact tie.
			if row.P == row.Alpha && c.P != r.Alpha {
				row.P = strconv.FormatFloat(c.P, 'g', -1, 64)
				row.Alpha = strconv.FormatFloat(r.Alpha, 'g', -1, 64)
			}
		} else if c.P == 0 {
			row.P = "記録なし"
		}
		v.Pairs = append(v.Pairs, row)
	}
	return nil
}

func buildReport(st State, synthetic bool) (reportPage, error) {
	p := st.Plan
	v := reportPage{Goal: p.Goal, Metric: p.Metric, Population: p.Population, Binary: p.MetricType == MetricBinary,
		NonInferiority: p.IsNonInferiority(),
		Synthetic: synthetic, Direction: "高いほど良い", Start: DisplayTime(p.Start), End: DisplayTime(p.Cut(Look2)),
		Schedule: fmt.Sprintf("最長%d日間。開始%d日後に中間判定を行います。", p.Look2Days, p.Look1Days)}
	if p.IsNonInferiority() {
		v.NonInferiorityMargin = p.MetricType.FormatPlanningEffect(p.NonInferiorityMargin)
	}
	for _, c := range p.Candidates {
		if c.Days == p.Look2Days && c.MDE > 0 {
			v.DetectableEffect = fmt.Sprintf("%d日間で約%s", c.Days, p.MetricType.FormatPlanningEffect(c.MDE))
			break
		}
	}
	if p.Direction == DirectionLower {
		v.Direction = "低いほど良い"
	}
	if p.Sequential != nil {
		v.Method = p.Sequential.Label()
		sided := "両側"
		interimA, finalA := p.Sequential.InterimAlpha, p.Sequential.FinalAlpha
		if p.IsNonInferiority() {
			sided = "片側"
		}
		switch st.Status {
		case StatusLook1Done:
			v.Design = fmt.Sprintf("本分析での%s p 値の上限は各比較で約%.6gです。", sided, finalA)
		case StatusComplete:
			if len(st.Reports) > 0 && st.Reports[len(st.Reports)-1].Stage == AnalysisLook2 {
				v.Design = fmt.Sprintf("中間判定での%s p 値の上限は各比較で約%.6gでした。", sided, interimA)
			}
		default:
			v.Design = fmt.Sprintf("各比較の%s p 値の上限は、中間で約%.6g、本分析で約%.6gです。", sided, interimA, finalA)
		}
		if p.Sequential.Method == methodCanonical {
			v.Design += "中間時点の情報量を全体の半分と見込み、独立増分を仮定しています。"
		} else if p.IsNonInferiority() {
			v.Design += "中間判定の基準を厳しくし、すべての比較と判定時点で片側の有意水準の合計が5%以内になるように配分しています。誤って非劣性と判定する確率（第1種の過誤）は片側2.5%ではなく合計5%を採用しており、各比較の両側信頼区間は片側有意水準 α に対応する (1 − 2α) 水準（2群・本分析で約91.5%相当）で表示しています。"
		} else {
			v.Design += "中間判定の基準を厳しくし、すべての比較と判定時点で両側の有意水準の合計が5%以内になるように配分しています。"
		}
	} else {
		v.Method = "旧計画の2回判定"
		if st.Status != StatusLook1Done && st.Status != StatusComplete {
			sided := "両側"
			if p.IsNonInferiority() {
				sided = "片側"
			}
			v.Design = fmt.Sprintf("各比較の%s p 値の上限は各回約%.6gです。", sided, .025/float64(p.Pairs()))
		}
		v.Design += "中間では早期終了せず、本分析で判定する計画です。"
	}
	if p.Groups > 2 {
		v.Design += fmt.Sprintf(" 計画した%d通りの比較による多重性を補正しています。", p.Pairs())
	}
	var last Report
	for i, r := range st.Reports {
		last = r
		step := reportStep{Time: DisplayTime(r.Cutoff)}
		switch r.Stage {
		case AnalysisAA:
			step.Stage = "事前確認（A/A）"
			if p.SeedFinder != nil {
				step.Stage = "割付の事前確認"
			}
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
			if p.SeedFinder != nil {
				step.Result = "本番と同じ割り付けで確認"
			}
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
		if i < len(st.Reports)-1 && len(r.Comparisons) == 1 && (r.Outcome == OutcomeContinue || r.Outcome == OutcomeComplete) {
			step.Result += "（p 値 " + reportPValue(r.Comparisons[0].P) + "）"
		}
		v.Steps = append(v.Steps, step)
	}
	guardrail := cmp.Or(p.SalesGuardrail, last.SalesGuardrail)
	if guardrail != nil {
		v.SalesGuardrail = fmt.Sprintf("対象者1人あたりの売上の減少率が現行版比で%g%%以内か、採用前に別途確認", guardrail.MaxDeclinePercent)
		if st.Status == StatusLook1Done {
			v.Guardrail = v.SalesGuardrail + "してください。"
		}
	}
	if st.Status == StatusComplete || st.Status == StatusLook1Done {
		if st.Status == StatusLook1Done {
			v.PairNote = "中間判定の結果です。採用判断は保留し、本分析まで実験を続けます。"
		} else if guardrail != nil {
			v.PairNote = fmt.Sprintf("対象者1人あたりの売上の減少率が現行版比で%g%%以内かは未確認です。採用判断は保留です。", guardrail.MaxDeclinePercent)
		}
		if !last.Cutoff.IsZero() {
			v.Cutoff = DisplayTime(last.Cutoff)
		}
		if err := v.addResults(p, last); err != nil {
			return reportPage{}, err
		}
		plot, err := buildDailyPlot(p, last)
		if err != nil {
			return reportPage{}, err
		}
		v.Plot = plot
	}
	v.describe(st, last)
	return v, nil
}

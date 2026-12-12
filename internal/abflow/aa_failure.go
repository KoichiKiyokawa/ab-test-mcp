package abflow

import "fmt"

const aaScope = "過去データによる事前確認（A/A）で停止しました。A/B テストによる変更の効果は検定していません。中間判定と本分析は実施しません。"
const aaNoRetry = "割り付けの再抽選や、別の実験 ID でのやり直しは行わないでください。"

type aaDiagnostic struct {
	Title, Allocation, Metric, Checks string
	Pairs                             []string
}

// Use only the saved aggregates, never the original free-form reason.
func (r Report) aaFailure(p Plan) aaDiagnostic {
	d := aaDiagnostic{
		Title:  "事前の確認で偏りを検出しました",
		Checks: "保存された集計結果だけでは停止理由を特定できません。対象者の抽出条件と集計期間を確認してください。",
	}
	if len(r.Counts) != p.Groups || r.SRMP < 0 || r.SRMP > 1 {
		return d
	}
	srm := fmt.Sprintf("割付比率の検定（SRM）の p 値は %s です。停止基準は %g 未満です。", reportPValue(r.SRMP), srmThreshold)
	if r.SRMP < srmThreshold {
		d.Title = "割付比率の異常を検出しました"
		d.Allocation = srm
		d.Metric = "人数の比率が計画から外れたため、主指標の差は検定していません。"
		d.Checks = "対象者の抽出やデータの結合でユーザー ID に重複や欠落が生じていないか、割り付けに使った ID とグループ数が計画どおりかを確認してください。"
		return d
	}
	d.Allocation = "割付比率の異常は検出されませんでした。" + srm
	for _, c := range r.Comparisons {
		if c.Significant && c.A.Valid(p.Groups) && c.B.Valid(p.Groups) && c.A < c.B && c.P >= 0 && c.P <= 1 {
			d.Pairs = append(d.Pairs, fmt.Sprintf("グループ%dとグループ%dの両側 p 値は %s です。", c.A, c.B, reportPValue(c.P)))
		}
	}
	if len(d.Pairs) == 0 {
		return d
	}
	d.Title = "過去の主指標にグループ間の有意差がありました"
	alpha := r.Alpha
	if alpha <= 0 || alpha >= 1 {
		alpha = p.alpha(AnalysisAA)
	}
	d.Metric = fmt.Sprintf("主指標は、いずれかの比較で両側 p 値が %.6g 以下なら停止します。", alpha)
	if r.CUPED != nil {
		d.Metric += "検定には CUPED 調整後の値を使いました。"
	}
	d.Checks = "対象者の抽出条件と集計期間が各グループで同じか、指標の集計に漏れがないか、値が 0 の人も含めているかを確認してください。"
	return d
}

func (r Report) historicalGroups(p Plan) []groupRow {
	if len(r.Counts) != p.Groups {
		return nil
	}
	total := 0
	for _, n := range r.Counts {
		total += n
	}
	if total == 0 {
		return nil
	}
	display := func(x float64) string {
		if p.MetricType == MetricBinary {
			return fmt.Sprintf("%.2f%%", 100*x)
		}
		return fmt.Sprintf("%.6g", x)
	}
	rows := make([]groupRow, p.Groups)
	for i, n := range r.Counts {
		rows[i].Label = fmt.Sprintf("グループ%d", i)
		rows[i].N = fmt.Sprintf("%d人　割付比率 %.2f%%（計画 %.2f%%）", n, 100*float64(n)/float64(total), 100*GroupWeight(GroupID(i), p.Groups))
		if r.SRMP >= srmThreshold && i < len(r.Means) {
			rows[i].Observed = display(r.Means[i])
			if r.CUPED != nil && i < len(r.CUPED.AdjustedMeans) {
				rows[i].Adjusted = display(r.CUPED.AdjustedMeans[i])
			}
		}
	}
	return rows
}

func (d aaDiagnostic) reason() string {
	reason := aaScope + d.Title + "。" + d.Allocation + d.Metric
	if len(d.Pairs) > 0 {
		reason += d.Pairs[0]
		if len(d.Pairs) > 1 {
			reason += fmt.Sprintf("ほかに%d通りの比較で有意差がありました。", len(d.Pairs)-1)
		}
	}
	return reason + d.Checks + aaNoRetry
}

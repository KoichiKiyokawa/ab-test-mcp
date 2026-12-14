package abflow

import (
	"fmt"
	"math"

	"abflow/internal/stats"
)

const (
	methodWeighted  = "weighted_bonferroni"
	methodCanonical = "obrien_fleming"
)

// SequentialDesign freezes both two-sided, per-comparison thresholds at registration.
// The stored method determines how the original thresholds are validated.
type SequentialDesign struct {
	Method       string  `json:"method"`
	InterimAlpha float64 `json:"interim_alpha"`
	FinalAlpha   float64 `json:"final_alpha"`
}

func newSequentialDesign(pairs int) *SequentialDesign {
	return newSequentialDesignFor(pairs, false)
}

func newSequentialDesignFor(pairs int, nonInferiority bool) *SequentialDesign {
	bounds := stats.WeightedBonferroni
	if nonInferiority {
		bounds = stats.WeightedBonferroniOneSided
	}
	interim, final, err := bounds(pairs)
	if err != nil {
		// Draft.Plan cannot return an error. Leave an invalid design for
		// validation; nil is reserved for previously registered plans.
		return &SequentialDesign{}
	}
	return &SequentialDesign{
		Method:       methodWeighted,
		InterimAlpha: interim,
		FinalAlpha:   final,
	}
}

func (d SequentialDesign) Label() string {
	if d.Method == methodCanonical {
		return "O’Brien–Fleming 型群逐次検定"
	}
	return "重み付き Bonferroni 補正"
}

func (p Plan) validateSequential() error {
	d := p.Sequential
	if d == nil {
		return nil
	}
	// A plan can be opened on a different architecture. Allow last-bit
	// differences in math.Erfc, but always test against the stored values.
	bounds := stats.WeightedBonferroni
	if p.IsNonInferiority() {
		if d.Method != methodWeighted {
			return fmt.Errorf("invalid sequential design")
		}
		bounds = stats.WeightedBonferroniOneSided
	} else if d.Method == methodCanonical {
		bounds = stats.OBrienFleming
	} else if d.Method != methodWeighted {
		return fmt.Errorf("invalid sequential design")
	}
	interim, final, err := bounds(p.Pairs())
	if err != nil {
		return err
	}
	matches := func(got, target float64) bool {
		return target > 0 && math.Abs(got-target) <= 1e-12*target
	}
	if !matches(d.InterimAlpha, interim) || !matches(d.FinalAlpha, final) {
		return fmt.Errorf("invalid sequential design or per-comparison thresholds")
	}
	return nil
}

func (p Plan) alpha(stage AnalysisStage) float64 {
	switch {
	case stage == AnalysisAA:
		// The diagnostic A/A test uses its own two-sided family.
		return .05 / float64(p.Pairs())
	case p.Sequential == nil:
		// Plans registered before group sequential testing split alpha equally.
		return .025 / float64(p.Pairs())
	case stage == AnalysisLook1:
		return p.Sequential.InterimAlpha
	default:
		return p.Sequential.FinalAlpha
	}
}

func (r *Report) decide(p Plan, wins []int) {
	if p.IsNonInferiority() {
		if r.Stage == AnalysisLook1 {
			allNonInferior := len(r.NonInferiorToControl) == p.Groups-1
			if p.Sequential == nil || !allNonInferior {
				r.Outcome = OutcomeContinue
				r.Reason = p.continuationReason()
				return
			}
		}
		r.Outcome = OutcomeComplete
		r.SalesGuardrail = p.SalesGuardrail
		r.Reason = r.decisionReason(p)
		return
	}
	// Each significant pair awards exactly one win, so at most one group
	// can beat every other group. Control-only comparisons cannot rank variants.
	var best *GroupID
	if p.Groups == 2 || p.ComparisonMode == CompareAll {
		for i, n := range wins {
			if n == p.Groups-1 {
				g := GroupID(i)
				best = &g
				break
			}
		}
	}
	if r.Stage == AnalysisLook1 {
		allAgainstControl := p.ComparisonMode == CompareControl &&
			len(r.BetterThanControl)+len(r.WorseThanControl) == p.Groups-1
		if p.Sequential == nil || (best == nil && !allAgainstControl) {
			r.Outcome = OutcomeContinue
			r.Reason = p.continuationReason()
			return
		}
	}
	r.Outcome = OutcomeComplete
	r.SalesGuardrail = p.SalesGuardrail
	if p.SalesGuardrail == nil {
		r.BestGroup = best
	}
	r.Reason = r.decisionReason(p)
}

func (p Plan) continuationReason() string {
	var reason string
	switch {
	case p.Sequential == nil:
		reason = "登録時の計画に従い、途中までのデータに有意差があっても早期終了しません。"
	case p.IsNonInferiority() && p.Groups == 2:
		reason = "早期終了の基準で主指標の非劣性を確認できませんでした。"
	case p.IsNonInferiority():
		reason = "現行版との比較で非劣性を確認できない変更版があります。"
	case p.Groups == 2:
		reason = "早期終了の基準で主指標に有意差を確認できませんでした。"
	case p.ComparisonMode == CompareControl:
		reason = "現行版との比較で有意差を確認できない変更版があります。"
	default:
		reason = "他のすべてのグループよりも主指標が有意に優れたグループがありません。"
	}
	return fmt.Sprintf("中間判定の結果、%s採用の判断を保留し、%sの本分析（最終判定）まで実験を継続してください。本分析には中間判定の対象者全員を含む累積データを使います。", reason, DisplayTime(p.Cut(Look2)))
}

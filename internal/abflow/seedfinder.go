package abflow

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"abflow/internal/stats"
)

// Microsoft describes selecting a seed on pre-experiment metrics:
// https://www.microsoft.com/en-us/research/articles/patterns-of-trustworthy-experimentation-pre-experiment-stage/
// The fixed search budget, score, and tie-break below are local design choices.
const (
	seedMethod          = "seedfinder_v1"
	seedCovariateMethod = "seedfinder_pre_metric_v2"
	seedCandidates      = 200
	seedTieBreak        = "lowest_candidate_number"
)

// SeedSelection and the chosen production salt are both covered by PlanSHA.
// BaseSalt and the 1-based numbers define the entire ordered set before scoring.
type SeedSelection struct {
	Method              string  `json:"method"`
	BaseSalt            Salt    `json:"base_salt"`
	Candidates          int     `json:"candidates"`
	Eligible            int     `json:"eligible"`
	Selected            int     `json:"selected"`
	SignificantPairs    int     `json:"significant_pairs"`
	AllocationChiSquare float64 `json:"allocation_chi_square"`
	MaxAbsT             float64 `json:"max_abs_t"`
	TieBreak            string  `json:"tie_break"`
}

func (s SeedSelection) salt() Salt {
	key := seedMethod + ":" + string(s.BaseSalt) + ":" + strconv.Itoa(s.Selected)
	h := sha256.Sum256([]byte(key))
	return Salt(hex.EncodeToString(h[:16]))
}

func (p Plan) validateSelectionSnapshot() error {
	raw, err := hex.DecodeString(p.HistoricalSHA)
	if err != nil || len(raw) != sha256.Size || len(p.Candidates) != len(AllDurations()) {
		return fmt.Errorf("MDE candidates and selected snapshot required")
	}
	seen := make(map[DurationDays]bool)
	for _, c := range p.Candidates {
		if !c.Days.Valid() || seen[c.Days] {
			return fmt.Errorf("invalid or duplicate MDE candidate")
		}
		seen[c.Days] = true
		if c.Days != p.Look2Days {
			continue
		}
		if c.DataSHA != p.HistoricalSHA || c.FirstDay != p.Look1Days {
			return fmt.Errorf("selected duration does not match the planned snapshot")
		}
		if err := p.CheckDuration(c); err != nil {
			return err
		}
	}
	return nil
}

func (p Plan) validateSeedSelection() error {
	s := p.SeedFinder
	if s == nil {
		return nil
	}
	validMethod := s.Method == seedMethod || (p.UseCUPED && s.Method == seedCovariateMethod)
	if p.Sequential == nil || !validMethod || s.TieBreak != seedTieBreak ||
		s.Candidates != seedCandidates || s.Eligible < 1 || s.Eligible > s.Candidates ||
		s.Selected < 1 || s.Selected > s.Candidates || !s.BaseSalt.Valid() || p.Salt != s.salt() ||
		s.SignificantPairs < 0 || s.SignificantPairs > p.Pairs() ||
		s.AllocationChiSquare < 0 || s.MaxAbsT < 0 || !stats.Finite(s.score(p.Groups)) {
		return fmt.Errorf("invalid Seedfinder selection or assignment salt")
	}
	prob, err := stats.GammaQ(float64(p.Groups-1)/2, s.AllocationChiSquare/2)
	if err != nil || prob < srmThreshold {
		return fmt.Errorf("invalid Seedfinder allocation")
	}
	return p.validateSelectionSnapshot()
}

// Put the Pearson statistic on a per-degree-of-freedom scale and penalize
// the largest standardized metric difference among all planned comparisons.
func (s SeedSelection) score(groups int) float64 {
	return s.AllocationChiSquare/float64(groups-1) + s.MaxAbsT*s.MaxAbsT
}

func (s SeedSelection) betterThan(other SeedSelection, groups int) bool {
	if s.SignificantPairs != other.SignificantPairs {
		return s.SignificantPairs < other.SignificantPairs
	}
	if a, b := s.score(groups), other.score(groups); a != b {
		return a < b
	}
	return s.Selected < other.Selected
}

func (s *SeedSelection) evaluate(p Plan, rows []metricRow) error {
	groups := make([]stats.BivariateMoments, p.Groups)
	key := []byte(string(s.salt()) + ":")
	prefix := len(key)
	for _, row := range rows {
		key = append(key[:prefix], row.id...)
		groups[bucket(key)*p.Groups/Buckets].Add(row.y, row.x)
	}

	var r Report
	moments, chi, err := r.prepareGroups(p, groups, len(rows))
	if err != nil {
		return err
	}
	// Keep eligibility checks on the original outcome. Rank by the
	// covariate adjusted for in production, never by the CUPED residual.
	if p.UseCUPED {
		for i, g := range groups {
			moments[i] = stats.Moments{N: g.N, Mean: g.MeanX, M2: g.M2X}
		}
	}
	s.AllocationChiSquare = chi
	alpha := p.alpha(AnalysisAA)
	for i, j := range p.comparisonPairs {
		w, err := stats.WelchTest(moments[i], moments[j])
		if err != nil {
			return err
		}
		if !stats.Finite(w.P) || !stats.Finite(w.T*w.T) {
			return fmt.Errorf("nonfinite Welch statistic")
		}
		if w.P <= alpha {
			s.SignificantPairs++
		}
		s.MaxAbsT = max(s.MaxAbsT, math.Abs(w.T))
	}
	return nil
}

// Parse the verified historical snapshot once. Workers read the same ordered
// rows and write disjoint results. Scheduling cannot affect the winning seed.
func selectSeed(p Plan, history []byte, base Salt) (*SeedSelection, error) {
	var rows []metricRow
	err := scanRows(history, p, AnalysisAA, func(_ int, row metricRow, _, expected *string, _ string) error {
		if expected != nil {
			return fmt.Errorf("historical snapshot must not contain expected_group")
		}
		rows = append(rows, row)
		return nil
	})
	if err != nil {
		return nil, err
	}

	var trials [seedCandidates]SeedSelection
	var failures [seedCandidates]error
	var wg sync.WaitGroup
	workers := min(8, runtime.GOMAXPROCS(0))
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < len(trials); i += workers {
				trials[i] = SeedSelection{BaseSalt: base, Selected: i + 1}
				failures[i] = trials[i].evaluate(p, rows)
			}
		})
	}
	wg.Wait()

	var best SeedSelection
	var eligible, allocation, small, binary, invalid int
	for i, trial := range trials {
		switch failures[i] {
		case nil:
			if eligible == 0 || trial.betterThan(best, p.Groups) {
				best = trial
			}
			eligible++
		case errSRM:
			allocation++
		case errMinimumN:
			small++
		case errBinaryCount:
			binary++
		default:
			invalid++
		}
	}
	if eligible == 0 {
		var reasons []string
		if allocation > 0 {
			reasons = append(reasons, fmt.Sprintf("割付比率の異常が%d件", allocation))
		}
		if small > 0 {
			reasons = append(reasons, fmt.Sprintf("人数が%d人未満のグループを含む候補が%d件", p.MinN, small))
		}
		if binary > 0 {
			reasons = append(reasons, fmt.Sprintf("0または1の人数が%d人未満のグループを含む候補が%d件", minBinaryCount, binary))
		}
		if invalid > 0 {
			reasons = append(reasons, fmt.Sprintf("分散などの計算条件を満たさない候補が%d件", invalid))
		}
		return nil, fmt.Errorf("割り付け候補%d件のうち、条件を満たす候補がありません。%sです。再抽選は行いません。", seedCandidates, strings.Join(reasons, "、"))
	}
	best.Method, best.TieBreak = seedMethod, seedTieBreak
	if p.UseCUPED {
		best.Method = seedCovariateMethod
	}
	best.Candidates, best.Eligible = seedCandidates, eligible
	return &best, nil
}

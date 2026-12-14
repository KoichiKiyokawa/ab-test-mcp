package abflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"abflow/internal/stats"
)

const (
	minBinaryCount = 10
	srmThreshold   = .001
)

type Plan struct {
	ID              ExperimentID   `json:"id"`
	Goal            string         `json:"goal,omitempty"`
	Metric          string         `json:"metric"`
	Population      string         `json:"population"`
	MetricType      MetricType     `json:"metric_type"`
	Direction       Direction      `json:"direction"`
	Groups          int            `json:"groups"`
	MinN            int            `json:"min_n_per_group"`
	Start           time.Time      `json:"start"`
	Look1Days       int            `json:"look1_days"`
	Look2Days       DurationDays   `json:"look2_days"`
	Salt            Salt           `json:"salt"`
	ComparisonMode  ComparisonMode `json:"comparison_mode"`
	Database        string         `json:"database"`
	HistoricalTable TableName      `json:"historical_table"`
	HistoricalEnd   time.Time      `json:"historical_end"`
	ObservedTable   TableName      `json:"observed_table"`
	TargetMDE            float64        `json:"target_mde"`
	NonInferiorityMargin float64        `json:"non_inferiority_margin,omitempty"`
	UseCUPED             bool           `json:"use_cuped,omitempty"`
	Candidates      []Candidate    `json:"candidates,omitempty"`
	HistoricalSHA   string         `json:"historical_sha256,omitempty"`

	SalesGuardrail      *SalesGuardrail   `json:"sales_guardrail,omitempty"`
	Sequential          *SequentialDesign `json:"sequential,omitempty"`
	DailyValuesRequired bool              `json:"daily_values_required,omitempty"`
	SeedFinder          *SeedSelection    `json:"seed_finder,omitempty"`
}

// SalesGuardrail is a decision criterion reviewed separately from the primary metric.
type SalesGuardrail struct {
	MaxDeclinePercent float64 `json:"max_decline_percent"`
}

func (p Plan) Cut(look LookNumber) time.Time {
	d := p.Look1Days
	if look == Look2 {
		d = int(p.Look2Days)
	}
	return p.Start.Add(time.Duration(d) * 24 * time.Hour)
}

func (p Plan) Pairs() int {
	return p.ComparisonMode.Pairs(p.Groups)
}

func (p Plan) IsNonInferiority() bool {
	return p.NonInferiorityMargin > 0
}

func (p Plan) Validate() error {
	if err := p.validateDesign(); err != nil {
		return err
	}
	if p.Start.IsZero() || !p.Look2Days.Valid() || p.Look1Days != p.Look2Days.Look1Days() {
		return fmt.Errorf("invalid look schedule")
	}
	if !p.HistoricalEnd.Before(p.Start) {
		return fmt.Errorf("historical_end must precede start")
	}
	return p.validateSeedSelection()
}

func (p Plan) validateDesign() error {
	if !p.ID.Valid() || strings.TrimSpace(p.Metric) == "" || strings.TrimSpace(p.Population) == "" {
		return fmt.Errorf("invalid id, metric or population")
	}
	if p.Groups < 2 || p.Groups > Buckets || p.MinN < 30 {
		return fmt.Errorf("groups 2..10000; min_n_per_group >=30 required")
	}
	if !p.MetricType.Valid() {
		return fmt.Errorf("metric_type: mean or binary")
	}
	if !p.Direction.Valid() {
		return fmt.Errorf("direction: higher or lower")
	}
	if !p.ComparisonMode.Valid() {
		return fmt.Errorf("comparison_mode: control or all")
	}
	if p.ComparisonMode == CompareAll && p.Groups > 200 {
		return fmt.Errorf("all pairs limited to 200 groups; control mode supports 10000")
	}
	if !filepath.IsAbs(p.Database) || !p.HistoricalTable.Valid() || !p.ObservedTable.Valid() || p.HistoricalTable == p.ObservedTable {
		return fmt.Errorf("invalid DuckDB source")
	}
	if p.HistoricalEnd.IsZero() {
		return fmt.Errorf("historical_end is required")
	}
	if !stats.Finite(p.TargetMDE) || p.TargetMDE < 0 {
		return fmt.Errorf("target_mde must be non-negative")
	}
	if !stats.Finite(p.NonInferiorityMargin) || p.NonInferiorityMargin < 0 {
		return fmt.Errorf("non_inferiority_margin must be non-negative")
	}
	if p.IsNonInferiority() {
		if p.MetricType == MetricBinary && p.NonInferiorityMargin >= 1 {
			return fmt.Errorf("binary non_inferiority_margin must be less than 1")
		}
		if p.ComparisonMode != CompareControl {
			return fmt.Errorf("non-inferiority testing only supports control comparison mode")
		}
	}
	if g := p.SalesGuardrail; g != nil && (!stats.Finite(g.MaxDeclinePercent) || g.MaxDeclinePercent < 0 || g.MaxDeclinePercent > 100) {
		return fmt.Errorf("sales guardrail decline must be between 0 and 100 percent")
	}
	return p.validateSequential()
}

func Digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func PlanHash(p Plan) string {
	b, _ := json.Marshal(p)
	return Digest(b)
}

type Comparison struct {
	A           GroupID `json:"a"`
	B           GroupID `json:"b"`
	Difference  float64 `json:"difference_b_minus_a"`
	P           float64 `json:"p_value"`
	Lower       float64 `json:"ci_lower"`
	Upper       float64 `json:"ci_upper"`
	Significant bool    `json:"significant"`
}

type CUPEDReport struct {
	Theta             float64   `json:"theta"`
	PooledCorrelation float64   `json:"pooled_correlation"`
	VarianceReduction float64   `json:"variance_reduction"`
	AdjustedMeans     []float64 `json:"adjusted_means"`
}

type Report struct {
	Stage             AnalysisStage `json:"stage"`
	Outcome           ReportOutcome `json:"outcome"`
	Cutoff            time.Time     `json:"cutoff"`
	Executed          time.Time     `json:"executed"`
	DataSHA           string        `json:"data_sha256"`
	Counts            []int         `json:"counts"`
	Means             []float64     `json:"means"`
	CUPED             *CUPEDReport  `json:"cuped,omitempty"`
	SRMP              float64       `json:"srm_p_value"`
	Alpha             float64       `json:"per_comparison_alpha,omitempty"`
	Comparisons       []Comparison  `json:"comparisons,omitempty"`
	BetterThanControl    []GroupID     `json:"better_than_control,omitempty"`
	WorseThanControl     []GroupID     `json:"worse_than_control,omitempty"`
	NonInferiorToControl []GroupID     `json:"non_inferior_to_control,omitempty"`
	BestGroup            *GroupID      `json:"best_group,omitempty"`
	Reason            string        `json:"reason,omitempty"`

	SalesGuardrail *SalesGuardrail `json:"sales_guardrail_pending_review,omitempty"`
	Daily          []DailyPoint    `json:"daily,omitempty"`
	DailyAnalysis  *DailyAnalysis  `json:"daily_analysis,omitempty"`
}

func (r Report) decisionReason(p Plan) string {
	var reason string
	if p.IsNonInferiority() {
		margin := p.MetricType.FormatPlanningEffect(p.NonInferiorityMargin)
		switch {
		case r.SalesGuardrail != nil:
			reason = "売上ガードレールの確認待ちです。採用の判断は保留し、対象ユーザー1人あたりの売上を現行版と比較してください。"
		case p.Groups == 2 && len(r.NonInferiorToControl) == 1:
			reason = fmt.Sprintf("変更版は現行版に対して許容する悪化幅（%s）を超えて悪化していない（非劣性）ことを確認しました。", margin)
		case p.Groups == 2:
			reason = fmt.Sprintf("計画した判定基準では、変更版が現行版に対して許容する悪化幅（%s）を超えて悪化していない（非劣性）とは確認できませんでした。", margin)
		case len(r.NonInferiorToControl) == p.Groups-1:
			reason = fmt.Sprintf("すべての変更版で、現行版に対して許容する悪化幅（%s）を超えて悪化していない（非劣性）ことを確認しました。", margin)
		case len(r.NonInferiorToControl) > 0:
			reason = fmt.Sprintf("一部の変更版で、現行版に対して許容する悪化幅（%s）を超えない（非劣性）ことを確認しました。確認できなかった変更版もあります。", margin)
		default:
			reason = fmt.Sprintf("どの変更版も、現行版に対して許容する悪化幅（%s）を超えない（非劣性）とは確認できませんでした。", margin)
		}
		if r.Stage == AnalysisLook1 {
			finding := "主指標の非劣性を確認した"
			if p.Groups > 2 {
				finding = "現行版とのすべての比較で主指標の非劣性を確認した"
			}
			reason = "中間判定で" + finding + "ため、検定を早期終了しました。本分析は行いません。" + reason
		} else {
			reason = "最終判定（本分析）が完了しました。" + reason
		}
		if r.CUPED != nil {
			reason += "調整前の平均は means です。検定には CUPED 調整後の平均（cuped.adjusted_means）を使いました。" +
				"difference_b_minus_a はグループ b の調整後の平均からグループ a の調整後の平均を引いた値です。" +
				"cuped.variance_reduction は分散の低減率で、例えば 0.03 は 3% の低減を表します。"
		}
		return reason
	}
	switch {
	case r.SalesGuardrail != nil:
		reason = "売上ガードレールの確認待ちです。勝者の確定と採用の判断は保留し、対象ユーザー1人あたりの売上を現行版と比較してください。"
	case r.BestGroup != nil:
		label := "変更版"
		if *r.BestGroup == 0 {
			label = "現行版"
		}
		reason = fmt.Sprintf("勝者はグループ%d（%s）です。計画した判定基準で、主指標が他のすべてのグループよりも有意に優れていました。", *r.BestGroup, label)
	case p.Groups == 2:
		reason = "計画した判定基準では主指標に有意差を確認できず、勝者を確定できませんでした。両案が同等とは限りません。"
	case p.ComparisonMode == CompareControl:
		reason = "現行版と各変更版のみを比較する計画のため、全グループの中で勝者を確定できません。変更版同士の優劣や同等性は判断できません。"
	default:
		reason = "他のすべてのグループよりも主指標が有意に優れたグループがなく、勝者を確定できませんでした。有意差を確認できなかったグループ同士が同等とは限りません。"
	}
	if r.Stage == AnalysisLook1 {
		finding := "主指標に有意差を確認した"
		if p.Groups > 2 && p.ComparisonMode == CompareControl {
			finding = "現行版とのすべての比較で主指標に有意差を確認した"
		}
		reason = "中間判定で" + finding + "ため、検定を早期終了しました。本分析は行いません。" + reason
	} else {
		reason = "最終判定（本分析）が完了しました。" + reason
	}
	if r.CUPED != nil {
		reason += "調整前の平均は means です。検定には CUPED 調整後の平均（cuped.adjusted_means）を使いました。" +
			"difference_b_minus_a はグループ b の調整後の平均からグループ a の調整後の平均を引いた値です。" +
			"cuped.variance_reduction は分散の低減率で、例えば 0.03 は 3% の低減を表します。"
	}
	return reason
}

type State struct {
	Version       int              `json:"version"`
	Plan          Plan             `json:"plan"`
	PlanSHA       string           `json:"plan_sha256"`
	Status        ExperimentStatus `json:"status"`
	Reports       []Report         `json:"reports"`
	FirstIDs      []string         `json:"first_look_id_sha256,omitempty"`
	FirstDailySHA string           `json:"first_look_daily_sha256,omitempty"`
}

type Store struct {
	Dir   string
	Now   func() time.Time
	Query func(database, sql string) ([]byte, error)
}

func (s Store) NowUTC() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s Store) path(id ExperimentID) (string, error) {
	if !id.Valid() {
		return "", fmt.Errorf("invalid id")
	}
	return filepath.Join(s.Dir, string(id)+".json"), nil
}

func (s Store) lock(id ExperimentID) (func(), error) {
	p, err := s.path(id)
	if err != nil {
		return nil, err
	}
	return lockStateFile(p)
}

func lockStateFile(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	lock := path + ".lock"
	if err := os.Mkdir(lock, 0o700); err != nil {
		return nil, fmt.Errorf("state locked or inaccessible: %w", err)
	}
	return func() { _ = os.Remove(lock) }, nil
}

func (s Store) Load(id ExperimentID) (State, error) {
	var st State
	p, err := s.path(id)
	if err != nil {
		return st, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return st, err
	}
	if err = json.Unmarshal(b, &st); err != nil {
		return st, err
	}
	if st.Version != 1 || st.Plan.ID != id || st.PlanSHA != PlanHash(st.Plan) {
		return st, fmt.Errorf("state integrity check failed")
	}
	if err = st.Plan.Validate(); err != nil {
		return st, err
	}
	if !st.Plan.Salt.Valid() {
		return st, fmt.Errorf("invalid salt")
	}
	if err = st.ValidateState(); err != nil {
		return st, err
	}
	return st, nil
}

var reportOrder = [3]AnalysisStage{AnalysisAA, AnalysisLook1, AnalysisLook2}

func (st State) ValidateState() error {
	r := st.Reports
	n := len(r)
	ok := false
	switch st.Status {
	case StatusRegistered:
		ok = n == 0
	case StatusAAPassed:
		ok = n == 1 && r[0].Outcome == OutcomeAAPassed
	case StatusAAFailed:
		ok = n == 1 && r[0].Outcome == OutcomeAAFailed
	case StatusLook1Done:
		ok = n == 2 && r[0].Outcome == OutcomeAAPassed && r[1].Outcome == OutcomeContinue && len(st.FirstIDs) > 0
	case StatusStopped:
		ok = (n == 2 || n == 3 && r[1].Outcome == OutcomeContinue) &&
			r[0].Outcome == OutcomeAAPassed && r[n-1].Outcome == OutcomeStopped
	case StatusComplete:
		ok = (n == 2 && st.Plan.Sequential != nil || n == 3 && r[1].Outcome == OutcomeContinue) &&
			r[0].Outcome == OutcomeAAPassed && r[n-1].Outcome == OutcomeComplete && len(st.FirstIDs) == 0
	}
	if !ok {
		return fmt.Errorf("inconsistent state")
	}
	if st.Plan.DailyValuesRequired && (st.Status == StatusLook1Done) != (st.FirstDailySHA != "") {
		return fmt.Errorf("中間判定の日別データの照合情報と実験の進行状況が一致しません。")
	}
	for i, v := range r {
		if v.Stage != reportOrder[i] {
			return fmt.Errorf("invalid report order")
		}
	}
	return nil
}

func (s Store) Save(st State) error {
	unlock, err := s.lock(st.Plan.ID)
	if err != nil {
		return err
	}
	defer unlock()
	old, err := s.Load(st.Plan.ID)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil && old.PlanSHA != st.PlanSHA {
		return fmt.Errorf("登録後に実験計画を差し替えることはできません。")
	}
	return s.saveLocked(st)
}

func (s Store) saveLocked(st State) error {
	if st.PlanSHA != PlanHash(st.Plan) {
		return fmt.Errorf("state integrity check failed")
	}
	path, err := s.path(st.Plan.ID)
	if err != nil {
		return err
	}
	return saveStateFile(path, st)
}

func saveStateFile(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, b)
}

func writeAtomic(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".state-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return nil
}

func (s Store) Register(p Plan) (State, error) {
	return s.register(p, nil)
}

func (s Store) register(p Plan, prepare func(Plan) error) (State, error) {
	var st State
	p.DailyValuesRequired = true
	if p.SeedFinder != nil {
		return st, fmt.Errorf("登録済みの割り付けを再選定できません。")
	}
	if p.Sequential == nil {
		p.Sequential = newSequentialDesignFor(p.Pairs(), p.IsNonInferiority())
	} else if p.Sequential.Method != methodWeighted {
		return st, fmt.Errorf("新規登録には現在の判定基準で作成した計画を使用してください。")
	}
	if err := p.Validate(); err != nil {
		return st, err
	}
	if err := p.validateSelectionSnapshot(); err != nil {
		return st, err
	}
	now := s.NowUTC()
	if p.HistoricalEnd.After(now) {
		return st, fmt.Errorf("historical_end is in the future")
	}
	if !p.Start.After(now) {
		return st, fmt.Errorf("start must be in the future")
	}
	unlock, err := s.lock(p.ID)
	if err != nil {
		return st, err
	}
	defer unlock()
	path, _ := s.path(p.ID)
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		return st, fmt.Errorf("experiment already exists or inaccessible")
	}
	base, err := NewSalt()
	if err != nil {
		return st, err
	}
	history, err := s.readSnapshot(p, AnalysisAA)
	if err != nil {
		return st, err
	}
	p.SeedFinder, err = selectSeed(p, history, base)
	if err != nil {
		return st, err
	}
	p.Salt = p.SeedFinder.salt()
	p.Start = p.Start.UTC()
	if err := p.validateSeedSelection(); err != nil {
		return st, err
	}
	if !p.Start.After(s.NowUTC()) {
		return st, fmt.Errorf("割り付けの選定中に実験の開始時刻を過ぎたため、登録を中止しました。")
	}
	hash := PlanHash(p)
	if prepare != nil {
		if err = prepare(p); err != nil {
			return st, err
		}
		if !p.Start.After(s.NowUTC()) {
			return st, fmt.Errorf("実験の準備中に開始時刻を過ぎたため、登録を中止しました。")
		}
	}
	st = State{
		Version: 1,
		Plan:    p,
		PlanSHA: hash,
		Status:  StatusRegistered,
		Reports: []Report{},
	}
	return st, s.saveLocked(st)
}

// DisplayTime keeps registration and decision times in the same local time zone.
func DisplayTime(t time.Time) string {
	t = t.Local()
	if t.Second() != 0 || t.Nanosecond() != 0 {
		return t.Format("2006年1月2日 15:04:05.999999999 (UTC-07:00)")
	}
	return t.Format("2006年1月2日 15:04 (UTC-07:00)")
}

func (st State) Next(now time.Time) (AnalysisStage, time.Time, error) {
	p := st.Plan
	switch st.Status {
	case StatusRegistered:
		if !now.Before(p.Start) {
			return "", time.Time{}, fmt.Errorf("AA must finish before experiment start")
		}
		return AnalysisAA, p.HistoricalEnd, nil
	case StatusAAPassed:
		if now.Before(p.Cut(Look1)) {
			return "", time.Time{}, fmt.Errorf("中間判定は%sから実行できます。", DisplayTime(p.Cut(Look1)))
		}
		if !now.Before(p.Cut(Look2)) {
			return "", time.Time{}, fmt.Errorf("look1 window missed; cannot backfill after look2 cutoff")
		}
		return AnalysisLook1, p.Cut(Look1), nil
	case StatusLook1Done:
		if now.Before(p.Cut(Look2)) {
			return "", time.Time{}, fmt.Errorf("最終判定は%sから実行できます。", DisplayTime(p.Cut(Look2)))
		}
		return AnalysisLook2, p.Cut(Look2), nil
	case StatusComplete, StatusStopped, StatusAAFailed:
		return "", time.Time{}, fmt.Errorf("実験「%s」は終了しています（%s）。再計算は行いません。ab_status に同じ実験IDを指定して、保存済みの結果を確認してください。", p.ID, st.Status)
	default:
		return "", time.Time{}, fmt.Errorf("unknown state %s", st.Status)
	}
}

type Dataset struct {
	Groups        []stats.BivariateMoments
	IDs           []string
	SHA           string
	Daily         []DailyPoint
	firstDailySHA string
}

type metricRow struct {
	id   UserID
	y, x float64
}

func ReadData(b []byte, p Plan, stage AnalysisStage) (Dataset, error) {
	if !stage.Valid() {
		return Dataset{}, fmt.Errorf("invalid analysis stage %q", stage)
	}
	d := Dataset{Groups: make([]stats.BivariateMoments, p.Groups), SHA: Digest(b)}
	if stage.IsHistorical() && p.SeedFinder != nil && d.SHA != p.HistoricalSHA {
		return d, fmt.Errorf("historical snapshot changed since planning")
	}
	salt, err := p.assignmentSalt(stage.AssignmentStage())
	if err != nil {
		return d, err
	}
	var daily *dailySummary
	if p.DailyValuesRequired && !stage.IsHistorical() {
		if !p.Look2Days.Valid() || p.Look1Days != p.Look2Days.Look1Days() {
			return d, fmt.Errorf("invalid look schedule")
		}
		daily = newDailySummary(p, stage)
	}
	err = scanRows(b, p, stage, func(row int, m metricRow, actual, expected *string, dailyValues string) error {
		g := GroupWithSalt(salt, m.id, p.Groups)
		if actual != nil {
			a, err := strconv.Atoi(*actual)
			if err != nil || GroupID(a) != g {
				return fmt.Errorf("actual_group differs from SHA-256 assignment at row %d", row)
			}
		}
		if expected != nil {
			x, err := strconv.Atoi(*expected)
			if err != nil || GroupID(x) != g {
				return fmt.Errorf("SQL/Go assignment mismatch at row %d", row)
			}
		}
		d.Groups[g].Add(m.y, m.x)
		id := Digest([]byte(string(p.Salt) + ":id:" + string(m.id)))
		d.IDs = append(d.IDs, id)
		if daily != nil {
			if err := daily.add(id, g, d.Groups[g].N, m.y, dailyValues); err != nil {
				return fmt.Errorf("%d行目の daily_values を確認してください。%w", row, err)
			}
		}
		return nil
	})
	if err != nil {
		return d, err
	}
	sort.Strings(d.IDs)
	if daily != nil {
		daily.finish(&d)
	}
	return d, nil
}

// Validate and parse a snapshot once, independently of the assignment.
func scanRows(b []byte, p Plan, stage AnalysisStage, visit func(int, metricRow, *string, *string, string) error) error {
	if !utf8.Valid(b) {
		return fmt.Errorf("CSV must be UTF-8")
	}
	r := csv.NewReader(bytes.NewReader(b))
	h, err := r.Read()
	if err != nil {
		return err
	}
	want := []string{"user_id", "metric"}
	preIdx := -1
	if p.UseCUPED {
		preIdx = len(want)
		want = append(want, "pre_metric")
	}
	actualIdx := -1
	dailyIdx := -1
	if !stage.IsHistorical() {
		actualIdx = len(want)
		want = append(want, "actual_group")
		if p.DailyValuesRequired {
			if p.Look1Days <= 0 || p.Look1Days > p.snapshotDays(stage) {
				return fmt.Errorf("invalid look schedule")
			}
			dailyIdx = len(h) - 1
			if dailyIdx < 0 || h[dailyIdx] != "daily_values" {
				return missingDailyValues(p, stage)
			}
			h = h[:dailyIdx]

		}
	}
	if len(h) != len(want) && len(h) != len(want)+1 {
		return fmt.Errorf("expected columns %v and optional expected_group", want)
	}
	for i, k := range want {
		if h[i] != k {
			return fmt.Errorf("expected columns %v", want)
		}
	}
	hasExpected := len(h) > len(want)
	if hasExpected && h[len(want)] != "expected_group" {
		return fmt.Errorf("unexpected extra column")
	}
	seen := map[UserID]bool{}
	for row := 2; ; row++ {
		v, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		uid, err := ParseUserID(v[0])
		if err != nil || seen[uid] {
			return fmt.Errorf("empty or duplicate user_id at row %d", row)
		}
		seen[uid] = true
		y, err := strconv.ParseFloat(v[1], 64)
		if err != nil || !stats.Finite(y) || (p.MetricType == MetricBinary && y != 0 && y != 1) {
			return fmt.Errorf("invalid metric at row %d", row)
		}
		var x float64
		if preIdx >= 0 {
			x, err = strconv.ParseFloat(v[preIdx], 64)
			if err != nil || !stats.Finite(x) {
				return fmt.Errorf("invalid pre_metric at row %d", row)
			}
		}
		var actual, expected *string
		if actualIdx >= 0 {
			actual = &v[actualIdx]
		}
		if hasExpected {
			expected = &v[len(want)]
		}
		var dailyValues string
		if dailyIdx >= 0 {
			dailyValues = v[dailyIdx]
		}
		if err := visit(row, metricRow{uid, y, x}, actual, expected, dailyValues); err != nil {
			return err
		}
	}
	if len(seen) == 0 {
		return fmt.Errorf("empty dataset")
	}
	return nil
}

func containsAll(haystack, needles []string) bool {
	i := 0
	for _, h := range haystack {
		if i < len(needles) && h == needles[i] {
			i++
		}
	}
	return i == len(needles)
}

var (
	errSRM         = fmt.Errorf("SRM p < 0.001; no effect test performed")
	errMinimumN    = fmt.Errorf("minimum sample size not reached; no effect test performed")
	errBinaryCount = fmt.Errorf("binary metric requires >=%d events and non-events per group", minBinaryCount)
)

// Seed selection and subsequent analysis use the same eligibility rules,
// including nominal bucket probabilities and within-group CUPED adjustment.
func (r *Report) prepareGroups(p Plan, groups []stats.BivariateMoments, total int) ([]stats.Moments, float64, error) {
	// Pearson chi-square goodness-of-fit for SRM, with fixed bucket probabilities.
	// Fabijan et al. (2019), Diagnosing Sample Ratio Mismatch:
	// https://www.microsoft.com/en-us/research/publication/diagnosing-sample-ratio-mismatch-in-online-controlled-experiments-a-taxonomy-and-rules-of-thumb-for-practitioners/
	// Pearson statistic and expected-count rule: https://www.itl.nist.gov/div898/handbook/eda/section3/eda35f.htm
	chi := 0.0
	for i, m := range groups {
		r.Counts = append(r.Counts, m.N)
		r.Means = append(r.Means, m.MeanY)
		expected := float64(total) * GroupWeight(GroupID(i), p.Groups)
		if expected < 5 {
			return nil, chi, fmt.Errorf("SRM requires expected count >=5 for every group")
		}
		delta := float64(m.N) - expected
		chi += delta * delta / expected
		if !stats.Finite(m.MeanY) || !stats.Finite(m.M2Y) {
			return nil, chi, fmt.Errorf("metric moments overflow")
		}
	}
	var err error
	// Chi-square(k-1) upper tail = Q((k-1)/2, chi/2).
	// https://www.itl.nist.gov/div898/handbook/eda/section3/eda3666.htm
	r.SRMP, err = stats.GammaQ(float64(p.Groups-1)/2, chi/2)
	if err != nil {
		return nil, chi, err
	}
	// 0.001 is the project's SRM threshold; it is not a universal cutoff.
	// Microsoft documents its different threshold (0.0005):
	// https://www.microsoft.com/en-us/research/articles/diagnosing-sample-ratio-mismatch-in-a-b-testing/
	if r.SRMP < srmThreshold {
		return nil, chi, errSRM
	}
	// Minimum sample and binary event counts are local screening heuristics,
	// not a guarantee that Welch's approximation is accurate for every metric.
	for _, m := range groups {
		if m.N < p.MinN {
			return nil, chi, errMinimumN
		}
		if p.MetricType == MetricBinary && (m.Ones < minBinaryCount || m.N-m.Ones < minBinaryCount) {
			return nil, chi, errBinaryCount
		}
	}

	testMoments := make([]stats.Moments, p.Groups)
	if p.UseCUPED {
		cuped, err := stats.ApplyCUPED(groups)
		if err != nil {
			return nil, chi, err
		}
		testMoments = cuped.Adjusted
		adjMeans := make([]float64, p.Groups)
		for i, m := range cuped.Adjusted {
			adjMeans[i] = m.Mean
		}
		r.CUPED = &CUPEDReport{
			Theta:             cuped.Theta,
			PooledCorrelation: cuped.PooledCorrelation,
			VarianceReduction: cuped.VarianceReduction,
			AdjustedMeans:     adjMeans,
		}
	} else {
		for i, m := range groups {
			testMoments[i] = m.Univariate()
		}
	}

	return testMoments, chi, nil
}

func (p Plan) comparisonPairs(yield func(int, int) bool) {
	for i := 0; i < p.Groups-1; i++ {
		if p.ComparisonMode == CompareControl && i > 0 {
			break
		}
		for j := i + 1; j < p.Groups; j++ {
			if !yield(i, j) {
				return
			}
		}
	}
}

func Analyze(p Plan, d Dataset, stage AnalysisStage, cut, now time.Time) (Report, error) {
	if !stage.Valid() {
		return Report{}, fmt.Errorf("invalid analysis stage %q", stage)
	}
	if err := p.validateSequential(); err != nil {
		return Report{}, err
	}
	r := Report{
		Stage:    stage,
		Cutoff:   cut,
		Executed: now,
		DataSHA:  d.SHA,
	}
	selectedHistory := stage == AnalysisAA && p.SeedFinder != nil
	if !selectedHistory {
		r.Alpha = p.alpha(stage)
	}
	testMoments, _, err := r.prepareGroups(p, d.Groups, len(d.IDs))
	if err == errSRM {
		r.Outcome = OutcomeStopped
		r.Reason = err.Error()
		r.Means = nil
		if stage == AnalysisAA {
			r.Outcome = OutcomeAAFailed
			r.Reason = r.aaFailure(p).reason()
		}
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if selectedHistory {
		r.Outcome = OutcomeAAPassed
		r.Reason = "登録時に選定した本番用の割り付けで、過去データの各グループの人数と主指標を確認しました。選定に同じデータを使ったため、独立した検定としては扱えません。"
		return r, nil
	}

	wins := make([]int, p.Groups)
	anySig := false
	nonInferiority := stage != AnalysisAA && p.IsNonInferiority()
	for i, j := range p.comparisonPairs {
		var w stats.WelchResult
		var err error
		if nonInferiority {
			w, err = stats.WelchNonInferiority(testMoments[i], testMoments[j], p.NonInferiorityMargin, p.Direction == DirectionHigher, r.Alpha)
		} else {
			w, err = stats.Welch(testMoments[i], testMoments[j], r.Alpha)
		}
		if err != nil {
			return r, err
		}
		c := Comparison{
			A:           GroupID(i),
			B:           GroupID(j),
			Difference:  w.Difference,
			P:           w.P,
			Lower:       w.Lower,
			Upper:       w.Upper,
			Significant: w.Significant,
		}
		r.Comparisons = append(r.Comparisons, c)
		if c.Significant {
			anySig = true
			if nonInferiority {
				if i == 0 {
					r.NonInferiorToControl = append(r.NonInferiorToControl, GroupID(j))
				}
			} else if p.Direction.IsBetter(c.Difference) {
				wins[j]++
				if i == 0 {
					r.BetterThanControl = append(r.BetterThanControl, GroupID(j))
				}
			} else {
				wins[i]++
				if i == 0 {
					r.WorseThanControl = append(r.WorseThanControl, GroupID(j))
				}
			}
		}
	}
	// Older plans retain the separate historical assignment and stopping rule.
	// Kohavi et al. (2009): https://doi.org/10.1007/s10618-008-0114-1
	if stage == AnalysisAA {
		r.Outcome = OutcomeAAPassed
		if anySig {
			r.Outcome = OutcomeAAFailed
			r.Reason = r.aaFailure(p).reason()
		}
		r.BetterThanControl = nil
		r.WorseThanControl = nil
		return r, nil
	}
	// Use the same event fractions as the daily summaries for display. The
	// inference above still uses the original, possibly adjusted, moments.
	if len(d.Daily) > 0 && p.MetricType == MetricBinary {
		for g, m := range d.Groups {
			r.Means[g] = float64(m.Ones) / float64(m.N)
		}
	}
	r.Daily = d.Daily
	r.DailyAnalysis = analyzeDays(p, r)
	r.decide(p, wins)
	return r, nil
}

func (s Store) Run(id ExperimentID, stage AnalysisStage, cut time.Time, b []byte) (Report, error) {
	return s.run(id, stage, cut, func(Plan, AnalysisStage) ([]byte, error) { return b, nil })
}

// Hold the state lock from the eligibility check through the snapshot read
// and save, so a delayed confirmation cannot query an already completed look.
func (s Store) run(id ExperimentID, stage AnalysisStage, cut time.Time, read func(Plan, AnalysisStage) ([]byte, error)) (Report, error) {
	var r Report
	unlock, err := s.lock(id)
	if err != nil {
		return r, err
	}
	defer unlock()
	st, err := s.Load(id)
	if err != nil {
		return r, err
	}
	actual, c, err := st.Next(s.NowUTC())
	if err != nil {
		return r, err
	}
	if stage != actual || !cut.Equal(c) {
		return r, fmt.Errorf("stage or cutoff changed; re-confirm")
	}
	b, err := read(st.Plan, stage)
	if err != nil {
		return r, err
	}
	// A slow snapshot may cross the start or final cutoff.
	now := s.NowUTC()
	if _, _, err := st.Next(now); err != nil {
		return r, err
	}
	d, err := ReadData(b, st.Plan, stage)
	if err != nil {
		return r, err
	}
	if stage == AnalysisLook2 && st.Plan.DailyValuesRequired && d.firstDailySHA != st.FirstDailySHA {
		return r, fmt.Errorf("本分析の daily_values で、最初の%d日間の対象者または日別の値が中間判定時と一致しません。割付前の日は NULL にし、中間判定と同じデータを含めてください。", st.Plan.Look1Days)
	}
	if stage == AnalysisLook2 && !containsAll(d.IDs, st.FirstIDs) {
		return r, fmt.Errorf("look2 must contain every look1 user")
	}
	r, err = Analyze(st.Plan, d, stage, cut, now)
	if err != nil {
		return Report{}, err
	}
	st.Reports = append(st.Reports, r)
	st.FirstDailySHA = ""
	switch r.Outcome {
	case OutcomeContinue:
		st.Status = StatusLook1Done
		st.FirstIDs = d.IDs
		st.FirstDailySHA = d.firstDailySHA
	case OutcomeAAPassed:
		st.Status = StatusAAPassed
		st.FirstIDs = nil
	case OutcomeAAFailed:
		st.Status = StatusAAFailed
		st.FirstIDs = nil
	case OutcomeStopped:
		st.Status = StatusStopped
		st.FirstIDs = nil
	case OutcomeComplete:
		st.Status = StatusComplete
		st.FirstIDs = nil
	}
	if err = s.saveLocked(st); err != nil {
		return Report{}, err
	}
	return r, nil
}

func (s Store) PublicStatus(id ExperimentID) (State, error) {
	st, err := s.Load(id)
	st.FirstIDs = nil
	st.FirstDailySHA = ""
	if err == nil && st.Status == StatusAAFailed {
		// Older reports stored an English reason. Leave the saved snapshot intact.
		r := &st.Reports[0]
		r.Reason = r.aaFailure(st.Plan).reason()
	}
	if err == nil && st.Status == StatusComplete {
		last := &st.Reports[len(st.Reports)-1]
		if last.Reason == "" {
			last.Reason = last.decisionReason(st.Plan)
		}
	}
	return st, err
}

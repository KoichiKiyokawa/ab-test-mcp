package abflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"abflow/internal/stats"
)

// DailyPoint describes unadjusted observations, never an additional hypothesis test.
// Means includes only users already assigned. Without keeps the entire look's
// population fixed and excludes only this day's events.
type DailyPoint struct {
	Day     int       `json:"day"`
	Counts  []int     `json:"counts"`
	Means   []float64 `json:"means"`
	Without []float64 `json:"means_without_day,omitempty"`
}

func (p Plan) snapshotDays(stage AnalysisStage) int {
	if stage == AnalysisLook1 {
		return p.Look1Days
	}
	return int(p.Look2Days)
}

func missingDailyValues(p Plan, stage AnalysisStage) error {
	return fmt.Errorf("観測テーブル「%s」に daily_values 列（DOUBLE[]）が必要です。ユーザーごとに、実験開始から%d日分の値を順に並べ、割付前は NULL、割付後に発生しなかった日は 0 としてください。", p.ObservedTable, p.snapshotDays(stage))
}

type dailySummary struct {
	points    []DailyPoint
	binary    bool
	standard  bool
	firstDays int
	firstRows [][sha256.Size]byte
	values    []*float64
}

func newDailySummary(p Plan, stage AnalysisStage) *dailySummary {
	d := &dailySummary{
		points:    make([]DailyPoint, p.snapshotDays(stage)),
		binary:    p.MetricType == MetricBinary,
		firstDays: p.Look1Days,
		values:    make([]*float64, p.snapshotDays(stage)),
	}
	for _, k := range builtInKPIs() {
		if p.MetricType == k.MetricType && (p.Metric == k.Name || strings.HasPrefix(p.Metric, k.Name+"（")) {
			d.standard = true
			break
		}
	}
	for i := range d.points {
		d.points[i] = DailyPoint{
			Day: i + 1, Counts: make([]int, p.Groups),
			Means: make([]float64, p.Groups), Without: make([]float64, p.Groups),
		}
	}
	return d
}

func (d *dailySummary) add(id string, group GroupID, groupN int, metric float64, raw string) error {
	if err := json.Unmarshal([]byte(raw), &d.values); err != nil || len(d.values) != len(d.points) {
		return fmt.Errorf("実験開始から%d日分の数値を配列（DOUBLE[]）で指定し、割付前だけ NULL にしてください。", len(d.points))
	}
	values := d.values
	first := 0
	for first < len(values) && values[first] == nil {
		first++
	}
	if first == len(values) {
		return fmt.Errorf("集計終了までに割り付けたユーザーだけを含め、割付日以降は値を記録してください。")
	}
	total := 0.0
	for i := first; i < len(values); i++ {
		v := values[i]
		if v == nil {
			return fmt.Errorf("実験%d日目の値が NULL です。割付後に発生しなかった日は 0 としてください。", i+1)
		}
		if d.binary && *v != 0 && *v != 1 {
			return fmt.Errorf("割合を測るには、%d日目の条件を満たした場合は 1、それ以外は 0 としてください。", i+1)
		}
		total += *v
	}
	if !stats.Finite(total) {
		return fmt.Errorf("日別の値の合計が数値の範囲を超えました。")
	}
	matches := math.Abs(total-metric) <= 1e-12*math.Max(1, math.Abs(metric))
	if d.binary {
		matches = (total > 0) == (metric == 1)
	}
	if !matches && d.standard {
		if d.binary {
			return fmt.Errorf("期間中に 1 が一度でもある場合は metric を 1、ない場合は 0 としてください。")
		}
		return fmt.Errorf("日別の売上の合計と期間全体の売上（metric）が一致しません。")
	}
	// A custom KPI may use a different aggregation rule. One such user makes
	// leave-one-day-out estimates unreliable for the entire snapshot.
	if !matches && d.points[0].Without != nil {
		for i := range d.points {
			d.points[i].Without = nil
		}
	}
	if first < d.firstDays {
		// The ID digest is fixed-width. The number of following doubles also
		// fixes the number of leading NULLs in the first look.
		buf := make([]byte, len(id), len(id)+8*(d.firstDays-first))
		copy(buf, id)
		for _, v := range values[first:d.firstDays] {
			// Normalize signed zero for comparisons between snapshots.
			buf = binary.LittleEndian.AppendUint64(buf, math.Float64bits(*v+0.0))
		}
		d.firstRows = append(d.firstRows, sha256.Sum256(buf))
	}
	return d.accumulate(group, groupN, metric, total)
}

func (d *dailySummary) accumulate(group GroupID, groupN int, metric, total float64) error {
	for i, v := range d.values {
		point := &d.points[i]
		without := metric
		if v != nil {
			point.Counts[group]++
			if d.binary {
				point.Means[group] += *v
			} else {
				point.Means[group] += (*v - point.Means[group]) / float64(point.Counts[group])
			}
			if !stats.Finite(point.Means[group]) {
				return fmt.Errorf("%d日目の平均が数値の範囲を超えました。", i+1)
			}
			// A binary event on another day still counts for the period.
			if !d.binary || total == 1 {
				without -= *v
			}
		}
		if point.Without != nil {
			if d.binary {
				point.Without[group] += without
			} else {
				point.Without[group] += (without - point.Without[group]) / float64(groupN)
			}
			if !stats.Finite(point.Without[group]) {
				return fmt.Errorf("%d日目を除く平均が数値の範囲を超えました。", i+1)
			}
		}
	}
	return nil
}

func (d *dailySummary) finish(data *Dataset) {
	// Equal event rates should compare equal regardless of input order.
	if d.binary {
		for _, day := range d.points {
			for g, m := range data.Groups {
				if day.Counts[g] > 0 {
					day.Means[g] /= float64(day.Counts[g])
				}
				if day.Without != nil && m.N > 0 {
					day.Without[g] /= float64(m.N)
				}
			}
		}
	}
	data.Daily = d.points
	data.firstDailySHA = d.firstLookHash()
}

// Hash the whole first look independently of CSV order, keeping no per-user
// measurements or per-user measurement hashes in state.
func (d *dailySummary) firstLookHash() string {
	slices.SortFunc(d.firstRows, func(a, b [sha256.Size]byte) int { return bytes.Compare(a[:], b[:]) })
	h := sha256.New()
	for _, row := range d.firstRows {
		h.Write(row[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

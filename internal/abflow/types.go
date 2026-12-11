package abflow

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

var (
	safeID    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)
	safeTable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
)

// ExperimentID is a validated experiment identifier.
type ExperimentID string

func ParseExperimentID(s string) (ExperimentID, error) {
	id := ExperimentID(s)
	if !id.Valid() {
		return "", fmt.Errorf("invalid experiment id %q", s)
	}
	return id, nil
}

func (id ExperimentID) Valid() bool    { return safeID.MatchString(string(id)) }
func (id ExperimentID) String() string { return string(id) }

// TableName is a validated DuckDB table identifier (table or schema.table).
type TableName string

func ParseTableName(s string) (TableName, error) {
	t := TableName(s)
	if !t.Valid() {
		return "", fmt.Errorf("invalid table identifier")
	}
	return t, nil
}

func (t TableName) Valid() bool    { return safeTable.MatchString(string(t)) }
func (t TableName) String() string { return string(t) }

func (t TableName) Quoted() (string, error) {
	if !t.Valid() {
		return "", fmt.Errorf("invalid table identifier")
	}
	parts := strings.Split(string(t), ".")
	for i, x := range parts {
		parts[i] = `"` + x + `"`
	}
	return strings.Join(parts, "."), nil
}

// UserID is a non-empty randomization unit identifier.
type UserID string

func ParseUserID(s string) (UserID, error) {
	if strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("empty user_id")
	}
	return UserID(s), nil
}

func (u UserID) Valid() bool    { return strings.TrimSpace(string(u)) != "" }
func (u UserID) String() string { return string(u) }

// GroupID is a 0-based experiment group index (0 is control).
type GroupID int

func (g GroupID) Valid(groups int) bool { return int(g) >= 0 && int(g) < groups }

// Salt is a 16-byte hex-encoded assignment salt.
type Salt string

func NewSalt() (Salt, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return Salt(hex.EncodeToString(raw[:])), nil
}

func (s Salt) Valid() bool {
	raw, err := hex.DecodeString(string(s))
	return err == nil && len(raw) == 16
}

func (s Salt) ForStage(stage AssignmentStage) (string, error) {
	switch stage {
	case StageAA:
		return string(s) + "-aa", nil
	case StageAB:
		return string(s), nil
	default:
		return "", fmt.Errorf("stage must be aa or ab")
	}
}

// MetricType specifies how the per-user metric is validated.
type MetricType string

const (
	MetricMean   MetricType = "mean"
	MetricBinary MetricType = "binary"
)

func (m MetricType) Valid() bool {
	return m == MetricMean || m == MetricBinary
}

// Direction specifies whether larger or smaller metric values are better.
type Direction string

const (
	DirectionHigher Direction = "higher"
	DirectionLower  Direction = "lower"
)

func (d Direction) Valid() bool {
	return d == DirectionHigher || d == DirectionLower
}

func (d Direction) IsBetter(diff float64) bool {
	if d == DirectionLower {
		return diff < 0
	}
	return diff > 0
}

// ComparisonMode specifies which group pairs are tested.
type ComparisonMode string

const (
	CompareControl ComparisonMode = "control"
	CompareAll     ComparisonMode = "all"
)

func (c ComparisonMode) Valid() bool {
	return c == CompareControl || c == CompareAll
}

func (c ComparisonMode) Pairs(groups int) int {
	if c == CompareAll {
		return groups * (groups - 1) / 2
	}
	return groups - 1
}

// AssignmentStage identifies whether assignment uses the A/A or A/B salt.
type AssignmentStage string

const (
	StageAA AssignmentStage = "aa"
	StageAB AssignmentStage = "ab"
)

func ParseAssignmentStage(s string) (AssignmentStage, error) {
	st := AssignmentStage(s)
	if !st.Valid() {
		return "", fmt.Errorf("stage must be aa or ab")
	}
	return st, nil
}

func (s AssignmentStage) Valid() bool {
	return s == StageAA || s == StageAB
}

// AnalysisStage identifies an executable analysis stage in the experiment lifecycle.
type AnalysisStage string

const (
	AnalysisAA    AnalysisStage = "aa"
	AnalysisLook1 AnalysisStage = "look1"
	AnalysisLook2 AnalysisStage = "look2"
)

func (s AnalysisStage) Valid() bool {
	return s == AnalysisAA || s == AnalysisLook1 || s == AnalysisLook2
}

func (s AnalysisStage) IsHistorical() bool {
	return s == AnalysisAA
}

func (s AnalysisStage) AssignmentStage() AssignmentStage {
	if s == AnalysisAA {
		return StageAA
	}
	return StageAB
}

func (s AnalysisStage) SnapshotStage() SnapshotStage {
	switch s {
	case AnalysisAA:
		return SnapshotAA
	case AnalysisLook1:
		return SnapshotLook1
	case AnalysisLook2:
		return SnapshotLook2
	default:
		return ""
	}
}

// SnapshotStage identifies which DuckDB snapshot query to build.
type SnapshotStage string

const (
	SnapshotPlanning SnapshotStage = "planning"
	SnapshotAA       SnapshotStage = "aa"
	SnapshotLook1    SnapshotStage = "look1"
	SnapshotLook2    SnapshotStage = "look2"
)

func (s SnapshotStage) Valid() bool {
	switch s {
	case SnapshotPlanning, SnapshotAA, SnapshotLook1, SnapshotLook2:
		return true
	default:
		return false
	}
}

func (s SnapshotStage) IsHistorical() bool {
	return s == SnapshotPlanning || s == SnapshotAA
}

func (s SnapshotStage) IsObserved() bool {
	return s == SnapshotLook1 || s == SnapshotLook2
}

// ExperimentStatus is the persisted state-machine status of an experiment.
type ExperimentStatus string

const (
	StatusRegistered ExperimentStatus = "REGISTERED"
	StatusAAPassed   ExperimentStatus = "AA_PASSED"
	StatusAAFailed   ExperimentStatus = "AA_FAILED"
	StatusLook1Done  ExperimentStatus = "LOOK1_DONE"
	StatusStopped    ExperimentStatus = "STOPPED"
	StatusComplete   ExperimentStatus = "COMPLETE"
)

// ReportOutcome is the recorded outcome of a single analysis stage.
type ReportOutcome string

const (
	OutcomeAAPassed ReportOutcome = "AA_PASSED"
	OutcomeAAFailed ReportOutcome = "AA_FAILED"
	OutcomeContinue ReportOutcome = "CONTINUE"
	OutcomeStopped  ReportOutcome = "STOPPED"
	OutcomeComplete ReportOutcome = "COMPLETE"
)

// DurationDays is a supported total experiment duration in days.
type DurationDays int

const (
	Duration7  DurationDays = 7
	Duration14 DurationDays = 14
	Duration21 DurationDays = 21
)

func AllDurations() []DurationDays {
	return []DurationDays{Duration7, Duration14, Duration21}
}

func ParseDurationDays(s string) (DurationDays, error) {
	switch s {
	case "7":
		return Duration7, nil
	case "14":
		return Duration14, nil
	case "21":
		return Duration21, nil
	default:
		return 0, fmt.Errorf("select 7, 14 or 21 days")
	}
}

func (d DurationDays) Valid() bool {
	return d == Duration7 || d == Duration14 || d == Duration21
}

func (d DurationDays) Look1Days() int {
	return (int(d) + 1) / 2
}

// LookNumber identifies the first or second A/B look.
type LookNumber int

const (
	Look1 LookNumber = 1
	Look2 LookNumber = 2
)

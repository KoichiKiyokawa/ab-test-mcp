package abflow

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/cryptotest"
	"time"
)

func TestRegisterBinaryEventMinimum(t *testing.T) {
	cryptotest.SetGlobalRandom(t, 51)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		metric         MetricType
		groups, events int
		allowed        bool
	}{
		{MetricBinary, 2, 12, false},
		{MetricBinary, 2, 20, true},
		{MetricBinary, 2, 580, true},
		{MetricBinary, 2, 581, false},
		{MetricBinary, 3, 29, false},
		{MetricBinary, 3, 30, true},
		{MetricMean, 3, 12, true},
	} {
		t.Run(fmt.Sprintf("%s-%d-%d", tc.metric, tc.groups, tc.events), func(t *testing.T) {
			var b strings.Builder
			b.WriteString("user_id,metric\n")
			for i := 0; i < 600; i++ {
				metric := 0
				if i < tc.events {
					metric = 1
				}
				fmt.Fprintf(&b, "u%d,%d\n", i, metric)
			}
			s := Store{
				Dir:   t.TempDir(),
				Now:   func() time.Time { return now },
				Query: func(_, _ string) ([]byte, error) { return []byte(b.String()), nil },
			}
			d := sampleDraft(now)
			d.MetricType, d.Groups = tc.metric, tc.groups
			cs, err := s.Candidates(d)
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.RegisterDraft(d, cs, Duration7, true)
			if (err == nil) != tc.allowed {
				t.Fatalf("registration allowed=%v, want %v: %v", err == nil, tc.allowed, err)
			}
		})
	}
}

// The exact serialized candidate participates in the saved plan hash.
func TestLegacyCandidateEncoding(t *testing.T) {
	const legacy = `{"days":7,"first_day":4,"historical_n":600,"min_expected_n_per_group":300,"historical_mean":0.02,"historical_sd":0.14,"mde_absolute":0.035,"data_sha256":"snapshot"}`
	var c Candidate
	if err := json.Unmarshal([]byte(legacy), &c); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(c)
	if err != nil || string(got) != legacy {
		t.Fatalf("changed a saved candidate: %s, %v", got, err)
	}
}

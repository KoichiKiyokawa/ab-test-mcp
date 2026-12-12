package abflow

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
)

const Buckets = 10000

// Bucket uses SHA-256 as a deterministic salted hash for randomization.
// Like Statsig, it hashes an experiment-specific salt with the user ID and takes the result modulo 10000.
// https://docs.statsig.com/sdks/how-evaluation-works
// SHA-256 specification: NIST FIPS 180-4, https://csrc.nist.gov/pubs/fips/180-4/upd1/final
// Hash-based experiment assignment: Kohavi et al. (2009),
// https://doi.org/10.1007/s10618-008-0114-1
// This implementation uses the first 60 bits of SHA-256;
// uniform buckets are an approximation (2^60 is not divisible by 10000).
func Bucket(salt string, id UserID) int {
	return bucket([]byte(salt + ":" + string(id)))
}

func bucket(key []byte) int {
	h := sha256.Sum256(key)
	v := binary.BigEndian.Uint64(h[:8]) >> 4
	return int(v % Buckets)
}

func GroupWithSalt(salt string, id UserID, n int) GroupID {
	return GroupID(Bucket(salt, id) * n / Buckets)
}

func Group(salt Salt, stage AssignmentStage, id UserID, n int) (GroupID, error) {
	return (Plan{Salt: salt, Groups: n}).Group(stage, id)
}

// Only plans registered before Seedfinder use a separate historical salt.
func (p Plan) assignmentSalt(stage AssignmentStage) (string, error) {
	if p.SeedFinder != nil && stage == StageAA {
		stage = StageAB
	}
	return p.Salt.ForStage(stage)
}

func (p Plan) Group(stage AssignmentStage, id UserID) (GroupID, error) {
	if !id.Valid() {
		return 0, fmt.Errorf("empty user_id")
	}
	if p.Groups < 2 || p.Groups > Buckets {
		return 0, fmt.Errorf("groups must be 2..%d", Buckets)
	}
	s, err := p.assignmentSalt(stage)
	if err != nil {
		return 0, err
	}
	return GroupWithSalt(s, id, p.Groups), nil
}

// GroupWeight counts integer buckets b satisfying floor(b*n/Buckets) == g.
// Their bounds are ceil(g*Buckets/n) <= b < ceil((g+1)*Buckets/n).
// Divide the bucket count by Buckets to obtain the nominal SRM probability.
func GroupWeight(g GroupID, n int) float64 {
	gi := int(g)
	ceil := func(x int) int { return (x + n - 1) / n }
	return float64(ceil((gi+1)*Buckets)-ceil(gi*Buckets)) / Buckets
}

func GroupSQL(p Plan, stage AssignmentStage) (string, error) {
	salt, err := p.assignmentSalt(stage)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("((CAST('0x' || substr(sha256('%s:' || CAST(user_id AS VARCHAR)), 1, 15) AS BIGINT) %% 10000) * %d // 10000)", salt, p.Groups), nil
}

func AssignmentSQL(p Plan, table TableName, stage AssignmentStage) (string, error) {
	source, err := table.Quoted()
	if err != nil {
		return "", err
	}
	g, err := GroupSQL(p, stage)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("SELECT CAST(user_id AS VARCHAR) AS user_id, %s AS expected_group FROM %s ORDER BY 1;", g, source), nil
}

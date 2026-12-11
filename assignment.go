package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const buckets = 10000

func bucket(salt, id string) int {
	h := sha256.Sum256([]byte(salt + ":" + id))
	v, _ := strconv.ParseUint(hex.EncodeToString(h[:])[:15], 16, 64)
	return int(v % buckets)
}
func group(salt, id string, n int) int { return bucket(salt, id) * n / buckets }
func groupWeight(g, n int) float64 {
	ceil := func(x int) int { return (x + n - 1) / n }
	return float64(ceil((g+1)*buckets)-ceil(g*buckets)) / buckets
}

var safeID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)
var safeTable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)

func quoteTable(table string) (string, error) {
	if !safeTable.MatchString(table) {
		return "", fmt.Errorf("invalid table identifier")
	}
	parts := strings.Split(table, ".")
	for i, x := range parts {
		parts[i] = `"` + x + `"`
	}
	return strings.Join(parts, "."), nil
}
func groupSQL(p Plan, stage string) (string, error) {
	salt := p.Salt
	if stage == "aa" {
		salt += "-aa"
	} else if stage != "ab" {
		return "", fmt.Errorf("stage must be aa or ab")
	}
	return fmt.Sprintf("((CAST('0x' || substr(sha256('%s:' || CAST(user_id AS VARCHAR)), 1, 15) AS BIGINT) %% 10000) * %d // 10000)", salt, p.Groups), nil
}
func assignmentSQL(p Plan, table, stage string) (string, error) {
	source, e := quoteTable(table)
	if e != nil {
		return "", e
	}
	g, e := groupSQL(p, stage)
	if e != nil {
		return "", e
	}
	return fmt.Sprintf("SELECT CAST(user_id AS VARCHAR) AS user_id, %s AS expected_group FROM %s ORDER BY 1;", g, source), nil
}

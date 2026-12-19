package mcp

import (
	cryptorand "crypto/rand"
	"math/rand"
	"os"
	"strconv"
	"testing"
	"time"

	"abflow/internal/abflow"
)

// Only compiled by go test in a disposable copy. The CLI never sees this seed or clock.
func TestMemberSimulation(t *testing.T) {
	seed, err := strconv.ParseInt(os.Getenv("ABFLOW_SIMULATION_SEED"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	previous := cryptorand.Reader
	cryptorand.Reader = rand.New(rand.NewSource(seed))
	defer func() { cryptorand.Reader = previous }()

	store := abflow.Store{
		Dir: "state",
		Now: func() time.Time {
			data, err := os.ReadFile("clock")
			if err != nil {
				t.Fatal(err)
			}
			now, err := time.Parse(time.RFC3339, string(data))
			if err != nil {
				t.Fatal(err)
			}
			return now
		},
	}
	if err := Serve(store, os.Stdin, os.Stdout); err != nil {
		t.Fatal(err)
	}
}

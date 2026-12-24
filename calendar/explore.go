package calendar

import (
	"errors"
	"slices"
	"strings"

	"github.com/WillBeebe/instantia"
	protocolfari "github.com/WillBeebe/instantia/fari5wave4/protocol"
)

const (
	explorePrefix = Rule + " | explore/v1 seed="
	// Seed, 3 local dates × 4 offsets × 2 edges, 4 UTC transitions ×
	// 3 nearby seconds, then at most 4 candidate reductions.
	probeLimit = 1 + 3*4*2 + 4*3 + 4
	scope      = "Seed and adjacent local dates at the supplied offset, +14:00, -12:00 and +00:00. Probe local day edges and the second before, at and after UTC midnight on the seed date. Try removing fractions and reducing the date, clock and offset. Smallest means shortest input in bytes, then bytewise order, among tested failures only."
)

// Exploration records every unique probe, including passing shrink attempts.
// It is an unsigned local observation. The plan can be signed and replayed.
type Exploration struct {
	Seed         string             `json:"seed"`
	Scope        string             `json:"scope"`
	ProbeLimit   int                `json:"probe_limit"`
	Probes       int                `json:"probes"`
	ShrinkProbes int                `json:"shrink_probes"`
	Reductions   int                `json:"reductions"`
	Failures     int                `json:"failures"`
	Smallest     *instantia.Finding `json:"smallest,omitempty"`
	Plan         instantia.Plan     `json:"plan"`
}

// Explore generates a finite suite for the installed revision. Each expectation
// comes directly from the input's date prefix, independently of Format.
func Explore(revision, seed string) (Exploration, error) {
	r, _, err := Resolve(revision)
	if err != nil {
		return Exploration{}, err
	}
	return explore(r, seed)
}

func explore(r instantia.Runner, seed string) (Exploration, error) {
	v, err := protocolfari.TryValidNumericOffsetStamp(seed, uint64(512-len(explorePrefix)))
	if err != nil {
		return Exploration{}, errors.New("expected a bounded RFC3339 timestamp with a numeric ±HH:MM offset")
	}
	if !v.Ok {
		return Exploration{}, errors.New(v.Message)
	}
	x := Exploration{Seed: seed, Scope: scope, ProbeLimit: probeLimit,
		Plan: instantia.Plan{Rule: explorePrefix + seed, CandidateSHA256: r.Plan.CandidateSHA256}}
	seen := make(map[string]bool)
	probe := func(input string, shrink bool) error {
		if seen[input] {
			return nil
		}
		if x.Probes >= probeLimit || x.Probes >= instantia.MaxCases {
			return errors.New("calendar probe limit exceeded")
		}
		seen[input] = true
		actual, err := r.Evaluate(input)
		if err != nil {
			return err
		}
		c := instantia.Case{Input: input, Expected: input[:10]}
		x.Plan.Cases = append(x.Plan.Cases, c)
		x.Probes++
		if shrink {
			x.ShrinkProbes++
		}
		if actual == c.Expected {
			return nil
		}
		x.Failures++
		if x.Smallest == nil || protocolfari.IsSmallerFinding(input, x.Smallest.Input) {
			x.Smallest = &instantia.Finding{Case: c, Actual: actual}
			if shrink {
				x.Reductions++
			}
		}
		return nil
	}
	probes, err := protocolfari.TryBuildExploreProbes(seed)
	if err != nil {
		return Exploration{}, err
	}
	for _, candidate := range probes {
		if err := probe(candidate, false); err != nil {
			return Exploration{}, err
		}
	}
	if x.Smallest != nil {
		clock, err := protocolfari.TryComputeShrinkClock(x.Smallest.Input)
		if err != nil {
			return Exploration{}, err
		}
		for step := int64(0); step < 4; step++ {
			cand, err := protocolfari.TryBuildShrinkStep(x.Smallest.Input, step, clock)
			if err != nil {
				return Exploration{}, err
			}
			if err := probe(cand, true); err != nil {
				return Exploration{}, err
			}
		}
	}
	if err := x.Plan.Validate(); err != nil {
		return Exploration{}, err
	}
	return x, nil
}

// ResolvePlan accepts only an installed fixed suite or the exact plan locally
// regenerated from a versioned exploration seed. Callers must check the trusted
// claim pin before resolution. No supplied case is used to generate the plan.
func ResolvePlan(plan instantia.Plan) (instantia.Runner, error) {
	if err := plan.Validate(); err != nil {
		return instantia.Runner{}, err
	}
	r, err := Lookup(plan.CandidateSHA256)
	if err != nil {
		return instantia.Runner{}, err
	}
	if seed, ok := strings.CutPrefix(plan.Rule, explorePrefix); ok {
		x, err := explore(r, seed)
		if err != nil {
			return instantia.Runner{}, err
		}
		r.Plan = x.Plan
	}
	if r.Plan.Rule != plan.Rule || !slices.Equal(r.Plan.Cases, plan.Cases) {
		return instantia.Runner{}, errors.New("calendar plan differs from the installed suite")
	}
	return r, nil
}

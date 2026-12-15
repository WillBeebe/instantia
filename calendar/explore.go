package calendar

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/WillBeebe/instantia"
)

const (
	explorePrefix = Rule + " | explore/v1 seed="
	// Seed, 3 local dates × 4 offsets × 2 edges, 4 UTC transitions ×
	// 3 nearby seconds, then at most 4 candidate reductions.
	probeLimit = 1 + 3*4*2 + 4*3 + 4
	scope      = "Seed and adjacent local dates at the supplied offset, +14:00, -12:00 and +00:00. Probe local day edges and the second before, at and after UTC midnight on the seed date. Try removing fractions and reducing the date, clock and offset. Smallest means shortest input in bytes, then bytewise order, among tested failures only."
)

// time.Parse alone also accepts a one-digit hour, comma fractions and +24:00.
var numericOffset = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?[+-]([01][0-9]|2[0-3]):[0-5][0-9]$`)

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
	if len(seed) > 512-len(explorePrefix) || !numericOffset.MatchString(seed) {
		return Exploration{}, errors.New("expected a bounded RFC3339 timestamp with a numeric ±HH:MM offset")
	}
	t, err := time.ParseInLocation(time.RFC3339, seed, time.UTC)
	if err != nil {
		return Exploration{}, errors.New("invalid RFC3339 date or time")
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
		best := x.Smallest
		if best == nil || len(input) < len(best.Input) || (len(input) == len(best.Input) && input < best.Input) {
			x.Smallest = &instantia.Finding{Case: c, Actual: actual}
			if shrink {
				x.Reductions++
			}
		}
		return nil
	}
	if err := probe(seed, false); err != nil {
		return Exploration{}, err
	}

	// Work in UTC as a neutral calendar to avoid local timezone and DST rules.
	date := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	for _, zone := range []string{seed[len(seed)-6:], "+14:00", "-12:00", "+00:00"} {
		for delta := -1; delta <= 1; delta++ {
			d := date.AddDate(0, 0, delta)
			if d.Year() < 0 || d.Year() > 9999 {
				continue
			}
			for _, clock := range []string{"00:00:00.123456789", "23:59:59.123456789"} {
				if err := probe(d.Format(time.DateOnly)+"T"+clock+zone, false); err != nil {
					return Exploration{}, err
				}
			}
		}
		// UTC midnight falls at a local wall time equal to the signed offset
		// modulo one day. Keep these probes on the original local date.
		boundary, err := time.ParseInLocation("-07:00", zone, time.UTC)
		if err != nil {
			return Exploration{}, err
		}
		_, offset := boundary.Zone()
		for s := offset - 1; s <= offset+1; s++ {
			clock := date.Add(time.Duration(s) * time.Second).Format(time.TimeOnly)
			if err := probe(seed[:10]+"T"+clock+".123456789"+zone, false); err != nil {
				return Exploration{}, err
			}
		}
	}

	// Each next proposal starts from the smallest failure retained so far.
	// A passing reduction stays in the suite but never replaces the failure.
	if x.Smallest != nil {
		clock := "00:00:00"
		// For westward offsets the first local second of the failure
		// interval is the following UTC midnight.
		if s := x.Smallest.Input; s[len(s)-6] == '-' {
			boundary, err := time.ParseInLocation("-07:00", s[len(s)-6:], time.UTC)
			if err != nil {
				return Exploration{}, err
			}
			_, offset := boundary.Zone()
			clock = date.Add(time.Duration(offset) * time.Second).Format(time.TimeOnly)
		}
		for _, reduce := range []func(string) string{
			func(s string) string { return s[:19] + s[len(s)-6:] },
			func(s string) string { return s[:4] + "-01-01" + s[10:] },
			func(s string) string { return s[:11] + clock + s[19:] },
			func(s string) string { return s[:len(s)-5] + "00:01" },
		} {
			if err := probe(reduce(x.Smallest.Input), true); err != nil {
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

package calendar_test

import (
	"crypto/ed25519"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WillBeebe/instantia"
	"github.com/WillBeebe/instantia/calendar"
)

func TestExplorationEdges(t *testing.T) {
	// The seed itself passes both revisions. The generated cases must uncover
	// the original date change, then shrink it without losing the failure.
	const seed = "2024-03-01T12:00:00.000+05:45"
	x, err := calendar.Explore("before", seed)
	if err != nil {
		t.Fatal(err)
	}
	if x.Probes != len(x.Plan.Cases) || x.Probes > x.ProbeLimit || x.ProbeLimit > instantia.MaxCases ||
		x.ShrinkProbes == 0 || x.Reductions == 0 || x.Reductions > x.ShrinkProbes ||
		x.Seed != seed || x.Plan.Cases[0].Input != seed || x.Scope == "" {
		t.Fatalf("unexpected exploration: %+v", x)
	}
	if x.Smallest == nil || x.Smallest.Input != "2024-01-01T00:00:00+00:01" ||
		x.Smallest.Expected != "2024-01-01" || x.Smallest.Actual != "2023-12-31" {
		t.Fatalf("unexpected minimum: %+v", x.Smallest)
	}
	seen := make(map[string]bool)
	for _, c := range x.Plan.Cases {
		if _, err := time.Parse(time.RFC3339, c.Input); err != nil || seen[c.Input] || c.Input[:10] != c.Expected {
			t.Fatalf("malformed, repeated or incorrectly scored case: %+v", c)
		}
		seen[c.Input] = true
	}
	for _, input := range []string{
		"2024-02-29T00:00:00.123456789+05:45",
		"2024-03-02T23:59:59.123456789-12:00",
		"2024-03-01T05:44:59.123456789+05:45",
		"2024-03-01T05:45:00.123456789+05:45",
		"2024-03-01T05:45:01.123456789+05:45",
	} {
		if !seen[input] {
			t.Errorf("missing boundary %s", input)
		}
	}
	fixed, err := calendar.Explore("after", seed)
	if err != nil {
		t.Fatal(err)
	}
	if fixed.Smallest != nil || fixed.Failures != 0 || fixed.ShrinkProbes != 0 ||
		!slices.Equal(fixed.Plan.Cases, x.Plan.Cases[:x.Probes-x.ShrinkProbes]) {
		t.Fatal("corrected revision should pass the same generated inputs without shrinking")
	}
}

func TestExplorationSignedReplay(t *testing.T) {
	_, ownerKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	first, firstKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	second, secondKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, revision := range []string{"before", "after"} {
		for _, seed := range []string{
			"0000-01-01T00:00:00+23:59",
			"9999-12-31T23:59:59-23:59",
			"2024-02-29T12:00:00+00:00",
			"2025-12-31T23:59:59.123456789123-02:30",
			"2025-01-01T00:00:00.123456789+14:00",
		} {
			x, err := calendar.Explore(revision, seed)
			if err != nil {
				t.Fatal(err)
			}
			repeat, err := calendar.Explore(revision, seed)
			if err != nil || !reflect.DeepEqual(repeat, x) {
				t.Fatalf("unstable exploration for %s", seed)
			}
			if _, err := json.Marshal(x); err != nil {
				t.Fatal(err)
			}
			if x.Plan.Cases[0].Input != seed || x.Probes > instantia.MaxCases {
				t.Fatalf("seed or bounds lost: %s", seed)
			}
			claim, err := instantia.Open(x.Plan, ownerKey, first, second)
			if err != nil {
				t.Fatal(err)
			}
			pin := claim.Digest()
			r, err := calendar.ResolvePlan(claim.Terms.Plan)
			if err != nil {
				t.Fatal(err)
			}
			ch, err := instantia.Search(claim, pin, firstKey, r)
			if err != nil {
				t.Fatal(err)
			}
			e, err := instantia.Replay(ch, pin, secondKey, r)
			if err != nil {
				t.Fatal(err)
			}
			result, err := instantia.Verify(e, pin, r)
			if err != nil || result.Failures != x.Failures || result.Cases != x.Probes || !reflect.DeepEqual(result.Smallest, x.Smallest) {
				t.Fatalf("signed result disagrees for %s: %+v, %v", seed, result, err)
			}
		}
	}
}

func TestExplorationRejectsBadInputs(t *testing.T) {
	for _, seed := range []string{
		"", "2024-01-01", "2024-01-01T00:00:00Z", "2023-02-29T00:00:00+00:00",
		"2024-01-01T00:00:00+24:00", "2024-01-01T00:00:00-01:60",
		"2024-01-01T2:00:00+00:00", "2024-01-01T00:00:00,1+00:00",
		"2024-01-01T00:00:00." + strings.Repeat("0", 512) + "+01:00",
	} {
		if _, err := calendar.Explore("before", seed); err == nil {
			t.Errorf("accepted invalid seed %q", seed)
		}
	}
	if _, err := calendar.Explore("unknown", "2024-01-01T00:00:00+01:00"); err == nil {
		t.Fatal("unknown revision")
	}
}

func TestResolvePlanRejectsChanges(t *testing.T) {
	x, err := calendar.Explore("before", "2024-01-01T00:00:00+01:00")
	if err != nil {
		t.Fatal(err)
	}
	fixed, _, err := calendar.Resolve("before")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []instantia.Plan{fixed.Plan, x.Plan} {
		if _, err := calendar.ResolvePlan(p); err != nil {
			t.Fatal(err)
		}
		bad := p
		bad.Rule += "x"
		if _, err := calendar.ResolvePlan(bad); err == nil {
			t.Fatal("accepted edited rule")
		}
		bad = p
		bad.Cases = slices.Clone(p.Cases)
		bad.Cases[0].Expected = "changed"
		if _, err := calendar.ResolvePlan(bad); err == nil {
			t.Fatal("accepted edited expectation")
		}
		bad = p
		bad.CandidateSHA256 = strings.Repeat("a", 64)
		if _, err := calendar.ResolvePlan(bad); err == nil {
			t.Fatal("accepted unknown candidate")
		}
	}
}

func TestExploreAndResolveLongSeed(t *testing.T) {
	// Blocking 1e: seeds of 129..421 bytes accepted by validator must not panic Explore or ResolvePlan.
	for _, zeros := range []int{174, 395} { // 200B and 421B total length
		seed := "2024-01-01T00:00:00." + strings.Repeat("0", zeros) + "+01:00"
		x, err := calendar.Explore("after", seed)
		if err != nil {
			t.Fatalf("Explore(%dB seed) failed: %v", len(seed), err)
		}
		if _, err := calendar.ResolvePlan(x.Plan); err != nil {
			t.Fatalf("ResolvePlan(%dB seed) failed: %v", len(seed), err)
		}
	}
}

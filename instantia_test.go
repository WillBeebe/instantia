package instantia_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/WillBeebe/instantia"
)

type evaluator func(string) (string, error)

func identity(s string) (string, error) { return s, nil }
func dissent(s string) (string, error)  { return s + "!", nil }

type fixture struct {
	plan                        instantia.Plan
	owner, challenger, reviewer ed25519.PrivateKey
	claim                       instantia.Claim
	pin                         string
}

func key(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, k, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func public(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

func setup(t *testing.T, cases ...instantia.Case) fixture {
	t.Helper()
	if len(cases) == 0 {
		cases = []instantia.Case{{Input: "", Expected: ""}, {Input: "x", Expected: "x"}}
	}
	f := fixture{
		plan:  instantia.Plan{Rule: "echo", CandidateSHA256: instantia.SHA256([]byte("candidate")), Cases: cases},
		owner: key(t), challenger: key(t), reviewer: key(t),
	}
	claim, err := instantia.Open(f.plan, f.owner, public(f.challenger), public(f.reviewer))
	if err != nil {
		t.Fatal(err)
	}
	f.claim, f.pin = claim, claim.Digest()
	return f
}

func (f fixture) runner(fn evaluator) instantia.Runner {
	return instantia.Runner{Plan: f.plan, Evaluate: fn}
}

func (f fixture) evidence(t *testing.T, first, replay evaluator) instantia.Evidence {
	t.Helper()
	ch, err := instantia.Search(f.claim, f.pin, f.challenger, f.runner(first))
	if err != nil {
		t.Fatal(err)
	}
	e, err := instantia.Replay(ch, f.pin, f.reviewer, f.runner(replay))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func encode(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func roundTrip[T instantia.Claim | instantia.Challenge | instantia.Evidence](t *testing.T, v T) T {
	t.Helper()
	got, err := instantia.Decode[T](encode(t, v))
	if err != nil || !reflect.DeepEqual(got, v) {
		t.Fatalf("round trip of %T failed: %v", v, err)
	}
	return got
}

func TestSignedEvidence(t *testing.T) {
	f := setup(t)
	e := f.evidence(t, identity, identity)
	roundTrip(t, f.claim)
	roundTrip(t, e.Challenge)
	imported := roundTrip(t, e)
	if got := instantia.SHA256(encode(t, f.claim)); got != f.pin ||
		e.Challenge.First.Run.ClaimSHA256 != got || e.Replay.Run.ClaimSHA256 != got ||
		e.Replay.Run.Predecessor != instantia.SHA256(encode(t, e.Challenge.First)) {
		t.Fatal("wrong claim or predecessor digest")
	}
	var inputs []string
	got, err := instantia.Verify(imported, f.pin, f.runner(func(s string) (string, error) {
		inputs = append(inputs, s)
		return identity(s)
	}))
	want := instantia.Result{Verdict: instantia.Survived, ClaimSHA256: f.pin, CandidateSHA256: f.plan.CandidateSHA256, Cases: 2}
	if err != nil || got != want || !reflect.DeepEqual(inputs, []string{"", "x"}) {
		t.Fatalf("result %+v, inputs %q, error %v", got, inputs, err)
	}
}

func TestSmallestFailingInput(t *testing.T) {
	f := setup(t,
		instantia.Case{Input: "long", Expected: "LONG"},
		instantia.Case{Input: "é", Expected: "É"},
		instantia.Case{Input: "z", Expected: "Z"},
		instantia.Case{Input: "", Expected: ""},
		instantia.Case{Input: "a", Expected: "A"},
	)
	got, err := instantia.Verify(f.evidence(t, identity, identity), f.pin, f.runner(identity))
	want := instantia.Finding{Case: instantia.Case{Input: "a", Expected: "A"}, Actual: "a"}
	if err != nil || got.Verdict != instantia.Confirmed || got.Cases != 5 || got.Failures != 4 ||
		got.Smallest == nil || *got.Smallest != want {
		t.Fatalf("wrong counterexample: %+v, %v", got, err)
	}
}

func TestUnavailabilityAndDissent(t *testing.T) {
	f := setup(t, instantia.Case{Input: "a", Expected: "A"})
	for name, runs := range map[string][3]evaluator{
		"challenger unavailable": {nil, identity, identity},
		"reviewer unavailable":   {identity, nil, identity},
		"local unavailable":      {identity, identity, nil},
		"challenger dissent":     {dissent, identity, identity},
		"reviewer dissent":       {identity, dissent, identity},
		"local dissent":          {identity, identity, dissent},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := instantia.Verify(f.evidence(t, runs[0], runs[1]), f.pin, f.runner(runs[2]))
			if err != nil || got.Verdict != instantia.Inconclusive || got.Failures != 0 || got.Smallest != nil {
				t.Fatalf("inconclusive run yielded %+v, %v", got, err)
			}
		})
	}
}

func TestDecodeRejectsNoncanonicalDocuments(t *testing.T) {
	f := setup(t)
	b := encode(t, f.evidence(t, identity, identity))
	replace := func(before, after string) []byte { return bytes.Replace(b, []byte(before), []byte(after), 1) }
	if _, err := instantia.Decode[instantia.Evidence](append(bytes.Clone(b), '\n')); err != nil {
		t.Fatalf("refused JSON framing whitespace: %v", err)
	}
	for name, bad := range map[string][]byte{
		"non-JSON whitespace": append(bytes.Clone(b), []byte("\u00a0")...),
		"empty":               nil, "null": []byte("null"),
		"truncated": b[:len(b)-1], "extra value": append(bytes.Clone(b), '0'),
		"invalid utf8":        replace("echo", "\xff"),
		"duplicate":           replace(`"rule":"echo"`, `"rule":"echo","rule":"echo"`),
		"unknown":             replace(`"rule":`, `"unknown":1,"rule":`),
		"alias":               replace(`"rule":`, `"Rule":`),
		"alternate escape":    replace("echo", `\u0065cho`),
		"interior whitespace": replace(`"rule":`, `"rule": `),
		"oversized":           append(b, bytes.Repeat([]byte{' '}, instantia.MaxBytes+1-len(b))...),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := instantia.Decode[instantia.Evidence](bad); err == nil {
				t.Fatal("accepted malformed or noncanonical evidence")
			}
		})
	}
}

func TestPlanBounds(t *testing.T) {
	f := setup(t)
	p := f.plan
	p.Cases = make([]instantia.Case, instantia.MaxCases)
	for i := range p.Cases {
		p.Cases[i].Input = fmt.Sprint(i)
	}
	p.Cases[0].Expected = strings.Repeat("é", 256)
	if err := p.Validate(); err != nil {
		t.Fatalf("valid boundary: %v", err)
	}
	for name, change := range map[string]func(*instantia.Plan){
		"missing rule":     func(p *instantia.Plan) { p.Rule = "" },
		"uppercase digest": func(p *instantia.Plan) { p.CandidateSHA256 = strings.ToUpper(p.CandidateSHA256) },
		"short digest":     func(p *instantia.Plan) { p.CandidateSHA256 = p.CandidateSHA256[:63] },
		"empty suite":      func(p *instantia.Plan) { p.Cases = nil },
		"too many":         func(p *instantia.Plan) { p.Cases = append(p.Cases, instantia.Case{Input: "extra"}) },
		"duplicate input":  func(p *instantia.Plan) { p.Cases[1].Input = p.Cases[0].Input },
		"long expected":    func(p *instantia.Plan) { p.Cases[0].Expected += "x" },
		"invalid utf8":     func(p *instantia.Plan) { p.Cases[0].Input = "\xff" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := p
			bad.Cases = append([]instantia.Case(nil), p.Cases...)
			change(&bad)
			if _, err := instantia.Open(bad, f.owner, public(f.challenger), public(f.reviewer)); err == nil {
				t.Fatal("signed malformed plan")
			}
		})
	}
}

func TestRejectBeforeEvaluation(t *testing.T) {
	f := setup(t)
	e := f.evidence(t, identity, identity)
	check := func(t *testing.T, pin string, plan instantia.Plan) {
		t.Helper()
		runner := instantia.Runner{Plan: plan, Evaluate: func(string) (string, error) {
			t.Fatal("runner invoked before validation completed")
			return "", nil
		}}
		if _, err := instantia.Search(f.claim, pin, f.challenger, runner); err == nil {
			t.Error("search accepted a mismatch")
		}
		if _, err := instantia.Replay(e.Challenge, pin, f.reviewer, runner); err == nil {
			t.Error("replay accepted a mismatch")
		}
		if _, err := instantia.Verify(e, pin, runner); err == nil {
			t.Error("verification accepted a mismatch")
		}
	}
	check(t, instantia.SHA256([]byte("other")), f.plan)
	for name, change := range map[string]func(*instantia.Plan){
		"candidate": func(p *instantia.Plan) { p.CandidateSHA256 = instantia.SHA256([]byte("replacement")) },
		"rule":      func(p *instantia.Plan) { p.Rule = "uppercase" },
		"input":     func(p *instantia.Plan) { p.Cases[0].Input = "a" },
		"expected":  func(p *instantia.Plan) { p.Cases[0].Expected = "a" },
		"order":     func(p *instantia.Plan) { p.Cases[0], p.Cases[1] = p.Cases[1], p.Cases[0] },
	} {
		t.Run(name, func(t *testing.T) {
			plan := f.plan
			plan.Cases = append([]instantia.Case(nil), plan.Cases...)
			change(&plan)
			check(t, f.pin, plan)
		})
	}
}

func TestSigningRoles(t *testing.T) {
	f := setup(t)
	e := f.evidence(t, identity, identity)
	for _, pair := range [][2]ed25519.PublicKey{
		{public(f.owner), public(f.reviewer)},
		{public(f.challenger), public(f.owner)},
		{public(f.challenger), public(f.challenger)},
		{public(f.challenger), nil},
	} {
		if _, err := instantia.Open(f.plan, f.owner, pair[0], pair[1]); err == nil {
			t.Error("invalid role assignment accepted")
		}
	}
	broken := ed25519.PrivateKey(bytes.Clone(f.owner))
	broken[len(broken)-1] ^= 1
	if _, err := instantia.Open(f.plan, broken, public(f.challenger), public(f.reviewer)); err == nil {
		t.Fatal("inconsistent owner key accepted")
	}
	r := f.runner(func(string) (string, error) { t.Fatal("invoked with wrong role"); return "", nil })
	if _, err := instantia.Search(f.claim, f.pin, f.reviewer, r); err == nil {
		t.Fatal("reviewer signed challenge")
	}
	if _, err := instantia.Replay(e.Challenge, f.pin, f.challenger, r); err == nil {
		t.Fatal("challenger signed replay")
	}
}

func TestEvidenceChain(t *testing.T) {
	f := setup(t)
	e := f.evidence(t, identity, identity)
	other := f.evidence(t, dissent, dissent)
	reissued, err := instantia.Open(f.plan, f.owner, public(f.challenger), public(f.reviewer))
	if err != nil || reissued.Digest() == f.pin {
		t.Fatalf("expected a fresh claim: %v", err)
	}
	if err := f.claim.Check(reissued.Digest(), f.plan); err == nil {
		t.Fatal("old claim matched fresh pin")
	}
	for name, change := range map[string]func(*instantia.Evidence){
		"schema":           func(e *instantia.Evidence) { e.Challenge.Claim.Terms.Schema = "other" },
		"nonce":            func(e *instantia.Evidence) { e.Challenge.Claim.Terms.Nonce = "" },
		"long observation": func(e *instantia.Evidence) { e.Replay.Run.Actual[0] = strings.Repeat("x", 513) },
		"owner signature":  func(e *instantia.Evidence) { e.Challenge.Claim.Signature[0] ^= 1 },
		"first signature":  func(e *instantia.Evidence) { e.Challenge.First.Signature[0] ^= 1 },
		"replay signature": func(e *instantia.Evidence) { e.Replay.Signature = nil },
		"first output":     func(e *instantia.Evidence) { e.Challenge.First.Run.Actual[0] = "edited" },
		"replay output":    func(e *instantia.Evidence) { e.Replay.Run.Actual[0] = "edited" },
		"replay count":     func(e *instantia.Evidence) { e.Replay.Run.Actual = nil },
		"availability":     func(e *instantia.Evidence) { e.Replay.Run.Available = false },
		"cross-run splice": func(e *instantia.Evidence) { e.Replay = other.Replay },
		"swapped roles":    func(e *instantia.Evidence) { e.Challenge.First, e.Replay = e.Replay, e.Challenge.First },
	} {
		t.Run(name, func(t *testing.T) {
			bad := roundTrip(t, e)
			change(&bad)
			r := f.runner(func(string) (string, error) { t.Fatal("evaluated unverified evidence"); return "", nil })
			if _, err := instantia.Verify(bad, f.pin, r); err == nil {
				t.Fatal("accepted altered evidence")
			}
			// Rehashing an edited claim must not substitute for the owner's signature.
			if name == "owner signature" && bad.Challenge.Claim.Check(bad.Challenge.Claim.Digest(), f.plan) == nil {
				t.Fatal("accepted edited owner signature with recomputed pin")
			}
		})
	}
}

func TestRunnerFailureAborts(t *testing.T) {
	f := setup(t)
	e := f.evidence(t, identity, identity)
	for name, fn := range map[string]evaluator{
		"error":        func(string) (string, error) { return "", errors.New("runner error") },
		"oversize":     func(string) (string, error) { return strings.Repeat("a", 513), nil },
		"invalid utf8": func(string) (string, error) { return "\xff", nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := f.runner(fn)
			if _, err := instantia.Search(f.claim, f.pin, f.challenger, r); err == nil {
				t.Error("search accepted failed runner")
			}
			if _, err := instantia.Replay(e.Challenge, f.pin, f.reviewer, r); err == nil {
				t.Error("replay accepted failed runner")
			}
			if _, err := instantia.Verify(e, f.pin, r); err == nil {
				t.Error("verification accepted failed runner")
			}
		})
	}
}

func TestRunnerCannotChangeCheckedPlan(t *testing.T) {
	f := setup(t)
	e := f.evidence(t, identity, identity)
	got, err := instantia.Verify(e, f.pin, f.runner(func(s string) (string, error) {
		f.plan.Cases[1] = instantia.Case{Input: "different", Expected: "edited"}
		return s, nil
	}))
	if err != nil || got.Verdict != instantia.Survived {
		t.Fatalf("runner changed the checked plan: %+v, %v", got, err)
	}
	if f.claim.Digest() != f.pin {
		t.Fatal("Open retained an alias to the input plan")
	}
}

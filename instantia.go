// Package instantia binds a finite behavioral claim to a candidate and two
// separately signed runs. The caller chooses the runner and trusted claim pin.
package instantia

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	protocolfari "github.com/WillBeebe/instantia/fari5wave4/protocol"
)

const (
	Schema       = "instantia/claim/v1"
	MaxBytes     = 1 << 20
	MaxCases     = 64
	Confirmed    = "confirmed_counterexample"
	Survived     = "no_counterexample_in_suite"
	Inconclusive = "inconclusive"
)

type Case struct {
	Input    string `json:"input"`
	Expected string `json:"expected"`
}
type Plan struct {
	Rule            string `json:"rule"`
	CandidateSHA256 string `json:"candidate_sha256"`
	Cases           []Case `json:"cases"`
}
type Terms struct {
	Schema     string            `json:"schema"`
	Nonce      string            `json:"nonce"`
	Owner      ed25519.PublicKey `json:"owner"`
	Challenger ed25519.PublicKey `json:"challenger"`
	Reviewer   ed25519.PublicKey `json:"reviewer"`
	Plan       Plan              `json:"plan"`
}
type Claim struct {
	Terms     Terms  `json:"terms"`
	Signature []byte `json:"signature"`
}
type Run struct {
	ClaimSHA256 string   `json:"claim_sha256"`
	Predecessor string   `json:"predecessor"`
	Available   bool     `json:"available"`
	Actual      []string `json:"actual"`
}
type Observation struct {
	Run       Run    `json:"run"`
	Signature []byte `json:"signature"`
}
type Challenge struct {
	Claim Claim       `json:"claim"`
	First Observation `json:"first"`
}
type Evidence struct {
	Challenge Challenge   `json:"challenge"`
	Replay    Observation `json:"replay"`
}
type Finding struct {
	Case
	Actual string `json:"actual"`
}
type Result struct {
	Verdict         string   `json:"verdict"`
	ClaimSHA256     string   `json:"claim_sha256"`
	CandidateSHA256 string   `json:"candidate_sha256"`
	Cases           int      `json:"cases"`
	Failures        int      `json:"failures"`
	Smallest        *Finding `json:"smallest,omitempty"`
}

// Runner is installed by the local operator. Plan equality is checked before
// execution. A nil Evaluate function records unavailability. Errors abort.
type Runner struct {
	Plan     Plan
	Evaluate func(string) (string, error)
}

func SHA256(b []byte) string {
	d := sha256.Sum256(b)
	return hex.EncodeToString(d[:])
}
func validHash(s string) bool {
	ok, err := protocolfari.TryValidSha256Hex(s)
	return err == nil && ok
}
func wire(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	} // only internal wire types of strings, slices and structs
	return b
}
func signingBytes(label string, v any) []byte {
	return append([]byte("instantia/v1/"+label+"\x00"), wire(v)...)
}
func (c Claim) Digest() string { return SHA256(wire(c)) }

// Decode requires the canonical encoding produced by json.Marshal. This also
// rejects duplicate names, case aliases, unknown fields and trailing values.
func Decode[T Claim | Challenge | Evidence](b []byte) (T, error) {
	var v T
	if len(b) > MaxBytes || !utf8.Valid(b) {
		return v, errors.New("invalid or oversized document")
	}
	b = bytes.Trim(b, " \t\r\n")
	if json.Unmarshal(b, &v) != nil || !bytes.Equal(b, wire(v)) {
		var zero T
		return zero, errors.New("expected canonical Instantia JSON")
	}
	return v, nil
}

func text(s string) bool { return len(s) <= 512 && utf8.ValidString(s) }
func planCaseLists(cases []Case) ([]string, []string, bool) {
	inps, exps, ok := make([]string, len(cases)), make([]string, len(cases)), true
	for i, tc := range cases {
		inps[i], exps[i] = tc.Input, tc.Expected
		if !utf8.ValidString(tc.Input) || !utf8.ValidString(tc.Expected) {
			ok = false
		}
	}
	return inps, exps, ok
}
func (p Plan) Validate() error {
	inps, exps, ok := planCaseLists(p.Cases)
	res, err := protocolfari.TryValidatePlan(p.Rule, utf8.ValidString(p.Rule), p.CandidateSHA256, inps, exps, ok)
	if err != nil {
		return errors.New("invalid plan")
	}
	if !res.Ok {
		return errors.New(res.Message)
	}
	return nil
}
func (t Terms) validate() error {
	inps, exps, ok := planCaseLists(t.Plan.Cases)
	res, err := protocolfari.TryValidateTerms(t.Schema, t.Nonce, t.Owner, t.Challenger, t.Reviewer, t.Plan.Rule, utf8.ValidString(t.Plan.Rule), t.Plan.CandidateSHA256, inps, exps, ok)
	if err != nil {
		return errors.New("invalid schema or nonce")
	}
	if !res.Ok {
		return errors.New(res.Message)
	}
	return nil
}
func validKey(k ed25519.PrivateKey) bool {
	return len(k) == ed25519.PrivateKeySize && bytes.Equal(ed25519.NewKeyFromSeed(k.Seed()), k)
}
func Open(plan Plan, owner ed25519.PrivateKey, challenger, reviewer ed25519.PublicKey) (Claim, error) {
	if !validKey(owner) {
		return Claim{}, errors.New("invalid owner key")
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return Claim{}, err
	}
	t := Terms{Schema, hex.EncodeToString(nonce[:]), owner.Public().(ed25519.PublicKey), bytes.Clone(challenger), bytes.Clone(reviewer), plan}
	t.Plan.Cases = append([]Case(nil), plan.Cases...)
	if err := t.validate(); err != nil {
		return Claim{}, err
	}
	return Claim{t, ed25519.Sign(owner, signingBytes("claim", t))}, nil
}

func (c Claim) Check(pin string, trusted Plan) error {
	if err := c.Terms.validate(); err != nil {
		return err
	}
	if c.Digest() != pin || !ed25519.Verify(c.Terms.Owner, signingBytes("claim", c.Terms), c.Signature) {
		return errors.New("claim pin or signature mismatch")
	}
	if trusted.Validate() != nil || !bytes.Equal(wire(c.Terms.Plan), wire(trusted)) {
		return errors.New("local rule, candidate or cases differ from claim")
	}
	return nil
}

func evaluate(pin, prev string, r Runner) (Run, error) {
	run := Run{ClaimSHA256: pin, Predecessor: prev, Available: r.Evaluate != nil}
	if !run.Available {
		return run, nil
	}
	for i, tc := range append([]Case(nil), r.Plan.Cases...) {
		v, err := r.Evaluate(tc.Input)
		if err != nil || !text(v) {
			return Run{}, fmt.Errorf("runner failed at case %d", i)
		}
		run.Actual = append(run.Actual, v)
	}
	return run, nil
}
func observe(k ed25519.PrivateKey, want ed25519.PublicKey, pin, prev string, r Runner) (Observation, error) {
	if !validKey(k) || !bytes.Equal(k.Public().(ed25519.PublicKey), want) {
		return Observation{}, errors.New("unexpected signing role")
	}
	run, err := evaluate(pin, prev, r)
	if err != nil {
		return Observation{}, err
	}
	return Observation{run, ed25519.Sign(k, signingBytes("run", run))}, nil
}
func (o Observation) check(pub ed25519.PublicKey, pin, prev string, n int) error {
	r, okUTF8 := o.Run, true
	for _, v := range r.Actual {
		if !utf8.ValidString(v) {
			okUTF8 = false
		}
	}
	res, err := protocolfari.TryValidateObservationRun(r.ClaimSHA256, pin, r.Predecessor, prev, r.Available, r.Actual == nil, r.Actual, okUTF8, uint64(n))
	if err != nil {
		return errors.New("invalid output")
	}
	if !res.Ok {
		return errors.New(res.Message)
	}
	if !ed25519.Verify(pub, signingBytes("run", r), o.Signature) {
		return errors.New("invalid observation signature")
	}
	return nil
}
func Search(c Claim, pin string, k ed25519.PrivateKey, r Runner) (Challenge, error) {
	if err := c.Check(pin, r.Plan); err != nil {
		return Challenge{}, err
	}
	o, err := observe(k, c.Terms.Challenger, pin, "", r)
	if err != nil {
		return Challenge{}, err
	}
	return Challenge{c, o}, nil
}
func (ch Challenge) Check(pin string, p Plan) error {
	if err := ch.Claim.Check(pin, p); err != nil {
		return err
	}
	return ch.First.check(ch.Claim.Terms.Challenger, pin, "", len(p.Cases))
}
func Replay(ch Challenge, pin string, k ed25519.PrivateKey, r Runner) (Evidence, error) {
	if err := ch.Check(pin, r.Plan); err != nil {
		return Evidence{}, err
	}
	o, err := observe(k, ch.Claim.Terms.Reviewer, pin, SHA256(wire(ch.First)), r)
	if err != nil {
		return Evidence{}, err
	}
	return Evidence{ch, o}, nil
}

// Verify checks the entire signed chain and recomputes all outputs locally.
// The shortest failing input wins, with a bytewise tie-break, within this suite.
func Verify(e Evidence, pin string, r Runner) (Result, error) {
	ch := e.Challenge
	if err := ch.Check(pin, r.Plan); err != nil {
		return Result{}, err
	}
	if err := e.Replay.check(ch.Claim.Terms.Reviewer, pin, SHA256(wire(ch.First)), len(r.Plan.Cases)); err != nil {
		return Result{}, err
	}
	res := Result{Verdict: Inconclusive, ClaimSHA256: pin, CandidateSHA256: r.Plan.CandidateSHA256}
	firstAvail, replayAvail, localAvail := ch.First.Run.Available, e.Replay.Run.Available, r.Evaluate != nil
	signed := wire(ch.First.Run.Actual)
	firstEqReplay := firstAvail && replayAvail && bytes.Equal(signed, wire(e.Replay.Run.Actual))
	var local Run
	localEqFirst := false
	if firstEqReplay && localAvail {
		r.Plan.Cases = append([]Case(nil), r.Plan.Cases...)
		var err error
		if local, err = evaluate(pin, "", r); err != nil {
			return Result{}, err
		}
		localEqFirst = bytes.Equal(wire(local.Actual), signed)
	}
	inps, exps, _ := planCaseLists(r.Plan.Cases)
	v, err := protocolfari.TryEvaluateVerdict(firstAvail, replayAvail, localAvail, firstEqReplay, localEqFirst, inps, exps, local.Actual)
	if err != nil {
		return Result{}, err
	}
	res.Verdict, res.Cases, res.Failures = v.Verdict, int(v.Cases), int(v.Failures)
	if v.HasSmallest {
		res.Smallest = &Finding{r.Plan.Cases[v.SmallestIdx], local.Actual[v.SmallestIdx]}
	}
	return res, nil
}

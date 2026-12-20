// Package reproduction exercises signed artifact comparisons and resumable
// delivery with two ephemeral roles controlled by a single local process.
package reproduction

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/WillBeebe/casus"
	"github.com/WillBeebe/instantia/forma"
	"github.com/WillBeebe/nexum/v3/nex"
	"github.com/WillBeebe/speculum"
	"github.com/WillBeebe/speculum/tessera"
	"github.com/WillBeebe/speculum/witness"
)

// Report summarizes a local drill. It carries neither signing material nor
// independently verifiable attestations. Casus checks the observations only.
type Report struct {
	RecipeSHA256        string       `json:"recipe_sha256,omitempty"`
	SourceSHA256        string       `json:"source_sha256,omitempty"`
	Scope               string       `json:"scope"`
	ClaimSHA256         string       `json:"claim_sha256"`
	CandidateSHA256     string       `json:"candidate_sha256"`
	PairSHA256          string       `json:"pair_sha256"`
	RequestID           string       `json:"request_id"`
	FirstDifference     int64        `json:"first_difference"`
	ReplayRejected      bool         `json:"replay_rejected"`
	ClaimChangeRejected bool         `json:"claim_change_rejected"`
	Casus               casus.Result `json:"casus"`
}

// Open checks a Speculum witness challenge against locally retained pins. In
// this drill the operation is an exact copy of the candidate under the approved
// claim. Source pins those bytes and Recipe pins the claim that defines the check.
func Open(pairRecord []byte, pairSHA256, claimSHA256, candidateSHA256 string, request nex.SignedPacket, now time.Time) (*witness.Job, error) {
	pair, err := tessera.Verify(pairRecord, pairSHA256)
	if err != nil {
		return nil, err
	}
	return witness.Open(witness.Pair(pair), witness.Inputs{Source: candidateSHA256, Recipe: claimSHA256}, request, now)
}

// Run attests two copies of candidate, then tests delivery, disagreement and
// request binding. It never executes the candidate. At least two bytes are
// needed to demonstrate resuming a partially delivered file.
func Run(claimSHA256 string, candidate []byte) (Report, error) {
	return exercise(claimSHA256, claimSHA256, forma.SHA256(candidate), candidate, candidate)
}

// Build compiles only caller-approved Go source twice in fresh Forma caches.
// Speculum witness binds both the selected claim and recipe through one commitment.
func Build(ctx context.Context, claimSHA256 string, source []byte) (Report, error) {
	if err := speculum.ValidateSHA256(claimSHA256); err != nil {
		return Report{}, err
	}
	recipe, err := forma.Plan(ctx, source)
	if err != nil {
		return Report{}, err
	}
	a, err := forma.Build(ctx, source, recipe)
	if err != nil {
		return Report{}, err
	}
	b, err := forma.Build(ctx, source, recipe)
	if err != nil {
		return Report{}, err
	}
	recipeHash := forma.SHA256(recipe)
	combined := nex.Hash([3]string{"instantia/forma/v1", claimSHA256, recipeHash})
	r, err := exercise(claimSHA256, combined, forma.SHA256(source), a, b)
	if err != nil {
		return Report{}, err
	}
	r.Scope = "Two fresh Forma builds of the approved source on one host. No downloaded executable was run."
	r.RecipeSHA256 = recipeHash
	return r, nil
}

func exercise(claimSHA256, method, source string, candidate, second []byte) (Report, error) {
	if err := speculum.ValidateSHA256(claimSHA256); err != nil {
		return Report{}, fmt.Errorf("claim digest: %w", err)
	}
	if len(candidate) < 2 {
		return Report{}, errors.New("candidate must contain at least two bytes for partial delivery")
	}
	digest, err := speculum.HashReader(bytes.NewReader(candidate))
	if err != nil {
		return Report{}, err
	}
	now := time.Now().UTC()
	owner, a, err := speculum.GenerateKeyPair(witness.Owner, now)
	if err != nil {
		return Report{}, err
	}
	witnessID, b, err := speculum.GenerateKeyPair(witness.Witness, now)
	if err != nil {
		return Report{}, err
	}
	pair, err := tessera.NewPair(a.Public, a.PublicID, b.Public, b.PublicID)
	if err != nil {
		return Report{}, err
	}
	record, pin, err := pair.Marshal()
	if err != nil {
		return Report{}, err
	}
	inputs := witness.Inputs{Source: source, Recipe: method}
	request, err := witness.Issue(witness.Pair(pair), inputs, owner.Identity, now)
	if err != nil {
		return Report{}, err
	}
	job, err := Open(record, pin, method, source, request, now)
	if err != nil {
		return Report{}, err
	}
	// Use a different, still well-formed digest. Syntax checks alone must
	// not explain the rejection.
	wrongClaim := "0" + method[1:]
	if wrongClaim == method {
		wrongClaim = "1" + method[1:]
	}
	if _, err := Open(record, pin, wrongClaim, source, request, now); err == nil {
		return Report{}, errors.New("request accepted under a different claim")
	}

	dir, err := os.MkdirTemp("", "instantia-reproduction-")
	if err != nil {
		return Report{}, err
	}
	defer os.RemoveAll(dir)
	left, right := filepath.Join(dir, "owner"), filepath.Join(dir, "witness")
	for path, data := range map[string][]byte{left: candidate, right: second} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			return Report{}, err
		}
	}
	original, err := job.Respond(witness.Owner, owner.Identity, left, now)
	if err != nil {
		return Report{}, err
	}
	missing, err := job.Compare(&original, nil, left, "", now)
	if err != nil {
		return Report{}, err
	}
	reply, err := job.Respond(witness.Witness, witnessID.Identity, right, now)
	if err != nil {
		return Report{}, err
	}
	approved, err := job.Verify(witness.Witness, &reply, now)
	if err != nil {
		return Report{}, err
	}
	if approved != digest {
		return Report{}, errors.New("witness reply differs from the approved candidate")
	}

	// Use another request so neither role signs contradictory replies to
	// the same challenge. Change a single byte without changing the size.
	otherRequest, err := witness.Issue(witness.Pair(pair), inputs, owner.Identity, now)
	if err != nil {
		return Report{}, err
	}
	other, err := Open(record, pin, method, source, otherRequest, now)
	if err != nil {
		return Report{}, err
	}
	changed := bytes.Clone(candidate)
	offset := len(changed) / 2
	changed[offset] ^= 1
	conflictFile := filepath.Join(dir, "conflict")
	if err := os.WriteFile(conflictFile, changed, 0600); err != nil {
		return Report{}, err
	}
	otherOwner, err := other.Respond(witness.Owner, owner.Identity, left, now)
	if err != nil {
		return Report{}, err
	}
	otherWitness, err := other.Respond(witness.Witness, witnessID.Identity, conflictFile, now)
	if err != nil {
		return Report{}, err
	}
	conflict, err := other.Compare(&otherOwner, &otherWitness, left, conflictFile, now)
	if err != nil {
		return Report{}, err
	}
	if conflict.FirstDifference == nil || *conflict.FirstDifference != int64(offset) {
		return Report{}, errors.New("signed disagreement did not locate the changed byte")
	}
	if _, err := other.Verify(witness.Witness, &reply, now); err == nil {
		return Report{}, errors.New("accepted a witness reply from a different request")
	}

	dest := filepath.Join(dir, "delivered")
	observations, err := deliver(right, dest, changed, approved)
	if err != nil {
		return Report{}, err
	}
	final, err := job.Compare(&original, &reply, left, dest, now)
	if err != nil {
		return Report{}, err
	}
	observations.MissingVerdict = missing.Verdict
	observations.ConflictVerdict = conflict.Verdict
	observations.FinalVerdict = final.Verdict
	check := casus.Check(observations)
	if !check.Accepted {
		return Report{}, fmt.Errorf("Casus rejected the drill: %v", check.Failures)
	}
	return Report{
		Scope:       "One local fixture, two signing roles, no independent builds.",
		ClaimSHA256: claimSHA256, SourceSHA256: source, CandidateSHA256: digest.SHA256,
		PairSHA256: pin, RequestID: job.ID(), FirstDifference: *conflict.FirstDifference,
		ReplayRejected: true, ClaimChangeRejected: true, Casus: check,
	}, nil
}

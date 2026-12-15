package settlement

import (
	"bytes"
	"crypto/sha256"
	"fmt"

	"github.com/WillBeebe/nexum/v3/nex"
)

type actor struct {
	key    nex.Identity
	public nex.Public
}

func signDelivery(claimSHA256 string, evidence []byte) (nex.TaskHandoff, error) {
	var owner, worker, witness actor
	participants := []*actor{&owner, &worker, &witness}
	for _, a := range participants {
		key, err := nex.NewIdentity()
		if err != nil {
			return nex.TaskHandoff{}, err
		}
		a.key = key
		a.public, err = key.Public()
		if err != nil {
			return nex.TaskHandoff{}, err
		}
	}

	method := methodHash(claimSHA256)
	task := nex.TaskSpec{
		GoalID: nex.Hash([2]string{"instantia/goal/v1", claimSHA256}), Nonce: "deliver",
		Purpose: "Deliver replay evidence for independent inspection", Scope: "instantia",
		Authority: owner.public, SpecificationHash: claimSHA256,
		AcceptanceHash:    nex.Hash([4]string{"nex/required-method/v1", nex.Hash(Criteria), method, Slot}),
		FailurePolicyHash: nex.Hash("Withhold delivery on artifact mismatch"),
		Outputs:           []string{Slot},
	}
	grant := func(role string, a actor, perms ...nex.ProtocolPermission) nex.RoleGrant {
		return nex.RoleGrant{ID: role, Label: role, Actor: a.public.ID(), Scope: task.Scope,
			Permissions: perms, ExpiresAtHeight: 12, LimitsHash: nex.Hash(role), EvidenceObligation: task.AcceptanceHash}
	}
	spec := nex.ProtocolSpec{
		Version: nex.ProtocolVersionV2, Nonce: "delivery", TaskID: task.ID(), Generation: 1,
		Purpose: task.Purpose, IntendedOutcome: task.Purpose, Scope: task.Scope,
		SpecificationHash: task.SpecificationHash, AcceptanceHash: task.AcceptanceHash, FailurePolicyHash: task.FailurePolicyHash,
		Initiator: owner.public.ID(), Participants: []nex.Public{owner.public, worker.public, witness.public},
		Roles: []nex.RoleGrant{
			grant("owner", owner, nex.PermitCommit, nex.PermitDecide, nex.PermitReturn),
			grant("worker", worker, nex.PermitWork, nex.PermitReturn),
			grant("witness", witness, nex.PermitReview),
		},
		WorkByHeight: 8, ReturnByHeight: 12, MaxEvents: 16,
		RequiredWitnesses: []string{witness.public.ID()}, DissentPolicy: "block",
		Return: nex.ReturnRequirements{SuccessArtifacts: task.Outputs, AllowedDisposition: []string{nex.DispositionContinue, nex.DispositionRetry}},
	}
	p, err := nex.NewProtocol(spec)
	if err != nil {
		return nex.TaskHandoff{}, err
	}
	claim := nex.ClaimRequest{
		GoalID: task.GoalID, TaskID: task.ID(), ProtocolID: p.View().ID, WorkerID: worker.public.ID(),
		RequestID: "deliver", LeaseUntilHeight: spec.ReturnByHeight + 1,
	}
	signature := nex.Sign(owner.key, nex.ClaimSignatureDomain, claim)
	apply := func(a actor, c nex.ProtocolCommand) error {
		if _, err := p.Apply(c, nex.Sign(a.key, "protocol", c), c.Height); err != nil {
			return fmt.Errorf("settlement: %s: %w", c.Action, err)
		}
		return nil
	}
	for i, a := range participants {
		cmd := p.Prepare(a.public.ID(), "", "", "admit", fmt.Sprintf("admit-%d", i), uint64(i+1))
		if err := apply(*a, cmd); err != nil {
			return nex.TaskHandoff{}, err
		}
	}
	if err := apply(owner, p.Prepare(owner.public.ID(), "owner", task.Scope, "commit", "commit", 4)); err != nil {
		return nex.TaskHandoff{}, err
	}
	ref := nex.ArtifactRef{Digest: fmt.Sprintf("%x", sha256.Sum256(evidence)), Size: uint64(len(evidence)), MediaType: "application/octet-stream"}
	cmd := p.Prepare(worker.public.ID(), "worker", task.Scope, "report", "report", 5)
	cmd.Report = &nex.WorkReport{
		Outcome: nex.WorkCompleted, Stage: "delivery", ReasonHash: nex.Hash(Criteria), Evidence: []string{ref.Digest},
		Manifest: &nex.EvidenceManifest{MethodHash: method, Outputs: []nex.NamedArtifact{{Name: Slot, Ref: ref}}},
	}
	if err := apply(worker, cmd); err != nil {
		return nex.TaskHandoff{}, err
	}
	report := p.View().Report
	if err := report.Manifest.Outputs[0].Ref.Verify(bytes.NewReader(evidence)); err != nil {
		return nex.TaskHandoff{}, err
	}
	cmd = p.Prepare(witness.public.ID(), "witness", task.Scope, "review", "review", 6)
	cmd.Review = &nex.WitnessReview{ReportHash: nex.Hash(report), AssessmentHash: nex.Hash([2]string{"checked evidence bytes", ref.Digest})}
	if err := apply(witness, cmd); err != nil {
		return nex.TaskHandoff{}, err
	}
	cmd = p.Prepare(owner.public.ID(), "owner", task.Scope, "resolve", "resolve", 7)
	cmd.Resolution = &nex.Resolution{ReportHash: nex.Hash(report), Outcome: "accept", ReasonHash: nex.Hash(Criteria)}
	if err := apply(owner, cmd); err != nil {
		return nex.TaskHandoff{}, err
	}
	v := p.View()
	cmd = p.Prepare(worker.public.ID(), "worker", task.Scope, "return", "return", 8)
	cmd.Return = &nex.ReturnManifest{
		ResolutionHash: nex.Hash(v.Resolution), ReviewsHash: nex.Hash(v.Reviews), Evidence: []string{ref.Digest},
		Uncertainty: "Claim validity requires a separate replay", SafeAssumptions: []string{"Only evidence delivery was accepted"},
		Disposition: nex.DispositionContinue,
		Artifacts:   []nex.ReturnArtifact{{ID: Slot, Commitment: ref.Digest, ReuseRestrictions: "Verify against retained pins before use"}},
	}
	if err := apply(worker, cmd); err != nil {
		return nex.TaskHandoff{}, err
	}
	lease := nex.TaskLease{
		GoalID: claim.GoalID, TaskID: claim.TaskID, WorkerID: claim.WorkerID, RequestID: claim.RequestID,
		ProtocolID: claim.ProtocolID, Generation: spec.Generation, LeaseUntilHeight: claim.LeaseUntilHeight,
	}
	return nex.TaskHandoff{
		Task: task, Claim: claim, ClaimSignature: signature, Protocol: p.Bundle(),
		Result: nex.TaskResult{Lease: lease, Head: p.View().Head, Outcome: nex.TaskAccepted,
			Artifacts: []nex.TaskArtifact{{Slot: Slot, Digest: ref.Digest}}},
	}, nil
}

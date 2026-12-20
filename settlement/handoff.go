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

func signDelivery(claimSHA256 string, evidence []byte) (nex.TaskHandoffV3, error) {
	var owner, worker, witness actor
	participants := []*actor{&owner, &worker, &witness}
	for _, a := range participants {
		key, err := nex.NewIdentity()
		if err != nil {
			return nex.TaskHandoffV3{}, err
		}
		a.key = key
		a.public, err = key.Public()
		if err != nil {
			return nex.TaskHandoffV3{}, err
		}
	}

	method := methodHash(claimSHA256)
	task := nex.TaskSpec{
		GoalID:            nex.Hash([2]string{"instantia/goal/v1", claimSHA256}),
		Nonce:             "deliver",
		Purpose:           "Deliver replay evidence for independent inspection",
		Scope:             "instantia",
		Authority:         owner.public,
		SpecificationHash: claimSHA256,
		AcceptanceHash:    nex.Hash([4]string{"nex/required-method/v1", nex.Hash(Criteria), method, Slot}),
		FailurePolicyHash: nex.Hash("Withhold delivery on artifact mismatch"),
		Outputs:           []string{Slot},
	}
	spec := nex.ProtocolSpecV3{
		Version:      nex.ProtocolVersionV3,
		ProtocolID:   nex.Hash([2]string{"instantia/protocol/v1", claimSHA256}),
		Nonce:        "delivery",
		Purpose:      task.Purpose,
		Participants: []nex.Public{owner.public, worker.public, witness.public},
		Stages: []nex.StageSpec{
			{
				ID:               "delivery",
				Name:             task.Purpose,
				Kind:             nex.StageKindWork,
				Entry:            true,
				Terminal:         true,
				Quorum:           &nex.WitnessQuorum{RequiredM: 1, TotalN: 1},
				AllowedWorkers:   []string{worker.public.ID()},
				AllowedWitnesses: []string{witness.public.ID()},
				AllowedDeciders:  []string{owner.public.ID()},
			},
		},
		ReviewPolicy: nex.GradedReviewPolicy{BlockOnCritical: true, MinAverageScore: 0.75},
	}
	if err := spec.Validate(); err != nil {
		return nex.TaskHandoffV3{}, err
	}
	specDigest, err := spec.Digest()
	if err != nil {
		return nex.TaskHandoffV3{}, err
	}
	claim, err := nex.SignTaskClaimV3(owner.key, nex.TaskClaimV3{
		GoalID:             task.GoalID,
		TaskID:             task.ID(),
		AuthorityID:        owner.public.ID(),
		WorkerID:           worker.public.ID(),
		RequestID:          "deliver",
		ProtocolID:         spec.ProtocolID,
		SpecDigest:         specDigest,
		ExpectedGeneration: 0,
		Generation:         1,
		LeaseUntilHeight:   13,
	})
	if err != nil {
		return nex.TaskHandoffV3{}, err
	}

	ref := nex.ArtifactRef{
		Digest:    fmt.Sprintf("%x", sha256.Sum256(evidence)),
		Size:      uint64(len(evidence)),
		MediaType: "application/octet-stream",
	}
	if err := ref.Verify(bytes.NewReader(evidence)); err != nil {
		return nex.TaskHandoffV3{}, err
	}
	manifest := &nex.EvidenceManifest{
		MethodHash: method,
		Outputs:    []nex.NamedArtifact{{Name: Slot, Ref: ref}},
	}
	report, err := nex.SignStageReport(worker.key, nex.StageReport{
		ProtocolID:  spec.ProtocolID,
		SpecDigest:  specDigest,
		StageID:     "delivery",
		WorkerID:    worker.public.ID(),
		ModelFamily: "instantia-worker",
		Digest:      nex.Hash(manifest),
		Summary:     Criteria,
		SubmittedAt: 5,
	})
	if err != nil {
		return nex.TaskHandoffV3{}, err
	}
	challengeDigest, err := nex.ComputeReviewChallengeDigest(spec, "delivery", report.Digest)
	if err != nil {
		return nex.TaskHandoffV3{}, err
	}
	review, err := nex.SignGradedReview(witness.key, nex.GradedReview{
		ProtocolID:       spec.ProtocolID,
		StageID:          "delivery",
		TargetDigest:     report.Digest,
		ReviewerID:       witness.public.ID(),
		ModelFamily:      "instantia-witness",
		Severity:         nex.SeverityAdvisory,
		Approve:          true,
		Score:            1.0,
		Assessment:       "checked evidence bytes",
		AssessmentDigest: nex.Hash([2]string{"checked evidence bytes", ref.Digest}),
		ChallengeDigest:  challengeDigest,
	})
	if err != nil {
		return nex.TaskHandoffV3{}, err
	}
	transcript := nex.ProtocolV3Transcript{
		ProtocolID: spec.ProtocolID,
		Stages: []nex.StageExecution{
			{
				StageID: "delivery",
				Status:  nex.QuorumAccepted,
				Report:  &report,
				Reviews: []nex.GradedReview{review},
			},
		},
	}
	transcriptDigest, err := nex.ComputeProtocolV3TranscriptDigest(spec, transcript)
	if err != nil {
		return nex.TaskHandoffV3{}, err
	}
	terminal, err := nex.SignTaskTerminalBindingV3(owner.key, nex.TaskTerminalBindingV3{
		GoalID:               task.GoalID,
		TaskID:               task.ID(),
		AuthorityID:          owner.public.ID(),
		WorkerID:             worker.public.ID(),
		ProtocolID:           spec.ProtocolID,
		SpecDigest:           specDigest,
		TranscriptDigest:     transcriptDigest,
		Generation:           1,
		FinalizedAtHeight:    8,
		SelectedStageID:      "delivery",
		SelectedReportDigest: report.Digest,
		WorkOutcome:          nex.WorkCompleted,
		ResolutionOutcome:    "accept",
		Outcome:              nex.TaskAccepted,
		ProtocolPhase:        "complete",
		Disposition:          nex.DispositionContinue,
		Manifest:             manifest,
		Artifacts:            []nex.TaskArtifact{{Slot: Slot, Digest: ref.Digest}},
		ReasonHash:           nex.Hash(Criteria),
	})
	if err != nil {
		return nex.TaskHandoffV3{}, err
	}
	return nex.BuildTaskHandoffV3(task, claim, spec, transcript, terminal, nil, nex.TrustedSoDContextV3{})
}

// This test compiles inside a temporary export of Comlink.
package nexumtools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/WillBeebe/comlink/handset"
	"github.com/WillBeebe/nexum/v3/nex"
	"github.com/WillBeebe/nexum/v3/session"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestInstantiaInterop(t *testing.T) {
	raw, err := os.ReadFile("instantia.json")
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &request); err != nil {
		t.Fatal(err)
	}
	// The handset validates the SDK schema before requesting a phone.
	// Stop at that boundary, without constructing a handset or dialing a peer.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	info := &mcp.Implementation{Name: "interop-test", Version: "1"}
	s := mcp.NewServer(info, nil)
	var entered atomic.Bool
	addAgreementTools(s, func() (*handset.Phone, error) {
		entered.Store(true)
		return nil, errors.New("offline boundary")
	}, nil)
	ct, st := mcp.NewInMemoryTransports()
	server, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := mcp.NewClient(info, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: request.Name, Arguments: request.Arguments})
	if err != nil {
		t.Fatal(err)
	}
	if !entered.Load() || !result.IsError {
		t.Fatal("handoff_send did not reach the offline handset boundary")
	}

	// Verify the decoded V3 handoff directly against the request pins and return it.
	var a struct {
		Handoff    nex.TaskHandoffV3 `json:"handoff"`
		TaskID     string            `json:"expected_task_id"`
		ResultHash string            `json:"expected_result_hash"`
	}
	if err := json.Unmarshal(request.Arguments, &a); err != nil {
		t.Fatal(err)
	}
	if _, _, err := nex.VerifyTaskHandoffV3(a.Handoff, nex.TaskHandoffV3Pins{
		ExpectedTaskID:     a.TaskID,
		ExpectedResultHash: a.ResultHash,
	}); err != nil {
		t.Fatal(err)
	}

	// Also exercise the Comlink V3 session envelope and receiver store without transport.
	openSess := func(label string) (*session.Session, nex.Identity, nex.Public) {
		key, err := nex.NewIdentity()
		if err != nil {
			t.Fatal(err)
		}
		pub, err := key.Public()
		if err != nil {
			t.Fatal(err)
		}
		sess, err := session.Open(filepath.Join(t.TempDir(), label+".profile"), key, label)
		if err != nil {
			t.Fatal(err)
		}
		return sess, key, pub
	}
	sender, senderKey, senderPub := openSess("sender")
	receiver, receiverKey, receiverPub := openSess("receiver")
	_, witnessKey, witnessPub := openSess("witness")
	sessHandoff, sessPins := buildParticipantHandoffV3(t, senderKey, senderPub, receiverKey, receiverPub, witnessKey, witnessPub)
	_, envelope, err := sender.PrepareHandoff(sessHandoff, sessPins)
	if err != nil {
		t.Fatal(err)
	}
	ack, isAck, err := receiver.IncomingWithAck(envelope, senderPub)
	if err != nil || isAck || len(ack) == 0 {
		t.Fatalf("handoff reception failed: %v", err)
	}
	h, err := receiver.GetHandoff(sessPins.ExpectedTaskID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := nex.VerifyTaskHandoffV3(h, sessPins); err != nil {
		t.Fatal(err)
	}

	received, err := json.Marshal(a.Handoff)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("received.json", received, 0600); err != nil {
		t.Fatal(err)
	}
}

func buildParticipantHandoffV3(t *testing.T, ownerKey nex.Identity, ownerPub nex.Public, workerKey nex.Identity, workerPub nex.Public, witnessKey nex.Identity, witnessPub nex.Public) (nex.TaskHandoffV3, nex.TaskHandoffV3Pins) {
	t.Helper()
	evidence := []byte("Synthetic replay bytes for local testing only.")
	claimSHA := nex.Hash("synthetic interop claim")
	method := nex.Hash([2]string{"instantia/replay/v1", claimSHA})
	criteria := "Only evidence delivery is attested"
	slot := "counterexample"
	task := nex.TaskSpec{
		GoalID:            nex.Hash([2]string{"instantia/goal/v1", claimSHA}),
		Nonce:             "deliver",
		Purpose:           "Deliver replay evidence for independent inspection",
		Scope:             "instantia",
		Authority:         ownerPub,
		SpecificationHash: claimSHA,
		AcceptanceHash:    nex.Hash([4]string{"nex/required-method/v1", nex.Hash(criteria), method, slot}),
		FailurePolicyHash: nex.Hash("Withhold delivery on artifact mismatch"),
		Outputs:           []string{slot},
	}
	spec := nex.ProtocolSpecV3{
		Version:      nex.ProtocolVersionV3,
		ProtocolID:   nex.Hash([2]string{"instantia/protocol/v1", claimSHA}),
		Nonce:        "delivery",
		Purpose:      task.Purpose,
		Participants: []nex.Public{ownerPub, workerPub, witnessPub},
		Stages: []nex.StageSpec{
			{
				ID:               "delivery",
				Name:             task.Purpose,
				Kind:             nex.StageKindWork,
				Entry:            true,
				Terminal:         true,
				Quorum:           &nex.WitnessQuorum{RequiredM: 1, TotalN: 1},
				AllowedWorkers:   []string{workerPub.ID()},
				AllowedWitnesses: []string{witnessPub.ID()},
				AllowedDeciders:  []string{ownerPub.ID()},
			},
		},
		ReviewPolicy: nex.GradedReviewPolicy{BlockOnCritical: true, MinAverageScore: 0.75},
	}
	specDigest, err := spec.Digest()
	if err != nil {
		t.Fatal(err)
	}
	claim, err := nex.SignTaskClaimV3(ownerKey, nex.TaskClaimV3{
		GoalID:             task.GoalID,
		TaskID:             task.ID(),
		AuthorityID:        ownerPub.ID(),
		WorkerID:           workerPub.ID(),
		RequestID:          "deliver",
		ProtocolID:         spec.ProtocolID,
		SpecDigest:         specDigest,
		ExpectedGeneration: 0,
		Generation:         1,
		LeaseUntilHeight:   13,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := nex.ArtifactRef{
		Digest:    fmt.Sprintf("%x", sha256.Sum256(evidence)),
		Size:      uint64(len(evidence)),
		MediaType: "application/octet-stream",
	}
	manifest := &nex.EvidenceManifest{
		MethodHash: method,
		Outputs:    []nex.NamedArtifact{{Name: slot, Ref: ref}},
	}
	report, err := nex.SignStageReport(workerKey, nex.StageReport{
		ProtocolID:  spec.ProtocolID,
		SpecDigest:  specDigest,
		StageID:     "delivery",
		WorkerID:    workerPub.ID(),
		ModelFamily: "instantia-worker",
		Digest:      nex.Hash(manifest),
		Summary:     criteria,
		SubmittedAt: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	challengeDigest, err := nex.ComputeReviewChallengeDigest(spec, "delivery", report.Digest)
	if err != nil {
		t.Fatal(err)
	}
	review, err := nex.SignGradedReview(witnessKey, nex.GradedReview{
		ProtocolID:       spec.ProtocolID,
		StageID:          "delivery",
		TargetDigest:     report.Digest,
		ReviewerID:       witnessPub.ID(),
		ModelFamily:      "instantia-witness",
		Severity:         nex.SeverityAdvisory,
		Approve:          true,
		Score:            1.0,
		Assessment:       "checked evidence bytes",
		AssessmentDigest: nex.Hash([2]string{"checked evidence bytes", ref.Digest}),
		ChallengeDigest:  challengeDigest,
	})
	if err != nil {
		t.Fatal(err)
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
		t.Fatal(err)
	}
	terminal, err := nex.SignTaskTerminalBindingV3(ownerKey, nex.TaskTerminalBindingV3{
		GoalID:               task.GoalID,
		TaskID:               task.ID(),
		AuthorityID:          ownerPub.ID(),
		WorkerID:             workerPub.ID(),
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
		Artifacts:            []nex.TaskArtifact{{Slot: slot, Digest: ref.Digest}},
		ReasonHash:           nex.Hash(criteria),
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := nex.BuildTaskHandoffV3(task, claim, spec, transcript, terminal, nil, nex.TrustedSoDContextV3{})
	if err != nil {
		t.Fatal(err)
	}
	return h, nex.TaskHandoffV3Pins{
		ExpectedTaskID:     h.Task.ID(),
		ExpectedResultHash: nex.Hash(h.Result),
	}
}

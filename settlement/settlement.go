// Package settlement signs and verifies delivery of Instantia replay evidence.
// The caller must check what that evidence means before requesting delivery.
package settlement

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/WillBeebe/nectere/fides"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	Slot     = "counterexample"
	Criteria = "Deliver the reviewed replay evidence for the pinned claim. Acceptance covers evidence delivery only."
)

// Report is a receipt summary. It contains neither a handoff nor evidence bytes.
type Report struct {
	TaskID                   string `json:"task_id"`
	ResultHash               string `json:"result_hash"`
	MethodHash               string `json:"method_hash"`
	EvidenceSHA256           string `json:"evidence_sha256"`
	EvidenceDeliveryAccepted bool   `json:"evidence_delivery_accepted"`
	FidesCoverage            string `json:"fides_coverage"`
	FidesAccepted            uint64 `json:"fides_accepted"`
	FidesReceiptRoot         string `json:"fides_receipt_root"`
}

// Pins are the verifier's expectations. Retain them independently of Proof.
type Pins struct {
	ClaimSHA256 string `json:"claim_sha256"`
	TaskID      string `json:"task_id"`
	ResultHash  string `json:"result_hash"`
	WorkerID    string `json:"worker_id"`
	WitnessID   string `json:"witness_id"`
}

// Proof includes public verification keys and signatures. Keep it separate
// from the report and supply the original evidence bytes when replaying it.
type Proof struct {
	Handoff  nex.TaskHandoffV3 `json:"handoff"`
	Standing fides.Standing    `json:"standing"`
}

func methodHash(claim string) string {
	return nex.Hash([2]string{"instantia/replay/v1", claim})
}

func validate(claim string, evidence []byte) error {
	if len(claim) != sha256.Size*2 || claim != strings.ToLower(claim) {
		return errors.New("settlement: expected a lowercase SHA-256 claim digest")
	}
	if _, err := hex.DecodeString(claim); err != nil {
		return errors.New("settlement: invalid claim digest")
	}
	if len(evidence) == 0 {
		return errors.New("settlement: no replay evidence")
	}
	return nil
}

func (p Pins) history(h nex.TaskHandoffV3) (fides.Pins, fides.Receipts) {
	return fides.Pins{
		SubjectID: p.WorkerID,
		Handoffs:  []fides.HandoffPin{{TaskID: p.TaskID, ResultHash: p.ResultHash}},
	}, fides.Receipts{Handoffs: []nex.TaskHandoffV3{h}}
}

// Run performs a synthetic local handoff and verifies the signed result.
func Run(claimSHA256 string, evidence []byte) (Report, error) {
	pins, proof, err := Issue(claimSHA256, evidence)
	if err != nil {
		return Report{}, err
	}
	return Verify(pins, proof, evidence)
}

// Issue uses three fresh signing identities in one process. The witness
// checks the artifact commitment. It makes no judgment about claim validity.
func Issue(claimSHA256 string, evidence []byte) (Pins, Proof, error) {
	if err := validate(claimSHA256, evidence); err != nil {
		return Pins{}, Proof{}, err
	}
	h, err := signDelivery(claimSHA256, evidence)
	if err != nil {
		return Pins{}, Proof{}, err
	}
	var witnessID string
	if len(h.Spec.Stages) == 1 && len(h.Spec.Stages[0].AllowedWitnesses) == 1 {
		witnessID = h.Spec.Stages[0].AllowedWitnesses[0]
	}
	pins := Pins{
		ClaimSHA256: claimSHA256, TaskID: h.Task.ID(), ResultHash: nex.Hash(h.Result),
		WorkerID: h.Claim.WorkerID, WitnessID: witnessID,
	}
	standing, err := fides.ComputeStanding(pins.history(h))
	if err != nil {
		return Pins{}, Proof{}, fmt.Errorf("settlement: compute standing: %w", err)
	}
	return pins, Proof{Handoff: h, Standing: standing}, nil
}

// Verify replays the handoff against independently retained pins and the
// original bytes. Trading a proof together with its pins breaks this trust.
func Verify(pins Pins, proof Proof, evidence []byte) (Report, error) {
	if err := validate(pins.ClaimSHA256, evidence); err != nil {
		return Report{}, err
	}
	method := methodHash(pins.ClaimSHA256)
	h := proof.Handoff
	if err := nex.VerifyRequiredMethod(h, nex.TaskHandoffV3Pins{
		ExpectedTaskID:     pins.TaskID,
		ExpectedResultHash: pins.ResultHash,
	}, nex.Hash(Criteria), method, Slot, bytes.NewReader(evidence)); err != nil {
		return Report{}, fmt.Errorf("settlement: verify delivery: %w", err)
	}
	history, receipts := pins.history(h)
	if err := fides.VerifyStanding(proof.Standing, history, receipts); err != nil {
		return Report{}, fmt.Errorf("settlement: verify standing: %w", err)
	}
	s := proof.Standing
	if s.Coverage != fides.Selected || s.Accepted != 1 || len(s.WitnessIDs) != 1 ||
		s.WitnessIDs[0] != pins.WitnessID || len(h.Spec.Stages) != 1 ||
		len(h.Spec.Stages[0].AllowedWitnesses) != 1 ||
		h.Spec.Stages[0].AllowedWitnesses[0] != pins.WitnessID {
		return Report{}, errors.New("settlement: expected a single witnessed delivery")
	}
	return Report{
		TaskID: pins.TaskID, ResultHash: pins.ResultHash, MethodHash: method,
		EvidenceSHA256: fmt.Sprintf("%x", sha256.Sum256(evidence)), EvidenceDeliveryAccepted: true,
		FidesCoverage: string(s.Coverage), FidesAccepted: s.Accepted, FidesReceiptRoot: s.ReceiptSetRoot,
	}, nil
}

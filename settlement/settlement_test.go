package settlement_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/WillBeebe/instantia/settlement"
	"github.com/WillBeebe/nexum/v3/nex"
)

var claim = nex.Hash("synthetic claim")

const evidence = "fixture bytes refuting the synthetic claim"

func TestDeliveryAndStanding(t *testing.T) {
	b := []byte(evidence)
	r, err := settlement.Run(claim, b)
	if err != nil {
		t.Fatal(err)
	}
	if !r.EvidenceDeliveryAccepted || r.FidesCoverage != "selected" || r.FidesAccepted != 1 || len(r.FidesReceiptRoot) != 64 {
		t.Fatalf("wrong receipt: %+v", r)
	}
	if r.MethodHash != nex.Hash([2]string{"instantia/replay/v1", claim}) || r.EvidenceSHA256 != fmt.Sprintf("%x", sha256.Sum256(b)) {
		t.Fatalf("wrong method or evidence binding: %+v", r)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{evidence, "key", "signature", "claim_accepted", "handoff"} {
		if strings.Contains(string(data), forbidden) {
			t.Fatalf("summary contains %q", forbidden)
		}
	}
}

func TestReplayWithRetainedPins(t *testing.T) {
	b := []byte(evidence)
	pins, proof, err := settlement.Issue(claim, b)
	if err != nil {
		t.Fatal(err)
	}
	if pins.WitnessID == pins.WorkerID || pins.WitnessID == proof.Handoff.Task.Authority.ID() || pins.WorkerID == proof.Handoff.Task.Authority.ID() {
		t.Fatal("roles must have distinct signing identities")
	}
	data, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, b) {
		t.Fatal("proof includes raw evidence")
	}
	var exported settlement.Proof
	if err := json.Unmarshal(data, &exported); err != nil {
		t.Fatal(err)
	}
	r, err := settlement.Verify(pins, exported, b)
	if err != nil {
		t.Fatal(err)
	}
	if r.FidesReceiptRoot != proof.Standing.ReceiptSetRoot || r.TaskID != pins.TaskID || r.ResultHash != pins.ResultHash {
		t.Fatal("export changed receipts")
	}
	if err := nex.VerifyRequiredMethod(exported.Handoff, nex.TaskHandoffV3Pins{
		ExpectedTaskID:     pins.TaskID,
		ExpectedResultHash: pins.ResultHash,
	}, nex.Hash(settlement.Criteria), nex.Hash([2]string{"instantia/replay/v1", claim}), "counterexample", bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}

	reject := func(p settlement.Pins, proof settlement.Proof, evidence []byte) {
		t.Helper()
		if got, err := settlement.Verify(p, proof, evidence); err == nil || got != (settlement.Report{}) {
			t.Fatalf("invalid input accepted: %+v, %v", got, err)
		}
	}
	for _, field := range []string{"claim", "task", "result", "worker", "witness"} {
		t.Run(field, func(t *testing.T) {
			bad := pins
			wrong := nex.Hash("another pin")
			switch field {
			case "claim":
				bad.ClaimSHA256 = wrong
			case "task":
				bad.TaskID = wrong
			case "result":
				bad.ResultHash = wrong
			case "worker":
				bad.WorkerID = wrong
			case "witness":
				bad.WitnessID = wrong
			}
			reject(bad, exported, b)
		})
	}
	reject(pins, exported, []byte("X"+evidence[1:]))
	reject(pins, exported, []byte(evidence+"!"))
	reject(pins, exported, b[:len(b)-1])
	bad := exported
	bad.Standing.Accepted++
	reject(pins, bad, b)
	exported.Handoff.Claim.Signature[0] ^= 1
	reject(pins, exported, b)
}

func TestRejectMalformedInput(t *testing.T) {
	for _, v := range []string{"", claim[1:], "g" + claim[1:], strings.ToUpper(claim)} {
		if _, err := settlement.Run(v, []byte(evidence)); err == nil {
			t.Fatalf("malformed claim accepted: %q", v)
		}
	}
	if _, err := settlement.Run(claim, nil); err == nil {
		t.Fatal("empty evidence accepted")
	}
}

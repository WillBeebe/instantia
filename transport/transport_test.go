package transport_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/WillBeebe/instantia/settlement"
	"github.com/WillBeebe/instantia/transport"
	"github.com/WillBeebe/nexum/v3/nex"
)

func sample(t *testing.T) (settlement.Pins, settlement.Proof, []byte) {
	t.Helper()
	b := []byte("Synthetic replay bytes for local testing only.")
	pins, proof, err := settlement.Issue(nex.Hash("synthetic claim"), b)
	if err != nil {
		t.Fatal(err)
	}
	return pins, proof, b
}

func TestRequestRoundTrip(t *testing.T) {
	pins, proof, evidence := sample(t)
	r, err := transport.Prepare("test-call", pins, proof, evidence)
	if err != nil {
		t.Fatal(err)
	}
	proof.Handoff.Claim.Signature[0] ^= 1 // The prepared request must be an independent snapshot.
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"signing_key", "encryption_key", "signature"} {
		if !bytes.Contains(data, []byte(`"`+key+`":[`)) {
			t.Fatalf("%s must use the Comlink SDK byte array schema", key)
		}
		if bytes.Contains(data, []byte(`"`+key+`":"`)) {
			t.Fatalf("%s leaked base64 string encoding instead of integer array", key)
		}
	}
	var wire struct {
		Name      string `json:"name"`
		Arguments struct {
			Call               string            `json:"call"`
			Handoff            nex.TaskHandoffV3 `json:"handoff"`
			ExpectedTaskID     string            `json:"expected_task_id"`
			ExpectedResultHash string            `json:"expected_result_hash"`
		} `json:"arguments"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&wire); err != nil {
		t.Fatal(err)
	}
	a := wire.Arguments
	if wire.Name != "handoff_send" || a.Call != "test-call" || a.ExpectedTaskID != pins.TaskID || a.ExpectedResultHash != pins.ResultHash {
		t.Fatal("incorrect MCP request")
	}
	if bytes.Contains(data, evidence) || bytes.Contains(data, []byte(proof.Standing.ReceiptSetRoot)) {
		t.Fatal("request includes raw evidence or the Fides summary")
	}
	got, err := transport.VerifyReceived(pins, a.Handoff, evidence)
	if err != nil || !got.EvidenceDeliveryAccepted || got.FidesReceiptRoot != proof.Standing.ReceiptSetRoot {
		t.Fatalf("bad replay: %+v, %v", got, err)
	}
}

func TestRejectTampering(t *testing.T) {
	pins, proof, evidence := sample(t)
	for _, id := range []string{"", " ", "\tbad", "x\ny", "\xff"} {
		if _, err := transport.Prepare(id, pins, proof, evidence); err == nil {
			t.Fatal("prepared invalid call ID")
		}
	}
	wrong := pins
	wrong.ResultHash = nex.Hash("wrong result")
	if _, err := transport.Prepare("test", wrong, proof, evidence); err == nil {
		t.Fatal("prepared foreign result")
	}
	if _, err := transport.VerifyReceived(wrong, proof.Handoff, evidence); err == nil {
		t.Fatal("received foreign result")
	}
	if _, err := transport.VerifyReceived(pins, proof.Handoff, []byte("different bytes")); err == nil {
		t.Fatal("accepted altered evidence")
	}
	proof.Standing.Accepted++
	if _, err := transport.Prepare("test", pins, proof, evidence); err == nil {
		t.Fatal("prepared altered standing")
	}
	proof.Handoff.Claim.Signature[0] ^= 1
	if _, err := transport.VerifyReceived(pins, proof.Handoff, evidence); err == nil {
		t.Fatal("accepted altered signature")
	}
}

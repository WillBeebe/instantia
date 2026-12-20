// Package transport prepares a Comlink handoff_send request offline.
// It never connects to a handset, opens a call or sends any bytes.
package transport

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/WillBeebe/instantia/settlement"
	"github.com/WillBeebe/nectere/fides"
	"github.com/WillBeebe/nexum/v3/nex"
)

// Request is the params object for MCP tools/call.
type Request struct {
	Name      string    `json:"name"`
	Arguments Arguments `json:"arguments"`
}

// Arguments carries the signed Nexum handoff. Evidence travels separately.
type Arguments struct {
	Call               string            `json:"call"`
	Handoff            nex.TaskHandoffV3 `json:"handoff"`
	ExpectedTaskID     string            `json:"expected_task_id"`
	ExpectedResultHash string            `json:"expected_result_hash"`
}

// Prepare verifies a snapshot before returning it. A handset needs a separately
// approved, answered call to send the request.
func Prepare(callID string, pins settlement.Pins, proof settlement.Proof, evidence []byte) (Request, error) {
	if callID == "" || !utf8.ValidString(callID) || strings.TrimSpace(callID) != callID || strings.IndexFunc(callID, unicode.IsControl) >= 0 {
		return Request{}, errors.New("transport: expected a call identifier")
	}
	data, err := json.Marshal(proof.Handoff)
	if err != nil {
		return Request{}, err
	}
	var handoff nex.TaskHandoffV3
	if err := json.Unmarshal(data, &handoff); err != nil {
		return Request{}, err
	}
	proof.Handoff = handoff
	if _, err := settlement.Verify(pins, proof, evidence); err != nil {
		return Request{}, err
	}
	return Request{
		Name: "handoff_send",
		Arguments: Arguments{
			Call: callID, Handoff: handoff,
			ExpectedTaskID: pins.TaskID, ExpectedResultHash: pins.ResultHash,
		},
	}, nil
}

// VerifyReceived checks a received handoff with independently retained pins and
// original evidence. It recomputes the worker's standing for this receipt.
func VerifyReceived(pins settlement.Pins, handoff nex.TaskHandoffV3, evidence []byte) (settlement.Report, error) {
	standing, err := fides.ComputeStanding(fides.Pins{
		SubjectID: pins.WorkerID,
		Handoffs:  []fides.HandoffPin{{TaskID: pins.TaskID, ResultHash: pins.ResultHash}},
	}, fides.Receipts{Handoffs: []nex.TaskHandoffV3{handoff}})
	if err != nil {
		return settlement.Report{}, err
	}
	return settlement.Verify(pins, settlement.Proof{Handoff: handoff, Standing: standing}, evidence)
}

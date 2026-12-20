package transport

import (
	"encoding/json"

	"github.com/WillBeebe/nexum/v3/nex"
)

// Comlink's inferred MCP schema describes Go byte slices as integer arrays.
// encoding/json emits base64 strings by default. Override these byte-slice
// fields at the MCP boundary. Nexum signs and verifies the original Go values.
type wirePublic struct {
	Signing    []int `json:"signing_key"`
	Encryption []int `json:"encryption_key"`
}

func byteArray(b []byte) []int {
	out := make([]int, len(b))
	for i, v := range b {
		out[i] = int(v)
	}
	return out
}

func public(p nex.Public) wirePublic {
	return wirePublic{Signing: byteArray(p.Signing), Encryption: byteArray(p.Encryption)}
}

type wireTask struct {
	nex.TaskSpec
	Authority wirePublic
}

type wireClaim struct {
	nex.TaskClaimV3
	Signature []int `json:"signature"`
}

type wireSpec struct {
	nex.ProtocolSpecV3
	Participants []wirePublic `json:"participants,omitempty"`
}

type wireStageReport struct {
	nex.StageReport
	Signature []int `json:"signature"`
}

type wireGradedReview struct {
	nex.GradedReview
	Signature []int `json:"signature"`
}

type wireSpeculativeAttempt struct {
	nex.SpeculativeAttempt
	RegisterSignature []int `json:"register_signature"`
	ReportSignature   []int `json:"report_signature,omitempty"`
}

type wireSpeculativeWinner struct {
	nex.SpeculativeWinnerCommitment
	Signature []int `json:"signature"`
}

type wireSpeculativePrune struct {
	nex.SpeculativePruneReceipt
	Signature []int `json:"signature"`
}

type wireSpeculativeSnapshot struct {
	nex.SpeculativeAttemptSnapshot
	Attempts []wireSpeculativeAttempt `json:"attempts"`
	Winner   *wireSpeculativeWinner   `json:"winner,omitempty"`
	Pruned   []wireSpeculativePrune   `json:"pruned,omitempty"`
}

type wireStageExecution struct {
	nex.StageExecution
	Report      *wireStageReport         `json:"report,omitempty"`
	Speculative *wireSpeculativeSnapshot `json:"speculative,omitempty"`
	Reviews     []wireGradedReview       `json:"reviews,omitempty"`
}

type wireStageTransition struct {
	nex.StageTransitionRecord
	Signature []int `json:"signature"`
}

type wireTranscript struct {
	nex.ProtocolV3Transcript
	Stages      []wireStageExecution  `json:"stages"`
	Transitions []wireStageTransition `json:"transitions,omitempty"`
}

type wireTerminal struct {
	nex.TaskTerminalBindingV3
	Signature []int `json:"signature"`
}

type wireHandoff struct {
	nex.TaskHandoffV3
	Task       wireTask       `json:"task"`
	Claim      wireClaim      `json:"claim"`
	Spec       wireSpec       `json:"spec"`
	Transcript wireTranscript `json:"transcript"`
	Terminal   wireTerminal   `json:"terminal"`
}

// MarshalJSON adapts public keys and signatures for the handoff_send tool.
func (a Arguments) MarshalJSON() ([]byte, error) {
	h := a.Handoff
	spec := wireSpec{ProtocolSpecV3: h.Spec}
	if len(h.Spec.Participants) > 0 {
		spec.Participants = make([]wirePublic, len(h.Spec.Participants))
		for i, participant := range h.Spec.Participants {
			spec.Participants[i] = public(participant)
		}
	}
	stages := make([]wireStageExecution, len(h.Transcript.Stages))
	for i, st := range h.Transcript.Stages {
		wst := wireStageExecution{StageExecution: st}
		if st.Report != nil {
			wst.Report = &wireStageReport{StageReport: *st.Report, Signature: byteArray(st.Report.Signature)}
		}
		if st.Speculative != nil {
			wsnap := &wireSpeculativeSnapshot{
				SpeculativeAttemptSnapshot: *st.Speculative,
				Attempts:                   make([]wireSpeculativeAttempt, len(st.Speculative.Attempts)),
			}
			for j, att := range st.Speculative.Attempts {
				watt := wireSpeculativeAttempt{
					SpeculativeAttempt: att,
					RegisterSignature:  byteArray(att.RegisterSignature),
				}
				if len(att.ReportSignature) > 0 {
					watt.ReportSignature = byteArray(att.ReportSignature)
				}
				wsnap.Attempts[j] = watt
			}
			if st.Speculative.Winner != nil {
				wsnap.Winner = &wireSpeculativeWinner{
					SpeculativeWinnerCommitment: *st.Speculative.Winner,
					Signature:                   byteArray(st.Speculative.Winner.Signature),
				}
			}
			if len(st.Speculative.Pruned) > 0 {
				wsnap.Pruned = make([]wireSpeculativePrune, len(st.Speculative.Pruned))
				for j, pr := range st.Speculative.Pruned {
					wsnap.Pruned[j] = wireSpeculativePrune{
						SpeculativePruneReceipt: pr,
						Signature:               byteArray(pr.Signature),
					}
				}
			}
			wst.Speculative = wsnap
		}
		if len(st.Reviews) > 0 {
			wst.Reviews = make([]wireGradedReview, len(st.Reviews))
			for j, rev := range st.Reviews {
				wst.Reviews[j] = wireGradedReview{GradedReview: rev, Signature: byteArray(rev.Signature)}
			}
		}
		stages[i] = wst
	}
	transcript := wireTranscript{
		ProtocolV3Transcript: h.Transcript,
		Stages:               stages,
	}
	if len(h.Transcript.Transitions) > 0 {
		transcript.Transitions = make([]wireStageTransition, len(h.Transcript.Transitions))
		for i, tr := range h.Transcript.Transitions {
			transcript.Transitions[i] = wireStageTransition{
				StageTransitionRecord: tr,
				Signature:             byteArray(tr.Signature),
			}
		}
	}
	type plain Arguments
	return json.Marshal(struct {
		plain
		Handoff wireHandoff `json:"handoff"`
	}{
		plain(a),
		wireHandoff{
			TaskHandoffV3: h,
			Task:          wireTask{TaskSpec: h.Task, Authority: public(h.Task.Authority)},
			Claim:         wireClaim{TaskClaimV3: h.Claim, Signature: byteArray(h.Claim.Signature)},
			Spec:          spec,
			Transcript:    transcript,
			Terminal:      wireTerminal{TaskTerminalBindingV3: h.Terminal, Signature: byteArray(h.Terminal.Signature)},
		},
	})
}

package transport

import (
	"encoding/json"

	"github.com/WillBeebe/nexum/v3/nex"
)

// Comlink's inferred MCP schema describes Go byte slices as integer arrays.
// encoding/json emits base64 strings by default. Override only these four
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

type wireSpec struct {
	nex.ProtocolSpec
	Participants []wirePublic
}

type wireEvent struct {
	nex.ProtocolEvent
	Signature []int
}

type wireBundle struct {
	Spec   wireSpec
	Events []wireEvent
}

type wireHandoff struct {
	nex.TaskHandoff
	Task           wireTask
	ClaimSignature []int
	Protocol       wireBundle
}

// MarshalJSON adapts public keys and signatures for the handoff_send tool.
func (a Arguments) MarshalJSON() ([]byte, error) {
	h := a.Handoff
	spec := wireSpec{ProtocolSpec: h.Protocol.Spec}
	for _, participant := range h.Protocol.Spec.Participants {
		spec.Participants = append(spec.Participants, public(participant))
	}
	bundle := wireBundle{Spec: spec}
	for _, e := range h.Protocol.Events {
		bundle.Events = append(bundle.Events, wireEvent{e, byteArray(e.Signature)})
	}
	type plain Arguments
	return json.Marshal(struct {
		plain
		Handoff wireHandoff `json:"handoff"`
	}{plain(a), wireHandoff{h, wireTask{h.Task, public(h.Task.Authority)}, byteArray(h.ClaimSignature), bundle}})
}

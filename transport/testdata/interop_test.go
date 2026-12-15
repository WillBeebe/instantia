// This test compiles inside a temporary export of Comlink.
package handset

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/WillBeebe/comlink/internal/agreement"
	"github.com/WillBeebe/nexum/v3/nex"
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
	addAgreementTools(s, func() (*Phone, error) {
		entered.Store(true)
		return nil, errors.New("offline boundary")
	})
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

	// Exercise the same Comlink envelope and receiver store without transport.
	var a struct {
		Handoff    nex.TaskHandoff `json:"handoff"`
		TaskID     string          `json:"expected_task_id"`
		ResultHash string          `json:"expected_result_hash"`
	}
	if err := json.Unmarshal(request.Arguments, &a); err != nil {
		t.Fatal(err)
	}
	session := func(label string) (*agreement.Session, nex.Public) {
		key, err := nex.NewIdentity()
		if err != nil {
			t.Fatal(err)
		}
		pub, err := key.Public()
		if err != nil {
			t.Fatal(err)
		}
		sess, err := agreement.Open(filepath.Join(t.TempDir(), label+".json"), key, label)
		if err != nil {
			t.Fatal(err)
		}
		return sess, pub
	}
	sender, pub := session("sender")
	receiver, _ := session("receiver")
	_, envelope, err := sender.PrepareHandoff(a.Handoff, a.TaskID, a.ResultHash)
	if err != nil {
		t.Fatal(err)
	}
	ack, isAck, err := receiver.IncomingWithAck(envelope, pub)
	if err != nil || isAck || len(ack) == 0 {
		t.Fatalf("handoff reception failed: %v", err)
	}
	h, err := receiver.GetHandoff(a.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nex.VerifyTaskHandoff(h, a.TaskID, a.ResultHash); err != nil {
		t.Fatal(err)
	}

	received, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("received.json", received, 0600); err != nil {
		t.Fatal(err)
	}
}

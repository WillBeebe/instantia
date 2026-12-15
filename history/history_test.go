package history_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/instantia/history"
	"github.com/WillBeebe/nexum/v3/decision"
	"github.com/WillBeebe/nexum/v3/nex"
)

func key(t *testing.T) nex.Identity {
	t.Helper()
	k, err := nex.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func fixture() []history.Event {
	a, b, c := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	row := func(id, kind, scope string, parents ...string) history.Event {
		return history.Event{ID: id, Kind: kind, Scope: scope, ObservedAt: "2000-02-29T12:00:00+01:00", EvidenceSHA256: nex.Hash(id), Parents: parents}
	}
	return []history.Event{
		row("proposal-001", "proposal", "review-scope"),
		row(a, "commit", "source-one"),
		row(b, "commit", "source-two"),
		row("objection-001", "objection", "review-scope", "proposal-001", a),
		row(c, "commit", "source-one", a, b),
		row("decision-001", "decision", "review-scope", "proposal-001", "objection-001", c),
	}
}

func TestSignedMergeFromGenesis(t *testing.T) {
	k, src := key(t), fixture()
	first, initial, err := history.Append(history.State{}, "", k, src[:4])
	if err != nil {
		t.Fatal(err)
	}
	state, snap, err := history.Append(first, initial.Pins.Root, k, src[4:])
	if err != nil {
		t.Fatal(err)
	}
	if initial.Pins.Root == snap.Pins.Root || len(first.Entries) != 4 || len(snap.Nodes) != 6 {
		t.Fatal("wrong append")
	}
	for i, n := range initial.Nodes {
		if snap.Nodes[i].ID() != n.ID() {
			t.Fatal("rewrote signed prefix")
		}
	}
	merge := snap.Nodes[4].Record
	parents := []string{snap.Nodes[1].ID(), snap.Nodes[2].ID()}
	slices.Sort(parents)
	if merge.Previous != snap.Nodes[3].ID() || !slices.Equal(merge.Parents, parents) {
		t.Fatal("lost Git parents or observer chain")
	}
	if len(snap.Nodes[5].Record.Parents) != 2 {
		t.Fatal("previous duplicated in decision edges")
	}
	if state.Entries[0].Binding.ObservedAt != src[0].ObservedAt || state.Entries[0].Binding.SignedAt == src[0].ObservedAt {
		t.Fatal("backdated signature")
	}
	if _, err := history.Verify(state, snap.Pins.Root, src); err != nil {
		t.Fatal(err)
	}
	if _, err := history.Verify(first, snap.Pins.Root, nil); err == nil {
		t.Fatal("accepted older prefix")
	}
	_, again, err := history.Append(state, snap.Pins.Root, k, src)
	if err != nil || again.Pins.Root != snap.Pins.Root {
		t.Fatalf("replay changed graph: %v", err)
	}
	g, err := decision.New(snap.Pins.Ledger, snap.Pins.Authors)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(snap.Nodes)
	if err := g.Merge(snap.Nodes); err != nil || g.Root() != snap.Pins.Root {
		t.Fatalf("Nexum replay: %v", err)
	}
	export, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range src {
		for _, raw := range []string{e.ID, e.Scope, e.ObservedAt, e.EvidenceSHA256, "signing_private", "encryption_private"} {
			if bytes.Contains(export, []byte(raw)) {
				t.Fatal("disclosed source information")
			}
		}
	}
}

func TestRejectAlteredHistory(t *testing.T) {
	k, src := key(t), fixture()
	s, snap, err := history.Append(history.State{}, "", k, src)
	if err != nil {
		t.Fatal(err)
	}
	root := snap.Pins.Root
	if _, _, err := history.Append(s, root, key(t), src); err == nil {
		t.Fatal("accepted another signer")
	}
	for _, change := range []func(*history.Event){
		func(e *history.Event) { e.Kind = "proposal" },
		func(e *history.Event) { e.EvidenceSHA256 = nex.Hash("replacement") },
		func(e *history.Event) { e.Scope = "unrelated" },
		func(e *history.Event) { e.ObservedAt = "1999-01-01T00:00:00Z" },
		func(e *history.Event) { e.Parents = []string{e.Parents[1], e.Parents[0]} },
	} {
		bad := fixture()
		change(&bad[4])
		if _, err := history.Verify(s, root, bad); err == nil {
			t.Fatal("accepted altered source")
		}
		if _, _, err := history.Append(s, root, k, bad); err == nil {
			t.Fatal("overwrote record")
		}
	}
	for _, parents := range [][]string{{"missing"}, {"proposal-001", "proposal-001"}, {"decision-001"}} {
		bad := fixture()
		bad[2].Parents = parents
		if _, _, err := history.Append(history.State{}, "", k, bad); err == nil {
			t.Fatal("invalid dependencies accepted")
		}
	}
	s.Entries[1].Binding.SignedAt, s.Entries[1].Binding.ObservedAt = s.Entries[1].Binding.ObservedAt, s.Entries[1].Binding.SignedAt
	if _, err := history.Verify(s, root, nil); err == nil {
		t.Fatal("accepted changed timestamps")
	}
	s.Entries[1].Binding.SignedAt, s.Entries[1].Binding.ObservedAt = s.Entries[1].Binding.ObservedAt, s.Entries[1].Binding.SignedAt
	s.Entries[0].Node.Signature[0] ^= 1
	if _, err := history.Verify(s, root, nil); err == nil {
		t.Fatal("accepted changed signature")
	}
}

func TestRead(t *testing.T) {
	row, _ := json.Marshal(fixture()[0])
	good := string(row)
	if rows, err := history.Read(strings.NewReader(good + "\n")); err != nil || len(rows) != 1 {
		t.Fatal(err)
	}
	for _, s := range []string{"", good + good, `{"id":"extra",` + good[1:], `{"text":"extra",` + good[1:], `{"parents":null,` + good[1:], strings.Replace(good, `"proposal"`, `"commit"`, 1), strings.Replace(good, `"scope"`, `"Scope"`, 1), strings.Replace(good, "2000-02-29", "2001-02-29", 1)} {
		if _, err := history.Read(strings.NewReader(s)); err == nil {
			t.Fatal("malformed row accepted")
		}
	}
}

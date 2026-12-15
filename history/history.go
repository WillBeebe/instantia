// Package history binds an observer's sanitized history to a signed Nexum
// decision graph. A source timestamp belongs to the observation. Only the
// observer signs an import, using the local clock at signing time.
package history

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/WillBeebe/nexum/v3/decision"
	"github.com/WillBeebe/nexum/v3/nex"
)

// Event is a local input. For commits ID is the full object ID. Preserve
// parent order, including the first parent of a Git merge.
type Event struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	Scope          string   `json:"scope"`
	ObservedAt     string   `json:"observed_at"`
	EvidenceSHA256 string   `json:"evidence_sha256"`
	Parents        []string `json:"parents,omitempty"`
}

// Binding contains a typed, signed commitment. ID, Scope and Parents are
// ledger-specific digests. The ordered list distinguishes explicit parentage
// from the observer's own monotonic sequence.
type Binding struct {
	Kind           string   `json:"kind"`
	ID             string   `json:"id_digest"`
	Scope          string   `json:"scope_digest"`
	ObservedAt     string   `json:"observed_at"`
	SignedAt       string   `json:"signed_at"`
	EvidenceSHA256 string   `json:"evidence_sha256"`
	Parents        []string `json:"parent_digests,omitempty"`
}

type Entry struct {
	Binding Binding       `json:"binding"`
	Node    decision.Node `json:"node"`
}

// State is local metadata. Export only Snapshot.Nodes and Snapshot.Pins.
type State struct {
	Ledger  string     `json:"ledger"`
	Author  nex.Public `json:"author"`
	Entries []Entry    `json:"entries"`
}

type Pins struct {
	Ledger  string            `json:"ledger"`
	Authors []nex.Public      `json:"authors"`
	Heads   map[string]string `json:"heads"`
	Root    string            `json:"root"`
}

type Snapshot struct {
	Pins  Pins
	Nodes []decision.Node
}

func hexID(s string, length int) bool {
	if len(s) != length || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func label(s string) bool {
	return len(s) > 0 && len(s) <= 512 && utf8.ValidString(s) && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func digest(domain, ledger, s string) string {
	return nex.Hash([3]string{"instantia/history/v1/" + domain, ledger, s})
}

func (e Event) bind(ledger, signedAt string) (Binding, error) {
	if !label(e.ID) || !label(e.Scope) || len(e.Parents) > decision.MaxParents {
		return Binding{}, errors.New("invalid record identifier, scope or parent count")
	}
	if e.Kind == "commit" && !hexID(e.ID, 40) && !hexID(e.ID, 64) {
		return Binding{}, errors.New("commit requires a full lowercase object ID")
	}
	b := Binding{
		Kind: e.Kind, ID: digest("id", ledger, e.ID), Scope: digest("scope", ledger, e.Scope),
		ObservedAt: e.ObservedAt, SignedAt: signedAt, EvidenceSHA256: e.EvidenceSHA256,
	}
	for _, parent := range e.Parents {
		if !label(parent) {
			return Binding{}, errors.New("invalid parent identifier")
		}
		b.Parents = append(b.Parents, digest("id", ledger, parent))
	}
	return b, b.validate()
}

func (b Binding) validate() error {
	switch b.Kind {
	case "commit", "proposal", "objection", "decision":
	default:
		return errors.New("invalid record kind")
	}
	if !hexID(b.ID, 64) || !hexID(b.Scope, 64) || !hexID(b.EvidenceSHA256, 64) || len(b.Parents) > decision.MaxParents {
		return errors.New("invalid commitment")
	}
	for _, stamp := range []string{b.ObservedAt, b.SignedAt} {
		if _, err := time.Parse(time.RFC3339Nano, stamp); err != nil || len(stamp) > 48 {
			return errors.New("expected RFC3339 timestamp")
		}
	}
	return nil
}

func (b Binding) content() string {
	return nex.Hash(struct {
		Schema  string  `json:"schema"`
		Binding Binding `json:"binding"`
	}{"instantia/history/v1", b})
}

type index struct {
	author, ledger, tip string
	byID                map[string]int
	ids                 []string
}

func (x *index) record(b Binding) (decision.Record, error) {
	if _, exists := x.byID[b.ID]; exists {
		return decision.Record{}, errors.New("duplicate source ID")
	}
	r := decision.Record{Ledger: x.ledger, Author: x.author, Previous: x.tip, Content: b.content(), Scope: b.Scope}
	seen := make(map[string]bool, len(b.Parents))
	for _, parent := range b.Parents {
		i, ok := x.byID[parent]
		if !ok || seen[parent] {
			return decision.Record{}, errors.New("missing, repeated or forward parent")
		}
		seen[parent] = true
		// Nexum requires Previous and additional edges to be disjoint.
		if x.ids[i] != x.tip {
			r.Parents = append(r.Parents, x.ids[i])
		}
	}
	slices.Sort(r.Parents)
	return r, nil
}

func (x *index) add(e Entry) {
	x.tip = e.Node.ID()
	x.byID[e.Binding.ID] = len(x.ids)
	x.ids = append(x.ids, x.tip)
}

func (s State) replay(root string, source []Event) (*index, *decision.Graph, error) {
	if len(s.Entries) == 0 || len(s.Entries) > decision.MaxNodes || !hexID(root, 64) {
		return nil, nil, errors.New("a nonempty history and independently retained root are required")
	}
	if source != nil && len(source) != len(s.Entries) {
		return nil, nil, errors.New("source count differs from history")
	}
	g, err := decision.New(s.Ledger, []nex.Public{s.Author})
	if err != nil {
		return nil, nil, err
	}
	x := &index{author: s.Author.ID(), ledger: s.Ledger, byID: make(map[string]int)}
	nodes := make([]decision.Node, 0, len(s.Entries))
	for i, e := range s.Entries {
		if err := e.Binding.validate(); err != nil {
			return nil, nil, fmt.Errorf("binding %d: %w", i+1, err)
		}
		if source != nil {
			want, err := source[i].bind(s.Ledger, e.Binding.SignedAt)
			if err != nil || want.content() != e.Binding.content() {
				return nil, nil, fmt.Errorf("source mismatch at record %d", i+1)
			}
		}
		want, err := x.record(e.Binding)
		if err != nil || nex.Hash(want) != nex.Hash(e.Node.Record) {
			return nil, nil, fmt.Errorf("binding mismatch at record %d", i+1)
		}
		x.add(e)
		nodes = append(nodes, e.Node)
	}
	if err := g.Merge(nodes); err != nil {
		return nil, nil, err
	}
	if g.Root() != root {
		return nil, nil, errors.New("history differs from retained root")
	}
	return x, g, nil
}

func snapshot(s State, g *decision.Graph) Snapshot {
	return Snapshot{Pins: Pins{Ledger: s.Ledger, Authors: []nex.Public{s.Author}, Heads: g.Heads(), Root: g.Root()}, Nodes: g.Nodes()}
}

// Verify replays from genesis. If source is non-nil, it must match every
// original input in order. Authenticate root separately even for local data.
func Verify(s State, root string, source []Event) (Snapshot, error) {
	_, g, err := s.replay(root, source)
	if err != nil {
		return Snapshot{}, err
	}
	return snapshot(s, g), nil
}

// Append verifies the existing history before signing new events. Only the
// initial import accepts an empty state and root. Repeated identical events
// keep their original signing time. A conflicting reuse of an ID fails.
func Append(s State, root string, key nex.Identity, batch []Event) (State, Snapshot, error) {
	if len(batch) == 0 || len(batch) > decision.MaxNodes {
		return State{}, Snapshot{}, errors.New("invalid batch size")
	}
	pub, err := key.Public()
	if err != nil {
		return State{}, Snapshot{}, err
	}
	var x *index
	var g *decision.Graph
	if s.Ledger == "" && len(s.Entries) == 0 && root == "" && s.Author.Signing == nil && s.Author.Encryption == nil {
		s = State{Ledger: rand.Text(), Author: pub}
		s.Ledger = nex.Hash([2]string{"instantia/ledger/v1", s.Ledger})
		x = &index{author: pub.ID(), ledger: s.Ledger, byID: make(map[string]int)}
		g, err = decision.New(s.Ledger, []nex.Public{pub})
	} else {
		x, g, err = s.replay(root, nil)
	}
	if err != nil {
		return State{}, Snapshot{}, err
	}
	if pub.ID() != x.author {
		return State{}, Snapshot{}, errors.New("unexpected signing identity")
	}
	s.Entries = slices.Clone(s.Entries)
	var added []decision.Node
	for i, e := range batch {
		b, err := e.bind(s.Ledger, time.Now().UTC().Format(time.RFC3339Nano))
		if err != nil {
			return State{}, Snapshot{}, fmt.Errorf("record %d: %w", i+1, err)
		}
		if j, exists := x.byID[b.ID]; exists {
			old := s.Entries[j].Binding
			b.SignedAt = old.SignedAt
			if old.content() != b.content() {
				return State{}, Snapshot{}, fmt.Errorf("record %d conflicts with an existing ID", i+1)
			}
			continue
		}
		r, err := x.record(b)
		if err != nil {
			return State{}, Snapshot{}, fmt.Errorf("record %d: %w", i+1, err)
		}
		node, err := decision.Sign(key, r)
		if err != nil {
			return State{}, Snapshot{}, err
		}
		entry := Entry{Binding: b, Node: node}
		x.add(entry)
		s.Entries = append(s.Entries, entry)
		added = append(added, node)
	}
	if err := g.Merge(added); err != nil {
		return State{}, Snapshot{}, err
	}
	return s, snapshot(s, g), nil
}

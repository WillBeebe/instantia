package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/instantia/history"
	"github.com/WillBeebe/nexum/v3/decision"
)

func TestRoundTrip(t *testing.T) {
	d := t.TempDir()
	path := func(name string) string { return filepath.Join(d, name) }
	key, state, dest := path("observer.key"), path("state"), path("export")
	input := `{"id":"proposal-1","kind":"proposal","scope":"example","observed_at":"2023-01-02T00:00:00Z","evidence_sha256":"` + strings.Repeat("1", 64) + `"}`
	call := func(ok bool, args ...string) report {
		t.Helper()
		var output bytes.Buffer
		err := run(args, strings.NewReader(input), &output)
		if (err == nil) != ok {
			t.Fatalf("%s: %v", args[0], err)
		}
		var r report
		if ok && args[0] != "keygen" {
			if err := json.Unmarshal(output.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	call(true, "keygen", "-key", key)
	call(false, "keygen", "-key", key)
	fi, err := os.Stat(key)
	if err != nil || fi.Mode().Perm()&0077 != 0 {
		t.Fatal("expected a private key file")
	}
	args := []string{"append", "-key", key, "-state", state, "-in", "-"}
	r := call(true, append(args, "-out", dest)...)
	if r.Nodes != 1 || r.Added != 1 || len(r.Root) != 64 {
		t.Fatal("bad summary")
	}
	call(false, args...)
	call(false, append(args, "-root", strings.Repeat("0", 64))...)
	call(true, "verify", "-state", state, "-root", r.Root, "-in", "-")
	call(false, "export", "-state", state, "-root", r.Root, "-out", dest)
	same := call(true, append(args, "-root", r.Root)...)
	if same.Root != r.Root || same.Added != 0 {
		t.Fatal("replay changed history")
	}
	input = strings.Replace(input, "proposal-1", "proposal-2", 1)
	call(false, "verify", "-state", state, "-root", r.Root, "-in", "-")
	next := call(true, append(args, "-root", r.Root)...)
	if next.Root == r.Root || next.Nodes != 2 || next.Added != 1 {
		t.Fatal("append failed")
	}
	call(false, "verify", "-state", state, "-root", r.Root)
	call(true, "export", "-state", state, "-root", next.Root, "-out", path("second"))
	var pins history.Pins
	var nodes []decision.Node
	for file, v := range map[string]any{"nodes.json": &nodes, "pins.json": &pins} {
		raw, err := os.ReadFile(filepath.Join(dest, file))
		if err != nil || json.Unmarshal(raw, v) != nil {
			t.Fatal("bad export")
		}
	}
	g, err := decision.New(pins.Ledger, pins.Authors)
	if err != nil || g.Merge(nodes) != nil || g.Root() != r.Root || pins.Root != r.Root {
		t.Fatal("first export no longer verifies")
	}
}

func TestRefuseWorktreeKey(t *testing.T) {
	d := t.TempDir()
	if err := os.Mkdir(filepath.Join(d, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"keygen", "-key", filepath.Join(d, "observer.key")}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("generated a key in a worktree")
	}
}

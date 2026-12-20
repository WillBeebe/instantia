package research

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func buildObserverForTest(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "observer")
	cmd := exec.Command("go", "build", "-mod=readonly", "-o", bin, "./cmd/instantia-history")
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build instantia-history: %v\n%s", err, out)
	}
	return bin
}

func TestGenesisSignedSequenceAndExplicitEdges(t *testing.T) {
	observer := buildObserverForTest(t)
	base := t.TempDir()
	home := filepath.Join(base, "example session")
	cfg := filepath.Join(base, "user.config")
	if err := os.WriteFile(cfg, []byte("[user]\n    name = Ambient User\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_DIR", filepath.Join(base, "unused"))
	t.Setenv("GIT_AUTHOR_NAME", "Ambient Author")

	first, err := RunGenesis(GenesisOptions{Action: "start", Dir: home, Observer: observer})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if first.Commits != 1 || first.Nodes != 3 || first.Value != 8 {
		t.Fatalf("unexpected first snapshot: %+v", first)
	}
	verified, err := RunGenesis(GenesisOptions{Action: "verify", Dir: home, Observer: observer, Root: first.Root})
	if err != nil || verified != first {
		t.Fatalf("verify first mismatch: %+v (%v)", verified, err)
	}

	obj := "Check the memory limit."
	second, err := RunGenesis(GenesisOptions{
		Action:    "record",
		Dir:       home,
		Observer:  observer,
		Root:      first.Root,
		Value:     12,
		Proposal:  "Consider a larger batch.",
		Decision:  "Try this limit.",
		Objection: &obj,
	})
	if err != nil {
		t.Fatalf("record second failed: %v", err)
	}
	if second.Commits != 2 || second.Nodes != 7 || second.Objections != 1 {
		t.Fatalf("unexpected second snapshot: %+v", second)
	}
	verified2, err := RunGenesis(GenesisOptions{Action: "verify", Dir: home, Observer: observer, Root: second.Root})
	if err != nil || verified2 != second {
		t.Fatalf("verify second mismatch: %+v (%v)", verified2, err)
	}

	version := filepath.Join(home, "versions", second.Root)
	histRaw, err := os.ReadFile(filepath.Join(version, "state", "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	var hist struct {
		Entries []struct {
			Binding struct {
				Kind          string   `json:"kind"`
				IDDigest      string   `json:"id_digest"`
				ParentDigests []string `json:"parent_digests"`
			} `json:"binding"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(histRaw, &hist); err != nil {
		t.Fatal(err)
	}
	if len(hist.Entries) != 7 {
		t.Fatalf("expected 7 entries, got %d", len(hist.Entries))
	}
	b := func(i int) (string, string, []string) {
		x := hist.Entries[i].Binding
		return x.Kind, x.IDDigest, x.ParentDigests
	}
	_, id2, _ := b(2)
	k3, id3, p3 := b(3)
	k4, id4, p4 := b(4)
	k5, id5, p5 := b(5)
	k6, _, p6 := b(6)
	if k3 != "proposal" || k4 != "objection" || k5 != "decision" || k6 != "commit" {
		t.Fatalf("unexpected kinds: %s %s %s %s", k3, k4, k5, k6)
	}
	if !equalStrings(p3, []string{id2}) || !equalStrings(p4, []string{id3}) ||
		!equalStrings(p5, []string{id3, id4}) || !equalStrings(p6, []string{id2, id5}) {
		t.Fatalf("unexpected parent edges")
	}

	expEntries, err := os.ReadDir(filepath.Join(version, "export"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range expEntries {
		raw, _ := os.ReadFile(filepath.Join(version, "export", ent.Name()))
		if bytes.Contains(raw, []byte("Check the memory limit.")) || bytes.Contains(raw, []byte("example.json")) {
			t.Fatalf("export leaked private text: %s", ent.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(base, "unused")); err == nil {
		t.Fatalf("ambient GIT_DIR was touched")
	}
	for _, name := range []string{"signer", "observer.key"} {
		st, err := os.Stat(filepath.Join(home, name))
		if err != nil || st.Mode().Perm()&0o077 != 0 {
			t.Fatalf("broad permissions on %s: %v", name, st.Mode())
		}
	}

	// Stale root and unchanged value must fail.
	if _, err := RunGenesis(GenesisOptions{Action: "verify", Dir: home, Observer: observer, Root: first.Root}); err == nil {
		t.Fatalf("expected stale verify to fail")
	}
	if _, err := RunGenesis(GenesisOptions{Action: "record", Dir: home, Observer: observer, Root: first.Root, Value: 20, Proposal: "p", Decision: "d"}); err == nil {
		t.Fatalf("expected stale record to fail")
	}
	if _, err := RunGenesis(GenesisOptions{Action: "record", Dir: home, Observer: observer, Root: second.Root, Value: 12, Proposal: "p", Decision: "d"}); err == nil {
		t.Fatalf("expected same-value record to fail")
	}

	third, err := RunGenesis(GenesisOptions{
		Action:   "record",
		Dir:      home,
		Observer: observer,
		Root:     second.Root,
		Value:    20,
		Proposal: "Consider a larger batch.",
		Decision: "Try this limit.",
	})
	if err != nil || third.Commits != 3 || third.Nodes != 10 || third.Objections != 1 {
		t.Fatalf("unexpected third snapshot: %+v (%v)", third, err)
	}
}

func TestGenesisRejectsExistingDirtyUnsignedAndTampered(t *testing.T) {
	observer := buildObserverForTest(t)
	base := t.TempDir()

	existing := filepath.Join(base, "existing")
	if err := os.Mkdir(existing, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := RunGenesis(GenesisOptions{Action: "start", Dir: existing, Observer: observer}); err == nil {
		t.Fatalf("expected start on existing dir to fail")
	}

	home := filepath.Join(base, "fresh")
	first, err := RunGenesis(GenesisOptions{Action: "start", Dir: home, Observer: observer})
	if err != nil {
		t.Fatal(err)
	}
	version := filepath.Join(home, "versions", first.Root)

	// Tampered state, export, or allowed_signers must fail verify.
	for _, target := range []string{
		filepath.Join(version, "state", "history.json"),
		filepath.Join(version, "export", "nodes.json"),
		filepath.Join(version, "export", "pins.json"),
		filepath.Join(home, "allowed_signers"),
	} {
		orig, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := RunGenesis(GenesisOptions{Action: "verify", Dir: home, Observer: observer, Root: first.Root}); err == nil {
			t.Fatalf("expected tampered %s to fail verify", filepath.Base(target))
		}
		if err := os.WriteFile(target, orig, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := RunGenesis(GenesisOptions{Action: "verify", Dir: home, Observer: observer, Root: first.Root}); err != nil {
		t.Fatalf("expected restored genesis verify to pass: %v", err)
	}

	// Dirty checkout must fail verify and record.
	exFile := filepath.Join(version, "repo", "example.json")
	origEx, _ := os.ReadFile(exFile)
	_ = os.WriteFile(exFile, []byte("uncommitted"), 0600)
	if _, err := RunGenesis(GenesisOptions{Action: "verify", Dir: home, Observer: observer, Root: first.Root}); err == nil {
		t.Fatalf("expected dirty verify to fail")
	}
	if _, err := RunGenesis(GenesisOptions{Action: "record", Dir: home, Observer: observer, Root: first.Root, Value: 9, Proposal: "p", Decision: "d"}); err == nil {
		t.Fatalf("expected dirty record to fail")
	}
	_ = os.WriteFile(exFile, origEx, 0600)

	// Unsigned Git tip must fail verify and record.
	cmd := exec.Command("git", "-c", "core.hooksPath="+os.DevNull, "commit", "--quiet", "--no-gpg-sign", "--allow-empty", "-m", "Unsigned change")
	cmd.Dir = filepath.Join(version, "repo")
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
		"HOME=" + base,
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("unsigned commit setup failed: %v (%s)", err, out)
	}
	if _, err := RunGenesis(GenesisOptions{Action: "verify", Dir: home, Observer: observer, Root: first.Root}); err == nil {
		t.Fatalf("expected unsigned commit to fail verify")
	}
}

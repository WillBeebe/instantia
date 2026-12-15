package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGenerateStaticProfile(t *testing.T) {
	dir := t.TempDir()
	workspace := filepath.Join(dir, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	// Generate the profile before the evidence arrives.
	pin := strings.Repeat("ac", 32)
	out := filepath.Join(dir, "profiles.json")
	if err := generate(workspace, pin, out); err != nil {
		t.Fatal(err)
	}
	if err := generate(workspace, strings.Repeat("b", 64), out); !os.IsExist(err) {
		t.Fatal("overwriting the operator pin should fail", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var profiles map[string]profile
	if err := json.Unmarshal(raw, &profiles); err != nil {
		t.Fatal(err)
	}
	p := profiles["instantia-gate"]
	want := []string{"/usr/bin/instantia", "gate", "-proof", "/workspace/evidence.json", "-pin", pin}
	if len(profiles) != 1 || p.Workspace != canonical || !slices.Equal(p.Command, want) ||
		p.WriteDirs == nil || len(p.WriteDirs) != 0 || p.TimeoutSeconds != 30 ||
		p.MemoryBytes != 256<<20 || p.CPUPercent != 100 {
		t.Fatalf("unexpected operator profile: %s", raw)
	}
}

func TestRejectInvalidInputs(t *testing.T) {
	dir := t.TempDir()
	workspace := filepath.Join(dir, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(workspace, alias); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "profiles.json")
	pin := strings.Repeat("a", 64)
	for _, tc := range []struct{ workspace, pin, out string }{
		{workspace, "", out},
		{workspace, pin[:63], out},
		{workspace, strings.ToUpper(pin), out},
		{workspace, "!" + pin[1:], out},
		{workspace, pin + " -extra", out},
		{"/", pin, out},
		{"relative", pin, out},
		{workspace, pin, "relative.json"},
		{workspace, pin, filepath.Join(workspace, "profile.json")},
		{workspace, pin, filepath.Join(alias, "profile.json")},
		{alias, pin, filepath.Join(workspace, "profile.json")},
	} {
		if err := generate(tc.workspace, tc.pin, tc.out); err == nil {
			t.Errorf("accepted unsafe profile: %+v", tc)
		}
	}
}

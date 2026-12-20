package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWriteDeterministicArchiveAndSymlinkRejection(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "README.md"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "bin", "tool"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}

	out := t.TempDir()
	stamp := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	d1, err := writeDeterministicArchive(filepath.Join(out, "a.tar.gz"), "instantia-v1.0.0", src, []string{"README.md", "bin"}, stamp)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := writeDeterministicArchive(filepath.Join(out, "b.tar.gz"), "instantia-v1.0.0", src, []string{"README.md", "bin"}, stamp)
	if err != nil {
		t.Fatal(err)
	}
	if d1 != d2 {
		t.Fatalf("archives not deterministic: %s != %s", d1, d2)
	}

	// Symlinks must be rejected.
	if err := os.Symlink(filepath.Join(src, "README.md"), filepath.Join(src, "bin", "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := writeDeterministicArchive(filepath.Join(out, "c.tar.gz"), "instantia-v1.0.0", src, []string{"bin"}, stamp); err == nil {
		t.Fatalf("expected symlink in archive to be rejected")
	}
}

func TestTagValidation(t *testing.T) {
	if err := buildRelease(".", "not-a-tag", filepath.Join(t.TempDir(), "out"), nil); err == nil {
		t.Fatalf("expected invalid tag to fail")
	}
}

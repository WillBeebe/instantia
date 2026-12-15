package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type reply struct {
	Result struct {
		Public  string `json:"public_key"`
		Pin     string `json:"claim_sha256"`
		Verdict string `json:"verdict"`
		Before  struct {
			Pin string `json:"claim_sha256"`
		} `json:"before"`
		After struct {
			Pin string `json:"claim_sha256"`
		} `json:"after"`
	} `json:"result"`
}

func invoke(t *testing.T, want int, args ...string) reply {
	t.Helper()
	var buf bytes.Buffer
	code, err := run(args, &buf)
	if code != want || (err != nil) != (want == 1) {
		t.Fatalf("%s: got %d (%v), expected %d", args[0], code, err, want)
	}
	var r reply
	if want != 1 {
		if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func TestThreeRoleCLI(t *testing.T) {
	for _, seed := range []string{"", "2024-03-01T12:30:00+01:00"} {
		d := t.TempDir()
		path := func(name string) string { return filepath.Join(d, name) }
		keys := map[string]string{}
		for _, id := range []string{"owner", "worker", "reviewer"} {
			keys[id] = invoke(t, 0, "keygen", "-key", path(id)).Result.Public
			invoke(t, 1, "keygen", "-key", path(id))
		}
		args := []string{"open", "-key", path("owner"), "-challenger", keys["worker"], "-reviewer", keys["reviewer"], "-revision", "before", "-out", path("claim")}
		if seed != "" {
			args = append(args, "-seed", seed)
			invoke(t, 0, "explore", "-revision", "before", "-seed", seed)
		}
		pin := invoke(t, 0, args...).Result.Pin
		invoke(t, 1, "challenge", "-claim", path("claim"), "-pin", pin, "-key", path("owner"), "-out", path("challenge"))
		invoke(t, 0, "challenge", "-claim", path("claim"), "-pin", pin, "-key", path("worker"), "-out", path("challenge"))
		invoke(t, 0, "replay", "-challenge", path("challenge"), "-pin", pin, "-key", path("reviewer"), "-out", path("proof"))
		invoke(t, 0, "verify", "-proof", path("proof"), "-pin", pin)
		invoke(t, 2, "gate", "-proof", path("proof"), "-pin", pin)
		invoke(t, 2, "regress", "-proof", path("proof"), "-pin", pin, "-revision", "before")
		invoke(t, 0, "regress", "-proof", path("proof"), "-pin", pin, "-revision", "after")
		if err := os.Chmod(path("worker"), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := readKey(path("worker")); err == nil {
			t.Fatal("accepted group-readable private file")
		}
	}
}
func TestDrillAndReceiptCLI(t *testing.T) {
	d := filepath.Join(t.TempDir(), "drill")
	s := invoke(t, 0, "drill", "-out", d)
	invoke(t, 1, "drill", "-out", d)
	proof := filepath.Join(d, "evidence.json")
	after := filepath.Join(d, "fixed.json")
	invoke(t, 0, "gate", "-proof", after, "-pin", s.Result.After.Pin)
	invoke(t, 1, "gate", "-proof", proof, "-pin", s.Result.After.Pin)
	args := []string{"-pins", filepath.Join(d, "pins.json"), "-delivery", filepath.Join(d, "delivery.json"), "-proof", proof}
	invoke(t, 0, append([]string{"receipt"}, args...)...)
	invoke(t, 0, append([]string{"prepare", "-call", "example", "-out", filepath.Join(d, "request2")}, args...)...)
	args[len(args)-1] = after
	invoke(t, 1, append([]string{"receipt"}, args...)...)
}

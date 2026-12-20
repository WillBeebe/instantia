package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstantiaResearchFieldAndNectereChecks(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "instantia-research")
	build := exec.Command("go", "build", "-mod=readonly", "-o", bin, ".")
	build.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build instantia-research: %v\n%s", err, out)
	}

	// field extraction
	cmd := exec.Command(bin, "field", "result.public_key")
	cmd.Stdin = strings.NewReader(`{"result":{"public_key":"abc123"}}`)
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "abc123" {
		t.Fatalf("field extraction failed: out=%q err=%v", out, err)
	}

	// check-nectere aggregate (ok and bad)
	aggOK := exec.Command(bin, "check-nectere", "aggregate")
	aggOK.Stdin = strings.NewReader(`{"status":"ok","result":{"aggregate":{"weighted_mean_exact_ratio":"1/2"}}}`)
	if out, err := aggOK.CombinedOutput(); err != nil || !bytes.Contains(out, []byte("1/2")) {
		t.Fatalf("check-nectere aggregate ok failed: out=%q err=%v", out, err)
	}
	aggBad := exec.Command(bin, "check-nectere", "aggregate")
	aggBad.Stdin = strings.NewReader(`{"status":"ok","result":{"aggregate":{"weighted_mean_exact_ratio":"1/4"}}}`)
	if err := aggBad.Run(); err == nil {
		t.Fatalf("expected bad aggregate ratio to fail")
	}

	// check-nectere recheck (ok and bad)
	recOK := exec.Command(bin, "check-nectere", "recheck")
	recOK.Stdin = strings.NewReader(`{"status":"ok","result":{"items":[{"claim_id":"failure-rate","status":"planned"},{"claim_id":"release","status":"planned"}]}}`)
	if out, err := recOK.CombinedOutput(); err != nil || !bytes.Contains(out, []byte("failure rate")) {
		t.Fatalf("check-nectere recheck ok failed: out=%q err=%v", out, err)
	}
	recBad := exec.Command(bin, "check-nectere", "recheck")
	recBad.Stdin = strings.NewReader(`{"status":"ok","result":{"items":[{"claim_id":"other","status":"planned"}]}}`)
	if err := recBad.Run(); err == nil {
		t.Fatalf("expected unexpected recheck plan to fail")
	}
}

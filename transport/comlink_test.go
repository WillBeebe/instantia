package transport_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/WillBeebe/instantia/transport"
	"github.com/WillBeebe/nexum/v3/nex"
)

const comlinkRevision = "29346babf6836639e0b0d0892b425b7b12fd64bb"

// TestComlinkInterop runs only with a trusted local repository and cached Go
// dependencies. Copy a pinned revision into a temporary directory so neither
// module needs to import the other's internal packages or change go.mod.
func TestComlinkInterop(t *testing.T) {
	repo := os.Getenv("INSTANTIA_COMLINK_CHECKOUT")
	if repo == "" {
		t.Skip("set INSTANTIA_COMLINK_CHECKOUT to run with a local Comlink repository")
	}
	dir := t.TempDir()
	archive := filepath.Join(dir, "source.tar")
	if out, err := exec.Command("git", "-C", repo, "archive", "-o", archive, comlinkRevision).CombinedOutput(); err != nil {
		t.Fatalf("export Comlink: %v\n%s", err, out)
	}
	if out, err := exec.Command("tar", "-xf", archive, "-C", dir).CombinedOutput(); err != nil {
		t.Fatalf("extract Comlink: %v\n%s", err, out)
	}
	source, err := os.ReadFile("testdata/interop_test.go")
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "internal", "nexumtools")
	if err := os.WriteFile(filepath.Join(target, "instantia_test.go"), source, 0600); err != nil {
		t.Fatal(err)
	}
	pins, proof, b := sample(t)
	request, err := transport.Prepare("test-call", pins, proof, b)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "instantia.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-mod=readonly", "-count=1", "-run", "^TestInstantiaInterop$", "./internal/nexumtools")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Comlink interoperability: %v\n%s", err, out)
	}

	received, err := os.ReadFile(filepath.Join(target, "received.json"))
	if err != nil {
		t.Fatal(err)
	}
	var h nex.TaskHandoffV3
	if err := json.Unmarshal(received, &h); err != nil {
		t.Fatal(err)
	}
	report, err := transport.VerifyReceived(pins, h, b)
	if err != nil || report.FidesReceiptRoot != proof.Standing.ReceiptSetRoot {
		t.Fatalf("received handoff failed independent replay: %v", err)
	}
}

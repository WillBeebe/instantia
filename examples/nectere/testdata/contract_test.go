// This test runs in an isolated archive of the public Nectere module, where
// the profile loader and DAG parser are internal packages.
package contract

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/WillBeebe/nectere/internal/leaseworker"
	"github.com/WillBeebe/nectere/internal/schema"
)

func TestInstantiaGate(t *testing.T) {
	path := os.Getenv("TEST_PIPELINE")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := schema.ParseAndValidate(body, path)
	if err != nil {
		t.Fatal(err)
	}
	node := plan.NodesByID["verify"]
	if len(plan.NodesByID) != 1 || plan.Pipeline.Coordinator.IsEnabled() ||
		node.LeaseWorker != "instantia-gate" || node.MaxRetries != 0 ||
		node.TimeoutSeconds != 30 || node.OnFailure != schema.OnFailureFailFast {
		t.Fatalf("unexpected pipeline: %+v", plan.Pipeline)
	}
	workspace, err := filepath.EvalSymlinks(os.Getenv("TEST_WORKSPACE"))
	if err != nil {
		t.Fatal(err)
	}
	spec, resolved, err := leaseworker.Resolve(node.LeaseWorker, []string{workspace})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/usr/bin/instantia", "gate", "-proof", "/workspace/evidence.json", "-pin", os.Getenv("TEST_PIN")}
	if resolved != workspace || !slices.Equal(spec.Command, want) || len(spec.WriteDirs) != 0 ||
		spec.MemoryBytes != 256<<20 || spec.CPUPercent != 100 || spec.TimeoutSeconds != 30 {
		t.Fatalf("unexpected worker permissions or command: %+v", spec)
	}
	if _, _, err := leaseworker.Resolve(node.LeaseWorker, []string{t.TempDir()}); err == nil {
		t.Fatal("worker accepted a different workspace")
	}
}

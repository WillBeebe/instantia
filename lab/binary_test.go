package lab

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/WillBeebe/instantia"
	"github.com/WillBeebe/instantia/calendar"
	"github.com/WillBeebe/instantia/forma"
)

// This optional check executes only locally compiled, embedded fixture code.
// A report can cause a digest check to fail. It cannot supply code, compiler
// flags, a program path, test inputs or expected answers.
func TestCompiledCalendar(t *testing.T) {
	reportPath := os.Getenv("INSTANTIA_BUILD_REPORT")
	if reportPath == "" {
		t.Skip("pass the JSON output from a local drill -build")
	}
	raw, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	var output struct {
		Result Report `json:"result"`
	}
	if err := json.Unmarshal(raw, &output); err != nil {
		t.Fatal(err)
	}
	drill := output.Result
	rep := drill.Reproduction
	if !rep.Casus.Accepted || rep.RecipeSHA256 == "" || rep.ClaimSHA256 != drill.Before.ClaimSHA256 || rep.CandidateSHA256 != rep.Casus.Observations.ReceivedSHA256 {
		t.Fatal("expected a completed build and recovery drill")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	search, err := calendar.Explore("before", "2024-03-01T12:30:00+01:00")
	if err != nil {
		t.Fatal(err)
	}
	for _, revision := range []string{"before", "after"} {
		t.Run(revision, func(t *testing.T) {
			r, src, err := calendar.Resolve(revision)
			if err != nil {
				t.Fatal(err)
			}
			expected := drill.Before
			if revision == "after" {
				expected = drill.After
			}
			if r.Plan.CandidateSHA256 != expected.CandidateSHA256 {
				t.Fatal("different embedded source")
			}
			recipe, err := forma.Plan(ctx, src)
			if err != nil {
				t.Fatal(err)
			}
			if revision == "before" && (forma.SHA256(recipe) != rep.RecipeSHA256 || forma.SHA256(src) != rep.SourceSHA256) {
				t.Fatal("source or recipe mismatch")
			}
			compiled, err := forma.Build(ctx, src, recipe)
			if err != nil {
				t.Fatal(err)
			}
			digest := instantia.SHA256(compiled)
			if revision == "before" && digest != rep.CandidateSHA256 {
				t.Fatal("binary differs from the artifact verified by Speculum witness")
			}
			t.Logf("verified local build %s", digest)
			if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
				t.Log("Linux/amd64 binary verified by hash only on this host")
				return
			}
			dir := t.TempDir()
			exe := filepath.Join(dir, "calendar")
			if err := os.WriteFile(exe, compiled, 0700); err != nil {
				t.Fatal(err)
			}
			for suite, cases := range [][]instantia.Case{r.Plan.Cases, search.Plan.Cases} {
				failures := 0
				for _, c := range cases {
					want, err := r.Evaluate(c.Input)
					if err != nil {
						t.Fatal(err)
					}
					cmd := exec.CommandContext(ctx, exe, c.Input)
					cmd.Dir = dir
					cmd.Env = []string{"TZ=UTC"}
					got, err := cmd.Output()
					if err != nil || string(got) != want+"\n" {
						t.Fatalf("compiled result differs from replay for %s: %q %v", c.Input, got, err)
					}
					if want != c.Expected {
						failures++
					}
				}
				wantFailures := 0
				if revision == "before" {
					wantFailures = []int{drill.Before.Failures, search.Failures}[suite]
				}
				if failures != wantFailures {
					t.Fatalf("expected %d failures, got %d", wantFailures, failures)
				}
				t.Logf("%d failures across %d inputs", failures, len(cases))
			}
		})
	}
}

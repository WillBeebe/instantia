package research

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func syntheticReplyExamples() []Episode {
	labels := [4]string{"probe", "assent", "challenge", "assent"}
	rows := make([]Episode, 100)
	for i := 0; i < 100; i++ {
		tok := "done"
		if i%2 == 0 {
			tok = "risk"
		}
		rows[i] = Episode{
			ID:          fmt.Sprintf("sample-%d", i),
			Group:       fmt.Sprintf("thread-%d", i/2),
			Fingerprint: fmt.Sprintf("text-%d", i),
			Label:       labels[i%4],
			Prefix:      [][]string{{"short", tok}},
			Links:       []string{},
		}
	}
	return rows
}

func TestTrainThreadAndDuplicateIsolation(t *testing.T) {
	rows := syntheticReplyExamples()
	rows[0].AlsoIn = []string{rows[7].Group}
	rows[7].Fingerprint = rows[13].Fingerprint

	bins, groups, err := Split(rows)
	if err != nil {
		t.Fatal(err)
	}
	if groups[0] != groups[12] {
		t.Fatalf("expected connected groups[0]==groups[12], got %q vs %q", groups[0], groups[12])
	}
	all := append(append(append([]int(nil), bins[0]...), bins[1]...), bins[2]...)
	sort.Ints(all)
	if len(all) != len(rows) {
		t.Fatalf("split dropped rows: %d != %d", len(all), len(rows))
	}
	for i, v := range all {
		if i != v {
			t.Fatalf("missing index %d in split", i)
		}
	}
	for _, pair := range [][2]int{{0, 1}, {0, 2}, {1, 2}} {
		seen := make(map[string]bool)
		for _, idx := range bins[pair[0]] {
			seen[groups[idx]] = true
		}
		for _, idx := range bins[pair[1]] {
			if seen[groups[idx]] {
				t.Fatalf("group %q bridged bins %v", groups[idx], pair)
			}
		}
	}
	if _, _, err := Split(rows[:4]); err == nil {
		t.Fatalf("expected tiny dataset split to fail")
	}
}

func TestTrainTiesAndBootstrap(t *testing.T) {
	y := []float64{0, 1, 0, 1}
	constant := []float64{0.5, 0.5, 0.5, 0.5}
	sConst := Scores(y, constant)
	if !floatClose(sConst.Brier, 0.25) || !floatClose(sConst.AUROC, 0.5) || !floatClose(sConst.AveragePrecision, 0.5) {
		t.Fatalf("unexpected constant scores: %+v", sConst)
	}
	sPerfect := Scores(y, y)
	if !floatClose(sPerfect.Brier, 0) || !floatClose(sPerfect.AUROC, 1) || !floatClose(sPerfect.AveragePrecision, 1) {
		t.Fatalf("unexpected perfect scores: %+v", sPerfect)
	}
	cmp := Compare(y, y, constant, []string{"a", "a", "b", "c"})
	if !floatClose(cmp.Interval95[0], 0.25) || !floatClose(cmp.Interval95[1], 0.25) {
		t.Fatalf("unexpected bootstrap interval: %+v", cmp)
	}
}

func TestEncryptedNeuralTrainingAndIndependentReplay(t *testing.T) {
	dir := t.TempDir()
	key := bytes.Repeat([]byte("k"), 32)
	if err := Seal(filepath.Join(dir, "episodes.enc"), key, "episodes", syntheticReplyExamples()); err != nil {
		t.Fatal(err)
	}
	metrics, err := RunTrain(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	if !(metrics.Models["neural"].Brier < metrics.Models["prior"].Brier) {
		t.Fatalf("expected neural Brier (%v) < prior Brier (%v)", metrics.Models["neural"].Brier, metrics.Models["prior"].Brier)
	}
	replayed, ids, err := Replay(dir, key)
	if err != nil {
		t.Fatalf("replay failed: %v", err)
	}
	if len(ids) != metrics.Test || replayed.Test != metrics.Test {
		t.Fatalf("replayed test count mismatch: %d vs %d", len(ids), metrics.Test)
	}
	pRisk, err := Predict(dir, key, [][]string{{"short", "risk"}})
	if err != nil {
		t.Fatal(err)
	}
	pDone, err := Predict(dir, key, [][]string{{"short", "done"}})
	if err != nil {
		t.Fatal(err)
	}
	if !(pRisk["neural"] > pDone["neural"]) {
		t.Fatalf("expected risk prob (%v) > done prob (%v)", pRisk["neural"], pDone["neural"])
	}

	// Tampering with metrics.json must fail Replay.
	mod := metrics.Models["neural"]
	mod.Brier = 0.999
	metrics.Models["neural"] = mod
	raw, _ := json.Marshal(metrics)
	if err := os.WriteFile(filepath.Join(dir, "metrics.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Replay(dir, key); err == nil {
		t.Fatalf("expected tampered metrics.json to fail Replay")
	}
}

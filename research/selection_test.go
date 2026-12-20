package research

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func utcChangesDate(t *testing.T, stamp string) bool {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		t.Fatal(err)
	}
	return parsed.UTC().Format("2006-01-02") != parsed.Format("2006-01-02")
}

func TestSelectionSplitsFeaturesAndCounterfactuals(t *testing.T) {
	raw, err := InvokeSamplesGenerator("..", "samples", nil)
	if err != nil {
		t.Fatal(err)
	}
	var ds SelectionDataset
	if err := json.Unmarshal(raw, &ds); err != nil {
		t.Fatal(err)
	}
	if len(ds.Train) != 16384 || len(ds.Test) != 2048 {
		t.Fatalf("unexpected dataset sizes: train=%d test=%d", len(ds.Train), len(ds.Test))
	}

	trainSet := make(map[string]bool, len(ds.Train))
	trainDates := make(map[string]bool)
	trainOffsets := make(map[string]bool)
	for _, row := range ds.Train {
		if trainSet[row.Input] {
			t.Fatalf("duplicate train input %s", row.Input)
		}
		trainSet[row.Input] = true
		trainDates[row.Input[:10]] = true
		trainOffsets[row.Input[len(row.Input)-5:]] = true
		wantLabel := 0
		if utcChangesDate(t, row.Input) {
			wantLabel = 1
		}
		if row.Label != wantLabel {
			t.Fatalf("label mismatch for %s: got %d want %d", row.Input, row.Label, wantLabel)
		}
	}
	testSet := make(map[string]bool, 2048*8)
	for _, slate := range ds.Test {
		if len(slate) != 8 {
			t.Fatalf("expected slate width 8, got %d", len(slate))
		}
		for _, stamp := range slate {
			if trainSet[stamp] || testSet[stamp] {
				t.Fatalf("overlapping or duplicate test stamp %s", stamp)
			}
			testSet[stamp] = true
			if trainDates[stamp[:10]] {
				t.Fatalf("date overlap %s", stamp[:10])
			}
			if trainOffsets[stamp[len(stamp)-5:]] {
				t.Fatalf("offset overlap %s", stamp[len(stamp)-5:])
			}
		}
	}

	f1, err := SelectionFeatures("2030-01-01T06:00:00-06:00")
	if err != nil || f1 != [2]float64{-0.5, -0.5} {
		t.Fatalf("unexpected features f1: %v (%v)", f1, err)
	}
	f2, err := SelectionFeatures("2000-02-29T06:00:00-06:00")
	if err != nil || f2 != [2]float64{-0.5, -0.5} {
		t.Fatalf("unexpected features f2: %v (%v)", f2, err)
	}
	f3, err := SelectionFeatures("2030-01-01T00:00:00+00:30")
	if err != nil || !floatClose(f3[0], -1.0) || !floatClose(f3[1], 1.0/24.0) {
		t.Fatalf("unexpected features f3: %v (%v)", f3, err)
	}

	// Independent counterfactual check with a deterministic pick vector.
	picks := make([]int, len(ds.Test))
	for i := range picks {
		picks[i] = i % 8
	}
	scoreRaw, err := InvokeSamplesGenerator("..", "score", picks)
	if err != nil {
		t.Fatal(err)
	}
	var rep SelectionReport
	if err := json.Unmarshal(scoreRaw, &rep); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{"mlx": 0, "midnight": 0, "direction": 0, "oracle": 0}
	failures := 0
	for n, row := range ds.Test {
		bestMid, midIdx := 86401, 0
		bestDir, dirIdx := 86401, 0
		anyFail := false
		var y [8]int
		for i, stamp := range row {
			parsed, _ := time.Parse(time.RFC3339, stamp)
			_, off := parsed.Zone()
			sec := parsed.Hour()*3600 + parsed.Minute()*60 + parsed.Second()
			mid := min(sec, 86400-sec)
			if mid < bestMid {
				bestMid, midIdx = mid, i
			}
			dir := sec
			if off <= 0 {
				dir = 86400 - sec
			}
			if dir < bestDir {
				bestDir, dirIdx = dir, i
			}
			if utcChangesDate(t, stamp) {
				y[i] = 1
				failures++
				anyFail = true
			}
		}
		counts["mlx"] += y[picks[n]]
		counts["midnight"] += y[midIdx]
		counts["direction"] += y[dirIdx]
		if anyFail {
			counts["oracle"]++
		}
	}
	if rep.BeforeFailures != failures || rep.AfterFailures != 0 || rep.Findable != counts["oracle"] {
		t.Fatalf("counterfactual mismatch: %+v vs failures=%d oracle=%d", rep, failures, counts["oracle"])
	}
	for name, expected := range counts {
		sc := rep.Scores[name]
		if sc.BeforeHits != expected || sc.AfterHits != 0 || sc.ModelOnly-sc.PolicyOnly != counts["mlx"]-expected {
			t.Fatalf("score mismatch for %s: got %+v want hits=%d", name, sc, expected)
		}
	}

	// Invalid pick counts/indices must be rejected by instantia-samples score.
	for _, bad := range [][]int{
		make([]int, len(ds.Test)-1),
		make([]int, len(ds.Test)+1),
		append([]int{-1}, make([]int, len(ds.Test)-1)...),
		append([]int{8}, make([]int, len(ds.Test)-1)...),
	} {
		if _, err := InvokeSamplesGenerator("..", "score", bad); err == nil {
			t.Fatalf("expected invalid score choices (len=%d) to fail", len(bad))
		}
	}
}

func TestSelectionPureGoNeuralExperimentSaveAndRank(t *testing.T) {
	dir := t.TempDir()
	weightsPath := filepath.Join(dir, "synthetic.json")

	rep, err := RunSelectionExperiment("..", weightsPath)
	if err != nil {
		t.Fatalf("RunSelectionExperiment failed: %v", err)
	}
	fi, err := os.Stat(weightsPath)
	if err != nil || fi.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 weights file, got %v (%v)", fi.Mode(), err)
	}

	model, err := LoadSelectionModel(weightsPath)
	if err != nil {
		t.Fatalf("LoadSelectionModel failed: %v", err)
	}
	if err := SaveSelectionModel(weightsPath, model); err == nil {
		t.Fatalf("expected SaveSelectionModel overwrite to fail")
	}

	raw, err := InvokeSamplesGenerator("..", "samples", nil)
	if err != nil {
		t.Fatal(err)
	}
	var ds SelectionDataset
	if err := json.Unmarshal(raw, &ds); err != nil {
		t.Fatal(err)
	}
	picks, err := model.PickSlates(ds.Test)
	if err != nil {
		t.Fatal(err)
	}
	pickBytes := make([]byte, len(picks))
	for i, c := range picks {
		pickBytes[i] = byte(c)
	}
	sum := sha256.Sum256(pickBytes)
	if hex.EncodeToString(sum[:]) != rep.PickSHA256 {
		t.Fatalf("pick_sha256 mismatch after reload")
	}

	// Pure Go neural selector must beat both midnight and direction heuristics,
	// approaching or matching the 1,832/2,048 oracle ceiling, with zero false hits on after.
	if !(rep.Scores["mlx"].BeforeHits > rep.Scores["direction"].BeforeHits) {
		t.Fatalf("expected neural hits (%d) > direction hits (%d)", rep.Scores["mlx"].BeforeHits, rep.Scores["direction"].BeforeHits)
	}
	if rep.Scores["mlx"].BeforeHits > rep.Findable || rep.Scores["mlx"].AfterHits != 0 {
		t.Fatalf("unexpected hit counts: %+v findable=%d", rep.Scores["mlx"], rep.Findable)
	}
	wantUniform := float64(rep.BeforeFailures) / float64(rep.Slates*rep.Width)
	if !floatClose(rep.UniformExpectedTop1["before"], wantUniform) {
		t.Fatalf("unexpected uniform expectation: %v vs %v", rep.UniformExpectedTop1["before"], wantUniform)
	}

	// Rank recommends index 1 for the crossing-midnight input.
	row := []string{"2030-01-01T12:00:00Z", "2030-01-01T00:01:00+08:00"}
	rowJSON, _ := json.Marshal(row)
	idx, err := RankSelection(weightsPath, bytes.NewReader(rowJSON))
	if err != nil || idx != 1 {
		t.Fatalf("expected rank index 1, got %d (%v)", idx, err)
	}

	// Reject malformed rank inputs.
	tooMany := make([]string, 66)
	for i := range tooMany {
		tooMany[i] = row[i%2]
	}
	tooManyJSON, _ := json.Marshal(tooMany)
	for _, bad := range [][]byte{
		[]byte("[]"),
		[]byte("{}"),
		[]byte("[null]"),
		[]byte(`["2030-02-31T12:00:00Z"]`),
		[]byte(`["2030-01-01T00:00:00"]`),
		[]byte(`["2030-01-01T00:00:00+08:99"]`),
		tooManyJSON,
		append(bytes.Repeat([]byte(" "), SelectionInputLimit), []byte("[]")...),
	} {
		if _, err := RankSelection(weightsPath, bytes.NewReader(bad)); err == nil {
			t.Fatalf("expected invalid rank input %q to fail", string(bad[:min(40, len(bad))]))
		}
	}

	// Reject malformed weight files.
	goodDoc := map[string]any{"schema": SelectionSchema, "weights": model.Flatten()}
	badDocs := []string{
		`{"schema":"unknown","weights":` + mustJSON(t, model.Flatten()) + `}`,
		`{"schema":"` + SelectionSchema + `","weights":[0]}`,
		`{"schema":"` + SelectionSchema + `","weights":` + mustJSON(t, make([]bool, 65)) + `}`,
		`{"schema":"` + SelectionSchema + `","weights":` + mustJSON(t, model.Flatten()) + `,"extra":"field"}`,
		`{"schema":"` + SelectionSchema + `","schema":"` + SelectionSchema + `","weights":` + mustJSON(t, model.Flatten()) + `}`,
	}
	_ = goodDoc
	for i, bad := range badDocs {
		p := filepath.Join(dir, "bad-"+string(rune('a'+i))+".json")
		_ = os.WriteFile(p, []byte(bad), 0600)
		if _, err := LoadSelectionModel(p); err == nil {
			t.Fatalf("expected malformed model %d to fail", i)
		}
	}
	if _, err := UnflattenSelectionModel(append([]float64{math.Inf(1)}, make([]float64, 64)...)); err == nil {
		t.Fatalf("expected Inf weight to fail")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

package research

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	researchfari "github.com/WillBeebe/instantia/fari5wave4/research"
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

func TestEncodeFiveBlockPrefixAndFailClosedParity(t *testing.T) {
	p4 := [][]string{{"hold"}, {"risk"}, {"short"}, {"done"}}
	p5 := [][]string{{"hold", "numbers"}, {"risk"}, {"short"}, {"done"}, {"code"}}
	p6 := [][]string{{"conditional"}, {"hold", "numbers"}, {"risk"}, {"short"}, {"done"}, {"code"}}

	for name, p := range map[string][][]string{"4-block": p4, "5-block": p5, "6-block": p6} {
		got := Encode(p)
		want := researchfari.EncodePrefix(p)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Encode(%s) mismatch: got=%v want=%v", name, got, want)
		}
	}
	// Verify blocks 4 & 5 (cur_n=3 -> slot 1, cur_n=4 -> slot 2) receive 0.5 weight rather than being dropped:
	if got := Encode(p5)[1*23+vocabIndex["risk"]]; !floatClose(got, 0.5) {
		t.Fatalf("expected 5-block slot 1 'risk' weight 0.5, got %v", got)
	}
	if got := Encode(p5)[2*23+vocabIndex["hold"]]; !floatClose(got, 0.5) {
		t.Fatalf("expected 5-block slot 2 'hold' weight 0.5, got %v", got)
	}
	if got := Encode(p5)[2*23+vocabIndex["numbers"]]; !floatClose(got, 0.5) {
		t.Fatalf("expected 5-block slot 2 'numbers' weight 0.5, got %v", got)
	}
	// Oversized (>64 tokens) and invalid-UTF-8/over-64B unknown tokens must not zero valid tokens:
	huge := make([][]string, 1)
	huge[0] = append([]string{string([]byte{0xff, 0xfe}), strings.Repeat("x", 65), "risk"}, make([]string, 70)...)
	for i := 3; i < len(huge[0]); i++ {
		huge[0][i] = "done"
	}
	gotHuge := Encode(huge)
	if !floatClose(gotHuge[vocabIndex["risk"]], 1.0) || !floatClose(gotHuge[vocabIndex["done"]], 70.0) {
		t.Fatalf("Encode oversized/invalid-utf8 mismatch: risk=%v done=%v", gotHuge[vocabIndex["risk"]], gotHuge[vocabIndex["done"]])
	}
	// Fail-closed panic on NaN/mismatched Scores and invalid meanBrier index/NaN chunks (no silent 0):
	assertPanics := func(label string, fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Fatalf("%s: expected fail-closed panic, returned without error", label)
			}
		}()
		fn()
	}
	assertPanics("Scores mismatched len", func() { Scores([]float64{0, 1}, []float64{0.5}) })
	assertPanics("Scores >4096 elements", func() {
		Scores(make([]float64, 4097), make([]float64, 4097))
	})
	if sNaN := Scores([]float64{0, 1}, []float64{math.NaN(), 0.5}); !math.IsNaN(sNaN.Brier) {
		t.Fatalf("expected Brier NaN propagation on NaN input, got %+v", sNaN)
	}
	yChunk := make([]float64, 4100)
	predChunk := make([]float64, 4100)
	idxsChunk := make([]int, 4100)
	for i := range idxsChunk {
		idxsChunk[i] = i
		predChunk[i] = 0.5
	}
	if mb := meanBrier(yChunk, predChunk, idxsChunk); !floatClose(mb, 0.25) {
		t.Fatalf("meanBrier(4100) = %v, want 0.25", mb)
	}
	predChunk[4098] = math.NaN()
	if mbNaN := meanBrier(yChunk, predChunk, idxsChunk); !math.IsNaN(mbNaN) {
		t.Fatalf("meanBrier(4100 with NaN) = %v, want NaN", mbNaN)
	}
}

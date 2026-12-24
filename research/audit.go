package research

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	researchfari "github.com/WillBeebe/instantia/fari5wave4/research"
	"github.com/WillBeebe/instantia/research/internal/policy"
)

var errReplayMismatch = errors.New("evaluation does not replay")

func floatClose(a, b float64) bool { return researchfari.FloatClose(a, b) }

func scoresClose(a, b ModelScores) bool {
	return researchfari.ScoresClose(
		researchfari.ScoresOut{Brier: a.Brier, Auroc: a.AUROC, AveragePrecision: a.AveragePrecision},
		researchfari.ScoresOut{Brier: b.Brier, Auroc: b.AUROC, AveragePrecision: b.AveragePrecision},
	)
}

// Replay recomputes every held-out prediction, metric, and bootstrap interval from
// sealed episodes.enc, model.enc, heldout.enc, and metrics.json.
func Replay(dir string, key []byte) (TrainMetrics, []string, error) {
	rows, err := Unseal[Episode](filepath.Join(dir, "episodes.enc"), key, "episodes")
	if err != nil {
		return TrainMetrics{}, nil, err
	}
	models, err := Unseal[SealedReplyModel](filepath.Join(dir, "model.enc"), key, "model")
	if err != nil {
		return TrainMetrics{}, nil, err
	}
	held, err := Unseal[HeldoutPrediction](filepath.Join(dir, "heldout.enc"), key, "heldout")
	if err != nil {
		return TrainMetrics{}, nil, err
	}
	if len(models) != 1 || models[0].Version != 1 || !equalStrings(models[0].Vocab, Vocab) {
		return TrainMetrics{}, nil, errReplayMismatch
	}
	model := models[0]
	bins, groups, err := Split(rows)
	if err != nil {
		return TrainMetrics{}, nil, err
	}
	trainIdx, validIdx, testIdx := bins[0], bins[1], bins[2]
	if len(held) != len(testIdx) {
		return TrainMetrics{}, nil, errReplayMismatch
	}

	xs := make([][]float64, len(rows))
	y := make([]float64, len(rows))
	for i, r := range rows {
		xs[i] = Encode(r.Prefix)
		if r.Label != "assent" {
			y[i] = 1
		}
	}
	var priorVal float64
	for _, i := range trainIdx {
		priorVal += y[i]
	}
	priorVal /= float64(len(trainIdx))
	if !floatClose(model.Prior, priorVal) {
		return TrainMetrics{}, nil, errReplayMismatch
	}

	priorAll := make([]float64, len(y))
	for i := range priorAll {
		priorAll[i] = priorVal
	}
	predictions := map[string][]float64{"prior": priorAll}
	for _, name := range []string{"linear", "neural"} {
		params, ok := model.Parameters[name]
		if !ok {
			return TrainMetrics{}, nil, errReplayMismatch
		}
		predictions[name] = Infer(params, xs)
	}

	ids := make([]string, len(held))
	for n, idx := range testIdx {
		h := held[n]
		if h.ID != rows[idx].ID || h.Observed != rows[idx].Label || len(h.Predictions) != len(predictions) {
			return TrainMetrics{}, nil, errReplayMismatch
		}
		for name, vec := range predictions {
			got, ok := h.Predictions[name]
			if !ok || !floatClose(got, vec[idx]) {
				return TrainMetrics{}, nil, errReplayMismatch
			}
		}
		ids[n] = h.ID
	}

	validation := make(map[string]float64, len(predictions))
	for name, vec := range predictions {
		validation[name] = meanBrier(y, vec, validIdx)
	}
	baseline := "prior"
	if validation["linear"] <= validation["prior"] {
		baseline = "linear"
	}

	testY := gather(y, testIdx)
	scoreMap := make(map[string]ModelScores, len(predictions))
	for name, vec := range predictions {
		scoreMap[name] = Scores(testY, gather(vec, testIdx))
	}
	comparison := Compare(
		testY,
		gather(predictions["neural"], testIdx),
		gather(predictions[baseline], testIdx),
		gather(groups, testIdx),
	)

	rawReport, err := os.ReadFile(filepath.Join(dir, "metrics.json"))
	if err != nil {
		return TrainMetrics{}, nil, err
	}
	var report TrainMetrics
	if err := json.Unmarshal(rawReport, &report); err != nil {
		return TrainMetrics{}, nil, errReplayMismatch
	}

	testGroupSet := make(map[string]struct{})
	testChallenges, testProbes := 0, 0
	for _, i := range testIdx {
		testGroupSet[groups[i]] = struct{}{}
		switch rows[i].Label {
		case "challenge":
			testChallenges++
		case "probe":
			testProbes++
		}
	}

	expected := TrainMetrics{
		Train:                        len(trainIdx),
		Validation:                   len(validIdx),
		Test:                         len(testIdx),
		TestGroups:                   len(testGroupSet),
		TestChallenges:               testChallenges,
		TestProbes:                   testProbes,
		BaselineSelectedOnValidation: baseline,
		ValidationBrier:              validation,
		BrierImprovement:             comparison,
		Models:                       scoreMap,
	}

	if ok, _ := researchfari.TryAuditHeaderMatches(
		int64(report.Train), int64(report.Validation), int64(report.Test), int64(report.TestGroups), int64(report.TestChallenges), int64(report.TestProbes), report.BaselineSelectedOnValidation,
		int64(expected.Train), int64(expected.Validation), int64(expected.Test), int64(expected.TestGroups), int64(expected.TestChallenges), int64(expected.TestProbes), expected.BaselineSelectedOnValidation,
	); !ok {
		return TrainMetrics{}, nil, errReplayMismatch
	}
	if len(report.ValidationBrier) != len(expected.ValidationBrier) {
		return TrainMetrics{}, nil, errReplayMismatch
	}
	for k, v := range expected.ValidationBrier {
		if rv, ok := report.ValidationBrier[k]; !ok || !floatClose(rv, v) {
			return TrainMetrics{}, nil, errReplayMismatch
		}
	}
	if len(report.Models) != len(expected.Models) {
		return TrainMetrics{}, nil, errReplayMismatch
	}
	for k, v := range expected.Models {
		if rv, ok := report.Models[k]; !ok || !scoresClose(rv, v) {
			return TrainMetrics{}, nil, errReplayMismatch
		}
	}
	if !floatClose(report.BrierImprovement.Gain, expected.BrierImprovement.Gain) ||
		!floatClose(report.BrierImprovement.Interval95[0], expected.BrierImprovement.Interval95[0]) ||
		!floatClose(report.BrierImprovement.Interval95[1], expected.BrierImprovement.Interval95[1]) {
		return TrainMetrics{}, nil, errReplayMismatch
	}
	return expected, ids, nil
}

// AuditResult summarizes an offline verified audit decision batch.
type AuditResult struct {
	Verified  int     `json:"verified"`
	PriorGain float64 `json:"prior_gain"`
	Action    string  `json:"action"`
}

// RunAudit verifies observer history, replays held-out scores, and writes an
// append-only proposal/evaluation/decision batch using Fari 4 policy classification.
func RunAudit(runDir, keyPath, root, observerBin, outDir string) (AuditResult, error) {
	cmd := exec.Command(observerBin, "verify", "-state", filepath.Join(runDir, "state"),
		"-root", root, "-in", filepath.Join(runDir, "observer.ndjson"))
	out, err := cmd.Output()
	if err != nil {
		return AuditResult{}, fmt.Errorf("observer verify failed: %w", err)
	}
	var verified struct {
		Root string `json:"root"`
	}
	if err := json.Unmarshal(out, &verified); err != nil || verified.Root != root {
		return AuditResult{}, errReplayMismatch
	}

	key, err := Keyfile(keyPath, false)
	if err != nil {
		return AuditResult{}, err
	}
	rows, err := Unseal[Episode](filepath.Join(runDir, "episodes.enc"), key, "episodes")
	if err != nil {
		return AuditResult{}, err
	}
	obsBytes, err := os.ReadFile(filepath.Join(runDir, "observer.ndjson"))
	if err != nil {
		return AuditResult{}, err
	}
	var signedDigests []string
	for _, line := range bytes.Split(bytes.TrimSpace(obsBytes), []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var rec ObserverRow
		if err := json.Unmarshal(line, &rec); err != nil {
			return AuditResult{}, errReplayMismatch
		}
		if rec.Kind == "objection" || rec.Kind == "decision" {
			signedDigests = append(signedDigests, rec.EvidenceSHA256)
		}
	}
	episodeDigests := make([]string, len(rows))
	for i, e := range rows {
		packed, err := Pack(e)
		if err != nil {
			return AuditResult{}, err
		}
		sum := sha256.Sum256(packed)
		episodeDigests[i] = hex.EncodeToString(sum[:])
	}
	if !equalStrings(episodeDigests, signedDigests) {
		return AuditResult{}, errReplayMismatch
	}

	result, ids, err := Replay(runDir, key)
	if err != nil {
		return AuditResult{}, err
	}

	artifacts := make(map[string]string, 4)
	for _, name := range []string{"episodes.enc", "model.enc", "heldout.enc", "metrics.json"} {
		data, err := os.ReadFile(filepath.Join(runDir, name))
		if err != nil {
			return AuditResult{}, err
		}
		sum := sha256.Sum256(data)
		artifacts[name] = hex.EncodeToString(sum[:])
	}

	if err := os.Mkdir(outDir, 0700); err != nil {
		return AuditResult{}, err
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000000Z")
	var batch []ObserverRow
	add := func(kind string, item any, parents []string) (string, error) {
		evidence, err := Pack(item)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(evidence)
		digest := hex.EncodeToString(sum[:])
		if parents == nil {
			parents = []string{}
		}
		batch = append(batch, ObserverRow{
			ID:             digest,
			Kind:           kind,
			Scope:          "instantia/reply-model/v1",
			ObservedAt:     now,
			Parents:        parents,
			EvidenceSHA256: digest,
		})
		if err := os.WriteFile(filepath.Join(outDir, digest+".json"), evidence, 0600); err != nil {
			return "", err
		}
		return digest, nil
	}

	candidate, err := add("proposal", map[string]any{
		"dataset_root": root,
		"artifacts":    artifacts,
		"hypothesis":   "Lower held-out Brier loss than the training prior",
	}, nil)
	if err != nil {
		return AuditResult{}, err
	}

	gain := result.Models["prior"].Brier - result.Models["neural"].Brier
	auditChoice, err := policy.ClassifyAudit(gain > 0)
	if err != nil {
		return AuditResult{}, err
	}
	evKind := "objection"
	if auditChoice == policy.AuditKindDecision {
		evKind = "decision"
	}
	evParents := []string{candidate}
	if len(ids) < 256 {
		evParents = append(evParents, ids...)
	}
	evidenceID, err := add(evKind, map[string]any{
		"prior_gain": gain,
		"replay":     result,
		"heldout":    ids,
	}, evParents)
	if err != nil {
		return AuditResult{}, err
	}

	if _, err := add("decision", map[string]any{
		"action":                   "research_only",
		"reason":                   "Reply labels cannot establish decision quality",
		"supervisor":               "offline evaluation",
		"verified_gain_over_prior": gain,
	}, []string{candidate, evidenceID}); err != nil {
		return AuditResult{}, err
	}

	var delta bytes.Buffer
	for _, item := range batch {
		raw, err := Pack(item)
		if err != nil {
			return AuditResult{}, err
		}
		delta.Write(raw)
		delta.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(outDir, "append.ndjson"), delta.Bytes(), 0600); err != nil {
		return AuditResult{}, err
	}
	allBytes := append(append([]byte(nil), obsBytes...), delta.Bytes()...)
	if err := os.WriteFile(filepath.Join(outDir, "all.ndjson"), allBytes, 0600); err != nil {
		return AuditResult{}, err
	}
	return AuditResult{Verified: len(ids), PriorGain: gain, Action: "research_only"}, nil
}

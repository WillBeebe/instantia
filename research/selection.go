package research

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/WillBeebe/instantia/research/internal/policy"
)

const (
	SelectionSchema       = "instantia/selection-weights/v1"
	SelectionInputLimit   = 16384
	SelectionSeed         = 117
	SelectionSteps        = 256
	SelectionWidth        = 16
	SelectionLearningRate = 0.04
	SelectionWeightCount  = SelectionWidth*2 + SelectionWidth + SelectionWidth + 1 // 65
)

var selectionStampRe = regexp.MustCompile(
	`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:[.][0-9]{1,9})?(?:Z|[+-](?:[01][0-9]|2[0-3]):[0-5][0-9])$`,
)

// SelectionModel is the 65-parameter pure Go MLP (2 -> 16 tanh -> 1 logit).
type SelectionModel struct {
	W1 [SelectionWidth][2]float64
	B1 [SelectionWidth]float64
	W2 [SelectionWidth]float64
	B2 float64
}

// SelectionExample is one training row from instantia-samples.
type SelectionExample struct {
	Input string `json:"input"`
	Label int    `json:"label"`
}

// SelectionDataset is emitted by instantia-samples samples.
type SelectionDataset struct {
	Train []SelectionExample `json:"train"`
	Test  [][]string         `json:"test"`
}

// SelectionScore holds per-policy hit counts from instantia-samples score.
type SelectionScore struct {
	BeforeHits int     `json:"before_hits"`
	AfterHits  int     `json:"after_hits"`
	ModelOnly  int     `json:"model_only"`
	PolicyOnly int     `json:"policy_only"`
	BeforeTop1 float64 `json:"before_top1"`
	AfterTop1  float64 `json:"after_top1"`
}

// SelectionReport is the full synthetic prioritization benchmark output.
type SelectionReport struct {
	Slates              int                       `json:"slates"`
	Width               int                       `json:"width"`
	BeforeFailures      int                       `json:"before_failures"`
	AfterFailures       int                       `json:"after_failures"`
	Findable            int                       `json:"findable"`
	Scores              map[string]SelectionScore `json:"scores"`
	UniformExpectedTop1 map[string]float64        `json:"uniform_expected_top1"`
	Training            map[string]any            `json:"training"`
	PickSHA256          string                    `json:"pick_sha256"`
}

// SelectionFeatures extracts wall-clock time and signed offset scaled by 43,200.
// Date and formatter answers are intentionally excluded.
func SelectionFeatures(stamp string) ([2]float64, error) {
	t, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return [2]float64{}, err
	}
	second := float64(3600*t.Hour() + 60*t.Minute() + t.Second())
	_, offsetSec := t.Zone()
	return [2]float64{second/43200.0 - 1.0, float64(offsetSec) / 43200.0}, nil
}

// Forward computes the scalar failure logit for feature vector x.
func (m *SelectionModel) Forward(x [2]float64) float64 {
	z := m.B2
	for h := 0; h < SelectionWidth; h++ {
		pre := m.W1[h][0]*x[0] + m.W1[h][1]*x[1] + m.B1[h]
		z += math.Tanh(pre) * m.W2[h]
	}
	return z
}

// Flatten packs the 65 weights in the exact instantia/selection-weights/v1 order.
func (m *SelectionModel) Flatten() []float64 {
	w := make([]float64, 0, SelectionWeightCount)
	for h := 0; h < SelectionWidth; h++ {
		w = append(w, m.W1[h][0], m.W1[h][1])
	}
	for h := 0; h < SelectionWidth; h++ {
		w = append(w, m.B1[h])
	}
	for h := 0; h < SelectionWidth; h++ {
		w = append(w, m.W2[h])
	}
	w = append(w, m.B2)
	return w
}

// Unflatten loads 65 finite float32-bounded weights into a SelectionModel.
func UnflattenSelectionModel(values []float64) (*SelectionModel, error) {
	if len(values) != SelectionWeightCount {
		return nil, errors.New("expected 65 finite float32 weights")
	}
	for _, v := range values {
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 3.4e38 {
			return nil, errors.New("expected 65 finite float32 weights")
		}
	}
	m := &SelectionModel{}
	pos := 0
	for h := 0; h < SelectionWidth; h++ {
		m.W1[h][0] = values[pos]
		m.W1[h][1] = values[pos+1]
		pos += 2
	}
	for h := 0; h < SelectionWidth; h++ {
		m.B1[h] = values[pos]
		pos++
	}
	for h := 0; h < SelectionWidth; h++ {
		m.W2[h] = values[pos]
		pos++
	}
	m.B2 = values[pos]
	return m, nil
}

// TrainSelectionModel trains the 65-parameter tanh MLP in pure deterministic Go
// using full-batch Adam (beta1=0.9, beta2=0.999, eps=1e-8, lr=0.04, 256 steps).
func TrainSelectionModel(train []SelectionExample) (*SelectionModel, error) {
	n := len(train)
	if n == 0 {
		return nil, errors.New("empty training set")
	}
	xs := make([][2]float64, n)
	ys := make([]float64, n)
	for i, row := range train {
		f, err := SelectionFeatures(row.Input)
		if err != nil {
			return nil, err
		}
		xs[i] = f
		ys[i] = float64(row.Label)
	}

	rng := rand.New(rand.NewPCG(SelectionSeed, 1))
	m := &SelectionModel{}
	scale1 := math.Sqrt(1.0 / 2.0)
	scale2 := math.Sqrt(1.0 / float64(SelectionWidth))
	for h := 0; h < SelectionWidth; h++ {
		m.W1[h][0] = (rng.Float64()*2 - 1) * scale1
		m.W1[h][1] = (rng.Float64()*2 - 1) * scale1
		m.B1[h] = (rng.Float64()*2 - 1) * scale1
		m.W2[h] = (rng.Float64()*2 - 1) * scale2
	}
	m.B2 = (rng.Float64()*2 - 1) * scale2

	// Flat parameter view for clean Adam updates.
	params := m.Flatten()
	var m1, m2 [SelectionWeightCount]float64
	const (
		beta1 = 0.9
		beta2 = 0.999
		eps   = 1e-8
	)
	invN := 1.0 / float64(n)

	for step := 1; step <= SelectionSteps; step++ {
		var grad [SelectionWeightCount]float64
		var act [SelectionWidth]float64
		for i := 0; i < n; i++ {
			x0, x1 := xs[i][0], xs[i][1]
			z := params[64]
			for h := 0; h < SelectionWidth; h++ {
				pre := params[2*h]*x0 + params[2*h+1]*x1 + params[32+h]
				a := math.Tanh(pre)
				act[h] = a
				z += a * params[48+h]
			}
			dz := (sigmoid(z) - ys[i]) * invN
			grad[64] += dz
			for h := 0; h < SelectionWidth; h++ {
				grad[48+h] += dz * act[h]
				dPre := dz * params[48+h] * (1.0 - act[h]*act[h])
				grad[32+h] += dPre
				grad[2*h] += dPre * x0
				grad[2*h+1] += dPre * x1
			}
		}

		bc1 := 1.0 - math.Pow(beta1, float64(step))
		bc2 := 1.0 - math.Pow(beta2, float64(step))
		for k := 0; k < SelectionWeightCount; k++ {
			g := grad[k]
			m1[k] = beta1*m1[k] + (1.0-beta1)*g
			m2[k] = beta2*m2[k] + (1.0-beta2)*g*g
			mHat := m1[k] / bc1
			vHat := m2[k] / bc2
			params[k] -= SelectionLearningRate * mHat / (math.Sqrt(vHat) + eps)
		}
	}
	return UnflattenSelectionModel(params)
}

// PickSlates chooses the highest-scoring timestamp index in each slate.
func (m *SelectionModel) PickSlates(slates [][]string) ([]int, error) {
	picks := make([]int, len(slates))
	for i, row := range slates {
		if len(row) == 0 {
			return nil, errors.New("empty slate")
		}
		bestIdx := 0
		bestLogit := math.Inf(-1)
		for j, stamp := range row {
			f, err := SelectionFeatures(stamp)
			if err != nil {
				return nil, err
			}
			z := m.Forward(f)
			if math.IsNaN(z) || math.IsInf(z, 0) {
				return nil, errors.New("nonfinite model score")
			}
			if j == 0 || z > bestLogit {
				bestLogit = z
				bestIdx = j
			}
		}
		ok, err := policy.ValidSelectionIndex(uint64(bestIdx), uint64(len(row)))
		if err != nil || !ok {
			return nil, errors.New("selection index out of bounds")
		}
		picks[i] = bestIdx
	}
	return picks, nil
}

// SaveSelectionModel exclusively writes mode-0600 instantia/selection-weights/v1 JSON.
func SaveSelectionModel(path string, m *SelectionModel) error {
	doc := map[string]any{
		"schema":  SelectionSchema,
		"weights": m.Flatten(),
	}
	raw, err := Pack(doc)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(append(raw, '\n'))
	closeErr := f.Close()
	if writeErr != nil {
		_ = os.Remove(path)
		return writeErr
	}
	if closeErr != nil {
		_ = os.Remove(path)
		return closeErr
	}
	return nil
}

func decodeStrictJSON(r io.Reader, limit int) (any, error) {
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("input too large")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	val, err := decodeStrictToken(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing JSON data")
	}
	return val, nil
}

func decodeStrictToken(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch d := tok.(type) {
	case json.Delim:
		switch d {
		case '{':
			obj := make(map[string]any)
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kt.(string)
				if !ok {
					return nil, errors.New("expected string key")
				}
				if _, dup := obj[key]; dup {
					return nil, errors.New("duplicate JSON field")
				}
				v, err := decodeStrictToken(dec)
				if err != nil {
					return nil, err
				}
				obj[key] = v
			}
			end, err := dec.Token()
			if err != nil || end != json.Delim('}') {
				return nil, errors.New("unterminated object")
			}
			return obj, nil
		case '[':
			arr := make([]any, 0)
			for dec.More() {
				v, err := decodeStrictToken(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			end, err := dec.Token()
			if err != nil || end != json.Delim(']') {
				return nil, errors.New("unterminated array")
			}
			return arr, nil
		default:
			return nil, errors.New("unexpected delimiter")
		}
	default:
		return tok, nil
	}
}

// LoadSelectionModel validates regular file (no symlink), size <= 16 KiB, exact schema,
// no extra/duplicate keys, and 65 finite float32-bounded numeric weights.
func LoadSelectionModel(path string) (*SelectionModel, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, errors.New("expected a regular weights file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	val, err := decodeStrictJSON(f, SelectionInputLimit)
	if err != nil {
		return nil, err
	}
	doc, ok := val.(map[string]any)
	if !ok || len(doc) != 2 {
		return nil, errors.New("unsupported model schema")
	}
	schema, ok := doc["schema"].(string)
	if !ok || schema != SelectionSchema {
		return nil, errors.New("unsupported model schema")
	}
	rawWeights, ok := doc["weights"].([]any)
	if !ok || len(rawWeights) != SelectionWeightCount {
		return nil, errors.New("expected 65 finite float32 weights")
	}
	weights := make([]float64, SelectionWeightCount)
	for i, item := range rawWeights {
		num, ok := item.(json.Number)
		if !ok {
			return nil, errors.New("expected 65 finite float32 weights")
		}
		v, err := num.Float64()
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 3.4e38 {
			return nil, errors.New("expected 65 finite float32 weights")
		}
		weights[i] = v
	}
	return UnflattenSelectionModel(weights)
}

// RankSelection reads 1..64 RFC3339 timestamps (<= 16 KiB) from r and returns the
// zero-based index recommended by the saved model at modelPath.
func RankSelection(modelPath string, r io.Reader) (int, error) {
	val, err := decodeStrictJSON(r, SelectionInputLimit)
	if err != nil {
		return 0, err
	}
	rawArr, ok := val.([]any)
	if !ok {
		return 0, errors.New("expected 1 to 64 timestamps with numeric offsets or Z")
	}
	okLen, err := policy.ValidSelectionSlate(uint64(len(rawArr)))
	if err != nil || !okLen {
		return 0, errors.New("expected 1 to 64 timestamps with numeric offsets or Z")
	}
	stamps := make([]string, len(rawArr))
	for i, item := range rawArr {
		s, ok := item.(string)
		if !ok || !selectionStampRe.MatchString(s) {
			return 0, errors.New("expected 1 to 64 timestamps with numeric offsets or Z")
		}
		if _, err := time.Parse(time.RFC3339Nano, s); err != nil {
			return 0, errors.New("expected 1 to 64 timestamps with numeric offsets or Z")
		}
		stamps[i] = s
	}
	model, err := LoadSelectionModel(modelPath)
	if err != nil {
		return 0, err
	}
	picks, err := model.PickSlates([][]string{stamps})
	if err != nil {
		return 0, err
	}
	return picks[0], nil
}

// InvokeSamplesGenerator calls instantia-samples (source checkout or bundled bin/instantia-samples).
func InvokeSamplesGenerator(repoRoot, mode string, choices []int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err == nil {
		cmd = exec.CommandContext(ctx, "go", "run", "-mod=readonly", "./cmd/instantia-samples", mode)
	} else {
		bin := filepath.Join(repoRoot, "bin", "instantia-samples")
		fi, err := os.Lstat(bin)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return nil, errors.New("expected a bundled bin/instantia-samples executable")
		}
		cmd = exec.CommandContext(ctx, bin, mode)
	}
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off", "GOTOOLCHAIN=local")
	if choices != nil {
		data, err := json.Marshal(choices)
		if err != nil {
			return nil, err
		}
		cmd.Stdin = bytes.NewReader(data)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("instantia-samples %s failed: %w (%s)", mode, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// RunSelectionExperiment executes the complete synthetic one-replay prioritization benchmark
// in pure Go using instantia-samples for data generation and retrospective scoring.
func RunSelectionExperiment(repoRoot, savePath string) (SelectionReport, error) {
	rawSamples, err := InvokeSamplesGenerator(repoRoot, "samples", nil)
	if err != nil {
		return SelectionReport{}, err
	}
	var ds SelectionDataset
	if err := json.Unmarshal(rawSamples, &ds); err != nil {
		return SelectionReport{}, err
	}
	model, err := TrainSelectionModel(ds.Train)
	if err != nil {
		return SelectionReport{}, err
	}
	if savePath != "" {
		if err := SaveSelectionModel(savePath, model); err != nil {
			return SelectionReport{}, err
		}
	}
	choices, err := model.PickSlates(ds.Test)
	if err != nil {
		return SelectionReport{}, err
	}
	rawScore, err := InvokeSamplesGenerator(repoRoot, "score", choices)
	if err != nil {
		return SelectionReport{}, err
	}
	var rep SelectionReport
	if err := json.Unmarshal(rawScore, &rep); err != nil {
		return SelectionReport{}, err
	}
	n := float64(rep.Slates)
	for name, row := range rep.Scores {
		row.BeforeTop1 = float64(row.BeforeHits) / n
		row.AfterTop1 = float64(row.AfterHits) / n
		rep.Scores[name] = row
	}
	candidates := float64(rep.Slates * rep.Width)
	rep.UniformExpectedTop1 = map[string]float64{
		"before": float64(rep.BeforeFailures) / candidates,
		"after":  float64(rep.AfterFailures) / candidates,
	}
	trainFailures := 0
	for _, r := range ds.Train {
		trainFailures += r.Label
	}
	rep.Training = map[string]any{
		"examples":      len(ds.Train),
		"failures":      trainFailures,
		"seed":          SelectionSeed,
		"steps":         SelectionSteps,
		"hidden":        SelectionWidth,
		"learning_rate": SelectionLearningRate,
		"runtime":       runtime.Version(),
		"device":        runtime.GOOS + "/" + runtime.GOARCH,
	}
	pickBytes := make([]byte, len(choices))
	for i, c := range choices {
		pickBytes[i] = byte(c)
	}
	sum := sha256.Sum256(pickBytes)
	rep.PickSHA256 = hex.EncodeToString(sum[:])
	return rep, nil
}

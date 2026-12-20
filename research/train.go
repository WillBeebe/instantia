package research

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"

	"github.com/WillBeebe/instantia/research/internal/policy"
)

// FeatureDim is 3 context slots * len(Vocab).
const FeatureDim = 3 * 23

// Encode converts a prefix of up to 5 decision-token blocks into a flat feature vector:
// slot 0 for the current assistant message, slots 1 and 2 for recent user/assistant history.
func Encode(prefix [][]string) []float64 {
	vlen := len(Vocab)
	x := make([]float64, 3*vlen)
	start := 0
	if len(prefix) > 5 {
		start = len(prefix) - 5
	}
	window := prefix[start:]
	for n := 0; n < len(window); n++ {
		block := window[len(window)-1-n]
		slot := 0
		if n > 0 {
			if n%2 == 1 {
				slot = 1
			} else {
				slot = 2
			}
		}
		weight := 1.0
		if n > 2 {
			weight = 0.5
		}
		for _, tok := range block {
			if idx, ok := vocabIndex[tok]; ok {
				x[slot*vlen+idx] += weight
			}
		}
	}
	return x
}

// Split partitions rows into 60/20/20 (train/valid/test) bins using union-find
// so linked conversations and repeated proposals never bridge two splits.
func Split(rows []Episode) ([3][]int, []string, error) {
	parent := make(map[string]string)
	var find func(string) string
	find = func(q string) string {
		if _, ok := parent[q]; !ok {
			parent[q] = q
			return q
		}
		for parent[q] != q {
			parent[q] = parent[parent[q]]
			q = parent[q]
		}
		return q
	}

	for _, r := range rows {
		rootGroup := find(r.Group)
		parent[find(r.Fingerprint)] = rootGroup
		for _, other := range r.AlsoIn {
			parent[find(other)] = rootGroup
		}
	}

	groups := make(map[string][]int)
	resolved := make([]string, len(rows))
	for i, r := range rows {
		g := find(r.Group)
		resolved[i] = g
		groups[g] = append(groups[g], i)
	}

	labelIdx := func(lbl string) (int, error) {
		switch lbl {
		case "assent":
			return 0, nil
		case "probe":
			return 1, nil
		case "challenge":
			return 2, nil
		default:
			return -1, fmt.Errorf("unexpected label %q", lbl)
		}
	}

	var totals [3]float64
	rowLabels := make([]int, len(rows))
	for i, r := range rows {
		li, err := labelIdx(r.Label)
		if err != nil {
			return [3][]int{}, nil, err
		}
		rowLabels[i] = li
		totals[li]++
	}

	fractions := [3]float64{0.60, 0.20, 0.20}
	var target [3][3]float64
	for b := 0; b < 3; b++ {
		for c := 0; c < 3; c++ {
			t := fractions[b] * totals[c]
			if t < 1 {
				t = 1
			}
			target[b][c] = t
		}
	}

	type groupEntry struct {
		name    string
		indices []int
	}
	ordered := make([]groupEntry, 0, len(groups))
	for name, idxs := range groups {
		ordered = append(ordered, groupEntry{name: name, indices: idxs})
	}
	sort.Slice(ordered, func(i, j int) bool {
		if len(ordered[i].indices) != len(ordered[j].indices) {
			return len(ordered[i].indices) > len(ordered[j].indices)
		}
		return ordered[i].name < ordered[j].name
	})

	var used [3][3]float64
	var bins [3][]int
	for _, g := range ordered {
		var counts [3]float64
		for _, idx := range g.indices {
			counts[rowLabels[idx]]++
		}
		bestBin := 0
		bestDelta := math.Inf(1)
		for b := 0; b < 3; b++ {
			delta := 0.0
			for c := 0; c < 3; c++ {
				after := used[b][c] + counts[c] - target[b][c]
				before := used[b][c] - target[b][c]
				delta += (after*after - before*before) / target[b][c]
			}
			if delta < bestDelta {
				bestDelta = delta
				bestBin = b
			}
		}
		bins[bestBin] = append(bins[bestBin], g.indices...)
		for c := 0; c < 3; c++ {
			used[bestBin][c] += counts[c]
		}
	}

	for b := 0; b < 3; b++ {
		hasPos, hasNeg := false, false
		for _, idx := range bins[b] {
			if rows[idx].Label == "assent" {
				hasNeg = true
			} else {
				hasPos = true
			}
		}
		ok, err := policy.ValidSplitBin(uint64(len(bins[b])), hasPos, hasNeg)
		if err != nil || !ok {
			return [3][]int{}, nil, errors.New("insufficient independent groups of each class for a three-way split")
		}
	}
	return bins, resolved, nil
}

// ModelScores holds Brier loss, AUROC, and average precision.
type ModelScores struct {
	Brier            float64 `json:"brier"`
	AUROC            float64 `json:"auroc"`
	AveragePrecision float64 `json:"average_precision"`
}

// Scores computes Brier score, tie-aware AUROC, and tie-aware average precision.
func Scores(y, p []float64) ModelScores {
	n := len(y)
	var brier float64
	var pos, neg []float64
	for i := 0; i < n; i++ {
		d := p[i] - y[i]
		brier += d * d
		if y[i] == 1 {
			pos = append(pos, p[i])
		} else {
			neg = append(neg, p[i])
		}
	}
	brier /= float64(n)

	var wins float64
	for _, q := range pos {
		for _, r := range neg {
			if r < q {
				wins += 1.0
			} else if r == q {
				wins += 0.5
			}
		}
	}
	auroc := wins / float64(len(pos)*len(neg))

	uniq := make(map[float64]struct{}, n)
	for _, q := range p {
		uniq[q] = struct{}{}
	}
	thresholds := make([]float64, 0, len(uniq))
	for q := range uniq {
		thresholds = append(thresholds, q)
	}
	sort.Slice(thresholds, func(i, j int) bool { return thresholds[i] > thresholds[j] })

	var tp, fp, ap float64
	for _, q := range thresholds {
		var hit, total float64
		for i := 0; i < n; i++ {
			if p[i] == q {
				total++
				hit += y[i]
			}
		}
		tp += hit
		fp += total - hit
		ap += hit * tp / (tp + fp)
	}
	return ModelScores{
		Brier:            brier,
		AUROC:            auroc,
		AveragePrecision: ap / float64(len(pos)),
	}
}

// ReplyModelParams holds either linear (Hidden==0) or 1-hidden-layer tanh MLP weights.
type ReplyModelParams struct {
	Hidden int         `json:"hidden"`
	W      [][]float64 `json:"w,omitempty"` // [dim][hidden] when hidden>0
	B      []float64   `json:"b,omitempty"` // [hidden] when hidden>0
	V      []float64   `json:"v,omitempty"` // [hidden] when hidden>0, or [dim] when linear
	Offset float64     `json:"offset"`
}

// ParameterCount returns the scalar parameter count of p.
func (p ReplyModelParams) ParameterCount() int {
	if p.Hidden == 0 {
		return len(p.V) + 1
	}
	wCount := 0
	for _, row := range p.W {
		wCount += len(row)
	}
	return wCount + len(p.B) + len(p.V) + 1
}

func sigmoid(z float64) float64 {
	if z > 40 {
		z = 40
	} else if z < -40 {
		z = -40
	}
	return 1.0 / (1.0 + math.Exp(-z))
}

func log1pExp(z float64) float64 {
	if z > 0 {
		return z + math.Log1p(math.Exp(-z))
	}
	return math.Log1p(math.Exp(z))
}

// InferOne evaluates p on a single feature vector x.
func InferOne(p ReplyModelParams, x []float64) float64 {
	if p.Hidden == 0 {
		z := p.Offset
		for j, xv := range x {
			z += xv * p.V[j]
		}
		return sigmoid(z)
	}
	z := p.Offset
	for h := 0; h < p.Hidden; h++ {
		acc := p.B[h]
		for j, xv := range x {
			acc += xv * p.W[j][h]
		}
		z += math.Tanh(acc) * p.V[h]
	}
	return sigmoid(z)
}

// Infer evaluates p on a slice of feature vectors.
func Infer(p ReplyModelParams, xs [][]float64) []float64 {
	out := make([]float64, len(xs))
	for i, x := range xs {
		out[i] = InferOne(p, x)
	}
	return out
}

func meanBrier(y []float64, pred []float64, idxs []int) float64 {
	var sum float64
	for _, idx := range idxs {
		d := pred[idx] - y[idx]
		sum += d * d
	}
	return sum / float64(len(idxs))
}

func cloneParams(p ReplyModelParams) ReplyModelParams {
	out := ReplyModelParams{
		Hidden: p.Hidden,
		Offset: p.Offset,
		B:      append([]float64(nil), p.B...),
		V:      append([]float64(nil), p.V...),
	}
	if len(p.W) > 0 {
		out.W = make([][]float64, len(p.W))
		for i := range p.W {
			out.W[i] = append([]float64(nil), p.W[i]...)
		}
	}
	return out
}

// FitReplyModel trains either a logistic regression (hidden==0) or a tanh MLP (hidden>0)
// in pure deterministic Go using full-batch gradient descent with L2 regularization.
func FitReplyModel(xs [][]float64, y []float64, trainIdx, validIdx []int, hidden int) (float64, int, ReplyModelParams) {
	dim := len(xs[0])
	rng := rand.New(rand.NewPCG(812, 1))

	var meanY float64
	for _, i := range trainIdx {
		meanY += y[i]
	}
	meanY /= float64(len(trainIdx))
	initOffset := math.Log(meanY / (1.0 - meanY))

	var p ReplyModelParams
	p.Hidden = hidden
	p.Offset = initOffset
	if hidden == 0 {
		p.V = make([]float64, dim)
	} else {
		p.W = make([][]float64, dim)
		for j := 0; j < dim; j++ {
			p.W[j] = make([]float64, hidden)
			for h := 0; h < hidden; h++ {
				p.W[j][h] = rng.NormFloat64() * 0.12
			}
		}
		p.B = make([]float64, hidden)
		p.V = make([]float64, hidden)
		for h := 0; h < hidden; h++ {
			p.V[h] = rng.NormFloat64() * 0.12
		}
	}

	const (
		lr       = 0.18
		l2Weight = 0.01
	)
	invN := 1.0 / float64(len(trainIdx))

	checkpoints := map[int]bool{1: true, 5: true, 10: true, 20: true, 40: true, 80: true, 160: true}
	bestMetric := math.Inf(1)
	bestEpoch := 0
	var bestParams ReplyModelParams

	for epoch := 1; epoch <= 160; epoch++ {
		if hidden == 0 {
			gV := make([]float64, dim)
			gOffset := 0.0
			for _, i := range trainIdx {
				x := xs[i]
				z := p.Offset
				for j := 0; j < dim; j++ {
					z += x[j] * p.V[j]
				}
				dz := (sigmoid(z) - y[i]) * invN
				gOffset += dz
				for j := 0; j < dim; j++ {
					gV[j] += dz * x[j]
				}
			}
			for j := 0; j < dim; j++ {
				gV[j] += 2 * l2Weight * p.V[j]
				p.V[j] -= lr * gV[j]
			}
			p.Offset -= lr * gOffset
		} else {
			gW := make([][]float64, dim)
			for j := 0; j < dim; j++ {
				gW[j] = make([]float64, hidden)
			}
			gB := make([]float64, hidden)
			gV := make([]float64, hidden)
			gOffset := 0.0
			act := make([]float64, hidden)

			for _, i := range trainIdx {
				x := xs[i]
				z := p.Offset
				for h := 0; h < hidden; h++ {
					pre := p.B[h]
					for j := 0; j < dim; j++ {
						if x[j] != 0 {
							pre += x[j] * p.W[j][h]
						}
					}
					a := math.Tanh(pre)
					act[h] = a
					z += a * p.V[h]
				}
				dz := (sigmoid(z) - y[i]) * invN
				gOffset += dz
				for h := 0; h < hidden; h++ {
					gV[h] += dz * act[h]
					dPre := dz * p.V[h] * (1.0 - act[h]*act[h])
					gB[h] += dPre
					for j := 0; j < dim; j++ {
						if x[j] != 0 {
							gW[j][h] += dPre * x[j]
						}
					}
				}
			}
			for j := 0; j < dim; j++ {
				for h := 0; h < hidden; h++ {
					gW[j][h] += 2 * l2Weight * p.W[j][h]
					p.W[j][h] -= lr * gW[j][h]
				}
			}
			for h := 0; h < hidden; h++ {
				p.B[h] -= lr * gB[h]
				gV[h] += 2 * l2Weight * p.V[h]
				p.V[h] -= lr * gV[h]
			}
			p.Offset -= lr * gOffset
		}

		if checkpoints[epoch] {
			var validBrier float64
			for _, idx := range validIdx {
				d := InferOne(p, xs[idx]) - y[idx]
				validBrier += d * d
			}
			validBrier /= float64(len(validIdx))
			if validBrier < bestMetric {
				bestMetric = validBrier
				bestEpoch = epoch
				bestParams = cloneParams(p)
			}
		}
	}
	return bestMetric, bestEpoch, bestParams
}

// BrierImprovement holds mean gain over baseline and 95% group-bootstrap confidence bounds.
type BrierImprovement struct {
	Gain       float64    `json:"gain"`
	Interval95 [2]float64 `json:"interval95"`
}

func quantileLinear(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	pos := q * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	frac := pos - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

// Compare runs paired group-resampled bootstrapping (2,000 draws, deterministic seed 31).
// Positive gain favors pred over baseline.
func Compare(y, pred, baseline []float64, groupIDs []string) BrierImprovement {
	n := len(y)
	deltas := make([]float64, n)
	var meanDelta float64
	for i := 0; i < n; i++ {
		db := baseline[i] - y[i]
		dp := pred[i] - y[i]
		deltas[i] = db*db - dp*dp
		meanDelta += deltas[i]
	}
	meanDelta /= float64(n)

	groupOrder := make([]string, 0)
	byGroup := make(map[string][]int)
	for i, g := range groupIDs {
		if _, exists := byGroup[g]; !exists {
			groupOrder = append(groupOrder, g)
		}
		byGroup[g] = append(byGroup[g], i)
	}
	m := len(groupOrder)
	sums := make([]float64, m)
	counts := make([]float64, m)
	for gi, g := range groupOrder {
		var s float64
		for _, idx := range byGroup[g] {
			s += deltas[idx]
		}
		sums[gi] = s
		counts[gi] = float64(len(byGroup[g]))
	}

	rng := rand.New(rand.NewPCG(31, 1))
	const draws = 2000
	samples := make([]float64, draws)
	for d := 0; d < draws; d++ {
		var sumVal, sumCount float64
		for k := 0; k < m; k++ {
			pick := rng.IntN(m)
			sumVal += sums[pick]
			sumCount += counts[pick]
		}
		samples[d] = sumVal / sumCount
	}
	sort.Float64s(samples)
	return BrierImprovement{
		Gain:       meanDelta,
		Interval95: [2]float64{quantileLinear(samples, 0.025), quantileLinear(samples, 0.975)},
	}
}

// SealedReplyModel is persisted inside model.enc.
type SealedReplyModel struct {
	Vocab      []string                    `json:"vocab"`
	Parameters map[string]ReplyModelParams `json:"parameters"`
	Prior      float64                     `json:"prior"`
	Version    int                         `json:"version"`
}

// HeldoutPrediction is persisted inside heldout.enc.
type HeldoutPrediction struct {
	ID          string             `json:"id"`
	Observed    string             `json:"observed"`
	Predictions map[string]float64 `json:"predictions"`
}

// TrainMetrics is emitted to metrics.json and stdout by RunTrain.
type TrainMetrics struct {
	Target                       string                 `json:"target"`
	Train                        int                    `json:"train"`
	Validation                   int                    `json:"validation"`
	Test                         int                    `json:"test"`
	TestGroups                   int                    `json:"test_groups"`
	TestChallenges               int                    `json:"test_challenges"`
	TestProbes                   int                    `json:"test_probes"`
	Parameters                   int                    `json:"parameters"`
	Epochs                       map[string]int         `json:"epochs"`
	ValidationBrier              map[string]float64     `json:"validation_brier"`
	Models                       map[string]ModelScores `json:"models"`
	BaselineSelectedOnValidation string                 `json:"baseline_selected_on_validation"`
	BrierImprovement             BrierImprovement       `json:"brier_improvement"`
}

func gatherFloats(src []float64, idxs []int) []float64 {
	out := make([]float64, len(idxs))
	for i, idx := range idxs {
		out[i] = src[idx]
	}
	return out
}

func gatherStrings(src []string, idxs []int) []string {
	out := make([]string, len(idxs))
	for i, idx := range idxs {
		out[i] = src[idx]
	}
	return out
}

func gatherMatrix(src [][]float64, idxs []int) [][]float64 {
	out := make([][]float64, len(idxs))
	for i, idx := range idxs {
		out[i] = src[idx]
	}
	return out
}

// RunTrain trains the linear and 4-hidden-unit neural reply probes in pure Go,
// seals model.enc and heldout.enc, and exclusively writes metrics.json.
func RunTrain(dir string, key []byte) (TrainMetrics, error) {
	rows, err := Unseal[Episode](filepath.Join(dir, "episodes.enc"), key, "episodes")
	if err != nil {
		return TrainMetrics{}, err
	}
	xs := make([][]float64, len(rows))
	y := make([]float64, len(rows))
	for i, r := range rows {
		xs[i] = Encode(r.Prefix)
		if r.Label != "assent" {
			y[i] = 1
		}
	}
	bins, groups, err := Split(rows)
	if err != nil {
		return TrainMetrics{}, err
	}
	trainIdx, validIdx, testIdx := bins[0], bins[1], bins[2]

	var priorVal float64
	for _, i := range trainIdx {
		priorVal += y[i]
	}
	priorVal /= float64(len(trainIdx))

	priorTest := make([]float64, len(testIdx))
	for i := range priorTest {
		priorTest[i] = priorVal
	}
	preds := map[string][]float64{"prior": priorTest}
	epochs := make(map[string]int)
	saved := make(map[string]ReplyModelParams)

	var priorValidBrier float64
	for _, i := range validIdx {
		d := y[i] - priorVal
		priorValidBrier += d * d
	}
	priorValidBrier /= float64(len(validIdx))
	validation := map[string]float64{"prior": priorValidBrier}

	testXs := gatherMatrix(xs, testIdx)
	for _, spec := range []struct {
		name   string
		hidden int
	}{{"linear", 0}, {"neural", 4}} {
		vb, ep, params := FitReplyModel(xs, y, trainIdx, validIdx, spec.hidden)
		validation[spec.name] = vb
		epochs[spec.name] = ep
		saved[spec.name] = params
		preds[spec.name] = Infer(params, testXs)
	}

	chosen := "prior"
	if validation["linear"] <= validation["prior"] {
		chosen = "linear"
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
	testY := gatherFloats(y, testIdx)
	models := make(map[string]ModelScores, len(preds))
	for name, pred := range preds {
		models[name] = Scores(testY, pred)
	}

	metrics := TrainMetrics{
		Target:                       "probe or challenge versus assent among labeled replies",
		Train:                        len(trainIdx),
		Validation:                   len(validIdx),
		Test:                         len(testIdx),
		TestGroups:                   len(testGroupSet),
		TestChallenges:               testChallenges,
		TestProbes:                   testProbes,
		Parameters:                   saved["neural"].ParameterCount(),
		Epochs:                       epochs,
		ValidationBrier:              validation,
		Models:                       models,
		BaselineSelectedOnValidation: chosen,
		BrierImprovement:             Compare(testY, preds["neural"], preds[chosen], gatherStrings(groups, testIdx)),
	}

	if err := Seal(filepath.Join(dir, "model.enc"), key, "model", []SealedReplyModel{{
		Vocab:      Vocab,
		Parameters: saved,
		Prior:      priorVal,
		Version:    1,
	}}); err != nil {
		return TrainMetrics{}, err
	}

	heldout := make([]HeldoutPrediction, len(testIdx))
	for n, idx := range testIdx {
		pMap := make(map[string]float64, len(preds))
		for name, vec := range preds {
			pMap[name] = vec[n]
		}
		heldout[n] = HeldoutPrediction{
			ID:          rows[idx].ID,
			Observed:    rows[idx].Label,
			Predictions: pMap,
		}
	}
	if err := Seal(filepath.Join(dir, "heldout.enc"), key, "heldout", heldout); err != nil {
		return TrainMetrics{}, err
	}

	packed, err := Pack(metrics)
	if err != nil {
		return TrainMetrics{}, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "metrics.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return TrainMetrics{}, err
	}
	_, writeErr := f.Write(packed)
	closeErr := f.Close()
	if writeErr != nil {
		return TrainMetrics{}, writeErr
	}
	if closeErr != nil {
		return TrainMetrics{}, closeErr
	}
	return metrics, nil
}

// Predict evaluates a sealed reply model on a 1..5 block decision-token prefix.
func Predict(dir string, key []byte, prefix [][]string) (map[string]float64, error) {
	models, err := Unseal[SealedReplyModel](filepath.Join(dir, "model.enc"), key, "model")
	if err != nil {
		return nil, err
	}
	if len(models) != 1 {
		return nil, errors.New("unsupported model archive")
	}
	m := models[0]
	if m.Version != 1 || !equalStrings(m.Vocab, Vocab) || len(prefix) < 1 || len(prefix) > 5 {
		return nil, errors.New("unsupported model or context")
	}
	x := Encode(prefix)
	out := map[string]float64{"prior": m.Prior}
	for name, params := range m.Parameters {
		out[name] = InferOne(params, x)
	}
	return out, nil
}

// DecodePrefixJSON parses a JSON array of 1..5 decision-token string arrays.
func DecodePrefixJSON(raw string) ([][]string, error) {
	var prefix [][]string
	if err := json.Unmarshal([]byte(raw), &prefix); err != nil {
		return nil, err
	}
	return prefix, nil
}

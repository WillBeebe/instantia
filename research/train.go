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
	"unicode/utf8"

	researchfari "github.com/WillBeebe/instantia/fari5wave4/research"
)

// FeatureDim is 3 context slots * len(Vocab).
const FeatureDim = 3 * 23

// Encode converts a prefix of up to 5 decision-token blocks into a flat feature vector:
// slot 0 for the current assistant message, slots 1 and 2 for recent user/assistant history.
func Encode(prefix [][]string) []float64 {
	if len(prefix) > 5 {
		prefix = prefix[len(prefix)-5:]
	}
	cleaned, chunked := make([][]string, len(prefix)), false
	for i, blk := range prefix {
		for _, tok := range blk {
			if len(tok) <= 64 && utf8.ValidString(tok) {
				cleaned[i] = append(cleaned[i], tok)
			}
		}
		chunked = chunked || len(cleaned[i]) > 64
	}
	if !chunked {
		out, err := researchfari.TryEncodePrefix(cleaned)
		if err != nil {
			panic(fmt.Errorf("research.Encode: %w", err))
		}
		return out
	}
	acc := make([]float64, FeatureDim)
	for i := len(cleaned) - 1; i >= 0; i-- {
		for off := 0; off < len(cleaned[i]); off += 64 {
			sub := make([][]string, len(cleaned)-i)
			sub[0] = cleaned[i][off:min(off+64, len(cleaned[i]))]
			part, err := researchfari.TryEncodePrefix(sub)
			if err != nil {
				panic(fmt.Errorf("research.Encode chunk: %w", err))
			}
			for j, v := range part {
				acc[j] += v
			}
		}
	}
	return acc
}

func Split(rows []Episode) ([3][]int, []string, error) {
	in := make([]researchfari.SplitEpisodeIn, len(rows))
	for i, r := range rows {
		in[i] = researchfari.SplitEpisodeIn{Group: r.Group, Fingerprint: r.Fingerprint, Label: r.Label, AlsoIn: r.AlsoIn}
	}
	res, err := researchfari.TrySplitEpisodes(in)
	if err != nil {
		return [3][]int{}, nil, err
	}
	if !res.Ok {
		return [3][]int{}, nil, errors.New(res.Message)
	}
	toInts := func(s []int64) []int {
		out := make([]int, len(s))
		for i, v := range s {
			out[i] = int(v)
		}
		return out
	}
	return [3][]int{toInts(res.Bin0), toInts(res.Bin1), toInts(res.Bin2)}, res.Resolved, nil
}

// ModelScores holds Brier loss, AUROC, and average precision.
type ModelScores struct {
	Brier            float64 `json:"brier"`
	AUROC            float64 `json:"auroc"`
	AveragePrecision float64 `json:"average_precision"`
}

// Scores computes Brier score, tie-aware AUROC, and tie-aware average precision.
func Scores(y, p []float64) ModelScores {
	if len(y) != len(p) || len(y) == 0 {
		panic(fmt.Errorf("research.Scores: invalid input lengths len(y)=%d len(p)=%d", len(y), len(p)))
	}
	sc, err := researchfari.TryComputeScores(y, p)
	if err != nil {
		panic(fmt.Errorf("research.Scores: %w", err))
	}
	return ModelScores{Brier: sc.Brier, AUROC: sc.Auroc, AveragePrecision: sc.AveragePrecision}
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

func meanBrier(y, pred []float64, idxs []int) float64 {
	if len(idxs) == 0 {
		return 0
	}
	var weighted float64
	for off := 0; off < len(idxs); off += 4096 {
		end := min(off+4096, len(idxs))
		n := end - off
		yc, pc, ic := make([]float64, n), make([]float64, n), make([]int64, n)
		for j, idx := range idxs[off:end] {
			yc[j], pc[j], ic[j] = y[idx], pred[idx], int64(j)
		}
		v, err := researchfari.TryMeanBrierIndexed(yc, pc, ic)
		if err != nil {
			panic(fmt.Errorf("research.meanBrier: %w", err))
		}
		weighted += v * float64(n)
	}
	return weighted / float64(len(idxs))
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
	if len(sorted) <= 4096 {
		if v, err := researchfari.TryQuantileLinear(sorted, q); err == nil {
			return v
		}
	}
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	pos := q * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := min(lo+1, len(sorted)-1)
	return sorted[lo]*(1-(pos-float64(lo))) + sorted[hi]*(pos-float64(lo))
}

func Compare(y, pred, baseline []float64, groupIDs []string) BrierImprovement {
	gd, err := researchfari.TryComputeGroupDeltas(y, pred, baseline, groupIDs)
	if err != nil {
		sums := make(map[string]float64)
		cnts := make(map[string]float64)
		var groups []string
		var tot float64
		for i := range y {
			d := math.Pow(pred[i]-y[i], 2) - math.Pow(baseline[i]-y[i], 2)
			tot += d
			g := groupIDs[i]
			if _, ok := cnts[g]; !ok {
				groups = append(groups, g)
			}
			sums[g] += d
			cnts[g]++
		}
		gd.MeanDelta = tot / float64(len(y))
		for _, g := range groups {
			gd.GroupSums = append(gd.GroupSums, sums[g])
			gd.GroupCounts = append(gd.GroupCounts, cnts[g])
		}
	}
	m := len(gd.GroupSums)
	rng := rand.New(rand.NewPCG(31, 1))
	const draws = 2000
	samples := make([]float64, draws)
	for d := 0; d < draws; d++ {
		var sumVal, sumCount float64
		for k := 0; k < m; k++ {
			pick := rng.IntN(m)
			sumVal += gd.GroupSums[pick]
			sumCount += gd.GroupCounts[pick]
		}
		samples[d] = sumVal / sumCount
	}
	sort.Float64s(samples)
	return BrierImprovement{
		Gain:       gd.MeanDelta,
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

func gather[T any](src []T, idxs []int) []T {
	out := make([]T, len(idxs))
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

	testXs := gather(xs, testIdx)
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
	testY := gather(y, testIdx)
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
		BrierImprovement:             Compare(testY, preds["neural"], preds[chosen], gather(groups, testIdx)),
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

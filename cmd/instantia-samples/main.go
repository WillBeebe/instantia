// Command instantia-samples runs a synthetic, offline prioritization experiment.
// It has no role in signing a claim, changing a suite, or accepting evidence.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"time"

	"github.com/WillBeebe/instantia/calendar/after"
	"github.com/WillBeebe/instantia/calendar/before"
)

const (
	slates = 2048
	width  = 8
	day    = 86400
)

type slate [width]string

// Each slate has its own local date. The split also changes the RNG stream
// and UTC offset magnitudes. No case is selected by its outcome.
func generate(heldOut bool) []slate {
	year, firstOffset, seed := 2000, 60, uint64(43)
	if heldOut {
		year, firstOffset, seed = 2030, 30, 97
	}
	rng := rand.New(rand.NewPCG(seed, 119))
	start := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
	rows := make([]slate, slates)
	for i := range rows {
		date := start.AddDate(0, 0, i).Format(time.DateOnly)
		seen := make(map[string]bool)
		for j := 0; j < width; {
			sec := rng.IntN(day)
			sign := "+-"[rng.IntN(2)]
			mins := firstOffset + 60*rng.IntN(12)
			stamp := fmt.Sprintf("%sT%02d:%02d:%02d%c%02d:%02d", date, sec/3600, sec/60%60, sec%60, sign, mins/60, mins%60)
			if !seen[stamp] {
				rows[i][j] = stamp
				seen[stamp] = true
				j++
			}
		}
	}
	return rows
}

// Derive the expectation independently from the supplied local date.
func failures(stamp string) (int, int, error) {
	old, err := before.Format(stamp)
	if err != nil {
		return 0, 0, err
	}
	fixed, err := after.Format(stamp)
	if err != nil {
		return 0, 0, err
	}
	var original, correction int
	if old != stamp[:10] {
		original++
	}
	if fixed != stamp[:10] {
		correction++
	}
	return original, correction, nil
}

type example struct {
	Input string `json:"input"`
	Label int    `json:"label"`
}

func samples() error {
	training := make([]example, 0, slates*width)
	for _, row := range generate(false) {
		for _, stamp := range row {
			y, fixed, err := failures(stamp)
			if err != nil {
				return err
			}
			if fixed != 0 {
				return errors.New("corrected candidate failed a training case")
			}
			training = append(training, example{stamp, y})
		}
	}
	// Held-out inputs have no labels. The score command regenerates the
	// exact same slates only after receiving one committed index per slate.
	return json.NewEncoder(os.Stdout).Encode(struct {
		Train []example `json:"train"`
		Test  []slate   `json:"test"`
	}{training, generate(true)})
}

// All policies commit to one index using only the timestamps. Ties go to
// the earliest index. The oracle knows that the old formatter uses UTC.
func choose(row slate, model int) (map[string]int, error) {
	picks := map[string]int{"mlx": model, "midnight": 0, "direction": 0, "oracle": 0}
	nearest, directional := day+1, day+1
	found := false
	for i, stamp := range row {
		t, err := time.Parse(time.RFC3339, stamp)
		if err != nil {
			return nil, err
		}
		_, offset := t.Zone()
		s := t.Hour()*3600 + t.Minute()*60 + t.Second()
		if d := min(s, day-s); d < nearest {
			nearest, picks["midnight"] = d, i
		}
		d := s
		if offset < 0 {
			d = day - s
		}
		if d < directional {
			directional, picks["direction"] = d, i
		}
		if utc := s - offset; !found && (utc < 0 || utc >= day) {
			picks["oracle"], found = i, true
		}
	}
	return picks, nil
}

type score struct {
	BeforeHits int `json:"before_hits"`
	AfterHits  int `json:"after_hits"`
	ModelOnly  int `json:"model_only"`
	PolicyOnly int `json:"policy_only"`
}

func evaluate() error {
	// Null is not an index. Do not let JSON decode it as a zero pick.
	var choices []*int
	buf, err := io.ReadAll(io.LimitReader(os.Stdin, 65537))
	if err != nil || len(buf) > 65536 || json.Unmarshal(buf, &choices) != nil || len(choices) != slates {
		return fmt.Errorf("expected a JSON array of %d indices", slates)
	}
	for _, pick := range choices {
		if pick == nil || *pick < 0 || *pick >= width {
			return errors.New("invalid selection index")
		}
	}
	report := struct {
		Slates         int              `json:"slates"`
		Width          int              `json:"width"`
		BeforeFailures int              `json:"before_failures"`
		AfterFailures  int              `json:"after_failures"`
		Findable       int              `json:"findable"`
		Scores         map[string]score `json:"scores"`
	}{Slates: slates, Width: width, Scores: make(map[string]score)}
	for n, row := range generate(true) {
		picks, err := choose(row, *choices[n])
		if err != nil {
			return err
		}
		// Exhaustive evaluation provides the counterfactuals and the exact
		// uniform expectation. No label is fed back into the choices.
		var old, fixed [width]int
		count := 0
		for i, stamp := range row {
			old[i], fixed[i], err = failures(stamp)
			if err != nil {
				return err
			}
			count += old[i]
			report.AfterFailures += fixed[i]
		}
		report.BeforeFailures += count
		if count > 0 {
			report.Findable++
		}
		for policy, i := range picks {
			s := report.Scores[policy]
			s.BeforeHits += old[i]
			s.AfterHits += fixed[i]
			if old[picks["mlx"]] > old[i] {
				s.ModelOnly++
			} else if old[picks["mlx"]] < old[i] {
				s.PolicyOnly++
			}
			report.Scores[policy] = s
		}
	}
	return json.NewEncoder(os.Stdout).Encode(report)
}

func run() error {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "samples":
			return samples()
		case "score":
			return evaluate()
		}
	}
	return errors.New("usage: instantia-samples samples | score")
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

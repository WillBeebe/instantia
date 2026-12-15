package lab

import (
	"errors"
	"strings"
	"time"

	"github.com/WillBeebe/concordia"
	"github.com/WillBeebe/instantia"
	"github.com/WillBeebe/vestigium"
)

// StudyInput is also accepted by Nectere's dag-ctl aggregate. In real use
// operators must authenticate the keyring independently of the measurements.
type StudyInput struct {
	Schema    string                    `json:"schema"`
	Study     concordia.StudyDefinition `json:"study"`
	Keyring   concordia.Keyring         `json:"keyring"`
	Summaries []concordia.LabSummary    `json:"summaries"`
}

// study distributes the eight checked cases across two unequal synthetic
// cohorts. This describes the fixture, not a population failure probability.
func study(e instantia.Evidence, r instantia.Result) (StudyInput, concordia.AggregateResult, error) {
	var empty concordia.AggregateResult
	in := StudyInput{Schema: "nectere.concordia-input/v1", Study: concordia.StudyDefinition{
		Schema: concordia.StudySchema, StudyID: "calendar-" + r.ClaimSHA256, MetricName: "mismatch", ValueColumn: "mismatch", Unit: "indicator", MinSamplesPerLab: 1, MinLabs: 2,
	}, Keyring: concordia.Keyring{Schema: concordia.KeyringSchema}}
	cases := e.Challenge.Claim.Terms.Plan.Cases
	if r.Cases != 8 || len(cases) != 8 || len(e.Replay.Run.Actual) != 8 {
		return in, empty, errors.New("expected eight replayed cases")
	}
	for i, name := range []string{"lab-a", "lab-b"} {
		key, pin, err := concordia.GenerateLabKey(name)
		if err != nil {
			return in, empty, err
		}
		sk, err := key.ParsePrivateKey()
		if err != nil {
			return in, empty, err
		}
		in.Keyring.Labs = append(in.Keyring.Labs, pin)
		var csv strings.Builder
		csv.WriteString("mismatch\n")
		for j, tc := range cases {
			if (j < 3) != (i == 0) {
				continue
			}
			if e.Replay.Run.Actual[j] != tc.Expected {
				csv.WriteString("1\n")
			} else {
				csv.WriteString("0\n")
			}
		}
		summary, err := concordia.SummarizeCSV(strings.NewReader(csv.String()), in.Study, name, sk, concordia.SummarizeOptions{})
		if err != nil {
			return in, empty, err
		}
		in.Summaries = append(in.Summaries, summary)
	}
	a, err := concordia.Aggregate(in.Study, in.Keyring, in.Summaries, concordia.AggregateOptions{})
	if err == nil && (a.TotalCount != int64(r.Cases) || a.TotalSumScaled != int64(r.Failures)) {
		return in, empty, errors.New("signed summaries disagree with replay")
	}
	return in, a, err
}

// Preserve the record for the old revision while identifying what needs a
// fresh check. A correction to the formatter leaves unrelated work intact.
func recheck(original, revision, summary, independent []byte) ([]byte, []string, error) {
	g := vestigium.New()
	now := time.Now().UTC()
	for _, c := range []struct {
		id   string
		deps []string
		data []byte
	}{
		{"calendar", nil, original}, {"failure-rate", []string{"calendar"}, summary}, {"release", []string{"failure-rate"}, original}, {"other-study", nil, independent},
	} {
		_, err := g.Add(vestigium.ClaimInput{ID: c.id, Statement: c.id, Author: "instantia", EvidenceSHA256: vestigium.DigestBytes(c.data), Confidence: 1, Dependencies: c.deps, Expiry: now.Add(24 * time.Hour)}, now)
		if err != nil {
			return nil, nil, err
		}
	}
	hash := vestigium.DigestBytes(revision)
	if _, err := g.Revise(vestigium.ClaimRevision{ID: "calendar", EvidenceSHA256: &hash}, now); err != nil {
		return nil, nil, err
	}
	q, err := g.RevalidationQueue(now)
	if err != nil {
		return nil, nil, err
	}
	if len(q) != 2 || q[0].ClaimID != "failure-rate" || q[1].ClaimID != "release" {
		return nil, nil, errors.New("unexpected revalidation order")
	}
	graph, err := vestigium.MarshalJSONGraph(g)
	return graph, []string{q[0].ClaimID, q[1].ClaimID}, err
}

// Package lab runs the synthetic, single-operator cooperation exercise.
package lab

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/WillBeebe/instantia"
	"github.com/WillBeebe/instantia/admission"
	"github.com/WillBeebe/instantia/calendar"
	"github.com/WillBeebe/instantia/reproduction"
	"github.com/WillBeebe/instantia/settlement"
	"github.com/WillBeebe/instantia/transport"
	"github.com/WillBeebe/legatus"
)

type Summary struct {
	Before                  instantia.Result `json:"before"`
	After                   instantia.Result `json:"after"`
	PreviousReceiptRejected bool             `json:"previous_receipt_rejected"`
}
type Report struct {
	EvidenceResumedBytes int64 `json:"evidence_resumed_bytes"`
	Summary
	Admission    admission.Report    `json:"admission"`
	Reproduction reproduction.Report `json:"reproduction"`
	Delivery     settlement.Report   `json:"delivery"`
	Transport    string              `json:"transport"`
	FailureRatio string              `json:"fixture_failure_ratio"`
	Rechecks     []string            `json:"rechecks"`
}

func makeEvidence(rev string) (instantia.Evidence, instantia.Result, error) {
	var zero instantia.Evidence
	var empty instantia.Result
	runner, _, err := calendar.Resolve(rev)
	if err != nil {
		return zero, empty, err
	}
	var k [3]ed25519.PrivateKey
	for i := range k {
		_, k[i], err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return zero, empty, err
		}
	}
	c, err := instantia.Open(runner.Plan, k[0], k[1].Public().(ed25519.PublicKey), k[2].Public().(ed25519.PublicKey))
	if err != nil {
		return zero, empty, err
	}
	pin := c.Digest()
	ch, err := instantia.Search(c, pin, k[1], runner)
	if err != nil {
		return zero, empty, err
	}
	e, err := instantia.Replay(ch, pin, k[2], runner)
	if err != nil {
		return zero, empty, err
	}
	result, err := instantia.Verify(e, pin, runner)
	return e, result, err
}

func Demo() (Summary, instantia.Evidence, instantia.Evidence, error) {
	var s Summary
	before, b, err := makeEvidence("before")
	if err != nil {
		return s, before, instantia.Evidence{}, err
	}
	after, a, err := makeEvidence("after")
	if err != nil {
		return s, before, after, err
	}
	r, _, err := calendar.Resolve("after")
	if err != nil {
		return s, before, after, err
	}
	_, stale := instantia.Verify(before, a.ClaimSHA256, r)
	if stale == nil || b.Verdict != instantia.Confirmed || a.Verdict != instantia.Survived || a.Cases != b.Cases {
		return s, before, after, errors.New("unexpected regression outcome")
	}
	return Summary{Before: b, After: a, PreviousReceiptRejected: true}, before, after, nil
}

// AgentReport keeps the report portable to Legatus. The summary alone is
// never accepted as evidence by the verifier.
func AgentReport(project, status, summary string, result any) ([]byte, error) {
	return json.Marshal(map[string]any{"schema": "agent-report/v1", "project": project, "status": status, "summary": summary, "result": result})
}

// Drill returns exportable synthetic artifacts without writing to any workspace.
// Build is opt-in. The default path needs no compiler after installation.
func Drill(ctx context.Context, build bool) (Report, map[string][]byte, error) {
	var report Report
	s, before, after, err := Demo()
	if err != nil {
		return report, nil, err
	}
	report.Summary = s
	pin := s.Before.ClaimSHA256
	files := map[string][]byte{}
	put := func(name string, v any) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		files[name] = raw
		return nil
	}
	if err := put("evidence.json", before); err != nil {
		return report, nil, err
	}
	if err := put("fixed.json", after); err != nil {
		return report, nil, err
	}
	evidence := files["evidence.json"]
	report.Admission, err = admission.Run(pin)
	if err != nil {
		return report, nil, fmt.Errorf("admission: %w", err)
	}
	_, src, err := calendar.Resolve("before")
	if err != nil {
		return report, nil, err
	}
	if build {
		report.Reproduction, err = reproduction.Build(ctx, pin, src)
	} else {
		report.Reproduction, err = reproduction.Run(pin, src)
	}
	if err != nil {
		return report, nil, fmt.Errorf("reproduction: %w", err)
	}
	if report.Reproduction.SourceSHA256 != s.Before.CandidateSHA256 {
		return report, nil, errors.New("wrong candidate source")
	}
	pins, proof, err := settlement.Issue(pin, evidence)
	if err != nil {
		return report, nil, err
	}
	req, err := transport.Prepare("synthetic-call", pins, proof, evidence)
	if err != nil {
		return report, nil, err
	}
	if err := put("request.json", req); err != nil {
		return report, nil, err
	}
	var received transport.Request
	if err := json.Unmarshal(files["request.json"], &received); err != nil {
		return report, nil, err
	}
	receipt, err := settlement.Verify(pins, proof, evidence)
	if err != nil {
		return report, nil, err
	}
	delivered, offset, err := deliver(ctx, evidence, receipt.EvidenceSHA256)
	if err != nil {
		return report, nil, err
	}
	report.EvidenceResumedBytes = offset
	report.Delivery, err = transport.VerifyReceived(pins, received.Arguments.Handoff, delivered)
	if err != nil {
		return report, nil, err
	}
	report.Transport = "Prepared and verified offline. No call placed."
	in, aggregate, err := study(before, s.Before)
	if err != nil {
		return report, nil, fmt.Errorf("study: %w", err)
	}
	report.FailureRatio = aggregate.WeightedMeanExactRatio
	for k, v := range map[string]any{"pins.json": pins, "delivery.json": proof, "study.json": in, "aggregate.json": aggregate} {
		if err := put(k, v); err != nil {
			return report, nil, err
		}
	}
	files["vestigium.json"], report.Rechecks, err = recheck(evidence, files["fixed.json"], files["aggregate.json"], []byte("unrelated control"))
	if err != nil {
		return report, nil, err
	}
	var inputs []legatus.Input
	for _, panel := range []struct {
		name, status, summary string
		result                any
	}{
		{"instantia", "attention", "The original formatter changed the date. The correction passed all eight cases.", s},
		{"fabrica", "ok", "The synthetic reservation was released. No work permission was granted.", report.Admission},
		{"casus", "ok", "The interrupted transfer resumed. Duplicate delivery was refused.", report.Reproduction},
		{"nexum", "ok", "The owner accepted delivery of the evidence after witness review.", report.Delivery},
		{"concordia", "ok", "Two local cohorts reported four mismatches across eight cases.", aggregate},
		{"vestigium", "attention", "Recheck the failure rate before revisiting the release.", map[string]any{"queue": report.Rechecks}},
	} {
		raw, err := AgentReport(panel.name, panel.status, panel.summary, panel.result)
		if err != nil {
			return report, nil, err
		}
		name := panel.name + "-report.json"
		files[name] = raw
		inputs = append(inputs, legatus.Input{Source: name, Data: raw})
	}
	data := legatus.Ingest(inputs, legatus.Options{Title: "Instantia · Calendar replay"})
	if data.Counts.Valid != len(inputs) {
		return report, nil, errors.New("invalid dashboard input")
	}
	files["dashboard.html"], err = legatus.RenderHTMLBytes(data)
	if err != nil {
		return report, nil, err
	}
	return report, files, nil
}

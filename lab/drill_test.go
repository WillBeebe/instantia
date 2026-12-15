package lab

import (
	"context"
	"encoding/json"
	"github.com/WillBeebe/instantia"
	"github.com/WillBeebe/instantia/calendar"
	"github.com/WillBeebe/instantia/settlement"
	"testing"
)

func TestCooperation(t *testing.T) {
	r, f, err := Drill(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if r.EvidenceResumedBytes <= 0 || r.FailureRatio != "1/2" || !r.PreviousReceiptRejected || r.Before.Failures != 4 || r.Before.Cases != 8 || r.After.Failures != 0 || r.Before.Smallest.Input != "2024-03-01T00:30:00+01:00" || r.After.Verdict != instantia.Survived || r.Admission.AuthorizationGranted || !r.Reproduction.Casus.Accepted || len(f["dashboard.html"]) == 0 {
		t.Fatalf("unexpected result %+v", r)
	}
	var proof settlement.Proof
	var pins settlement.Pins
	if json.Unmarshal(f["delivery.json"], &proof) != nil || json.Unmarshal(f["pins.json"], &pins) != nil {
		t.Fatal("bad delivery")
	}
	if _, err = settlement.Verify(pins, proof, f["evidence.json"]); err != nil {
		t.Fatal(err)
	}
	if _, err = settlement.Verify(pins, proof, f["fixed.json"]); err == nil {
		t.Fatal("replacement accepted")
	}
	for _, name := range []string{"evidence.json", "fixed.json"} {
		e, err := instantia.Decode[instantia.Evidence](f[name])
		if err != nil {
			t.Fatal(err)
		}
		c := e.Challenge.Claim
		runner, err := calendar.Lookup(c.Terms.Plan.CandidateSHA256)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := instantia.Verify(e, c.Digest(), runner); err != nil {
			t.Fatal(err)
		}
	}
}

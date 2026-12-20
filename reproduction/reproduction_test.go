package reproduction_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/WillBeebe/casus"
	"github.com/WillBeebe/instantia/reproduction"
	"github.com/WillBeebe/speculum"
	"github.com/WillBeebe/speculum/tessera"
	"github.com/WillBeebe/speculum/witness"
)

func TestRun(t *testing.T) {
	for _, data := range [][]byte{
		{0, 255},
		[]byte("date format: preserve original offset"),
		bytes.Repeat([]byte("0123456789"), 60001),
	} {
		t.Run(fmt.Sprint(len(data)), func(t *testing.T) {
			t.Parallel()
			claim := strings.Repeat("0", 64)
			expected := fmt.Sprintf("%x", sha256.Sum256(data))
			report, err := reproduction.Run(claim, data)
			if err != nil {
				t.Fatal(err)
			}
			if report.ClaimSHA256 != claim || report.CandidateSHA256 != expected ||
				report.PairSHA256 == "" || report.RequestID == "" ||
				!report.ReplayRejected || !report.ClaimChangeRejected {
				t.Fatalf("incorrect challenge evidence: %+v", report)
			}
			o := report.Casus.Observations
			if !report.Casus.Accepted || !casus.Check(o).Accepted ||
				o.ArtifactSHA256 != expected || o.ReceivedSHA256 != expected ||
				o.ArtifactBytes != int64(len(data)) || o.ResumedBytes != int64(len(data)/2) ||
				report.FirstDifference != int64(len(data)/2) {
				t.Fatalf("incorrect transfer or comparison: %+v", report)
			}
			if fmt.Sprintf("%x", sha256.Sum256(data)) != expected {
				t.Fatal("drill modified caller's candidate")
			}
			wire, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			for _, forbidden := range []string{"private", "signing_key", "identity", "encryption", "instantia-reproduction-", "date format:"} {
				if bytes.Contains(wire, []byte(forbidden)) {
					t.Errorf("unexpected %q in exported report", forbidden)
				}
			}
		})
	}
}

func TestRunRejectsInvalidInputs(t *testing.T) {
	for _, digest := range []string{"", strings.Repeat("f", 63), strings.Repeat("A", 64), strings.Repeat("x", 64)} {
		if _, err := reproduction.Run(digest, []byte("ok")); err == nil {
			t.Errorf("accepted claim %q", digest)
		}
	}
	for _, data := range [][]byte{nil, {0}} {
		if _, err := reproduction.Run(strings.Repeat("a", 64), data); err == nil {
			t.Errorf("accepted insufficient data for a partial delivery: %d bytes", len(data))
		}
	}
}

func TestOpenBindsPairCandidateClaimAndTime(t *testing.T) {
	now := time.Now().UTC()
	owner, a, err := speculum.GenerateKeyPair(witness.Owner, now)
	if err != nil {
		t.Fatal(err)
	}
	_, b, err := speculum.GenerateKeyPair(witness.Witness, now)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tessera.NewPair(a.Public, a.PublicID, b.Public, b.PublicID)
	if err != nil {
		t.Fatal(err)
	}
	record, pin, err := pair.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	claim, candidate, other := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	request, err := witness.Issue(witness.Pair(pair), witness.Inputs{Source: candidate, Recipe: claim}, owner.Identity, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reproduction.Open(record, pin, claim, candidate, request, now); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, pair, claim, candidate string
		at                           time.Time
	}{
		{"wrong pair", other, claim, candidate, now},
		{"wrong claim", pin, other, candidate, now},
		{"wrong candidate", pin, claim, other, now},
		{"expired", pin, claim, candidate, now.Add(witness.Lifetime)},
	} {
		if _, err := reproduction.Open(record, tc.pair, tc.claim, tc.candidate, request, tc.at); err == nil {
			t.Errorf("accepted %s", tc.name)
		}
	}
}

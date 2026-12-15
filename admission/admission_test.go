package admission

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAdmissionDrill(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	claim := strings.Repeat("ab", 32)
	got, err := Run(claim)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Synthetic || got.ClaimSHA256 != claim || !got.Discovered || !got.Qualified ||
		!got.AgreementVerified || !got.InvitationVerified || !got.ReplayRejected ||
		!got.CapacityReserved || !got.CapacityReleased || got.AuthorizationGranted {
		t.Fatalf("incomplete drill: %+v", got)
	}
	b, err := json.Marshal(got)
	if err != nil || !strings.Contains(string(b), `"authorization_granted":false`) {
		t.Fatalf("report must explicitly deny execution: %s (%v)", b, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("mailbox cleanup failed: %v (%v)", files, err)
	}
}

func TestInvalidClaim(t *testing.T) {
	valid := strings.Repeat("ab", 32)
	for _, bad := range []string{"", valid[:63], valid + "0", strings.ToUpper(valid), "g" + valid[1:], "sha256:" + valid} {
		if got, err := Run(bad); err == nil || got != (Report{}) {
			t.Errorf("invalid claim %q returned %+v, %v", bad, got, err)
		}
	}
}

func TestQualificationRequiresFullScore(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	if err := qualify("replay", "yes", now); err == nil {
		t.Fatal("incorrect answer met qualification threshold")
	}
}

func TestClaimBinding(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	claim := strings.Repeat("a", 64)
	a, err := agree(claim, now)
	if err != nil {
		t.Fatal(err)
	}
	b, err := agree(strings.Repeat("b", 64), now)
	if err != nil {
		t.Fatal(err)
	}
	if a.TermsDigest == b.TermsDigest || a.ProposalDigest == b.ProposalDigest {
		t.Fatal("different claims yielded interchangeable terms")
	}
	if a.Terms.Tools.Required[0] != replayScope(claim) || !a.Terms.Review.RequireHumanApproval ||
		!a.Terms.Review.RequireIndependentWitness || a.Terms.Budget.MaxCents != 0 {
		t.Fatal("incorrect agreement terms")
	}

	// Recover fixture keys only for these rejection tests. A real verifier
	// obtains trusted pins independently of the agreement.
	pins := make(map[string]string)
	for _, approval := range a.Approvals {
		pins[approval.PartyID] = approval.PublicKey
	}
	if err := CheckAgreement(a, pins, claim, now, now.Add(lease-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := CheckAgreement(a, pins, strings.Repeat("b", 64), now, now); err == nil {
		t.Fatal("agreement accepted for a different claim")
	}
	if err := CheckAgreement(a, pins, claim, now, now.Add(lease)); err == nil {
		t.Fatal("expired agreement accepted")
	}
	if err := CheckAgreement(a, pins, claim, now.Add(-time.Second), now); err == nil {
		t.Fatal("agreement accepted under a different window")
	}
	pins[witness] = pins[requester]
	if err := CheckAgreement(a, pins, claim, now, now); err == nil {
		t.Fatal("duplicate party key accepted")
	}
}

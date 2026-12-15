package admission

import (
	"errors"
	"time"

	"github.com/WillBeebe/pactum"
)

// The scoped tool ID puts the exact claim into both approvals. Only a local,
// zero-cost replay for one minute with separate review may be proposed.
func policy(party, scope string, now time.Time) pactum.Policy {
	start, end := now.Format(time.RFC3339), now.Add(lease).Format(time.RFC3339)
	duration := int64(lease / time.Second)
	return pactum.Policy{
		Schema: pactum.PolicySchema, PartyID: party,
		Tools:       &pactum.ToolPolicy{Allowed: []string{scope}, Required: []string{scope}},
		DataRegions: []string{"local"},
		Budget: &pactum.BudgetPolicy{
			Currency: new("USD"), MinCents: new(int64), MaxCents: new(int64),
		},
		CompletionWindow: &pactum.CompletionWindowPolicy{
			Earliest: &start, Latest: &end, MinDurationSeconds: &duration, MaxDurationSeconds: &duration,
		},
		Review: &pactum.ReviewPolicy{
			MinReviewers: new(1), MaxReviewers: new(1),
			RequireIndependentWitness: new(true), RequireHumanApproval: new(true),
			AllowedModes: []string{"replay"}, RequiredModes: []string{"replay"},
		},
	}
}

func agree(claimSHA256 string, now time.Time) (pactum.Agreement, error) {
	var empty pactum.Agreement
	scope := replayScope(claimSHA256)
	terms, err := pactum.Negotiate(policy(requester, scope, now), policy(witness, scope, now))
	if err != nil {
		return empty, err
	}
	if !terms.Feasible || terms.Proposal == nil {
		return empty, errors.New("no mutually acceptable replay policy")
	}
	var approvals []pactum.Approval
	pins := make(map[string]string)
	for _, party := range []string{requester, witness} {
		key, err := pactum.GenerateKeypair(party)
		if err != nil {
			return empty, err
		}
		pins[party] = key.PublicKey
		approval, err := pactum.ApproveProposal(*terms.Proposal, key, now.Format(time.RFC3339))
		if err != nil {
			return empty, err
		}
		approvals = append(approvals, approval)
	}
	agreement, err := pactum.BindApprovals(*terms.Proposal, approvals, pins, nil)
	if err != nil {
		return empty, err
	}
	if err := CheckAgreement(agreement, pins, claimSHA256, now, now); err != nil {
		return empty, err
	}
	return agreement, nil
}

// CheckAgreement checks the signed terms against independently selected pins,
// claim and start time. Successful verification never grants permission to run.
func CheckAgreement(agreement pactum.Agreement, pins map[string]string, claimSHA256 string, start, now time.Time) error {
	if !pactum.IsValidDigest("sha256:" + claimSHA256) {
		return errors.New("expected a lowercase SHA-256 claim digest")
	}
	if start.IsZero() || start.Nanosecond() != 0 || now.Before(start) || !now.Before(start.Add(lease)) {
		return errors.New("outside the pinned one-minute replay window")
	}
	if pins[requester] == "" || pins[witness] == "" || pins[requester] == pins[witness] {
		return errors.New("two distinct approval pins required")
	}
	if err := pactum.VerifyAgreement(agreement, pins, pactum.VerifyOptions{}); err != nil {
		return err
	}
	scope := replayScope(claimSHA256)
	expected, err := pactum.Negotiate(policy(requester, scope, start.UTC()), policy(witness, scope, start.UTC()))
	if err != nil {
		return err
	}
	if !expected.Feasible || expected.Proposal == nil || agreement.ProposalDigest != expected.Proposal.ProposalDigest || agreement.Revision != 1 {
		return errors.New("approval for another proposal")
	}
	return nil
}

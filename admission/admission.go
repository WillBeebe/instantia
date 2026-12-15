// Package admission rehearses advisory checks for one replay claim.
// It never runs the replay or grants permission to do so.
package admission

import (
	"errors"
	"fmt"
	"time"

	"github.com/WillBeebe/pactum"
)

const (
	requester = "requester"
	witness   = "witness"
	lease     = time.Minute
)

// Report is a summary of a synthetic drill. No credentials leave the drill.
type Report struct {
	ClaimSHA256          string `json:"claim_sha256"`
	Synthetic            bool   `json:"synthetic"`
	Discovered           bool   `json:"discovered"`
	Qualified            bool   `json:"qualified"`
	AgreementVerified    bool   `json:"agreement_verified"`
	InvitationVerified   bool   `json:"invitation_verified"`
	ReplayRejected       bool   `json:"replay_rejected"`
	CapacityReserved     bool   `json:"capacity_reserved"`
	CapacityReleased     bool   `json:"capacity_released"`
	AuthorizationGranted bool   `json:"authorization_granted"`
}

func replayScope(claimSHA256 string) string { return "instantia.replay/" + claimSHA256 }

// Run takes a lowercase hex digest of the claim chosen by the caller.
// On failure it returns no successful checks, even if earlier stages passed.
func Run(claimSHA256 string) (Report, error) {
	if !pactum.IsValidDigest("sha256:" + claimSHA256) {
		return Report{}, errors.New("expected a lowercase SHA-256 claim digest")
	}
	now := time.Now().UTC().Truncate(time.Second)
	scope := replayScope(claimSHA256)
	if err := discover(scope, now); err != nil {
		return Report{}, fmt.Errorf("forum: %w", err)
	}
	if err := qualify(scope, "no", now); err != nil {
		return Report{}, fmt.Errorf("probatio: %w", err)
	}
	agreement, err := agree(claimSHA256, now)
	if err != nil {
		return Report{}, fmt.Errorf("pactum: %w", err)
	}
	if err := invite(scope, agreement.AgreementDigest, now); err != nil {
		return Report{}, fmt.Errorf("posta: %w", err)
	}
	if err := reserve(agreement, now); err != nil {
		return Report{}, fmt.Errorf("fabrica: %w", err)
	}
	return Report{
		ClaimSHA256: claimSHA256, Synthetic: true, Discovered: true, Qualified: true,
		AgreementVerified: true, InvitationVerified: true, ReplayRejected: true,
		CapacityReserved: true, CapacityReleased: true, AuthorizationGranted: false,
	}, nil
}

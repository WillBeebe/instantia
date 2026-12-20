package admission

import (
	"errors"
	"time"

	"github.com/WillBeebe/forum"
)

func discover(scope string, now time.Time) error {
	pub, key, err := forum.GenerateKeypair()
	if err != nil {
		return err
	}
	const issuer = "directory"
	trust, err := forum.NewTrustStore(forum.TrustConfig{
		Schema: forum.TrustSchemaV1,
		Issuers: []forum.TrustedIssuer{{
			IssuerID: issuer, PublicKey: forum.EncodePublicKey(pub), AllowedPeers: []string{witness},
		}},
	})
	if err != nil {
		return err
	}
	dir, err := forum.NewDirectory(trust)
	if err != nil {
		return err
	}
	listing, err := forum.SignListing(forum.ServiceListing{
		Schema: forum.ListingSchemaV1, PeerID: witness, IssuerID: issuer, Revision: 1,
		IssuedAt: now, ExpiresAt: now.Add(lease), Capabilities: []string{scope},
		Availability: forum.AvailabilityAvailable, AvailableSlots: 1, CostUnit: "USD",
	}, key)
	if err != nil {
		return err
	}
	if err := dir.Upsert(listing, now); err != nil {
		return err
	}
	return checkCandidate(dir, scope, now)
}

func checkCandidate(dir *forum.Directory, scope string, now time.Time) error {
	var zero uint64
	result, err := dir.Search(forum.Query{
		Capabilities: []string{scope}, MinAvailability: forum.AvailabilityAvailable,
		MinSlots: 1, CostUnit: "USD", MaxBudget: &zero,
	}, now)
	if err != nil {
		return err
	}
	if !result.AdvisoryOnly || result.AuthorizationGranted || len(result.Candidates) != 1 ||
		result.Candidates[0].PeerID != witness || !result.Candidates[0].ExactCapabilitySet {
		return errors.New("expected one advisory match for the selected witness and claim")
	}
	return nil
}

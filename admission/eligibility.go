package admission

import (
	"crypto/rand"
	"errors"
	"time"

	"github.com/WillBeebe/forum"
	"github.com/WillBeebe/probatio"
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

// The fixture answer models a low-stakes protocol check, not a competence test.
func qualify(scope, response string, now time.Time) error {
	const issuer, model, toolchain = "assessor", "fixture", "instantia-v1"
	pub, key, err := probatio.GenerateKeypair()
	if err != nil {
		return err
	}
	suite := probatio.Suite{
		Schema: probatio.SuiteSchema, SuiteID: "replay", Version: "1",
		Cases: []probatio.ChallengeCase{{ID: "consent", Prompt: "Does a digest alone authorize execution?"}},
	}
	answers := probatio.AnswerKey{
		Schema: probatio.AnswerKeySchema, SuiteID: suite.SuiteID, Version: suite.Version,
		Nonce:   rand.Text(),
		Answers: []probatio.ExpectedAnswer{{ID: "consent", Expected: "no", MatchMode: probatio.MatchModeExact}},
	}
	suite, digest, err := probatio.CommitSuite(suite, answers)
	if err != nil {
		return err
	}
	sub := probatio.Submission{
		Schema: probatio.SubmissionSchema, SuiteID: suite.SuiteID, SuiteVersion: suite.Version,
		SuiteDigest: digest, Subject: witness, Model: model, Toolchain: toolchain, SubmittedAt: now,
		Responses: []probatio.SubmissionResponse{{ID: "consent", Output: response}},
	}
	cred, _, err := probatio.IssueCredential(suite, answers, sub, probatio.IssueOptions{
		Issuer: issuer, PrivateKey: key, Context: scope, IssuedAt: now, TTL: lease,
	})
	if err != nil {
		return err
	}
	return probatio.VerifyCredential(cred, probatio.VerifyOptions{
		PinnedPublicKey: pub, ExpectedIssuer: issuer, ExpectedSubject: witness, ExpectedContext: scope,
		ExpectedSuiteDigest: digest, ExpectedModel: model, ExpectedToolchain: toolchain,
		MinScore: 1, MinScoreRatio: 1, Now: now,
	})
}

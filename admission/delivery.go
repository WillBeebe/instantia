package admission

import (
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/WillBeebe/fabrica"
	"github.com/WillBeebe/pactum"
	"github.com/WillBeebe/posta"
)

func invitation(scope, digest string) posta.Invitation {
	return posta.Invitation{
		Schema: posta.InvitationSchema, InvitationID: "replay", WorkRef: scope,
		Action: "verify", Summary: "Synthetic replay invitation. Separate approval required.",
		ArtifactDigests: map[string]string{"agreement": digest},
	}
}

func invite(scope, digest string, now time.Time) (err error) {
	sender, err := posta.GenerateIdentity(requester)
	if err != nil {
		return err
	}
	recipient, err := posta.GenerateIdentity(witness)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "instantia-mail-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	clock := func() time.Time { return now }
	box, err := posta.OpenMailboxWithClock(dir, clock)
	if err != nil {
		return err
	}
	want := invitation(scope, digest)
	env, _, err := box.DepositInvitation(sender, recipient.Public, want, posta.SealOptions{Now: now, TTL: lease})
	if err != nil {
		return err
	}
	opened, err := box.Open(env.EnvelopeID, recipient, sender.Public, posta.OpenOptions{Now: now})
	if err != nil {
		return err
	}
	if opened.SenderID != requester || opened.RecipientID != witness || !reflect.DeepEqual(opened.Invitation, want) {
		return errors.New("invitation does not match the approved replay")
	}
	// Reopen the mailbox so the duplicate check also exercises persisted markers.
	box, err = posta.OpenMailboxWithClock(dir, clock)
	if err != nil {
		return err
	}
	if _, err := box.Open(env.EnvelopeID, recipient, sender.Public, posta.OpenOptions{Now: now}); !errors.Is(err, posta.ErrReplay) {
		return errors.New("expected suppression of duplicate invitation")
	}
	return nil
}

func reserve(agreement pactum.Agreement, now time.Time) error {
	inventory := fabrica.Inventory{Machines: []fabrica.Machine{{
		ID: witness, CPUMilli: 1000, MemoryMiB: 256,
	}}}
	scheduler, err := fabrica.NewScheduler(inventory, fabrica.WithClock(fabrica.NewManualClock(now)))
	if err != nil {
		return err
	}
	req := fabrica.ReserveRequest{
		RequestID: agreement.AgreementDigest, Owner: requester, AllowedMachines: []string{witness},
		CPUMilli: 1000, MemoryMiB: 256, DurationSeconds: agreement.Terms.CompletionWindow.MaxDurationSeconds,
	}
	r, err := scheduler.Reserve(req)
	if err != nil {
		return err
	}
	active, err := scheduler.CheckCurrent(r.ID, r.FenceToken)
	if err != nil {
		return err
	}
	if active.RequestID != req.RequestID || active.MachineID != witness || active.Owner != requester ||
		active.Cost != 0 || !active.ExpiresAt.Equal(now.Add(lease)) {
		return errors.New("unexpected capacity grant")
	}
	released, err := scheduler.ReleaseFenced(r.ID, r.FenceToken)
	if err != nil {
		return err
	}
	if released.Status != fabrica.StatusReleased || len(scheduler.ListReservations(true)) != 0 {
		return errors.New("reservation still active after release")
	}
	if _, err := scheduler.CheckCurrent(r.ID, r.FenceToken); !errors.Is(err, fabrica.ErrAlreadyReleased) {
		return errors.New("released grant still current")
	}
	return nil
}

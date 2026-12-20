package admission

import (
	"errors"
	"time"

	"github.com/WillBeebe/fabrica"
	"github.com/WillBeebe/pactum"
)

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

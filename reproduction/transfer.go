package reproduction

import (
	"bytes"
	"context"
	"errors"
	"os"

	"github.com/WillBeebe/casus"
	"github.com/WillBeebe/nexum/v3/portus"
	"github.com/WillBeebe/speculum"
)

// Casus uses the Portus CLI convention. Translate the actual library result
// only after checking the specific failure, including duplicate publication.
func exitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, portus.ErrInterrupted):
		return 2
	default:
		return 1
	}
}

func deliver(src, dest string, changed []byte, digest speculum.FileDigest) (casus.Observations, error) {
	approval := portus.Approval{SHA256: digest.SHA256, Size: digest.Size}
	ctx := context.Background()
	transfer := func(limit int64) (portus.Result, error) {
		f, err := os.Open(src)
		if err != nil {
			return portus.Result{}, err
		}
		defer f.Close()
		return portus.Transfer(ctx, f, dest, approval, portus.Options{MaxBytes: limit})
	}
	var o casus.Observations
	o.Schema, o.ArtifactBytes, o.ArtifactSHA256 = casus.Schema, digest.Size, digest.SHA256
	_, err := portus.Transfer(ctx, bytes.NewReader(changed), dest, approval, portus.Options{})
	if !errors.Is(err, portus.ErrIntegrity) {
		return o, errors.Join(errors.New("expected Portus to reject the changed bytes"), err)
	}
	o.BadInputExit = exitCode(err)

	limit := digest.Size / 2
	first, err := transfer(limit)
	if !errors.Is(err, portus.ErrInterrupted) || first.WrittenBytes != limit {
		return o, errors.Join(errors.New("expected a controlled partial transfer"), err)
	}
	o.InterruptionExit = exitCode(err)
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		return o, errors.Join(errors.New("partial destination should be absent"), err)
	}
	resumed, err := transfer(0)
	if err != nil {
		return o, err
	}
	if resumed.ResumedBytes != limit || resumed.WrittenBytes != digest.Size-limit {
		return o, errors.New("delivery did not resume at the saved offset")
	}
	o.ResumedBytes = resumed.ResumedBytes
	before, err := os.Stat(dest)
	if err != nil {
		return o, err
	}
	// Identical re-publication is idempotent and leaves the destination intact.
	idem, err := transfer(0)
	if err != nil || !idem.AlreadyPublished || idem.SHA256 != digest.SHA256 {
		return o, errors.Join(errors.New("expected idempotent retry on matching destination"), err)
	}
	// Conflicting content at an existing destination must still be refused with os.ErrExist.
	changedDigest, err := speculum.HashReader(bytes.NewReader(changed))
	if err != nil {
		return o, err
	}
	changedApproval := portus.Approval{SHA256: changedDigest.SHA256, Size: changedDigest.Size}
	_, err = portus.Transfer(ctx, bytes.NewReader(changed), dest, changedApproval, portus.Options{})
	if !errors.Is(err, os.ErrExist) {
		return o, errors.Join(errors.New("expected conflicting duplicate publication to be refused"), err)
	}
	o.DuplicateExit = exitCode(err)
	after, err := os.Stat(dest)
	if err != nil {
		return o, err
	}
	received, err := speculum.HashFile(dest)
	if err != nil {
		return o, err
	}
	o.DuplicateUnchanged = os.SameFile(before, after) && before.ModTime().Equal(after.ModTime()) && received == digest
	o.ReceivedSHA256 = received.SHA256
	return o, nil
}

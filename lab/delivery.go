package lab

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/WillBeebe/instantia"
	"github.com/WillBeebe/nexum/v3/portus"
)

// Pins come from the already verified handoff. The receiving side gets only
// the evidence bytes, independent of any in-process claim or runner.
func deliver(ctx context.Context, raw []byte, digest string) ([]byte, int64, error) {
	dir, err := os.MkdirTemp("", "instantia-receive-")
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "evidence.json")
	approval := portus.Approval{SHA256: digest, Size: int64(len(raw))}
	offset := approval.Size / 2
	if _, err = portus.Transfer(ctx, bytes.NewReader(raw), path, approval, portus.Options{MaxBytes: offset}); !errors.Is(err, portus.ErrInterrupted) {
		return nil, 0, errors.New("expected a partial proof transfer")
	}
	res, err := portus.Transfer(ctx, bytes.NewReader(raw), path, approval, portus.Options{})
	if err != nil {
		return nil, 0, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	if res.ResumedBytes != offset || instantia.SHA256(b) != digest {
		return nil, 0, errors.New("evidence delivery mismatch")
	}
	return b, res.ResumedBytes, nil
}

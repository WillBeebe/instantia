// Package research implements Instantia's offline historical replay, decision
// matrix, prospective signed genesis, and synthetic prioritization models in
// pure Go backed by compiled Fari 4 policies.
package research

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// Magic prefixes framed AES-256-GCM research streams (wire-compatible with INST1).
	Magic = "INST1\x00"
	// MaxFrameSize bounds a single encrypted frame in bytes.
	MaxFrameSize = 16 * 1024 * 1024
)

var (
	// ErrInvalidKey reports a missing, symlinked, overly permissive, or wrong-length key file.
	ErrInvalidKey = errors.New("expected private key file with mode 0600 and 32 bytes")
	// ErrInvalidStream reports a truncated, tampered, malformed, or wrong-key stream.
	ErrInvalidStream = errors.New("invalid or unauthenticated research stream")
)

// Keyfile reads (or exclusively creates with mode 0600) a 32-byte symmetric key.
func Keyfile(path string, create bool) ([]byte, error) {
	if create {
		key := make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, key); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		_, writeErr := f.Write(key)
		closeErr := f.Close()
		if writeErr != nil {
			_ = os.Remove(path)
			return nil, writeErr
		}
		if closeErr != nil {
			_ = os.Remove(path)
			return nil, closeErr
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return nil, ErrInvalidKey
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, ErrInvalidKey
	}
	return key, nil
}

// Pack encodes v as compact, sorted-key, ASCII-only canonical JSON without HTML escaping.
// Rejects non-finite floating-point numbers.
func Pack(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	return escapeNonASCII(raw), nil
}

func escapeNonASCII(in []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(in))
	for len(in) > 0 {
		b := in[0]
		if b < utf8.RuneSelf {
			out.WriteByte(b)
			in = in[1:]
			continue
		}
		r, size := utf8.DecodeRune(in)
		in = in[size:]
		if r <= 0xFFFF {
			fmt.Fprintf(&out, `\u%04x`, r)
		} else {
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, r1, r2)
		}
	}
	return out.Bytes()
}

func hmacSHA256(key []byte, parts ...[]byte) []byte {
	mac := hmac.New(sha256.New, key)
	for _, p := range parts {
		_, _ = mac.Write(p)
	}
	return mac.Sum(nil)
}

// Ident computes a keyed domain-separated HMAC-SHA256 identifier over parts.
func Ident(key []byte, parts ...any) (string, error) {
	if parts == nil {
		parts = []any{}
	}
	packed, err := Pack(parts)
	if err != nil {
		return "", err
	}
	sum := hmacSHA256(key, []byte("instantia/id/v1\x00"), packed)
	return hex.EncodeToString(sum), nil
}

func streamAEAD(key, header []byte, purpose string) (cipher.AEAD, error) {
	purposeBytes, err := Pack(purpose)
	if err != nil {
		return nil, err
	}
	derived := hmacSHA256(key, []byte("instantia/frame/v1\x00"), header, purposeBytes)
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func frameNonce(n uint64) []byte {
	var nonce [12]byte
	binary.BigEndian.PutUint64(nonce[4:], n)
	return nonce[:]
}

// Seal writes records into a new mode-0600 framed AES-256-GCM file with an
// authenticated end-of-stream frame. Refuses to overwrite existing files.
func Seal[T any](path string, key []byte, purpose string, records []T) error {
	if len(key) != 32 {
		return ErrInvalidKey
	}
	header := make([]byte, len(Magic)+32)
	copy(header, Magic)
	if _, err := io.ReadFull(rand.Reader, header[len(Magic):]); err != nil {
		return err
	}
	aead, err := streamAEAD(key, header, purpose)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	writeFrame := func(n uint64, plaintext []byte) error {
		if len(plaintext)+16 > MaxFrameSize {
			return errors.New("oversize record")
		}
		enc := aead.Seal(nil, frameNonce(n), plaintext, header)
		var sz [4]byte
		binary.BigEndian.PutUint32(sz[:], uint32(len(enc)))
		if _, err := f.Write(sz[:]); err != nil {
			return err
		}
		_, err := f.Write(enc)
		return err
	}

	var failed error
	if _, err := f.Write(header); err != nil {
		failed = err
	}
	for i, item := range records {
		if failed != nil {
			break
		}
		raw, err := Pack(item)
		if err != nil {
			failed = err
			break
		}
		if err := writeFrame(uint64(i), raw); err != nil {
			failed = err
			break
		}
	}
	if failed == nil {
		failed = writeFrame(uint64(len(records)), nil)
	}
	closeErr := f.Close()
	if failed != nil {
		_ = os.Remove(path)
		return failed
	}
	if closeErr != nil {
		_ = os.Remove(path)
		return closeErr
	}
	return nil
}

// Unseal verifies and decrypts all frames from a sealed stream, releasing records
// only after authenticating the end marker and confirming no trailing bytes exist.
func Unseal[T any](path string, key []byte, purpose string) ([]T, error) {
	if len(key) != 32 {
		return nil, ErrInvalidKey
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	header := make([]byte, len(Magic)+32)
	if _, err := io.ReadFull(f, header); err != nil {
		return nil, fmt.Errorf("%w: invalid header", ErrInvalidStream)
	}
	if string(header[:len(Magic)]) != Magic {
		return nil, fmt.Errorf("%w: invalid magic", ErrInvalidStream)
	}
	aead, err := streamAEAD(key, header, purpose)
	if err != nil {
		return nil, err
	}

	records := make([]T, 0)
	var szBuf [4]byte
	for {
		if _, err := io.ReadFull(f, szBuf[:]); err != nil {
			return nil, fmt.Errorf("%w: missing end marker", ErrInvalidStream)
		}
		size := binary.BigEndian.Uint32(szBuf[:])
		if size < 16 || size > MaxFrameSize {
			return nil, fmt.Errorf("%w: invalid frame size %d", ErrInvalidStream, size)
		}
		payload := make([]byte, size)
		if _, err := io.ReadFull(f, payload); err != nil {
			return nil, fmt.Errorf("%w: truncated frame", ErrInvalidStream)
		}
		plaintext, err := aead.Open(nil, frameNonce(uint64(len(records))), payload, header)
		if err != nil {
			return nil, fmt.Errorf("%w: authentication failed", ErrInvalidStream)
		}
		if len(plaintext) == 0 {
			var extra [1]byte
			n, _ := f.Read(extra[:])
			if n > 0 {
				return nil, fmt.Errorf("%w: unexpected trailing data", ErrInvalidStream)
			}
			return records, nil
		}
		var item T
		if err := json.Unmarshal(plaintext, &item); err != nil {
			return nil, fmt.Errorf("%w: decode record: %v", ErrInvalidStream, err)
		}
		records = append(records, item)
	}
}

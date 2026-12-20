package research

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func randKey(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, k); err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealedRoundTripAndPermissions(t *testing.T) {
	base := t.TempDir()
	private := filepath.Join(base, "key")
	key, err := Keyfile(private, true)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Keyfile(private, false)
	if err != nil || !bytes.Equal(got, key) || len(key) != 32 {
		t.Fatalf("key mismatch: err=%v len=%d", err, len(key))
	}
	fi, err := os.Stat(private)
	if err != nil || fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("unexpected permissions: %v", fi.Mode())
	}
	if _, err := Keyfile(private, true); err == nil {
		t.Fatalf("expected existing key creation to fail")
	}

	alias := filepath.Join(base, "alias")
	if err := os.Symlink(private, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := Keyfile(alias, false); err == nil {
		t.Fatalf("expected symlink keyfile to fail")
	}

	if err := os.Chmod(private, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Keyfile(private, false); err == nil {
		t.Fatalf("expected world-readable keyfile to fail")
	}
	if err := os.Chmod(private, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(private, bytes.Repeat([]byte("x"), 31), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Keyfile(private, false); err == nil {
		t.Fatalf("expected short keyfile to fail")
	}

	cases := [][]any{
		{},
		{nil, false, float64(0), "", []any{}, map[string]any{}, map[string]any{"unicode": "測試"}},
	}
	for i, rows := range cases {
		p := filepath.Join(base, string(rune('a'+i)))
		if err := Seal(p, key, "episodes", rows); err != nil {
			t.Fatal(err)
		}
		restored, err := Unseal[any](p, key, "episodes")
		if err != nil {
			t.Fatal(err)
		}
		a, _ := Pack(restored)
		b, _ := Pack(rows)
		if !bytes.Equal(a, b) {
			t.Fatalf("round-trip mismatch:\ngot:  %s\nwant: %s", a, b)
		}
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm()&0o077 != 0 {
			t.Fatalf("sealed file permissions too broad: %v", st.Mode())
		}
		if err := Seal(p, key, "episodes", []any{}); err == nil {
			t.Fatalf("expected Seal overwrite to fail")
		}
	}
}

func TestSealedIntegrityOrderAndEndMarker(t *testing.T) {
	base := t.TempDir()
	key := randKey(t)
	path := filepath.Join(base, "stream")
	second := filepath.Join(base, "second")
	rows := []map[string]string{
		{"observation": "synthetic-sunrise"},
		{"observation": "synthetic-twilight"},
	}
	if err := Seal(path, key, "episodes", rows); err != nil {
		t.Fatal(err)
	}
	if err := Seal(second, key, "episodes", rows); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw2, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(raw, raw2) {
		t.Fatalf("expected randomized stream headers")
	}
	if bytes.Contains(raw, []byte("synthetic-sunrise")) {
		t.Fatalf("plaintext leaked in ciphertext")
	}
	if _, err := Unseal[any](path, randKey(t), "episodes"); err == nil {
		t.Fatalf("expected wrong key to fail")
	}
	if _, err := Unseal[any](path, key, "other"); err == nil {
		t.Fatalf("expected wrong purpose to fail")
	}

	headLen := len(Magic) + 32
	head := append([]byte(nil), raw[:headLen]...)
	var frames [][]byte
	for pos := headLen; pos < len(raw); {
		n := int(binary.BigEndian.Uint32(raw[pos : pos+4]))
		frames = append(frames, append([]byte(nil), raw[pos:pos+4+n]...))
		pos += 4 + n
	}
	if len(frames) != 3 {
		t.Fatalf("expected 3 frames, got %d", len(frames))
	}
	f0, f1, end := frames[0], frames[1], frames[2]
	changed := append([]byte(nil), f0...)
	changed[len(changed)-1] ^= 1
	badHead := append([]byte(nil), head...)
	badHead[len(badHead)-1] ^= 1

	var oversize [4]byte
	binary.BigEndian.PutUint32(oversize[:], MaxFrameSize+1)
	var badEndSize [4]byte
	binary.BigEndian.PutUint32(badEndSize[:], uint32(len(end)))

	concat := func(parts ...[]byte) []byte {
		var out []byte
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}

	malformed := map[string][]byte{
		"magic":         concat([]byte("X"), raw[1:]),
		"header":        concat(badHead, raw[headLen:]),
		"tamper":        concat(head, changed, f1, end),
		"reorder":       concat(head, f1, f0, end),
		"repeat":        concat(head, f0, f0, f1, end),
		"omit":          concat(head, f0, end),
		"drop terminal": concat(head, f0, f1),
		"terminal size": concat(raw[:len(raw)-len(end)], badEndSize[:], end[4:]),
		"oversize":      concat(head, oversize[:]),
		"trailing":      concat(raw, []byte("x")),
		"concatenation": concat(raw, raw),
	}
	for name, invalid := range malformed {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, invalid, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Unseal[any](path, key, "episodes"); err == nil {
				t.Fatalf("malformed case %s unexpectedly succeeded", name)
			}
		})
	}
	for n := 0; n < len(raw); n++ {
		if err := os.WriteFile(path, raw[:n], 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Unseal[any](path, key, "episodes"); err == nil {
			t.Fatalf("truncated stream at %d unexpectedly succeeded", n)
		}
	}
}

func TestIdentBindsDomainAndTuple(t *testing.T) {
	key := randKey(t)
	tok, err := Ident(key, "body", "x", "y")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(tok) {
		t.Fatalf("unexpected token format: %q", tok)
	}
	same, _ := Ident(key, "body", "x", "y")
	diffDomain, _ := Ident(key, "block", "x", "y")
	diffTuple, _ := Ident(key, "body", "xy")
	diffKey, _ := Ident(randKey(t), "body", "x", "y")
	if tok != same || tok == diffDomain || tok == diffTuple || tok == diffKey {
		t.Fatalf("domain/tuple binding failed")
	}
}

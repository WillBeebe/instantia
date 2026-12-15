package history

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/WillBeebe/nexum/v3/decision"
)

// Read parses sanitized NDJSON. Diagnostics identify records by line only.
func Read(r io.Reader) ([]Event, error) {
	in := &io.LimitedReader{R: r, N: 64<<20 + 1}
	s := bufio.NewScanner(in)
	s.Buffer(make([]byte, 64<<10), 1<<20)
	var events []Event
	for i := 1; s.Scan(); i++ {
		if len(events) >= decision.MaxNodes {
			return nil, decision.ErrLimit
		}
		v, ok := parse(s.Bytes())
		if !ok {
			return nil, fmt.Errorf("invalid sanitized record on line %d", i)
		}
		events = append(events, v)
	}
	if s.Err() != nil || in.N <= 0 || len(events) == 0 {
		return nil, errors.New("empty, unreadable or oversized NDJSON")
	}
	return events, nil
}

func parse(raw []byte) (Event, bool) {
	var v Event
	if !utf8.Valid(raw) {
		return v, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return v, false
	}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		k, ok := t.(string)
		if err != nil || !ok || seen[k] {
			return v, false
		}
		seen[k] = true
		switch k {
		case "id":
			err = d.Decode(&v.ID)
		case "scope":
			err = d.Decode(&v.Scope)
		case "kind":
			err = d.Decode(&v.Kind)
		case "observed_at":
			err = d.Decode(&v.ObservedAt)
		case "evidence_sha256":
			err = d.Decode(&v.EvidenceSHA256)
		case "parents":
			err = d.Decode(&v.Parents)
			if v.Parents == nil {
				return v, false
			}
		default:
			return v, false
		}
		if err != nil {
			return v, false
		}
	}
	t, err = d.Token()
	if err != nil || t != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return v, false
	}
	_, err = v.bind("", "2000-01-01T00:00:00Z")
	return v, err == nil
}

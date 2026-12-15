// Package calendar is the built-in, network-free Instantia adapter.
// Both revisions are compiled into the local verifier. No input selects a path.
package calendar

import (
	"bytes"
	_ "embed"
	"errors"
	"github.com/WillBeebe/instantia"
	"github.com/WillBeebe/instantia/calendar/after"
	"github.com/WillBeebe/instantia/calendar/before"
)

//go:embed before/date.go
var original []byte

//go:embed after/date.go
var corrected []byte

const Rule = "instantia/calendar/v1: preserve the calendar date at the supplied offset"

// Resolve returns the local executable behavior and its standalone Go source.
// The only source transformation is the package declaration.
func Resolve(revision string) (instantia.Runner, []byte, error) {
	var eval func(string) (string, error)
	var src []byte
	switch revision {
	case "before":
		src, eval = original, before.Format
	case "after":
		src, eval = corrected, after.Format
	default:
		return instantia.Runner{}, nil, errors.New("choose before or after")
	}
	src = bytes.Replace(src, []byte("package "+revision+"\n"), []byte("package main\n"), 1)
	// Expectations are frozen independently of either implementation.
	plan := instantia.Plan{Rule: Rule, CandidateSHA256: instantia.SHA256(src), Cases: []instantia.Case{
		{Input: "2024-03-01T00:30:00.000000000+01:00", Expected: "2024-03-01"},
		{Input: "2024-03-01T00:30:00.000+01:00", Expected: "2024-03-01"},
		{Input: "2024-03-01T00:30:00+01:00", Expected: "2024-03-01"},
		{Input: "2024-03-01T12:00:00Z", Expected: "2024-03-01"},
		{Input: "2024-02-29T23:00:00+01:00", Expected: "2024-02-29"},
		{Input: "2025-12-31T23:59:59-02:00", Expected: "2025-12-31"},
		{Input: "2026-01-02T06:10:00-05:00", Expected: "2026-01-02"},
		{Input: "2024-06-30T12:00:00+00:00", Expected: "2024-06-30"},
	}}
	return instantia.Runner{Plan: plan, Evaluate: eval}, src, nil
}

func Lookup(digest string) (instantia.Runner, error) {
	for _, rev := range []string{"before", "after"} {
		r, _, err := Resolve(rev)
		if err == nil && r.Plan.CandidateSHA256 == digest {
			return r, nil
		}
	}
	return instantia.Runner{}, errors.New("candidate is not installed")
}

// Command instantia runs the calendar exercise and verifies pinned evidence.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/WillBeebe/instantia"
	"github.com/WillBeebe/instantia/calendar"
	"github.com/WillBeebe/instantia/lab"
	"github.com/WillBeebe/instantia/settlement"
	"github.com/WillBeebe/instantia/transport"
)

const usage = `instantia commands
  demo
  explore -revision before|after -seed RFC3339_WITH_OFFSET
  drill -out NEW_DIRECTORY [-build]
  keygen -key NEW_PRIVATE_FILE
  open -key OWNER -challenger PUBLIC_HEX -reviewer PUBLIC_HEX -revision before|after [-seed RFC3339_WITH_OFFSET] -out CLAIM
  challenge -key CHALLENGER -claim CLAIM -pin SHA256 -out CHALLENGE
  replay -key REVIEWER -challenge CHALLENGE -pin SHA256 -out EVIDENCE
  verify -proof EVIDENCE -pin SHA256
  regress -proof EVIDENCE -pin SHA256 -revision before|after
  gate -proof EVIDENCE -pin SHA256
  receipt -proof EVIDENCE -pins PINS -delivery PROOF
  prepare -proof EVIDENCE -pins PINS -delivery PROOF -call APPROVED_ID -out REQUEST

All output paths must be new. No command places a call.
Verify reports any valid verdict. Gate exits 2 unless all cases survive.
Malformed inputs and invalid proofs exit 1.`

func main() {
	code, err := run(os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "instantia:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func run(args []string, out io.Writer) (int, error) {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, usage)
		return 0, nil
	}
	cmd := args[0]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var key, rev, challenger, reviewer, claim, challenge, pin, proof, dir, pins, delivery, call, seed string
	var build bool
	str := func(p *string, name string) { fs.StringVar(p, name, "", "") }
	switch cmd {
	case "demo":
	case "explore":
		str(&rev, "revision")
		str(&seed, "seed")
	case "drill":
		str(&dir, "out")
		fs.BoolVar(&build, "build", false, "")
	case "keygen":
		str(&key, "key")
	case "open":
		str(&seed, "seed")
		str(&key, "key")
		str(&challenger, "challenger")
		str(&reviewer, "reviewer")
		str(&rev, "revision")
		str(&dir, "out")
	case "challenge", "replay":
		str(&key, "key")
		str(&pin, "pin")
		str(&dir, "out")
		if cmd == "challenge" {
			str(&claim, "claim")
		} else {
			str(&challenge, "challenge")
		}
	case "verify", "gate", "regress":
		if cmd == "regress" {
			str(&rev, "revision")
		}
		str(&proof, "proof")
		str(&pin, "pin")
	case "receipt", "prepare":
		str(&proof, "proof")
		str(&pins, "pins")
		str(&delivery, "delivery")
		if cmd == "prepare" {
			str(&call, "call")
			str(&dir, "out")
		}
	default:
		return 1, errors.New(usage)
	}
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return 1, errors.New(usage)
	}
	report := func(status, summary string, value any) (int, error) {
		b, err := lab.AgentReport("instantia", status, summary, value)
		if err != nil {
			return 1, err
		}
		_, err = fmt.Fprintln(out, string(b))
		return 0, err
	}
	switch cmd {
	case "explore":
		exploration, err := calendar.Explore(rev, seed)
		if err != nil {
			return 1, err
		}
		if exploration.Smallest != nil {
			return report("attention", "Found a failing input. The search is unsigned.", exploration)
		}
		return report("ok", "No counterexample in the generated cases.", exploration)
	case "demo":
		s, _, _, err := lab.Demo()
		if err != nil {
			return 1, err
		}
		return report("ok", "The replay confirmed a date error and the corrected revision passed the same suite.", s)
	case "drill":
		if err := os.Mkdir(dir, 0700); err != nil {
			return 1, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		r, files, err := lab.Drill(ctx, build)
		if err != nil {
			return 1, err
		}
		names := make([]string, 0, len(files))
		for name := range files {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if err := writeNew(filepath.Join(dir, name), files[name]); err != nil {
				return 1, err
			}
		}
		return report("ok", "The local drill confirmed a counterexample, checked a correction and marked dependent results stale.", r)
	case "keygen":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return 1, err
		}
		if err := writeNew(key, []byte(hex.EncodeToString(priv.Seed()))); err != nil {
			return 1, err
		}
		return report("ok", "Store the signing key privately. Authenticate the public key separately.", map[string]string{"public_key": hex.EncodeToString(pub)})
	case "open", "challenge", "replay":
		k, err := readKey(key)
		if err != nil {
			return 1, err
		}
		var v any
		switch cmd {
		case "open":
			r, _, err := calendar.Resolve(rev)
			if err != nil {
				return 1, err
			}
			if seed != "" {
				exploration, err := calendar.Explore(rev, seed)
				if err != nil {
					return 1, err
				}
				r.Plan = exploration.Plan
			}
			a, e1 := hex.DecodeString(challenger)
			b, e2 := hex.DecodeString(reviewer)
			if e1 != nil || e2 != nil {
				return 1, errors.New("invalid public key")
			}
			c, err := instantia.Open(r.Plan, k, a, b)
			if err != nil {
				return 1, err
			}
			pin = c.Digest()
			v = c
		case "challenge":
			c, err := readWire[instantia.Claim](claim)
			if err != nil {
				return 1, err
			}
			r, err := resolve(c, pin)
			if err != nil {
				return 1, err
			}
			v, err = instantia.Search(c, pin, k, r)
			if err != nil {
				return 1, err
			}
		case "replay":
			ch, err := readWire[instantia.Challenge](challenge)
			if err != nil {
				return 1, err
			}
			r, err := resolve(ch.Claim, pin)
			if err != nil {
				return 1, err
			}
			v, err = instantia.Replay(ch, pin, k, r)
			if err != nil {
				return 1, err
			}
		}
		if err := writeJSON(dir, v); err != nil {
			return 1, err
		}
		return report("ok", "Signed "+cmd+" record.", map[string]string{"claim_sha256": pin})
	case "regress":
		raw, old, err := verifyFile(proof, pin)
		if err != nil {
			return 1, err
		}
		if old.Verdict != instantia.Confirmed {
			return 1, errors.New("regression needs a confirmed failure")
		}
		runner, _, err := calendar.Resolve(rev)
		if err != nil {
			return 1, err
		}
		e, err := instantia.Decode[instantia.Evidence](raw)
		if err != nil {
			return 1, err
		}
		var count int
		failures := []instantia.Finding{}
		for i, tc := range e.Challenge.Claim.Terms.Plan.Cases {
			if tc.Expected == e.Replay.Run.Actual[i] {
				continue
			}
			count++
			got, err := runner.Evaluate(tc.Input)
			if err != nil {
				return 1, err
			}
			if got != tc.Expected {
				failures = append(failures, instantia.Finding{Case: tc, Actual: got})
			}
		}
		regression := map[string]any{"original_claim": pin, "candidate_sha256": runner.Plan.CandidateSHA256, "retested": count, "remaining": len(failures), "failures": failures}
		if len(failures) > 0 {
			_, err := report("attention", "Regression remains.", regression)
			return 2, err
		}
		return report("ok", "All previously failing inputs passed locally. Sign a new claim for independent review.", regression)
	case "verify", "gate":
		_, res, err := verifyFile(proof, pin)
		if err != nil {
			return 1, err
		}
		status := "attention"
		if res.Verdict == instantia.Survived {
			status = "ok"
		}
		code, err := report(status, res.Verdict, res)
		if cmd == "gate" && status != "ok" {
			code = 2
		}
		return code, err
	default:
		var trusted settlement.Pins
		var p settlement.Proof
		if err := readCanonical(pins, &trusted); err != nil {
			return 1, err
		}
		if err := readCanonical(delivery, &p); err != nil {
			return 1, err
		}
		raw, res, err := verifyFile(proof, trusted.ClaimSHA256)
		if err != nil {
			return 1, err
		}
		rec, err := settlement.Verify(trusted, p, raw)
		if err != nil {
			return 1, err
		}
		if cmd == "prepare" {
			req, err := transport.Prepare(call, trusted, p, raw)
			if err != nil {
				return 1, err
			}
			if err := writeJSON(dir, req); err != nil {
				return 1, err
			}
			return report("ok", "Prepared a verified handoff request offline. No call placed.", rec)
		}
		return report("ok", "The handoff verifies delivery of this evidence.", map[string]any{"behavior": res, "receipt": rec})
	}
}

func resolve(c instantia.Claim, pin string) (instantia.Runner, error) {
	if err := c.Check(pin, c.Terms.Plan); err != nil {
		return instantia.Runner{}, err
	}
	return calendar.ResolvePlan(c.Terms.Plan)
}

func verifyFile(path, pin string) ([]byte, instantia.Result, error) {
	var empty instantia.Result
	raw, err := read(path, false)
	if err != nil {
		return nil, empty, err
	}
	e, err := instantia.Decode[instantia.Evidence](raw)
	if err != nil {
		return nil, empty, err
	}
	r, err := resolve(e.Challenge.Claim, pin)
	if err != nil {
		return nil, empty, err
	}
	result, err := instantia.Verify(e, pin, r)
	return raw, result, err
}

func read(path string, private bool) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > instantia.MaxBytes || private && info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("expected a bounded regular file and owner-only signing keys")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !os.SameFile(info, stat) {
		return nil, errors.New("input changed while opening")
	}
	b, err := io.ReadAll(io.LimitReader(f, instantia.MaxBytes+1))
	if err != nil || len(b) > instantia.MaxBytes {
		return nil, errors.New("unable to read bounded file")
	}
	return b, nil
}
func readCanonical(path string, v any) error {
	b, err := read(path, false)
	if err != nil {
		return err
	}
	if json.Unmarshal(b, v) != nil {
		return errors.New("invalid document")
	}
	canon, err := json.Marshal(v)
	if err != nil || !bytes.Equal(canon, b) {
		return errors.New("noncanonical document")
	}
	return nil
}
func readWire[T instantia.Claim | instantia.Challenge](path string) (T, error) {
	b, err := read(path, false)
	if err != nil {
		var zero T
		return zero, err
	}
	return instantia.Decode[T](b)
}
func readKey(path string) (ed25519.PrivateKey, error) {
	b, err := read(path, true)
	if err != nil {
		return nil, err
	}
	seed, err := hex.DecodeString(string(b))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("invalid signing key")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
func writeJSON(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeNew(path, raw)
}
func writeNew(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Close())
}

package research

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func extractHelper(t *testing.T, key []byte, pairs [][2]string, exclude []string) []Episode {
	t.Helper()
	turns := make([]Turn, len(pairs))
	for i, p := range pairs {
		turns[i] = Turn{
			Source:       "codex",
			Role:         p[0],
			Text:         p[1],
			Conversation: "fixture-session",
			Turn:         strconv.Itoa(i),
		}
	}
	eps, err := Episodes(turns, key, make(map[string]map[string]int), exclude)
	if err != nil {
		t.Fatal(err)
	}
	return eps
}

func TestPilotTimeNormalizationAndMissingTime(t *testing.T) {
	for _, raw := range []string{
		"2023-12-31T16:00:00-08:00",
		"2024-01-01T01:00:00+01:00",
		"1704067200",
		"1704067200000",
		"2024-01-01T00:00:00Z",
	} {
		r := raw
		got := Stamp(&r)
		if got == nil || *got != "2024-01-01T00:00:00Z" {
			t.Fatalf("Stamp(%q) = %v", raw, got)
		}
	}
	ms := "1704067200125"
	if got := Stamp(&ms); got == nil || *got != "2024-01-01T00:00:00.125000Z" {
		t.Fatalf("Stamp(%q) = %v", ms, got)
	}
	for _, raw := range []string{"", "2024-01-01", "2024-01-01T01:15:00", "bad", strings.Repeat("9", 80)} {
		r := raw
		if got := Stamp(&r); got != nil {
			t.Fatalf("expected nil Stamp for %q, got %q", raw, *got)
		}
	}
	if Stamp(nil) != nil {
		t.Fatalf("expected nil Stamp(nil)")
	}

	key := randKey(t)
	eps := extractHelper(t, key, [][2]string{{"assistant", "I recommend a fixture."}, {"user", "Yes."}}, nil)
	if len(eps) != 1 || eps[0].Start != nil || eps[0].End != nil {
		t.Fatalf("unexpected sample: %+v", eps)
	}
	now := "2031-01-01T00:00:00Z"
	rows, err := Events(nil, eps, now)
	if err != nil || len(rows) != 2 || rows[0].ObservedAt != now || rows[1].ObservedAt != now {
		t.Fatalf("unexpected events: %+v (%v)", rows, err)
	}
}

func TestPilotWeakLabelControls(t *testing.T) {
	cases := [][2]string{
		{"Yes.", "assent"},
		{"No, try again.", "challenge"},
		{"Could you explain it?", "probe"},
		{"Okay, but change it.", "other"},
		{"Yes, are you sure?", "other"},
		{"Yes, why now?", "other"},
		{"`yes`", "other"},
		{"Unknown.", "other"},
		{"yes " + strings.Repeat("x", 1600), "other"},
	}
	for _, tc := range cases {
		if got := Label(Normalize(tc[0])); got != tc[1] {
			t.Errorf("Label(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}

func TestPilotProspectiveFeaturesDoNotSeeReplyOrFuture(t *testing.T) {
	key := randKey(t)
	replies := []string{"Yes, ZEBRAFJORD.", "No, ZEBRAFJORD 2029.", "What about ZEBRAFJORD?"}
	samples := make([]Episode, 0, len(replies))
	for _, reply := range replies {
		eps := extractHelper(t, key, [][2]string{
			{"assistant", "discarded early block"},
			{"assistant", "I recommend ZEBRAFJORD."},
			{"user", reply},
			{"assistant", "I shipped it because it passed."},
			{"user", "No, ZEBRAFJORD."},
		}, nil)
		s := eps[0]
		samples = append(samples, s)
		if len(s.Prefix) != 1 || !equalStrings(s.Prefix[0], []string{"short", "recommend"}) {
			t.Fatalf("unexpected prefix: %+v", s.Prefix)
		}
		packed, _ := Pack(s)
		low := strings.ToLower(string(packed))
		if strings.Contains(low, "zebrafjord") || strings.Contains(string(packed), "fixture-session") {
			t.Fatalf("leaked text/session in %s", packed)
		}
	}
	if samples[0].Label != "assent" || samples[1].Label != "challenge" || samples[2].Label != "probe" {
		t.Fatalf("unexpected labels: %+v", samples)
	}
	if samples[0].Fingerprint != samples[1].Fingerprint || samples[1].Fingerprint != samples[2].Fingerprint {
		t.Fatalf("fingerprints differed across identical proposals")
	}
	if samples[0].ID == samples[1].ID || samples[1].ID == samples[2].ID {
		t.Fatalf("expected distinct episode IDs")
	}
}

func TestPilotPriorFeedbackOnly(t *testing.T) {
	key := randKey(t)
	var prefixes [][][]string
	for _, reply := range []string{"Yes.", "No, this is wrong.", "Can we check that?"} {
		eps := extractHelper(t, key, [][2]string{
			{"assistant", "Consider a fixture."},
			{"user", "Yes."},
			{"assistant", "I tested it."},
			{"user", reply},
		}, nil)
		prefixes = append(prefixes, eps[1].Prefix)
	}
	want, _ := Pack([][]string{{"short"}, {"assent", "short"}, {"short", "evidence"}})
	for i, pref := range prefixes {
		got, _ := Pack(pref)
		if !bytes.Equal(got, want) {
			t.Fatalf("reply %d prefix = %s, want %s", i, got, want)
		}
	}
}

func TestPilotRunWritesSanitizedObservations(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "rollout-hidden-session.jsonl")
	turns := [][2]string{
		{"assistant", "I recommend ZEBRAFJORD."},
		{"user", "Yes, ZEBRAFJORD."},
		{"assistant", "Omit CHERRYHILLS."},
		{"user", "No."},
		{"assistant", "I tested it."},
		{"user", "Why?"},
	}
	var sb strings.Builder
	for _, turn := range turns {
		b, _ := json.Marshal(map[string]any{
			"type":    "response_item",
			"payload": map[string]any{"type": "message", "role": turn[0], "content": turn[1]},
		})
		sb.Write(b)
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(sb.String()), 0600); err != nil {
		t.Fatal(err)
	}
	excl := filepath.Join(base, "exclude")
	if err := os.WriteFile(excl, []byte("cherryhills\n"), 0600); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(base, "key")
	outDir := filepath.Join(base, "out")

	summary, err := RunPilot([]SpecPair{{Name: "codex", Path: path}}, nil, "origin/main", excl, outDir, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Episodes != 2 || summary.Undated != 2 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	key, err := Keyfile(keyPath, false)
	if err != nil {
		t.Fatal(err)
	}
	samples, err := Unseal[Episode](filepath.Join(outDir, "episodes.enc"), key, "episodes")
	if err != nil || len(samples) != 2 || samples[0].Label != "assent" || samples[1].Label != "probe" {
		t.Fatalf("unexpected samples: %+v (%v)", samples, err)
	}
	obsRaw, err := os.ReadFile(filepath.Join(outDir, "observer.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	var obsRows []ObserverRow
	for _, line := range bytes.Split(bytes.TrimSpace(obsRaw), []byte("\n")) {
		var r ObserverRow
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatal(err)
		}
		obsRows = append(obsRows, r)
	}
	if len(obsRows) != 4 || obsRows[0].Kind != "proposal" || obsRows[1].Kind != "decision" ||
		obsRows[2].Kind != "proposal" || obsRows[3].Kind != "objection" {
		t.Fatalf("unexpected observer rows: %+v", obsRows)
	}
	combined, _ := Pack([]any{summary, samples, obsRows})
	low := strings.ToLower(string(combined))
	for _, forbidden := range []string{"zebrafjord", "cherryhills", filepath.Base(path), strings.ToLower(base)} {
		if strings.Contains(low, forbidden) {
			t.Fatalf("forbidden string %q leaked in output", forbidden)
		}
	}
	st, err := os.Stat(outDir)
	if err != nil || st.Mode().Perm()&0o077 != 0 {
		t.Fatalf("broad permissions on outDir: %v", st.Mode())
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		fi, err := ent.Info()
		if err != nil || fi.Mode().Perm()&0o077 != 0 {
			t.Fatalf("broad permissions on %s: %v", ent.Name(), fi.Mode())
		}
	}
}

func TestPilotWindowBoundAndExclusion(t *testing.T) {
	key := randKey(t)
	var rows [][2]string
	for i := 0; i < 6; i++ {
		rows = append(rows, [2]string{"assistant", "I recommend zebra."}, [2]string{"user", "Yes."})
	}
	samples := extractHelper(t, key, rows, nil)
	for _, s := range samples {
		if len(s.Prefix) > 5 {
			t.Fatalf("prefix exceeded window bound: %d", len(s.Prefix))
		}
		for _, step := range s.Prefix {
			for _, w := range step {
				if _, ok := vocabIndex[w]; !ok {
					t.Fatalf("unexpected vocab token %q", w)
				}
			}
		}
	}
	rows = append(rows,
		[2]string{"assistant", "leave-this-out"},
		[2]string{"user", "Yes."},
		[2]string{"assistant", "Possibly."},
		[2]string{"user", "No."},
	)
	filtered := extractHelper(t, key, rows, []string{"leave-this-out"})
	if len(filtered) != 7 {
		t.Fatalf("expected 7 episodes, got %d", len(filtered))
	}
	last := filtered[len(filtered)-1]
	if !equalStrings(last.Prefix[len(last.Prefix)-1], []string{"short", "uncertain"}) {
		t.Fatalf("unexpected last prefix: %+v", last.Prefix)
	}
	packed, _ := Pack(filtered)
	if bytes.Contains(packed, []byte("leave-this-out")) {
		t.Fatalf("excluded phrase leaked")
	}
}

func TestPilotDuplicateSessionsAndCitationAmbiguity(t *testing.T) {
	key := randKey(t)
	shared := "abc1234"
	a := shared + strings.Repeat("1", 33)
	b := shared + strings.Repeat("2", 33)
	c := "fe3210c" + strings.Repeat("0", 33)

	opts := &BuildPilotOptions{
		ReadGit: func(name, path, ref string) ([]GitCommitRow, error) {
			return []GitCommitRow{
				{Row: ObserverRow{ID: a}},
				{Row: ObserverRow{ID: b}},
				{Row: ObserverRow{ID: c}},
			}, nil
		},
		ReadTurns: func(source, path string) ([]Turn, error) {
			return []Turn{
				{Source: source, Role: "assistant", Text: "Compare " + shared + " with " + strings.ToUpper(c[:7]), Conversation: path, Turn: "one"},
				{Source: source, Role: "user", Text: "No, revisit " + a + " and " + a + ".", Conversation: path, Turn: "two"},
			}, nil
		},
	}

	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	summary, commits, samples, err := BuildPilot(
		[]SpecPair{{Name: "codex", Path: "one"}, {Name: "codex", Path: "two"}},
		[]SpecPair{{Name: "test", Path: "unused"}},
		"HEAD", key, nil, opts,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 3 || summary.Sources["codex"]["duplicate"] != 1 || len(samples) != 1 {
		t.Fatalf("unexpected dedup result: summary=%+v commits=%d samples=%d", summary, len(commits), len(samples))
	}
	s := samples[0]
	if !equalStrings(s.Links, []string{a, c}) {
		t.Fatalf("unexpected links: %v", s.Links)
	}
	if len(s.AlsoIn) != 1 || s.AlsoIn[0] == s.Group {
		t.Fatalf("expected distinct also_in group: %+v", s)
	}
	if _, _, _, err := BuildPilot([]SpecPair{{Name: "antigravity_artifacts", Path: "unused"}}, nil, "HEAD", key, nil, opts); err == nil {
		t.Fatalf("expected antigravity_artifacts to be rejected")
	}
}

func TestPilotSyntheticGitMergeAndFeedbackEvidence(t *testing.T) {
	base := t.TempDir()
	key := randKey(t)
	repo := filepath.Join(base, "fixture.git")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + base,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_AUTHOR_NAME=Example",
		"GIT_COMMITTER_NAME=Example",
		"GIT_AUTHOR_EMAIL=example@instantia.invalid",
		"GIT_COMMITTER_EMAIL=example@instantia.invalid",
		"GIT_AUTHOR_DATE=2024-01-01T00:00:00Z",
		"GIT_COMMITTER_DATE=2024-01-01T00:00:00Z",
	}
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = env
		cmd.Stdin = bytes.NewReader(nil)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "--quiet", "--bare", "--template=", "--object-format=sha1")
	tree := git("mktree")
	commit := func(msg string, parents ...string) string {
		args := []string{"commit-tree", tree, "-m", msg}
		for _, p := range parents {
			args = append(args, "-p", p)
		}
		return git(args...)
	}
	rootCommit := commit("synthetic original")
	left := commit("left", rootCommit)
	right := commit("right", rootCommit)
	merge := commit("synthetic merge", left, right)
	git("update-ref", "refs/heads/main", merge)

	rollout := filepath.Join(base, "rollout-hidden-name.jsonl")
	body := "I recommend ZEBRAFJORD at " + merge[:9] + "."
	feedback := "No, check the small case."
	writeJSONL(t, base, "rollout-hidden-name.jsonl",
		map[string]any{"type": "response_item", "timestamp": "2024-01-01T09:00:00+09:00",
			"payload": map[string]any{"type": "message", "role": "assistant", "content": body}},
		map[string]any{"type": "response_item", "timestamp": "2024-01-01T09:00:00+09:00",
			"payload": map[string]any{"type": "message", "role": "user", "content": feedback}},
	)

	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	summary, commits, samples, err := BuildPilot(
		[]SpecPair{{Name: "codex", Path: rollout}},
		[]SpecPair{{Name: "test", Path: repo}, {Name: "copy", Path: repo}},
		"main", key, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 4 || commits[0].ID != rootCommit || !equalStrings(commits[3].Parents, []string{left, right}) {
		t.Fatalf("unexpected git commits: %+v", commits)
	}
	rawMergeCmd := exec.Command("git", "-C", repo, "cat-file", "commit", merge)
	rawMergeCmd.Env = env
	rawMerge, err := rawMergeCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(rawMerge)
	if commits[3].EvidenceSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("merge object hash mismatch")
	}
	if summary.Repositories["test"]["signature_headers"] != 0 || len(samples) != 1 || !equalStrings(samples[0].Links, []string{merge}) {
		t.Fatalf("unexpected merge link result: %+v %+v", summary, samples)
	}

	rows, err := Events(commits, samples, "2030-01-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, r := range rows {
		for _, p := range r.Parents {
			if !seen[p] {
				t.Fatalf("missing parent %s before %s", p, r.ID)
			}
		}
		if seen[r.ID] {
			t.Fatalf("duplicate event ID %s", r.ID)
		}
		seen[r.ID] = true
		if r.ObservedAt != "2024-01-01T00:00:00Z" {
			t.Fatalf("unexpected timestamp %s", r.ObservedAt)
		}
	}
	prop, outc := rows[len(rows)-2], rows[len(rows)-1]
	packedSample, _ := Pack(samples[0])
	sampleSum := sha256.Sum256(packedSample)
	if prop.Kind != "proposal" || outc.Kind != "objection" ||
		!equalStrings(outc.Parents, []string{prop.ID, merge}) ||
		prop.EvidenceSHA256 != samples[0].Proposal ||
		outc.EvidenceSHA256 != hex.EncodeToString(sampleSum[:]) {
		t.Fatalf("unexpected proposal/outcome linkage: %+v %+v", prop, outc)
	}
	allPacked, _ := Pack([]any{summary, rows, samples[0]})
	low := strings.ToLower(string(allPacked))
	for _, excl := range []string{"zebrafjord", strings.ToLower(feedback), filepath.Base(rollout), strings.ToLower(base), "synthetic merge"} {
		if strings.Contains(low, excl) {
			t.Fatalf("excluded content %q leaked", excl)
		}
	}
}

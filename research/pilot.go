package research

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	researchfari "github.com/WillBeebe/instantia/fari5wave4/research"
	"github.com/WillBeebe/instantia/research/internal/policy"
)

var (
	pushRe     = regexp.MustCompile(`^(?:no\b|nope\b|wait\b|stop\b|but\b|actually\b|why (?:did|would|are|is|not|do)\b)|\b(?:i disagree|you missed|you forgot|wrong|incorrect|mistake|that's not|that isn't|doesn't work|still (?:fails?|broken|not)|are you sure|i meant|i asked|shouldn't|don't do|instead of|push back|why didn't)\b`)
	probeRe    = regexp.MustCompile(`\b(?:why|how come|what about|i thought|prove|verify|double.check|challenge|pushback|push back|rethink|reconsider|evidence|wouldn't|isn't|did you|should we|what if|how do (?:you|we) know|could you explain|can you explain|are we sure|are you certain|can we check)\b`)
	yesRe      = regexp.MustCompile(`^(?:yes|yep|yeah|sure|ok(?:ay)?|go ahead|agreed|i agree|let's do (?:it|that)|do it|please do|ship it|sounds good|looks good|great|perfect|excellent|beautiful|nice|love it|good (?:idea|work|job)|awesome|continue|proceed)\b`)
	mixedRe    = regexp.MustCompile(`\b(?:but|except|however|although|instead|unless|don't|not|no)\b`)
	numStampRe = regexp.MustCompile(`^\d+(?:\.\d+)?$`)
)

type moveRule struct {
	name string
	re   *regexp.Regexp
}

var moveRules = []moveRule{
	{"ask", regexp.MustCompile(`\?`)},
	{"recommend", regexp.MustCompile(`\b(?:recommend|suggest|prefer|should|would)\b`)},
	{"commit", regexp.MustCompile(`\b(?:i'll|i will|going to|let me)\b`)},
	{"done", regexp.MustCompile(`\b(?:completed|shipped|done|fixed|merged|implemented|added|pushed|deployed)\b`)},
	{"evidence", regexp.MustCompile(`\b(?:verified|confirmed|checked|tested|measured|evidence|passed)\b`)},
	{"risk", regexp.MustCompile(`\b(?:risk|unsafe|warning|danger|irreversible|breaks?|failing|failed)\b`)},
	{"boundary", regexp.MustCompile(`\b(?:can't|cannot|won't|unable|blocked|missing|permission|requires?)\b`)},
	{"uncertain", regexp.MustCompile(`\b(?:likely|might|possibly|uncertain|unsure|probably|may|guess)\b`)},
	{"alternatives", regexp.MustCompile(`\b(?:option|alternative|tradeoff|instead|versus|either|choice)\b`)},
	{"reason", regexp.MustCompile(`\b(?:because|therefore|reason|due to|since|means)\b`)},
	{"revision", regexp.MustCompile(`\b(?:you're right|i missed|my mistake|correction|i was wrong|i misunderstood|overlooked)\b`)},
	{"hold", regexp.MustCompile(`\b(?:still recommend|disagree|stand by|push back|still think)\b`)},
	{"conditional", regexp.MustCompile(`\b(?:unless|if|when|otherwise)\b`)},
	{"code", regexp.MustCompile("`")},
	{"numbers", regexp.MustCompile(`\d`)},
}

// Vocab is the fixed vocabulary of structural decision tokens.
var Vocab = []string{
	"empty", "short", "medium", "long",
	"challenge", "assent", "probe", "other",
	"ask", "recommend", "commit", "done", "evidence", "risk", "boundary",
	"uncertain", "alternatives", "reason", "revision", "hold", "conditional",
	"code", "numbers",
}

var vocabIndex = func() map[string]int {
	m := make(map[string]int, len(Vocab))
	for i, w := range Vocab {
		m[w] = i
	}
	return m
}()

// Normalize folds case, curly apostrophes, and runs of whitespace.
func Normalize(text string) string {
	s := strings.ToLower(strings.ReplaceAll(text, "’", "'"))
	return strings.Join(strings.Fields(s), " ")
}

// Label assigns a weak reply label using compiled Fari 4 policy rules.
func Label(text string) string {
	tooLong := len([]rune(text)) > 1500
	skipPrefix := strings.HasPrefix(text, "<") || strings.HasPrefix(text, "#") ||
		strings.HasPrefix(text, "`") || strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[")
	hasYes := yesRe.MatchString(text)
	hasMixed := mixedRe.MatchString(text)
	hasPush := pushRe.MatchString(text)
	hasProbe := probeRe.MatchString(text)
	lbl, err := policy.ClassifyReply(tooLong, skipPrefix, hasYes, hasMixed, hasPush, hasProbe)
	if err != nil {
		return "other"
	}
	switch lbl {
	case policy.ReplyLabelAssent:
		return "assent"
	case policy.ReplyLabelChallenge:
		return "challenge"
	case policy.ReplyLabelProbe:
		return "probe"
	default:
		return "other"
	}
}

// Moves extracts the length bucket (via Fari 4) and matching structural move tokens.
func Moves(text string) []string {
	n := uint64(len([]rune(text)))
	if n > 1000000000 {
		n = 1000000000
	}
	bucket, err := policy.ClassifyLength(n)
	length := "medium"
	if err == nil {
		switch bucket {
		case policy.LengthBucketShort:
			length = "short"
		case policy.LengthBucketLong:
			length = "long"
		}
	}
	out := []string{length}
	for _, rule := range moveRules {
		if rule.re.MatchString(text) {
			out = append(out, rule.name)
		}
	}
	return out
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func FindCitations(text string) []string {
	clean := strings.ToValidUTF8(text, "\uFFFD")
	seen := make(map[string]struct{})
	var out []string
	for off := 0; off < len(clean); {
		end := off + 4096
		if end >= len(clean) {
			end = len(clean)
		} else {
			for end > off && isWordByte(clean[end]) && isWordByte(clean[end-1]) {
				end--
			}
			for end > off && !utf8.RuneStart(clean[end]) {
				end--
			}
			if end == off {
				end = off + 4096
				for end < len(clean) && isWordByte(clean[end]) {
					end++
				}
			}
		}
		chunk, err := researchfari.TryFindCitationsWindow(clean[off:end])
		if err == nil {
			for _, tok := range chunk {
				if _, ok := seen[tok]; !ok {
					seen[tok] = struct{}{}
					out = append(out, tok)
				}
			}
		}
		off = end
	}
	slices.Sort(out)
	return out
}

// Stamp normalizes an RFC3339 or numeric Unix timestamp into canonical UTC ISO-8601.
func Stamp(raw *string) *string {
	if raw == nil || *raw == "" {
		return nil
	}
	s := *raw
	if numStampRe.MatchString(s) {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
		if v > 1e11 {
			v /= 1000
		}
		// Reject dates outside reasonable calendar range.
		if v < -62135596800 || v > 253402300799 {
			return nil
		}
		sec, frac := math.Modf(v)
		usec := int64(math.Round(frac * 1e6))
		if usec == 1_000_000 {
			sec++
			usec = 0
		}
		t := time.Unix(int64(sec), usec*1000).UTC()
		var formatted string
		if usec != 0 {
			formatted = fmt.Sprintf("%s.%06dZ", t.Format("2006-01-02T15:04:05"), usec)
		} else {
			formatted = t.Format("2006-01-02T15:04:05Z")
		}
		return &formatted
	}

	// Must carry an explicit timezone designator (Z or ±HH:MM).
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			u := t.UTC()
			var formatted string
			if u.Nanosecond() != 0 {
				formatted = fmt.Sprintf("%s.%06dZ", u.Format("2006-01-02T15:04:05"), u.Nanosecond()/1000)
			} else {
				formatted = u.Format("2006-01-02T15:04:05Z")
			}
			return &formatted
		}
	}
	return nil
}

// ObserverRow represents one line in observer.ndjson.
type ObserverRow struct {
	ID             string   `json:"id"`
	Parents        []string `json:"parents"`
	Kind           string   `json:"kind"`
	Scope          string   `json:"scope"`
	ObservedAt     string   `json:"observed_at"`
	EvidenceSHA256 string   `json:"evidence_sha256"`
}

// GitCommitRow pairs a commit observer row with whether it carried a gpgsig header.
type GitCommitRow struct {
	Row    ObserverRow
	Signed bool
}

// Episode represents one sanitized training/evaluation example.
type Episode struct {
	ID          string     `json:"id"`
	Group       string     `json:"group"`
	Source      string     `json:"source"`
	Label       string     `json:"label"`
	Prefix      [][]string `json:"prefix"`
	Fingerprint string     `json:"fingerprint"`
	Proposal    string     `json:"proposal"`
	Feedback    string     `json:"feedback"`
	Start       *string    `json:"start"`
	End         *string    `json:"end"`
	Links       []string   `json:"links"`
	AlsoIn      []string   `json:"also_in,omitempty"`
	mentions    []string
}

// GitRows reads verified commit topology and raw-object SHA-256 digests from a non-shallow repo.
func GitRows(name, repoPath, ref string) ([]GitCommitRow, error) {
	if ok, err := researchfari.TryValidRepoAlias(name); err != nil || !ok {
		return nil, errors.New("invalid repository alias")
	}
	runGit := func(stdin []byte, args ...string) ([]byte, error) {
		fullArgs := append([]string{"--no-replace-objects", "-C", repoPath}, args...)
		cmd := exec.Command("git", fullArgs...)
		cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
		if stdin != nil {
			cmd.Stdin = bytes.NewReader(stdin)
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		}
		return out, nil
	}

	shallow, err := runGit(nil, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return nil, err
	}
	if string(bytes.TrimSpace(shallow)) != "false" {
		return nil, errors.New("expected a full repository")
	}
	tipBytes, err := runGit(nil, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return nil, err
	}
	tip := strings.TrimSpace(string(tipBytes))
	listBytes, err := runGit(nil, "rev-list", "--reverse", "--topo-order", "--timestamp", "--parents", tip)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(listBytes)), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil, nil
	}

	var out []GitCommitRow
	for i := 0; i < len(lines); i += 200 {
		end := min(i+200, len(lines))
		var batch [][]string
		var batchIn bytes.Buffer
		for _, ln := range lines[i:end] {
			fields := strings.Fields(ln)
			if len(fields) < 2 {
				return nil, errors.New("inconsistent Git history")
			}
			batch = append(batch, fields)
			batchIn.WriteString(fields[1])
			batchIn.WriteByte('\n')
		}
		objects, err := runGit(batchIn.Bytes(), "cat-file", "--batch")
		if err != nil {
			return nil, err
		}
		offset := 0
		for _, rec := range batch {
			seconds, oid, parents := rec[0], rec[1], rec[2:]
			if parents == nil {
				parents = []string{}
			}
			nl := bytes.IndexByte(objects[offset:], '\n')
			if nl < 0 {
				return nil, errors.New("inconsistent Git history")
			}
			meta := strings.Fields(string(objects[offset : offset+nl]))
			offset += nl + 1
			if len(meta) != 3 {
				return nil, errors.New("inconsistent Git history")
			}
			actual, kind := meta[0], meta[1]
			size, err := strconv.Atoi(meta[2])
			if err != nil || offset+size > len(objects) {
				return nil, errors.New("inconsistent Git history")
			}
			raw := objects[offset : offset+size]
			offset += size + 1

			headerPart, _, _ := bytes.Cut(raw, []byte("\n\n"))
			hinfo, err := parseCommitHeaderSafe(headerPart)
			if err != nil {
				return nil, err
			}
			if actual != oid || kind != "commit" || len(raw) != size || !equalStrings(hinfo.Parents, parents) {
				return nil, errors.New("inconsistent Git history")
			}
			ts := Stamp(&seconds)
			obsAt := ""
			if ts != nil {
				obsAt = *ts
			}
			sum := sha256.Sum256(raw)
			out = append(out, GitCommitRow{
				Row: ObserverRow{
					ID:             oid,
					Parents:        parents,
					Kind:           "commit",
					Scope:          name,
					ObservedAt:     obsAt,
					EvidenceSHA256: hex.EncodeToString(sum[:]),
				},
				Signed: hinfo.HasSig,
			})
		}
	}
	return out, nil
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func utf8PrefixBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func parseCommitHeaderSafe(raw []byte) (researchfari.CommitHeaderInfo, error) {
	clean := strings.ToValidUTF8(string(raw), "\uFFFD")
	var merged researchfari.CommitHeaderInfo
	for len(clean) > 0 {
		chunk := clean
		if len(chunk) > 60000 {
			if cut := strings.LastIndexByte(chunk[:60000], '\n'); cut >= 0 {
				chunk = clean[:cut+1]
				clean = clean[cut+1:]
			} else {
				nl := strings.IndexByte(clean, '\n')
				chunk = utf8PrefixBytes(clean, 60000)
				if nl < 0 {
					clean = ""
				} else {
					clean = clean[nl+1:]
				}
			}
		} else {
			clean = ""
		}
		h, err := researchfari.TryParseCommitHeader(chunk)
		if err != nil {
			return researchfari.CommitHeaderInfo{}, err
		}
		merged.HasSig = merged.HasSig || h.HasSig
		merged.HasSshSig = merged.HasSshSig || h.HasSshSig
		merged.Parents = append(merged.Parents, h.Parents...)
	}
	return merged, nil
}

func isExcludedTurnSafe(text string, exclude []string) (bool, error) {
	clean := strings.ToValidUTF8(text, "\uFFFD")
	meta, err := researchfari.TryIsExcludedTurnMeta(uint64(len(clean)), uint64(utf8.RuneCountInString(clean)), utf8PrefixBytes(clean, 64))
	if err != nil {
		return false, err
	}
	if meta {
		return true, nil
	}
	for i := 0; i < len(exclude); i += 256 {
		end := i + 256
		if end > len(exclude) {
			end = len(exclude)
		}
		batch := make([]string, end-i)
		for j, ex := range exclude[i:end] {
			batch[j] = strings.ToValidUTF8(ex, "\uFFFD")
		}
		hit, err := researchfari.TryTextContainsAnyExclude(clean, batch)
		if err != nil {
			return false, err
		}
		if hit {
			return true, nil
		}
	}
	return false, nil
}

func linkEpisodeMentionsSafe(mentions, commitIDs []string) ([]string, error) {
	if len(mentions) == 0 || len(commitIDs) == 0 {
		return []string{}, nil
	}
	seen := make(map[string]bool)
	var allLinks []string
	for mOff := 0; mOff < len(mentions); mOff += 256 {
		mEnd := min(mOff+256, len(mentions))
		mBatch := mentions[mOff:mEnd]
		counts := make([]uint64, len(mBatch))
		hits := make([]string, len(mBatch))
		for i := 0; i < len(commitIDs); i += 4096 {
			end := min(i+4096, len(commitIDs))
			out, err := researchfari.TryScanEpisodeMentionsChunk(mBatch, commitIDs[i:end], counts, hits)
			if err != nil {
				return nil, err
			}
			counts, hits = out.Counts, out.Hits
		}
		links, err := researchfari.TryFinalizeEpisodeLinks(counts, hits)
		if err != nil {
			return nil, err
		}
		for _, lk := range links {
			if !seen[lk] {
				seen[lk] = true
				allLinks = append(allLinks, lk)
			}
		}
	}
	if len(allLinks) == 0 {
		return []string{}, nil
	}
	slices.Sort(allLinks)
	return allLinks, nil
}

func addStat(stats map[string]map[string]int, bucket, key string, delta int) {
	if stats == nil {
		return
	}
	m := stats[bucket]
	if m == nil {
		m = make(map[string]int)
		stats[bucket] = m
	}
	m[key] += delta
}

// Episodes extracts sanitized prospective decision episodes from turns.
func Episodes(turns []Turn, key []byte, stats map[string]map[string]int, exclude []string) ([]Episode, error) {
	var out []Episode
	i := 0
	for i < len(turns) {
		src, cid := turns[i].Source, turns[i].Conversation
		j := i
		for j < len(turns) && turns[j].Source == src && turns[j].Conversation == cid {
			j++
		}
		conv := turns[i:j]
		i = j

		group, err := Ident(key, "conversation", src, cid)
		if err != nil {
			return nil, err
		}
		addStat(stats, src, "sessions", 1)

		var history [][]string
		type priorMsg struct {
			turn Turn
			text string
		}
		var prior *priorMsg

		k := 0
		for k < len(conv) {
			role := conv[k].Role
			m := k
			for m < len(conv) && conv[m].Role == role {
				m++
			}
			chunks := conv[k:m]
			k = m

			addStat(stats, src, "blocks", len(chunks))
			msg := chunks[0]
			if role == "assistant" {
				msg = chunks[len(chunks)-1]
			}
			text := Normalize(msg.Text)
			excluded, err := isExcludedTurnSafe(text, exclude)
			if err != nil {
				return nil, err
			}
			if excluded {
				history = nil
				prior = nil
				continue
			}

			if role == "assistant" {
				prior = &priorMsg{turn: msg, text: text}
				history = append(history, Moves(text))
				continue
			}

			feedback := Label(text)
			if prior != nil && feedback != "other" {
				eid, err := Ident(key, "episode", prior.text, text)
				if err != nil {
					return nil, err
				}
				fp, err := Ident(key, "body", prior.text)
				if err != nil {
					return nil, err
				}
				propID, err := Ident(key, "block", group, prior.turn.Turn, prior.turn.Text)
				if err != nil {
					return nil, err
				}
				fbID, err := Ident(key, "block", group, msg.Turn, msg.Text)
				if err != nil {
					return nil, err
				}
				startIdx := 0
				if len(history) > 5 {
					startIdx = len(history) - 5
				}
				prefix := make([][]string, len(history)-startIdx)
				for idx := range prefix {
					step := history[startIdx+idx]
					prefix[idx] = append([]string(nil), step...)
				}
				out = append(out, Episode{
					ID:          eid,
					Group:       group,
					Source:      src,
					Label:       feedback,
					Prefix:      prefix,
					Fingerprint: fp,
					Proposal:    propID,
					Feedback:    fbID,
					Start:       Stamp(prior.turn.Timestamp),
					End:         Stamp(msg.Timestamp),
					Links:       []string{},
					mentions:    FindCitations(prior.text + " " + text),
				})
			}
			prior = nil
			step := append([]string{feedback}, Moves(text)...)
			history = append(history, step)
		}
	}
	return out, nil
}

// SpecPair binds a format/alias name to a local path.
type SpecPair struct {
	Name string
	Path string
}

// PilotSummary captures aggregate counts emitted to summary.json.
type PilotSummary struct {
	Sources      map[string]map[string]int `json:"sources"`
	Repositories map[string]map[string]int `json:"repositories"`
	Episodes     int                       `json:"episodes,omitempty"`
	ImportedAt   string                    `json:"imported_at,omitempty"`
	Undated      int                       `json:"undated,omitempty"`
}

// BuildPilotOptions allows tests to inject synthetic turn/git readers.
type BuildPilotOptions struct {
	ReadTurns func(source, path string) ([]Turn, error)
	ReadGit   func(name, path, ref string) ([]GitCommitRow, error)
}

// BuildPilot ingests selected sources and repositories, links unambiguous commit mentions,
// and deduplicates identical episode commitments.
func BuildPilot(sources, repos []SpecPair, ref string, key []byte, exclude []string, opts *BuildPilotOptions) (PilotSummary, []ObserverRow, []Episode, error) {
	readTurns := IterTurns
	readGit := GitRows
	if opts != nil {
		if opts.ReadTurns != nil {
			readTurns = opts.ReadTurns
		}
		if opts.ReadGit != nil {
			readGit = opts.ReadGit
		}
	}

	srcStats := make(map[string]map[string]int)
	gitStats := make(map[string]map[string]int)
	var commitList []ObserverRow
	var commitIDs []string
	commitsByID := make(map[string]bool)

	for _, repo := range repos {
		rows, err := readGit(repo.Name, repo.Path, ref)
		if err != nil {
			return PilotSummary{}, nil, nil, err
		}
		for _, item := range rows {
			oid := item.Row.ID
			if commitsByID[oid] {
				continue
			}
			commitsByID[oid] = true
			commitList = append(commitList, item.Row)
			commitIDs = append(commitIDs, oid)
			addStat(gitStats, repo.Name, "commits", 1)
			sigDelta := 0
			if item.Signed {
				sigDelta = 1
			}
			addStat(gitStats, repo.Name, "signature_headers", sigDelta)
		}
	}

	var episodeOrder []string
	episodesByID := make(map[string]*Episode)

	for _, src := range sources {
		if src.Name == "antigravity_artifacts" {
			return PilotSummary{}, nil, nil, errors.New("summaries are ineligible for decision training")
		}
		turns, err := readTurns(src.Name, src.Path)
		if err != nil {
			return PilotSummary{}, nil, nil, err
		}
		eps, err := Episodes(turns, key, srcStats, exclude)
		if err != nil {
			return PilotSummary{}, nil, nil, err
		}
		for idx := range eps {
			e := eps[idx]
			links, err := linkEpisodeMentionsSafe(e.mentions, commitIDs)
			if err != nil {
				return PilotSummary{}, nil, nil, err
			}
			e.mentions = nil
			if existing, dup := episodesByID[e.ID]; dup {
				addStat(srcStats, src.Name, "duplicate", 1)
				if e.Group != existing.Group {
					existing.AlsoIn = append(existing.AlsoIn, e.Group)
				}
				continue
			}
			e.Links = links
			copyEp := e
			episodesByID[e.ID] = &copyEp
			episodeOrder = append(episodeOrder, e.ID)
			addStat(srcStats, src.Name, e.Label, 1)
			if len(links) > 0 {
				addStat(srcStats, src.Name, "linked", 1)
			} else {
				addStat(srcStats, src.Name, "linked", 0)
			}
		}
	}

	outEps := make([]Episode, 0, len(episodeOrder))
	for _, id := range episodeOrder {
		outEps = append(outEps, *episodesByID[id])
	}
	return PilotSummary{Sources: srcStats, Repositories: gitStats}, commitList, outEps, nil
}

// Events emits the observer.ndjson rows for commits followed by each episode's proposal and outcome.
func Events(commits []ObserverRow, samples []Episode, now string) ([]ObserverRow, error) {
	rows := make([]ObserverRow, 0, len(commits)+2*len(samples))
	rows = append(rows, commits...)
	for _, e := range samples {
		pid := e.ID + "-p"
		startAt := now
		if e.Start != nil {
			startAt = *e.Start
		}
		endAt := now
		if e.End != nil {
			endAt = *e.End
		}
		packed, err := Pack(e)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(packed)
		kind := "decision"
		if e.Label != "assent" {
			kind = "objection"
		}
		parents := make([]string, 0, 1+len(e.Links))
		parents = append(parents, pid)
		parents = append(parents, e.Links...)
		rows = append(rows,
			ObserverRow{
				ID:             pid,
				Parents:        []string{},
				Kind:           "proposal",
				Scope:          e.Group,
				ObservedAt:     startAt,
				EvidenceSHA256: e.Proposal,
			},
			ObserverRow{
				ID:             e.ID,
				Parents:        parents,
				Kind:           kind,
				Scope:          e.Group,
				ObservedAt:     endAt,
				EvidenceSHA256: hex.EncodeToString(sum[:]),
			},
		)
	}
	return rows, nil
}

func insideGitRepo(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return true
	}
	cur := abs
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

// RunPilot executes the full pilot import, writing episodes.enc, observer.ndjson, and summary.json.
func RunPilot(sources, repos []SpecPair, ref, excludeFile, outDir, keyPath string) (PilotSummary, error) {
	if insideGitRepo(outDir) || insideGitRepo(filepath.Dir(keyPath)) {
		return PilotSummary{}, errors.New("keep inputs, keys and output outside repositories")
	}
	_, statErr := os.Stat(keyPath)
	key, err := Keyfile(keyPath, os.IsNotExist(statErr))
	if err != nil {
		return PilotSummary{}, err
	}
	if err := os.Mkdir(outDir, 0700); err != nil {
		return PilotSummary{}, err
	}

	var exclude []string
	if excludeFile != "" {
		raw, err := os.ReadFile(excludeFile)
		if err != nil {
			return PilotSummary{}, err
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.TrimSpace(line) != "" {
				exclude = append(exclude, Normalize(line))
			}
		}
	}

	summary, commits, samples, err := BuildPilot(sources, repos, ref, key, exclude, nil)
	if err != nil {
		return PilotSummary{}, err
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000000Z")
	undated := 0
	for _, s := range samples {
		if s.End == nil {
			undated++
		}
	}
	summary.Episodes = len(samples)
	summary.ImportedAt = now
	summary.Undated = undated

	epPath := filepath.Join(outDir, "episodes.enc")
	if err := Seal(epPath, key, "episodes", samples); err != nil {
		return PilotSummary{}, err
	}
	restored, err := Unseal[Episode](epPath, key, "episodes")
	if err != nil {
		return PilotSummary{}, err
	}
	evRows, err := Events(commits, restored, now)
	if err != nil {
		return PilotSummary{}, err
	}

	obsPath := filepath.Join(outDir, "observer.ndjson")
	f, err := os.OpenFile(obsPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return PilotSummary{}, err
	}
	for _, ev := range evRows {
		raw, err := Pack(ev)
		if err != nil {
			_ = f.Close()
			return PilotSummary{}, err
		}
		if _, err := f.Write(append(raw, '\n')); err != nil {
			_ = f.Close()
			return PilotSummary{}, err
		}
	}
	if err := f.Close(); err != nil {
		return PilotSummary{}, err
	}

	sumBytes, err := Pack(summary)
	if err != nil {
		return PilotSummary{}, err
	}
	if err := os.WriteFile(filepath.Join(outDir, "summary.json"), sumBytes, 0600); err != nil {
		return PilotSummary{}, err
	}
	return summary, nil
}

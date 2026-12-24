package fari5wave4_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	protocolfari "github.com/WillBeebe/instantia/fari5wave4/protocol"
	researchfari "github.com/WillBeebe/instantia/fari5wave4/research"
)

func TestProtocolEngineBoundariesAndParity(t *testing.T) {
	sha := strings.Repeat("a", 64)
	if !protocolfari.ValidSha256Hex(sha) {
		t.Fatalf("expected valid sha256")
	}
	if protocolfari.ValidSha256Hex(strings.Repeat("A", 64)) || protocolfari.ValidSha256Hex(sha[:63]) {
		t.Fatalf("expected invalid uppercase or short sha256")
	}
	// Cap & cap+1 for ValidSha256Hex (1024-byte UTF-8 input cap)
	if ok, err := protocolfari.TryValidSha256Hex(strings.Repeat("a", 1024)); err != nil || ok {
		t.Fatalf("1024-byte non-64 hex should return false without error: ok=%v err=%v", ok, err)
	}
	if _, err := protocolfari.TryValidSha256Hex(strings.Repeat("a", 1025)); err == nil {
		t.Fatalf("1025-byte string must exceed Utf8<0,1024> cap")
	}
	if res := protocolfari.ValidatePlan("r", true, sha, []string{"x", "y"}, []string{"1", "2"}, true); !res.Ok {
		t.Fatalf("valid plan rejected: %+v", res)
	}
	if res := protocolfari.ValidatePlan("r", true, sha, []string{"x", "x"}, []string{"1", "2"}, true); res.Ok {
		t.Fatalf("duplicate input case accepted")
	}
	// Non-ASCII UTF-8 history label preservation and validation
	if ok, err := protocolfari.TryValidHistoryLabel("Café-日本語-🚀", true); err != nil || !ok {
		t.Fatalf("valid non-ASCII history label rejected: err=%v ok=%v", err, ok)
	}
	// O(parents) history record parent validation (replaces cubic replay; excludes implicit tip)
	pRes, err := protocolfari.TryValidateHistoryRecordParents(false, "tip0", []string{"n1"}, []bool{true}, []string{"n1"})
	if err != nil || !pRes.Ok || len(pRes.Parents) != 1 || pRes.Parents[0] != "n1" {
		t.Fatalf("valid history parents failed: err=%v res=%+v", err, pRes)
	}
	// Missing parent must fail closed
	pBad, err := protocolfari.TryValidateHistoryRecordParents(false, "tip0", []string{"missing"}, []bool{false}, []string{""})
	if err != nil || pBad.Ok {
		t.Fatalf("missing history parent must be rejected: err=%v res=%+v", err, pBad)
	}
	// Cap & cap+1 for parents slice (cap 64)
	p64 := make([]string, 64)
	f64 := make([]bool, 64)
	for i := range p64 {
		p64[i] = fmt.Sprintf("p%02d", i)
		f64[i] = true
	}
	if res, err := protocolfari.TryValidateHistoryRecordParents(false, "", p64, f64, p64); err != nil || !res.Ok || len(res.Parents) != 64 {
		t.Fatalf("64 parents at cap should pass: err=%v res=%+v", err, res)
	}
	p65 := append(append([]string(nil), p64...), "p64")
	f65 := append(append([]bool(nil), f64...), true)
	if _, err := protocolfari.TryValidateHistoryRecordParents(false, "", p65, f65, p65); err == nil {
		t.Fatalf("65 parents (cap+1) must return explicit error")
	}

	v, err := protocolfari.TryEvaluateVerdict(true, true, true, true, true, []string{"zzz", "b", "a"}, []string{"1", "2", "3"}, []string{"1", "x", "y"})
	if err != nil || v.Verdict != "confirmed_counterexample" || v.Failures != 2 || !v.HasSmallest || v.SmallestIdx != 2 {
		t.Fatalf("unexpected verdict: err=%v v=%+v", err, v)
	}
	if res := protocolfari.ValidNumericOffsetStamp("2024-02-29T23:59:59+14:00", 400); !res.Ok {
		t.Fatalf("valid leap day rejected: %+v", res)
	}
	if res := protocolfari.ValidNumericOffsetStamp("2025-02-29T23:59:59+14:00", 400); res.Ok {
		t.Fatalf("invalid non-leap day accepted")
	}
	probes := protocolfari.BuildExploreProbes("2026-03-01T12:00:00-05:00")
	if len(probes) != 37 || probes[0] != "2026-03-01T12:00:00-05:00" {
		t.Fatalf("unexpected probe schedule len=%d", len(probes))
	}
	if got := protocolfari.ComputeShrinkClock("2026-03-01T12:00:00-05:00"); got != "19:00:00" {
		t.Fatalf("westward shrink clock = %q, want 19:00:00", got)
	}
	if res := protocolfari.ValidateSettlementInputs(sha, 0); res.Ok {
		t.Fatalf("empty settlement evidence must fail")
	}
}

func TestResearchEngineBoundariesCapAndRegressions(t *testing.T) {
	enc := researchfari.EncodePrefix([][]string{{"short", "ask"}, {"long", "risk"}, {"medium", "code"}, {"short", "done"}})
	if len(enc) != 69 {
		t.Fatalf("EncodePrefix len=%d, want 69", len(enc))
	}
	sc := researchfari.ComputeScores([]float64{1, 0, 1, 0}, []float64{0.9, 0.2, 0.7, 0.2})
	if sc.Auroc != 1.0 || sc.AveragePrecision != 1.0 {
		t.Fatalf("unexpected scores: %+v", sc)
	}
	// NaN / +/-Inf / -0.0 checks
	if researchfari.FloatClose(math.NaN(), 0) || researchfari.FloatClose(math.Inf(1), math.Inf(1)) || researchfari.FloatClose(math.Inf(-1), math.Inf(-1)) {
		t.Fatalf("non-finite float must not be close")
	}
	if !researchfari.FloatClose(math.Copysign(0, -1), 0.0) {
		t.Fatalf("-0.0 must equal +0.0")
	}
	if q := researchfari.QuantileLinear([]float64{10, 20, 30, 40}, 0.25); !researchfari.FloatClose(q, 17.5) {
		t.Fatalf("quantile = %v, want 17.5", q)
	}

	// Blocker #3a: >4,096 commits via chunked ScanEpisodeMentionsChunk + FinalizeEpisodeLinks
	mentions := []string{"abcdef1234"}
	counts := []uint64{0}
	hits := []string{""}
	// Feed 4,097 commits in chunks of 2,048 (4096 + 1)
	totalCommits := 4097
	for start := 0; start < totalCommits; start += 2048 {
		end := start + 2048
		if end > totalCommits {
			end = totalCommits
		}
		chunk := make([]string, 0, end-start)
		for i := start; i < end; i++ {
			if i == totalCommits-1 {
				chunk = append(chunk, "abcdef1234567890abcdef1234567890abcdef12")
			} else {
				chunk = append(chunk, fmt.Sprintf("%040x", i+1))
			}
		}
		out, err := researchfari.TryScanEpisodeMentionsChunk(mentions, chunk, counts, hits)
		if err != nil {
			t.Fatalf("chunk %d..%d failed: %v", start, end, err)
		}
		counts, hits = out.Counts, out.Hits
	}
	linked, err := researchfari.TryFinalizeEpisodeLinks(counts, hits)
	if err != nil || len(linked) != 1 || linked[0] != "abcdef1234567890abcdef1234567890abcdef12" {
		t.Fatalf("4097-commit chunked linking failed: err=%v linked=%v", err, linked)
	}
	// Cap+1 check on single chunk (4097 commits in one call -> explicit error, never panic)
	overCommits := make([]string, 4097)
	for i := range overCommits {
		overCommits[i] = fmt.Sprintf("%040x", i+1)
	}
	if _, err := researchfari.TryScanEpisodeMentionsChunk(mentions, overCommits, []uint64{0}, []string{""}); err == nil {
		t.Fatalf("4097 commits in single chunk (cap+1) must return explicit error")
	}

	// Blocker #3b: Streaming Cursor Markdown >64 KiB + 37-backtick & 40-tilde fences
	fence37 := strings.Repeat("`", 37)
	fence40 := strings.Repeat("~", 40)
	step1, err := researchfari.TryStepCursorMdLine(fence37+"go", 0, 0)
	if err != nil || step1.NextFenceCh != '`' || step1.NextFenceLen != 37 || step1.IsHeading {
		t.Fatalf("37-backtick fence open failed: err=%v step=%+v", err, step1)
	}
	stepInside, err := researchfari.TryStepCursorMdLine("## User", step1.NextFenceCh, step1.NextFenceLen)
	if err != nil || stepInside.IsHeading {
		t.Fatalf("heading inside 37-backtick fence must be ignored: err=%v step=%+v", err, stepInside)
	}
	stepClose, err := researchfari.TryStepCursorMdLine(fence37, step1.NextFenceCh, step1.NextFenceLen)
	if err != nil || stepClose.NextFenceCh != 0 || stepClose.NextFenceLen != 0 {
		t.Fatalf("37-backtick fence close failed: err=%v step=%+v", err, stepClose)
	}
	stepTilde, err := researchfari.TryStepCursorMdLine(fence40, 0, 0)
	if err != nil || stepTilde.NextFenceCh != '~' || stepTilde.NextFenceLen != 40 {
		t.Fatalf("40-tilde fence open failed: err=%v step=%+v", err, stepTilde)
	}
	// 70 KiB line streaming check (exceeds old 64 KiB whole-doc cap)
	bigLines := 200
	var fenceCh uint8
	var fenceLen uint64
	headings := 0
	for i := 0; i < bigLines; i++ {
		line := strings.Repeat("x", 400) // 200 * 400 = 80 KiB
		if i == 0 {
			line = "## User"
		} else if i == 100 {
			line = "## Assistant"
		}
		st, err := researchfari.TryStepCursorMdLine(line, fenceCh, fenceLen)
		if err != nil {
			t.Fatalf("streaming line %d failed: %v", i, err)
		}
		fenceCh, fenceLen = st.NextFenceCh, st.NextFenceLen
		if st.IsHeading {
			headings++
		}
	}
	if headings != 2 {
		t.Fatalf("expected 2 headings across 80 KiB stream, got %d", headings)
	}
	if keep, err := researchfari.TryShouldKeepCursorMdTurn("assistant", "thinking...", false); err != nil || keep {
		t.Fatalf("thinking assistant turn must be suppressed: keep=%v err=%v", keep, err)
	}
	if keep, err := researchfari.TryShouldKeepCursorMdTurn("assistant", "Café real reply 日本語", false); err != nil || !keep {
		t.Fatalf("non-ASCII assistant turn must be kept: keep=%v err=%v", keep, err)
	}

	// Blocker #3c: Non-UTF-8 Latin-1 commit header returns error on TryParseCommitHeader (never panics)
	latin1 := "tree 1234567890abcdef1234567890abcdef12345678\nauthor Jos\xe9 <a@b>\n"
	if _, err := researchfari.TryParseCommitHeader(latin1); err == nil {
		t.Fatalf("non-UTF-8 Latin-1 commit header must return explicit error instead of panicking")
	}
	validHdr := "tree 1234567890abcdef1234567890abcdef12345678\nparent aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\ngpgsig -----BEGIN SSH SIGNATURE-----\n"
	hInfo, err := researchfari.TryParseCommitHeader(validHdr)
	if err != nil || !hInfo.HasSig || !hInfo.HasSshSig || len(hInfo.Parents) != 1 {
		t.Fatalf("valid commit header parse failed: err=%v info=%+v", err, hInfo)
	}

	// #82 Exclusions cap (258) & cap+1 (259) + non-ASCII UTF-8 + declared 4096-byte item size
	ex258 := make([]string, 258)
	for i := range ex258 {
		ex258[i] = fmt.Sprintf("secret-%03d", i)
	}
	if hit, err := researchfari.TryTextContainsAnyExclude("Café 日本語 clean text", ex258); err != nil || hit {
		t.Fatalf("258 exclusions at cap should return false without error: hit=%v err=%v", hit, err)
	}
	ex259 := append(append([]string(nil), ex258...), "secret-258")
	if _, err := researchfari.TryTextContainsAnyExclude("clean text", ex259); err == nil {
		t.Fatalf("259 exclusions (cap+1) must return explicit error")
	}
	// #157/#163 Declared item-size checks (rel_parts=256 vs 257, excludes=4096 vs 4097, links=128 vs 129, parents=256 vs 257)
	if ok, err := researchfari.TryMatchSourceFile("codex", true, "sessions", []string{strings.Repeat("d", 256), "rollout-1.jsonl"}, "rollout-1.jsonl", ".jsonl", "rollout-1", false); err != nil || !ok {
		t.Fatalf("256B rel_part must pass: ok=%v err=%v", ok, err)
	}
	if _, err := researchfari.TryMatchSourceFile("codex", true, "sessions", []string{strings.Repeat("d", 257), "rollout-1.jsonl"}, "rollout-1.jsonl", ".jsonl", "rollout-1", false); err == nil {
		t.Fatalf("257B rel_part (cap+1) must fail")
	}
	if hit, err := researchfari.TryTextContainsAnyExclude("hello world", []string{strings.Repeat("x", 4096)}); err != nil || hit {
		t.Fatalf("4096B exclude must pass without error: hit=%v err=%v", hit, err)
	}
	if _, err := researchfari.TryTextContainsAnyExclude("hello world", []string{strings.Repeat("x", 4097)}); err == nil {
		t.Fatalf("4097B exclude (cap+1) must fail")
	}

	cites, err := researchfari.TryFindCitations("commit 1234567 and deadbeef00 and short12 and nothexzzzz")
	if err != nil || len(cites) != 2 || cites[0] != "1234567" || cites[1] != "deadbeef00" {
		t.Fatalf("unexpected citations: err=%v cites=%v", err, cites)
	}
	if ok, err := researchfari.TryValidBrierComparison("linear", 0.05, -0.02, 0.12); err != nil || !ok {
		t.Fatalf("brier comparison positive check failed: ok=%v err=%v", ok, err)
	}
	if ok, err := researchfari.TryValidBrierComparison("linear", 0.05, 0.2, 0.1); err != nil || ok {
		t.Fatalf("brier comparison negative check failed: ok=%v err=%v", ok, err)
	}
}

// Independent pure-Go reference oracles for differential fuzzing.
func refValidSha256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func refValidRepoAlias(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func refIsKnownSource(s string) bool {
	switch s {
	case "codex", "cursor", "cursor_markdown", "antigravity", "antigravity_artifacts", "chatgpt":
		return true
	default:
		return false
	}
}

func refStepCursorMdLine(line string, fenceCh uint8, fenceLen uint64) (nextCh uint8, nextLen uint64, isHeading bool, role string) {
	// Check fence marker: up to 3 leading spaces then >=3 ` or ~
	sp := 0
	for sp < len(line) && sp < 3 && line[sp] == ' ' {
		sp++
	}
	if sp < len(line) && (line[sp] == '`' || line[sp] == '~') {
		ch := line[sp]
		j := sp
		for j < len(line) && line[j] == ch {
			j++
		}
		mlen := uint64(j - sp)
		if mlen >= 3 {
			restEmpty := strings.TrimSpace(line[j:]) == ""
			if fenceLen == 0 {
				return ch, mlen, false, ""
			}
			if ch == fenceCh && mlen >= fenceLen && restEmpty {
				return 0, 0, false, ""
			}
		}
	}
	if fenceLen != 0 {
		return fenceCh, fenceLen, false, ""
	}
	trimmed := strings.TrimRight(line, "\r\n")
	switch trimmed {
	case "## User":
		return 0, 0, true, "user"
	case "## Assistant":
		return 0, 0, true, "assistant"
	case "## Tool":
		return 0, 0, true, "tool"
	case "## System":
		return 0, 0, true, "system"
	default:
		return 0, 0, false, ""
	}
}

func FuzzProtocolAndResearchEngines(f *testing.F) {
	f.Add("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "instantia", "codex", "## User")
	f.Add("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "instantia", "cursor", "## Assistant")
	f.Add("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "instantia", "cursor_markdown", "## System")
	f.Add("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "instantia", "antigravity", "## Tool")
	f.Add("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "instantia", "antigravity_artifacts", "## User")
	f.Add("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "instantia", "chatgpt", "## User")
	f.Add("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "instantia", "claude", "## User")
	f.Add("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "instantia", "gemini", "## User")
	f.Add("ABCDEF", "bad/repo", "unknown", "```````go")
	f.Add("Café-日本語", "ok_repo-1.2", "cursor", "## Assistant")
	f.Add("", "", "", "~~~")
	f.Fuzz(func(t *testing.T, shaIn, repoIn, srcIn, mdLine string) {
		if utf8.ValidString(shaIn) && len(shaIn) <= 128 {
			got, err := protocolfari.TryValidSha256Hex(shaIn)
			if err != nil {
				t.Fatalf("TryValidSha256Hex unexpected err for valid len<=128: %v", err)
			}
			if want := refValidSha256Hex(shaIn); got != want {
				t.Fatalf("ValidSha256Hex(%q) = %v, want %v", shaIn, got, want)
			}
		}
		if utf8.ValidString(repoIn) && len(repoIn) <= 128 {
			got, err := researchfari.TryValidRepoAlias(repoIn)
			if err != nil {
				t.Fatalf("TryValidRepoAlias unexpected err: %v", err)
			}
			if want := refValidRepoAlias(repoIn); got != want {
				t.Fatalf("ValidRepoAlias(%q) = %v, want %v", repoIn, got, want)
			}
		}
		if utf8.ValidString(srcIn) && len(srcIn) <= 64 {
			got, err := researchfari.TryIsKnownSource(srcIn)
			if err != nil {
				t.Fatalf("TryIsKnownSource unexpected err: %v", err)
			}
			if want := refIsKnownSource(srcIn); got != want {
				t.Fatalf("IsKnownSource(%q) = %v, want %v", srcIn, got, want)
			}
		}
		if utf8.ValidString(mdLine) && len(mdLine) <= 4096 && !strings.ContainsAny(mdLine, "\n") {
			got, err := researchfari.TryStepCursorMdLine(mdLine, 0, 0)
			if err != nil {
				t.Fatalf("TryStepCursorMdLine unexpected err: %v", err)
			}
			wCh, wLen, wHead, wRole := refStepCursorMdLine(mdLine, 0, 0)
			if got.NextFenceCh != wCh || got.NextFenceLen != wLen || got.IsHeading != wHead || got.HeadingRole != wRole {
				t.Fatalf("StepCursorMdLine(%q) = %+v, want (%d,%d,%v,%q)", mdLine, got, wCh, wLen, wHead, wRole)
			}
		}
	})
}

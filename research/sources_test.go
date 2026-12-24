package research

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeJSONL(t *testing.T, root, rel string, rows ...map[string]any) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for _, r := range rows {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		sb.Write(b)
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(p, []byte(sb.String()), 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSourcesCodex(t *testing.T) {
	root := t.TempDir()
	msg := func(role string, content any, extra map[string]any) map[string]any {
		payload := map[string]any{"type": "message", "role": role, "content": content}
		for k, v := range extra {
			payload[k] = v
		}
		return map[string]any{"type": "response_item", "timestamp": "T", "payload": payload}
	}
	good := msg("user", []any{
		map[string]any{"type": "input_text", "text": "  alpha\n"},
		map[string]any{"type": "input_image", "text": "ignore"},
	}, map[string]any{"id": "u"})

	writeJSONL(t, root, "sessions/rollout-test.jsonl",
		map[string]any{"type": "session_meta", "payload": map[string]any{"id": "a"}},
		good,
		msg("system", "ignore", nil),
		msg("developer", "ignore", nil),
		msg("user", "<environment_context>ignore", nil),
		msg("assistant", "ignore", map[string]any{"channel": "analysis"}),
		msg("assistant", "ignore", map[string]any{"recipient": "tool"}),
		map[string]any{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": "ignore"}},
		msg("assistant", []any{map[string]any{"type": "output_text", "text": "beta"}}, map[string]any{"phase": "final_answer"}),
	)
	writeJSONL(t, root, "rollout-agent.jsonl",
		map[string]any{"type": "session_meta", "payload": map[string]any{"source": map[string]any{"subagent": map[string]any{}}}},
		good,
	)
	writeJSONL(t, root, "unrelated.jsonl", good)

	turns, err := IterTurns("codex", root)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 || turns[0].Role != "user" || turns[0].Text != "  alpha\n" || turns[1].Role != "assistant" || turns[1].Text != "beta" {
		t.Fatalf("unexpected turns: %+v", turns)
	}
	if turns[0].Conversation != "a" || turns[0].Turn != "u:0" || turns[0].Timestamp == nil || *turns[0].Timestamp != "T" {
		t.Fatalf("unexpected locator/timestamp: %+v", turns[0])
	}
	if strings.Contains(fmt.Sprintf("%v %#v", turns[0], turns[0]), "alpha") {
		t.Fatalf("Turn representation leaked text")
	}
}

func TestSourcesCodexArchiveSameLocators(t *testing.T) {
	if _, err := exec.LookPath("zstd"); err != nil {
		t.Skip("zstd binary unavailable")
	}
	root := t.TempDir()
	p := writeJSONL(t, root, "rollout-archive.jsonl", map[string]any{
		"type":    "response_item",
		"payload": map[string]any{"role": "user", "type": "message", "content": "alpha"},
	})
	compressed := p + ".zst"
	if out, err := exec.Command("zstd", "-q", "-o", compressed, p).CombinedOutput(); err != nil {
		t.Fatalf("zstd compress failed: %v (%s)", err, out)
	}
	plain, err := IterTurns("codex", p)
	if err != nil {
		t.Fatal(err)
	}
	arc, err := IterTurns("codex", compressed)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != 1 || len(arc) != 1 || plain[0] != arc[0] {
		t.Fatalf("archive mismatch: plain=%+v arc=%+v", plain, arc)
	}
}

func TestSourcesCursor(t *testing.T) {
	root := t.TempDir()
	row := map[string]any{
		"role": "assistant",
		"message": map[string]any{
			"content": []any{
				map[string]any{"type": "text", "text": "alpha"},
				map[string]any{"type": "tool_use", "text": "ignore"},
				map[string]any{"type": "thinking", "text": "ignore"},
				map[string]any{"type": "text", "text": "beta"},
			},
		},
	}
	p := writeJSONL(t, root, "project/agent-transcripts/id/id.jsonl", row, map[string]any{"role": "tool", "message": map[string]any{"text": "ignore"}})
	writeJSONL(t, root, "project/agent-transcripts/id/subagents/id.jsonl", row)
	if err := os.Symlink(p, filepath.Join(filepath.Dir(p), "alias.jsonl")); err != nil {
		t.Fatal(err)
	}
	turns, err := IterTurns("cursor", root)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 || turns[0].Text != "alpha" || turns[1].Text != "beta" || turns[0].Turn == turns[1].Turn || turns[0].Timestamp != nil {
		t.Fatalf("unexpected cursor turns: %+v", turns)
	}
}

func TestSourcesCursorMarkdown(t *testing.T) {
	root := t.TempDir()
	content := "# Title\n\n## User\n\nalpha\n\n## Assistant\n\ntool_use: ignore\n\n" +
		"## Assistant\n\nbeta\n~~~\n## User\n~~~\n\n## System\n\nignore"
	if err := os.WriteFile(filepath.Join(root, "sample.md"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	turns, err := IterTurns("cursor_markdown", root)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 || turns[0].Text != "alpha" || turns[1].Text != "beta\n~~~\n## User\n~~~" {
		t.Fatalf("unexpected markdown turns: %+v", turns)
	}
}

func TestSourcesAntigravity(t *testing.T) {
	root := t.TempDir()
	base := "id/.system_generated/logs/"
	req := map[string]any{
		"type": "USER_INPUT", "step_index": 2, "status": "DONE", "created_at": "T",
		"content": "<USER_REQUEST>\n  alpha\n</USER_REQUEST>\n<ADDITIONAL_METADATA>ignore",
	}
	res := map[string]any{
		"type": "PLANNER_RESPONSE", "step_index": 3, "status": "DONE",
		"source": "MODEL", "content": "beta", "thinking": "ignore",
	}
	inProg := map[string]any{
		"type": "PLANNER_RESPONSE", "step_index": 3, "status": "IN_PROGRESS",
		"source": "MODEL", "content": "beta",
	}
	tool := map[string]any{
		"type": "TOOL_RESPONSE", "step_index": 3, "status": "DONE",
		"source": "MODEL", "content": "beta",
	}
	broken := map[string]any{
		"type": "USER_INPUT", "step_index": 2, "status": "DONE", "content": "<USER_REQUEST>broken",
	}
	writeJSONL(t, root, base+"transcript.jsonl", req, res, inProg, tool, broken)
	writeJSONL(t, root, base+"transcript-full.jsonl", req, res)
	writeJSONL(t, root, base+"more/transcript/part.jsonl", req, res)

	turns, err := IterTurns("antigravity", root)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 || turns[0].Text != "  alpha" || turns[1].Text != "beta" {
		t.Fatalf("unexpected antigravity turns: %+v", turns)
	}
	if turns[0].Conversation != "id" || turns[0].Turn != "2:0" || turns[0].Timestamp == nil || *turns[0].Timestamp != "T" {
		t.Fatalf("unexpected antigravity metadata: %+v", turns[0])
	}
}

func TestSourcesChatGPTVisibleBranch(t *testing.T) {
	root := t.TempDir()
	node := func(parent any, role, text string, meta map[string]any) map[string]any {
		return map[string]any{
			"parent": parent,
			"message": map[string]any{
				"author":   map[string]any{"role": role},
				"metadata": meta,
				"content":  map[string]any{"content_type": "text", "parts": []any{text}},
			},
		}
	}
	export := map[string]any{
		"id":           "id",
		"current_node": "e",
		"mapping": map[string]any{
			"a": node(nil, "user", "alpha", map[string]any{}),
			"b": node("a", "assistant", "discarded", map[string]any{}),
			"c": node("a", "assistant", "hidden", map[string]any{"is_visually_hidden_from_conversation": true}),
			"d": node("c", "tool", strings.Repeat("x", 70000), map[string]any{}),
			"e": node("d", "assistant", "beta", map[string]any{}),
		},
	}
	other := map[string]any{"id": "other", "current_node": "e", "mapping": export["mapping"]}
	raw, err := json.Marshal([]any{export, other})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "conversations.json"), raw, 0644); err != nil {
		t.Fatal(err)
	}
	turns, err := IterTurns("chatgpt", root)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 4 || turns[0].Text != "alpha" || turns[1].Text != "beta" || turns[2].Text != "alpha" || turns[3].Text != "beta" {
		t.Fatalf("unexpected chatgpt turns: %+v", turns)
	}
	if turns[0].Conversation != "id" || turns[2].Conversation != "other" {
		t.Fatalf("unexpected conversations: %+v", turns)
	}
}

func TestSourcesInvalidRoot(t *testing.T) {
	root := t.TempDir()
	for _, tc := range [][2]string{
		{"unknown", root},
		{"codex", ""},
		{"chatgpt", filepath.Join(root, "absent")},
	} {
		if _, err := IterTurns(tc[0], tc[1]); err == nil {
			t.Fatalf("expected error for source=%q root=%q", tc[0], tc[1])
		}
	}
}

func TestSourcesCodexStandard70ByteFilename(t *testing.T) {
	// Blocking 1b: standard 70-byte rollout-<time>-<uuid>.jsonl filename must be found by IterTurns("codex").
	root := t.TempDir()
	rel := "sessions/2026/12/23/rollout-2026-12-23T10-00-00-01234567-89ab-cdef-0123-456789abcdef.jsonl"
	writeJSONL(t, root, rel, map[string]any{
		"type":      "response_item",
		"timestamp": "T",
		"payload": map[string]any{
			"type":    "message",
			"role":    "user",
			"content": []any{map[string]any{"type": "input_text", "text": "hello codex"}},
		},
	})
	turns, err := IterTurns("codex", root)
	if err != nil || len(turns) != 1 || turns[0].Text != "hello codex" {
		t.Fatalf("IterTurns(codex, 70B name) = (%v, %v), want 1 turn", len(turns), err)
	}
}

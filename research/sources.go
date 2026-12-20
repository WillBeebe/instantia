package research

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/WillBeebe/instantia/research/internal/policy"
)

// Sources lists the supported local export formats.
var Sources = []string{
	"codex",
	"cursor",
	"cursor_markdown",
	"antigravity",
	"antigravity_artifacts",
	"chatgpt",
}

const maxRecordBytes = 64 << 20

var contextPrefixes = []string{
	"<environment_context>",
	"<user_instructions>",
	"<turn_aborted>",
	"<subagent_notification>",
	"<permissions",
	"<collaboration_mode>",
	"<system-reminder>",
	"<tool_result",
	"# AGENTS.md instructions for ",
}

var markdownFenceRe = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")

// Turn represents one displayed message block from an approved local export.
// String/GoString intentionally omit Text so private content never leaks in logs.
type Turn struct {
	Source       string
	Role         string
	Timestamp    *string
	Text         string
	Conversation string
	Turn         string
}

func (t Turn) String() string {
	return fmt.Sprintf("Turn{Source:%q Role:%q Conversation:%q Turn:%q}", t.Source, t.Role, t.Conversation, t.Turn)
}

func (t Turn) GoString() string { return t.String() }

func isKnownSource(source string) bool {
	for _, s := range Sources {
		if s == source {
			return true
		}
	}
	return false
}

func hasSymlinkComponent(root, rel string) bool {
	cur := root
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

func collectFiles(root, source string) ([]string, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
		return nil, errors.New("expected a regular export file or directory")
	}

	var candidates []string
	if info.Mode().IsRegular() {
		candidates = []string{root}
	} else {
		switch source {
		case "antigravity":
			g1, _ := filepath.Glob(filepath.Join(root, "*", ".system_generated", "logs", "transcript.jsonl"))
			g2, _ := filepath.Glob(filepath.Join(root, "*.json"))
			g3, _ := filepath.Glob(filepath.Join(root, "*.jsonl"))
			sort.Strings(g1)
			sort.Strings(g2)
			sort.Strings(g3)
			candidates = append(candidates, g1...)
			candidates = append(candidates, g2...)
			candidates = append(candidates, g3...)
		default:
			err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return nil
				}
				if p == root {
					return nil
				}
				if d.Type()&os.ModeSymlink != 0 {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if !d.IsDir() {
					if source != "cursor_markdown" || strings.HasSuffix(p, ".md") {
						candidates = append(candidates, p)
					}
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			sort.Strings(candidates)
		}
	}

	var out []string
	rootIsDir := info.IsDir()
	for _, p := range candidates {
		rel := filepath.Base(p)
		if rootIsDir {
			r, err := filepath.Rel(root, p)
			if err != nil {
				continue
			}
			rel = r
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		skipHidden := false
		for _, part := range parts {
			if strings.HasPrefix(part, ".") && !(source == "antigravity" && part == ".system_generated") {
				skipHidden = true
				break
			}
		}
		if skipHidden {
			continue
		}
		if rootIsDir && hasSymlinkComponent(root, rel) {
			continue
		}
		fi, err := os.Lstat(p)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			continue
		}
		base := filepath.Base(p)
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		switch source {
		case "codex":
			if strings.HasPrefix(base, "rollout-") && (strings.HasSuffix(base, ".jsonl") || strings.HasSuffix(base, ".jsonl.zst")) {
				out = append(out, p)
			}
		case "cursor":
			hasSubagents := false
			hasTranscripts := filepath.Base(root) == "agent-transcripts"
			for _, part := range parts {
				if part == "subagents" {
					hasSubagents = true
				}
				if part == "agent-transcripts" {
					hasTranscripts = true
				}
			}
			if ext == ".jsonl" && !hasSubagents && (!rootIsDir || hasTranscripts) {
				out = append(out, p)
			}
		case "cursor_markdown":
			if ext == ".md" && !isCloudPlaceholder(fi) {
				out = append(out, p)
			}
		case "antigravity":
			if (ext == ".json" || ext == ".jsonl") && !strings.HasSuffix(base, ".metadata.json") {
				if !rootIsDir || strings.HasPrefix(stem, "conversation") || strings.HasPrefix(stem, "transcript") || strings.HasPrefix(stem, "chat") || strings.HasPrefix(stem, "messages") {
					out = append(out, p)
				}
			}
		case "antigravity_artifacts":
			if strings.HasSuffix(base, ".md.metadata.json") && len(parts) <= 2 {
				out = append(out, p)
			}
		case "chatgpt":
			if ext == ".json" && (!rootIsDir || strings.HasPrefix(stem, "conversations")) {
				out = append(out, p)
			}
		}
	}
	return out, nil
}

type jsonlRow struct {
	lineNo int
	obj    map[string]any
}

func readJSONL(p string) ([]jsonlRow, error) {
	var r io.Reader
	var cleanup func() error
	if strings.HasSuffix(p, ".zst") {
		zstdPath, err := exec.LookPath("zstd")
		if err != nil {
			return nil, errors.New("compressed rollouts require zstd in PATH")
		}
		cmd := exec.Command(zstdPath, "-dc", "--", p)
		pipe, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		r = pipe
		cleanup = func() error {
			_ = pipe.Close()
			return cmd.Wait()
		}
	} else {
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		r = f
		cleanup = f.Close
	}

	br := bufio.NewReaderSize(r, 64*1024)
	var rows []jsonlRow
	lineNo := 0
	for {
		line, err := readBoundedLine(br, maxRecordBytes)
		if err != nil && !errors.Is(err, io.EOF) {
			_ = cleanup()
			return nil, err
		}
		if len(line) == 0 && errors.Is(err, io.EOF) {
			break
		}
		lineNo++
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			if errors.Is(err, io.EOF) {
				break
			}
			continue
		}
		var raw any
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		if decErr := dec.Decode(&raw); decErr != nil {
			if !bytes.HasSuffix(line, []byte("\n")) {
				break
			}
			_ = cleanup()
			return nil, errors.New("malformed transcript record")
		}
		if obj, ok := raw.(map[string]any); ok {
			rows = append(rows, jsonlRow{lineNo: lineNo, obj: obj})
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	if err := cleanup(); err != nil {
		return nil, err
	}
	return rows, nil
}

func readBoundedLine(br *bufio.Reader, limit int) ([]byte, error) {
	var out []byte
	for {
		chunk, err := br.ReadSlice('\n')
		out = append(out, chunk...)
		if len(out) > limit {
			return nil, errors.New("oversized transcript record")
		}
		if err == nil {
			return out, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return out, err
	}
}

func readDocuments(p string) ([]map[string]any, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	var docs []map[string]any
	if raw[0] == '[' {
		tok, err := dec.Token()
		if err != nil || tok != json.Delim('[') {
			return nil, errors.New("malformed conversation export")
		}
		for dec.More() {
			var item any
			if err := dec.Decode(&item); err != nil {
				return nil, errors.New("malformed conversation export")
			}
			if obj, ok := item.(map[string]any); ok {
				docs = append(docs, obj)
			}
		}
		if tok, err := dec.Token(); err != nil || tok != json.Delim(']') {
			return nil, errors.New("malformed conversation export")
		}
		return docs, nil
	}
	var item any
	if err := dec.Decode(&item); err != nil {
		return nil, errors.New("malformed conversation export")
	}
	if obj, ok := item.(map[string]any); ok {
		docs = append(docs, obj)
	}
	return docs, nil
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		f, err := x.Float64()
		return err == nil && f != 0
	case float64:
		return x != 0
	case int:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}

func isVisible(obj map[string]any) bool {
	if obj == nil {
		return false
	}
	var meta map[string]any
	if rawMeta, exists := obj["metadata"]; exists && rawMeta != nil {
		m, ok := rawMeta.(map[string]any)
		if !ok {
			return false
		}
		meta = m
	}
	hiddenKeys := []string{
		"hidden", "is_hidden", "isHidden",
		"is_visually_hidden_from_conversation", "isVisuallyHiddenFromConversation",
		"isMeta", "is_meta", "is_thinking",
	}
	for _, part := range []map[string]any{obj, meta} {
		if part == nil {
			continue
		}
		flaggedHidden := false
		for _, k := range hiddenKeys {
			if truthy(part[k]) {
				flaggedHidden = true
				break
			}
		}
		explicitInvisible := false
		if v, ok := part["visible"].(bool); ok && !v {
			explicitInvisible = true
		}
		blockedChannel := false
		if ch, ok := part["channel"].(string); ok && (ch == "analysis" || ch == "tool" || ch == "internal") {
			blockedChannel = true
		}
		recipientOK := true
		if rec, exists := part["recipient"]; exists && rec != nil {
			s, ok := rec.(string)
			recipientOK = ok && (s == "all" || s == "user")
		}
		phaseOK := true
		if ph, exists := part["phase"]; exists && ph != nil {
			s, ok := ph.(string)
			phaseOK = ok && (s == "final_answer" || s == "commentary")
		}
		ok, err := policy.IsVisible(flaggedHidden, explicitInvisible, blockedChannel, recipientOK, phaseOK)
		if err != nil || !ok {
			return false
		}
	}
	return true
}

func extractTimestamp(records ...map[string]any) *string {
	keys := []string{"timestamp", "create_time", "createdAt", "created_at", "updatedAt"}
	for _, rec := range records {
		if rec == nil {
			continue
		}
		for _, k := range keys {
			v, exists := rec[k]
			if !exists || v == nil {
				continue
			}
			switch x := v.(type) {
			case string:
				if x != "" {
					s := x
					return &s
				}
			case json.Number:
				s := x.String()
				if s != "" {
					return &s
				}
			case float64:
				s := strconv.FormatFloat(x, 'f', -1, 64)
				return &s
			}
		}
	}
	return nil
}

func hasContextPrefix(s string) bool {
	trimmed := strings.TrimLeft(s, " \t\r\n")
	for _, pref := range contextPrefixes {
		if strings.HasPrefix(trimmed, pref) {
			return true
		}
	}
	return false
}

type textPart struct {
	index int
	text  string
}

func extractParts(content any, role string) []textPart {
	var list []any
	switch c := content.(type) {
	case string:
		list = []any{c}
	case map[string]any:
		if !isVisible(c) {
			return nil
		}
		ct, _ := c["content_type"].(string)
		if ct != "text" && ct != "multimodal_text" {
			return nil
		}
		parts, ok := c["parts"].([]any)
		if !ok {
			return nil
		}
		list = parts
	case []any:
		list = c
	default:
		return nil
	}

	kind := "output_text"
	if role == "user" {
		kind = "input_text"
	}
	var out []textPart
	for i, part := range list {
		if m, ok := part.(map[string]any); ok {
			pt, _ := m["type"].(string)
			if !isVisible(m) || (pt != "text" && pt != kind) {
				continue
			}
			part = m["text"]
		}
		s, ok := part.(string)
		if ok && strings.TrimSpace(s) != "" && !hasContextPrefix(s) {
			out = append(out, textPart{index: i, text: s})
		}
	}
	return out
}

func makeTurns(source, conversation, ident, role string, ts *string, content any) []Turn {
	if role != "user" && role != "assistant" {
		return nil
	}
	parts := extractParts(content, role)
	turns := make([]Turn, 0, len(parts))
	for _, part := range parts {
		turns = append(turns, Turn{
			Source:       source,
			Role:         role,
			Timestamp:    ts,
			Text:         part.text,
			Conversation: conversation,
			Turn:         fmt.Sprintf("%s:%d", ident, part.index),
		})
	}
	return turns
}

func stringOrEmpty(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	default:
		return ""
	}
}

func readRollout(p string) ([]Turn, error) {
	conv := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(p), ".zst"), ".jsonl")
	rows, err := readJSONL(p)
	if err != nil {
		return nil, err
	}
	var out []Turn
	for _, row := range rows {
		payload, ok := row.obj["payload"].(map[string]any)
		if !ok {
			continue
		}
		if row.obj["type"] == "session_meta" {
			origin := payload["source"]
			if m, ok := origin.(map[string]any); ok {
				if _, has := m["subagent"]; has {
					return nil, nil
				}
			}
			if s, ok := origin.(string); ok && s == "subagent" {
				return nil, nil
			}
			if truthy(payload["agent_role"]) {
				return nil, nil
			}
			if sid := stringOrEmpty(payload["session_id"]); sid != "" {
				conv = sid
			} else if id := stringOrEmpty(payload["id"]); id != "" {
				conv = id
			}
			continue
		}
		if row.obj["type"] != "response_item" || payload["type"] != "message" {
			continue
		}
		if !isVisible(row.obj) || !isVisible(payload) {
			continue
		}
		ident := stringOrEmpty(payload["id"])
		if ident == "" {
			ident = strconv.Itoa(row.lineNo)
		}
		role, _ := payload["role"].(string)
		out = append(out, makeTurns("codex", conv, ident, role, extractTimestamp(row.obj, payload), payload["content"])...)
	}
	return out, nil
}

func readMessages(source, p string) ([]Turn, error) {
	stem := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	type group struct {
		conv string
		rows []jsonlRow
	}
	var groups []group
	if filepath.Ext(p) == ".jsonl" {
		rows, err := readJSONL(p)
		if err != nil {
			return nil, err
		}
		groups = []group{{conv: stem, rows: rows}}
	} else {
		docs, err := readDocuments(p)
		if err != nil {
			return nil, err
		}
		for n, doc := range docs {
			cid := stringOrEmpty(doc["conversationId"])
			if cid == "" {
				cid = stringOrEmpty(doc["id"])
			}
			if cid == "" {
				cid = fmt.Sprintf("%s:%d", stem, n)
			}
			msgs, _ := doc["messages"].([]any)
			var rows []jsonlRow
			for idx, m := range msgs {
				if obj, ok := m.(map[string]any); ok {
					rows = append(rows, jsonlRow{lineNo: idx, obj: obj})
				}
			}
			groups = append(groups, group{conv: cid, rows: rows})
		}
	}

	var out []Turn
	for _, g := range groups {
		for _, row := range g.rows {
			obj := row.obj
			if !isVisible(obj) {
				continue
			}
			typ, _ := obj["type"].(string)
			if source == "antigravity" && (typ == "USER_INPUT" || typ == "PLANNER_RESPONSE") {
				if obj["status"] != "DONE" {
					continue
				}
				body, ok := obj["content"].(string)
				if !ok {
					continue
				}
				var role string
				if typ == "USER_INPUT" {
					role = "user"
					if strings.HasPrefix(body, "<USER_REQUEST>") {
						rest := body[len("<USER_REQUEST>"):]
						before, _, found := strings.Cut(rest, "</USER_REQUEST>")
						if !found {
							continue
						}
						body = strings.TrimSuffix(strings.TrimPrefix(before, "\n"), "\n")
					} else if strings.HasPrefix(body, "<") || strings.Contains(body, "<ADDITIONAL_METADATA>") {
						continue
					}
				} else {
					if obj["source"] != "MODEL" {
						continue
					}
					role = "assistant"
				}
				cid := g.conv
				parent := filepath.Dir(p)
				if filepath.Base(parent) == "logs" {
					cid = filepath.Base(filepath.Dir(filepath.Dir(parent)))
				}
				ident := stringOrEmpty(obj["step_index"])
				if ident == "" {
					ident = strconv.Itoa(row.lineNo)
				}
				out = append(out, makeTurns(source, cid, ident, role, extractTimestamp(obj), body)...)
				continue
			}

			msg := obj
			if nested, ok := obj["message"].(map[string]any); ok {
				msg = nested
			}
			if !isVisible(msg) {
				continue
			}
			role := stringOrEmpty(obj["role"])
			if role == "" {
				role = stringOrEmpty(msg["role"])
			}
			if msgRole := stringOrEmpty(msg["role"]); msgRole != "" && msgRole != role {
				continue
			}
			if typ != "" && typ != "message" && typ != "user" && typ != "assistant" {
				continue
			}
			cid := stringOrEmpty(obj["conversationId"])
			if cid == "" {
				cid = stringOrEmpty(obj["sessionId"])
			}
			if cid == "" {
				cid = g.conv
			}
			ident := stringOrEmpty(obj["id"])
			if ident == "" {
				ident = stringOrEmpty(msg["id"])
			}
			if ident == "" {
				ident = strconv.Itoa(row.lineNo)
			}
			content, exists := msg["content"]
			if !exists {
				content = msg["text"]
			}
			out = append(out, makeTurns(source, cid, ident, role, extractTimestamp(obj, msg), content)...)
		}
	}
	return out, nil
}

func readCursorMarkdown(p, root string) ([]Turn, error) {
	conv := filepath.Base(p)
	if p != root {
		if rel, err := filepath.Rel(root, p); err == nil {
			conv = filepath.ToSlash(rel)
		}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})

	var out []Turn
	var role, fence string
	turnNo := 0
	var lines []string

	emit := func() {
		body := strings.Join(lines, "")
		if strings.HasPrefix(body, "\r\n") {
			body = body[2:]
		} else {
			body = strings.TrimPrefix(body, "\n")
		}
		if strings.HasSuffix(body, "\r\n\r\n") {
			body = body[:len(body)-4]
		} else {
			body = strings.TrimSuffix(body, "\n\n")
		}
		if role == "assistant" {
			low := strings.ToLower(strings.TrimLeft(body, " \t\r\n"))
			for _, bad := range []string{"tool", "thinking", "reasoning", "<think", "[tool"} {
				if strings.HasPrefix(low, bad) {
					return
				}
			}
		}
		out = append(out, makeTurns("cursor_markdown", conv, strconv.Itoa(turnNo), role, nil, body)...)
	}

	s := string(raw)
	lineNo := 0
	for len(s) > 0 {
		lineNo++
		var line string
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			line = s[:idx+1]
			s = s[idx+1:]
		} else {
			line = s
			s = ""
		}
		if m := markdownFenceRe.FindStringSubmatchIndex(line); m != nil {
			marker := line[m[2]:m[3]]
			if fence == "" {
				fence = marker
			} else if strings.HasPrefix(marker, fence) && strings.TrimSpace(line[m[1]:]) == "" {
				fence = ""
			}
		}
		heading := strings.TrimRight(line, "\r\n")
		isHeading := heading == "## User" || heading == "## Assistant" || heading == "## Tool" ||
			heading == "## System" || heading == "## Developer" || heading == "## Thinking"
		if fence == "" && isHeading {
			emit()
			role = strings.ToLower(heading[3:])
			turnNo = lineNo
			lines = nil
		} else if role == "user" || role == "assistant" {
			lines = append(lines, line)
		}
	}
	emit()
	return out, nil
}

func readChatGPT(p string) ([]Turn, error) {
	docs, err := readDocuments(p)
	if err != nil {
		return nil, err
	}
	stem := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	var out []Turn
	for idx, doc := range docs {
		mapping, ok := doc["mapping"].(map[string]any)
		if !ok {
			continue
		}
		conv := stringOrEmpty(doc["conversation_id"])
		if conv == "" {
			conv = stringOrEmpty(doc["id"])
		}
		if conv == "" {
			conv = fmt.Sprintf("%s:%d", stem, idx)
		}
		nodeID, ok := doc["current_node"].(string)
		if !ok {
			continue
		}
		type entry struct {
			id   string
			node map[string]any
		}
		var branch []entry
		seen := make(map[string]bool)
		for nodeID != "" && !seen[nodeID] {
			rawNode, exists := mapping[nodeID]
			if !exists {
				break
			}
			node, ok := rawNode.(map[string]any)
			if !ok {
				break
			}
			seen[nodeID] = true
			branch = append(branch, entry{id: nodeID, node: node})
			parent, _ := node["parent"].(string)
			nodeID = parent
		}
		for i := len(branch) - 1; i >= 0; i-- {
			e := branch[i]
			msg, ok := e.node["message"].(map[string]any)
			if !ok || !isVisible(e.node) || !isVisible(msg) {
				continue
			}
			author, ok := msg["author"].(map[string]any)
			if !ok {
				continue
			}
			role, _ := author["role"].(string)
			out = append(out, makeTurns("chatgpt", conv, e.id, role, extractTimestamp(msg), msg["content"])...)
		}
	}
	return out, nil
}

func readArtifactSummary(p string) ([]Turn, error) {
	fi, err := os.Stat(p)
	if err != nil || fi.Size() > 1<<20 {
		return nil, err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var meta map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&meta); err != nil {
		return nil, err
	}
	if !isVisible(meta) {
		return nil, nil
	}
	summary, _ := meta["summary"].(string)
	if strings.TrimSpace(summary) == "" {
		return nil, nil
	}
	return []Turn{{
		Source:       "antigravity_artifacts",
		Role:         "assistant",
		Timestamp:    extractTimestamp(meta),
		Text:         summary,
		Conversation: filepath.Base(filepath.Dir(p)),
		Turn:         filepath.Base(p),
	}}, nil
}

// IterTurns reads a specifically approved local export file or directory.
// Never uses default home directories or makes network requests.
func IterTurns(source, root string) ([]Turn, error) {
	if !isKnownSource(source) {
		return nil, errors.New("unrecognized source")
	}
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("an approved export root is required")
	}
	files, err := collectFiles(root, source)
	if err != nil {
		return nil, fmt.Errorf("local export could not be read: %w", err)
	}
	var all []Turn
	for _, p := range files {
		var chunk []Turn
		switch source {
		case "codex":
			chunk, err = readRollout(p)
		case "cursor_markdown":
			chunk, err = readCursorMarkdown(p, root)
		case "chatgpt":
			chunk, err = readChatGPT(p)
		case "antigravity_artifacts":
			chunk, err = readArtifactSummary(p)
		default:
			chunk, err = readMessages(source, p)
		}
		if err != nil {
			return nil, fmt.Errorf("local export could not be read: %w", err)
		}
		all = append(all, chunk...)
	}
	return all, nil
}

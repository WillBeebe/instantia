"""Read explicitly selected local exports. Nothing is logged, written or uploaded."""

from dataclasses import dataclass
import json
import re
from pathlib import Path
from typing import Iterator

SOURCES = ("codex", "cursor", "cursor_markdown", "antigravity", "antigravity_artifacts", "chatgpt")
_MAX_RECORD = 64 << 20
_ROLES = {"user", "assistant"}
_CONTEXT = (
    "<environment_context>", "<user_instructions>", "<turn_aborted>",
    "<subagent_notification>", "<permissions", "<collaboration_mode>",
    "<system-reminder>", "<tool_result", "# AGENTS.md instructions for ",
)


@dataclass(frozen=True, repr=False)
class Turn:
    source: str
    role: str
    timestamp: str | None
    text: str
    conversation: str
    turn: str


def _files(root: Path, source: str) -> Iterator[Path]:
    if root.is_file():
        paths = (root,)
    elif source == "antigravity":
        paths = sorted(root.glob("*/.system_generated/logs/transcript.jsonl"))
        paths += sorted(root.glob("*.json")) + sorted(root.glob("*.jsonl"))
    elif source == "cursor_markdown":
        paths = sorted(root.rglob("*.md"))
    else:
        paths = sorted(root.rglob("*"))
    for p in paths:
        rel = p.relative_to(root) if root.is_dir() else Path(p.name)
        if any(part.startswith(".") and not (source == "antigravity" and part == ".system_generated")
               for part in rel.parts):
            continue
        if any((root / parent).is_symlink() for parent in rel.parents) or p.is_symlink() or not p.is_file():
            continue
        if source == "codex" and p.name.startswith("rollout-") and p.name.endswith((".jsonl", ".jsonl.zst")):
            yield p
        elif source == "cursor" and p.suffix == ".jsonl" and "subagents" not in rel.parts:
            if root.is_file() or "agent-transcripts" in (root.name, *rel.parts):
                yield p
        elif source == "cursor_markdown" and p.suffix == ".md":
            info = p.stat()
            # Darwin SF_DATALESS marks a cloud placeholder. Never request a download.
            if getattr(info, "st_flags", 0) & 0x40000000 or not getattr(info, "st_blocks", 1):
                continue
            yield p
        elif source == "antigravity" and p.suffix in (".json", ".jsonl"):
            if not p.name.endswith(".metadata.json") and (root.is_file() or p.stem.startswith(("conversation", "transcript", "chat", "messages"))):
                yield p
        elif source == "antigravity_artifacts" and p.name.endswith(".md.metadata.json"):
            if len(rel.parts) <= 2:
                yield p
        elif source == "chatgpt" and p.suffix == ".json" and (root.is_file() or p.stem.startswith("conversations")):
            yield p


def _jsonl(p: Path):
    if p.suffix == ".zst":
        try:
            from compression import zstd
        except ImportError:
            try:
                import zstandard as zstd
            except ImportError:
                raise RuntimeError("Compressed rollouts require Python 3.14+ or zstandard") from None
        import io
        stream = io.BufferedReader(zstd.open(p, "rb"))
    else:
        stream = p.open("rb")
    with stream:
        line_no = 0
        while line := stream.readline(_MAX_RECORD + 1):
            line_no += 1
            if len(line) > _MAX_RECORD:
                raise ValueError("Oversized transcript record")
            if not line.strip():
                continue
            try:
                obj = json.loads(line)
            except (ValueError, UnicodeError):
                # An active session can end in an incomplete write.
                if not line.endswith(b"\n"):
                    break
                raise ValueError("Malformed transcript record") from None
            if isinstance(obj, dict):
                yield line_no, obj


def _documents(p: Path):
    """Incrementally decode an export array, holding one conversation at a time."""
    decoder = json.JSONDecoder()
    with p.open(encoding="utf-8-sig") as f:
        buf = f.read(65536).lstrip()
        array = buf.startswith("[")
        if array:
            buf = buf[1:]
        first = True
        while True:
            buf = buf.lstrip()
            while not buf and (chunk := f.read(65536)):
                buf = chunk.lstrip()
            if array and buf.startswith("]"):
                break
            if not array and not first and not buf:
                break
            if not first:
                if not array or not buf.startswith(","):
                    raise ValueError("Malformed conversation export")
                buf = buf[1:].lstrip()
            while True:
                try:
                    obj, end = decoder.raw_decode(buf)
                    break
                except json.JSONDecodeError:
                    chunk = f.read(max(65536, len(buf)))
                    if not chunk or len(buf) + len(chunk) > _MAX_RECORD:
                        raise ValueError("Malformed or oversized conversation export") from None
                    buf = (buf + chunk).lstrip()
            if isinstance(obj, dict):
                yield obj
            first, buf = False, buf[end:]


def _visible(obj):
    if not isinstance(obj, dict):
        return False
    meta = obj.get("metadata") or {}
    if not isinstance(meta, dict):
        return False
    for part in (obj, meta):
        if any(part.get(k) for k in ("hidden", "is_hidden", "isHidden", "is_visually_hidden_from_conversation", "isVisuallyHiddenFromConversation", "isMeta", "is_meta", "is_thinking")):
            return False
        if part.get("visible") is False or part.get("channel") in ("analysis", "tool", "internal"):
            return False
        if part.get("recipient") not in (None, "all", "user") or part.get("phase") not in (None, "final_answer", "commentary"):
            return False
    return True


def _timestamp(*records):
    for obj in records:
        for key in ("timestamp", "create_time", "createdAt", "created_at", "updatedAt"):
            value = obj.get(key)
            if type(value) in (int, float, str) and value != "":
                return str(value)
    return None


def _parts(content, role):
    """Keep original text spans separate rather than introducing separators."""
    if isinstance(content, str):
        content = [content]
    elif isinstance(content, dict):
        if not _visible(content) or content.get("content_type") not in ("text", "multimodal_text"):
            return
        content = content.get("parts")
    if not isinstance(content, list):
        return
    for i, part in enumerate(content):
        if isinstance(part, dict):
            kind = "input_text" if role == "user" else "output_text"
            if not _visible(part) or part.get("type") not in ("text", kind):
                continue
            part = part.get("text")
        if isinstance(part, str) and part.strip() and not part.lstrip().startswith(_CONTEXT):
            yield i, part


def _turns(source, conversation, ident, role, stamp, content):
    if role not in ("user", "assistant"):
        return
    for i, text in _parts(content, role):
        yield Turn(source, role, stamp, text, conversation, f"{ident}:{i}")


def _rollout(p):
    conversation = p.name.removesuffix(".zst").removesuffix(".jsonl")
    for line, obj in _jsonl(p):
        payload = obj.get("payload")
        if not isinstance(payload, dict):
            continue
        if obj.get("type") == "session_meta":
            origin = payload.get("source")
            if (isinstance(origin, dict) and "subagent" in origin) or origin == "subagent" or payload.get("agent_role"):
                return
            conversation = str(payload.get("session_id") or payload.get("id") or conversation)
            continue
        # response_item/message is the displayed conversation. Mirrored events,
        # tool calls, agent-to-agent messages and reasoning have other types.
        if obj.get("type") != "response_item" or payload.get("type") != "message":
            continue
        if not _visible(obj) or not _visible(payload):
            continue
        yield from _turns("codex", conversation, payload.get("id") or line,
                          payload.get("role"), _timestamp(obj, payload), payload.get("content"))


def _messages(source, p):
    if p.suffix == ".jsonl":
        groups = ((p.stem, _jsonl(p)),)
    else:
        groups = ((doc.get("conversationId") or doc.get("id") or f"{p.stem}:{n}",
                   enumerate(doc.get("messages", []))) for n, doc in enumerate(_documents(p)))
    for conversation, rows in groups:
        for idx, obj in rows:
            if not _visible(obj):
                continue
            if source == "antigravity" and obj.get("type") in ("USER_INPUT", "PLANNER_RESPONSE"):
                if obj.get("status") != "DONE":
                    continue
                body = obj.get("content")
                if not isinstance(body, str):
                    continue
                if obj["type"] == "USER_INPUT":
                    role = "user"
                    # Strip only the export framing. Never ingest appended context.
                    if body.startswith("<USER_REQUEST>"):
                        body, end, _ = body[len("<USER_REQUEST>"):].partition("</USER_REQUEST>")
                        if not end:
                            continue
                        body = body.removeprefix("\n").removesuffix("\n")
                    elif body.startswith("<") or "<ADDITIONAL_METADATA>" in body:
                        continue
                else:
                    if obj.get("source") != "MODEL":
                        continue
                    role = "assistant"
                cid = p.parents[2].name if p.parent.name == "logs" else conversation
                yield from _turns(source, cid, obj.get("step_index", idx), role, _timestamp(obj), body)
                continue
            msg = obj.get("message", obj)
            if not _visible(msg):
                continue
            role = obj.get("role", msg.get("role"))
            if msg.get("role", role) != role:
                continue
            if obj.get("type") not in (None, "message", "user", "assistant"):
                continue
            cid = obj.get("conversationId") or obj.get("sessionId") or conversation
            ident = obj.get("id") or msg.get("id") or idx
            yield from _turns(source, str(cid), ident, role, _timestamp(obj, msg),
                              msg.get("content", msg.get("text")))


def _cursor_markdown(p: Path, root: Path):
    # Recognize role headings only outside fenced code. Ignore export headers
    # and tool sections. Markdown exports do not carry reliable turn times.
    conversation = str(p.relative_to(root)) if p != root else p.name
    role = None
    turn = 0
    lines = []
    fence = None

    def emit():
        body = "".join(lines)
        if body.startswith("\r\n"):
            body = body[2:]
        else:
            body = body.removeprefix("\n")
        if body.endswith("\r\n\r\n"):
            body = body[:-4]
        else:
            body = body.removesuffix("\n\n")
        if role == "assistant" and body.lstrip().lower().startswith(("tool", "thinking", "reasoning", "<think", "[tool")):
            return
        yield from _turns("cursor_markdown", conversation, turn, role, None, body)

    with p.open(encoding="utf-8-sig", newline="") as f:
        for i, line in enumerate(f, 1):
            code = re.match(r"^ {0,3}(```+|~~~+)", line)
            if code:
                if fence is None:
                    fence = code.group(1)
                elif code.group(1).startswith(fence) and not line[code.end():].strip():
                    fence = None
            heading = line.rstrip("\r\n")
            if fence is None and heading in ("## User", "## Assistant", "## Tool", "## System", "## Developer", "## Thinking"):
                yield from emit()
                role = heading[3:].lower()
                turn, lines = i, []
            elif role in _ROLES:
                lines.append(line)
        yield from emit()


def _chatgpt(p):
    for idx, doc in enumerate(_documents(p)):
        mapping = doc.get("mapping")
        if not isinstance(mapping, dict):
            continue
        conversation = str(doc.get("conversation_id") or doc.get("id") or f"{p.stem}:{idx}")
        # Only the selected branch. Omitted current_node cannot establish which
        # branch was visible, so skip it rather than including discarded drafts.
        node_id = doc.get("current_node")
        branch, seen = [], set()
        while isinstance(node_id, str) and node_id in mapping and node_id not in seen:
            seen.add(node_id)
            node = mapping[node_id]
            if not isinstance(node, dict):
                break
            branch.append((node_id, node))
            node_id = node.get("parent")
        for ident, node in reversed(branch):
            msg = node.get("message")
            if not _visible(node) or not _visible(msg):
                continue
            author = msg.get("author")
            if not isinstance(author, dict):
                continue
            yield from _turns("chatgpt", conversation, ident, author.get("role"),
                              _timestamp(msg), msg.get("content"))


def _artifact_summary(p):
    # Separate opt-in corpus. Metadata summaries are not direct quotations.
    if p.stat().st_size > 1 << 20:
        return
    with p.open(encoding="utf-8-sig") as f:
        meta = json.load(f)
    if not _visible(meta):
        return
    summary = meta.get("summary")
    if isinstance(summary, str) and summary.strip():
        yield Turn("antigravity_artifacts", "assistant", _timestamp(meta), summary, p.parent.name, p.name)


def iter_turns(source: str, root: Path | str) -> Iterator[Turn]:
    """Read a specifically approved export file or directory. No default roots."""
    if source not in SOURCES:
        raise ValueError("Unrecognized source")
    if not str(root).strip():
        raise ValueError("An approved export root is required")
    root = Path(root)
    try:
        yield from _read(source, root)
    except (OSError, UnicodeError, json.JSONDecodeError):
        raise ValueError("Local export could not be read") from None


def _read(source: str, root: Path) -> Iterator[Turn]:
    if root.is_symlink() or not (root.is_dir() or root.is_file()):
        raise ValueError("Expected a regular export file or directory")
    for p in _files(root, source):
        if source == "codex":
            yield from _rollout(p)
        elif source == "cursor_markdown":
            yield from _cursor_markdown(p, root)
        elif source == "chatgpt":
            yield from _chatgpt(p)
        elif source == "antigravity_artifacts":
            yield from _artifact_summary(p)
        else:
            yield from _messages(source, p)

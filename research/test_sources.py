"""Offline synthetic fixtures only."""

import json
from pathlib import Path
import tempfile
import unittest

from research.sources import iter_turns


class SourcesTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)

    def rows(self, name, *rows):
        p = self.root / name
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text("".join(json.dumps(row) + "\n" for row in rows), encoding="utf-8")
        return p

    def test_codex(self):
        def message(role, content, **meta):
            return {"type": "response_item", "timestamp": "T",
                    "payload": {"type": "message", "role": role, "content": content, **meta}}

        good = message("user", [{"type": "input_text", "text": "  alpha\n"},
                                {"type": "input_image", "text": "ignore"}], id="u")
        self.rows("sessions/rollout-test.jsonl", {"type": "session_meta", "payload": {"id": "a"}},
                  good, message("system", "ignore"), message("developer", "ignore"),
                  message("user", "<environment_context>ignore"),
                  message("assistant", "ignore", channel="analysis"),
                  message("assistant", "ignore", recipient="tool"),
                  {"type": "event_msg", "payload": {"type": "user_message", "message": "ignore"}},
                  message("assistant", [{"type": "output_text", "text": "beta"}], phase="final_answer"))
        self.rows("rollout-agent.jsonl", {"type": "session_meta", "payload": {"source": {"subagent": {}}}}, good)
        self.rows("unrelated.jsonl", good)
        turns = list(iter_turns("codex", self.root))
        self.assertEqual([(t.role, t.text) for t in turns], [("user", "  alpha\n"), ("assistant", "beta")])
        self.assertEqual((turns[0].conversation, turns[0].turn, turns[0].timestamp), ("a", "u:0", "T"))
        self.assertNotIn("alpha", repr(turns[0]))

    def test_codex_archive_same_locators(self):
        try:
            from compression import zstd
        except ImportError:
            import zstandard as zstd
        p = self.rows("rollout-archive.jsonl", {"type": "response_item", "payload": {
            "role": "user", "type": "message", "content": "alpha"}})
        compressed = p.with_suffix(".jsonl.zst")
        compressed.write_bytes(zstd.compress(p.read_bytes()))
        self.assertEqual(list(iter_turns("codex", p)), list(iter_turns("codex", compressed)))

    def test_cursor(self):
        row = {"role": "assistant", "message": {"content": [
            {"type": "text", "text": "alpha"}, {"type": "tool_use", "text": "ignore"},
            {"type": "thinking", "text": "ignore"}, {"type": "text", "text": "beta"}]}}
        p = self.rows("project/agent-transcripts/id/id.jsonl", row, {"role": "tool", "message": {"text": "ignore"}})
        self.rows("project/agent-transcripts/id/subagents/id.jsonl", row)
        (p.parent / "alias.jsonl").symlink_to(p)
        turns = list(iter_turns("cursor", self.root))
        self.assertEqual([t.text for t in turns], ["alpha", "beta"])
        self.assertNotEqual(turns[0].turn, turns[1].turn)
        self.assertIsNone(turns[0].timestamp)

    def test_cursor_markdown(self):
        (self.root / "sample.md").write_text(
            "# Title\n\n## User\n\nalpha\n\n## Assistant\n\ntool_use: ignore\n\n"
            "## Assistant\n\nbeta\n~~~\n## User\n~~~\n\n## System\n\nignore", encoding="utf-8")
        turns = list(iter_turns("cursor_markdown", self.root))
        self.assertEqual([t.text for t in turns], ["alpha", "beta\n~~~\n## User\n~~~"])

    def test_antigravity(self):
        base = "id/.system_generated/logs/"
        req = {"type": "USER_INPUT", "step_index": 2, "status": "DONE", "created_at": "T",
               "content": "<USER_REQUEST>\n  alpha\n</USER_REQUEST>\n<ADDITIONAL_METADATA>ignore"}
        res = {"type": "PLANNER_RESPONSE", "step_index": 3, "status": "DONE",
               "source": "MODEL", "content": "beta", "thinking": "ignore"}
        self.rows(base + "transcript.jsonl", req, res, {**res, "status": "IN_PROGRESS"},
                  {**res, "type": "TOOL_RESPONSE"}, {**req, "content": "<USER_REQUEST>broken"})
        self.rows(base + "transcript-full.jsonl", req, res)
        self.rows(base + "more/transcript/part.jsonl", req, res)
        turns = list(iter_turns("antigravity", self.root))
        self.assertEqual([t.text for t in turns], ["  alpha", "beta"])
        self.assertEqual((turns[0].conversation, turns[0].turn, turns[0].timestamp), ("id", "2:0", "T"))

    def test_chatgpt_visible_branch(self):
        def node(parent, role, text, **meta):
            return {"parent": parent, "message": {
                "author": {"role": role}, "metadata": meta,
                "content": {"content_type": "text", "parts": [text]}}}

        export = {"id": "id", "current_node": "e", "mapping": {
            "a": node(None, "user", "alpha"), "b": node("a", "assistant", "discarded"),
            "c": node("a", "assistant", "hidden", is_visually_hidden_from_conversation=True),
            "d": node("c", "tool", "x" * 70000), "e": node("d", "assistant", "beta")}}
        (self.root / "conversations.json").write_text(json.dumps([export, {**export, "id": "other"}]), encoding="utf-8")
        turns = list(iter_turns("chatgpt", self.root))
        self.assertEqual([t.text for t in turns], ["alpha", "beta", "alpha", "beta"])
        self.assertEqual([t.conversation for t in turns], ["id", "id", "other", "other"])

    def test_invalid_root(self):
        for source, root in [("unknown", self.root), ("codex", ""), ("chatgpt", self.root / "absent")]:
            with self.assertRaises(ValueError):
                list(iter_turns(source, root))

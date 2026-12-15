"""Synthetic offline decision-matrix fixtures. No local pilot is required."""
import base64
from hashlib import sha256
import html
import json
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

from cryptography.exceptions import InvalidTag

from research import matrix
from research.pilot import events
from research.sealed import keyfile, pack, seal

STAMP = "2025-11-02T03:45:20Z"
UNTRUSTED = "</template><script>unknownInput()</script>"
ROOT = "9" * 64


def fixture(directory):
    keypath = directory / "key"
    key = keyfile(keypath, create=True)
    commits = []
    for i, repo in enumerate(("Nectere", "Nexum", "Comlink", "Instantia"), 1):
        for j in range(2):
            commits.append(dict(kind="commit", scope=repo, id=f"{i}{j}" * 20,
                                observed_at=STAMP, evidence_sha256="c"*64,
                                parents=[f"{i}0" * 20] if j else []))
    samples = []
    for i, label in enumerate(("assent", "challenge", "probe")):
        samples.append(dict(id=str(i+1)*64, group="d"*64, fingerprint="c"*64,
                            source=("cursor", "codex", "antigravity")[i], label=label,
                            prefix=[["medium", "risk"], ["probe"], ["short", "reason"]],
                            proposal="f"*64, feedback="e"*64, start=STAMP,
                            end=STAMP if i else None, links=[commits[1]["id"]] if i else [],
                            ignored=UNTRUSTED))
    seal(directory / "episodes.enc", key, "episodes", samples)
    rows = list(events(commits, samples, STAMP))
    (directory / "observer.ndjson").write_bytes(b"".join(pack(row)+b"\n" for row in rows))
    (directory / "receipt.json").write_bytes(pack(dict(root=ROOT, nodes=len(rows), ignored=UNTRUSTED)))
    return keypath


class MatrixTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.run_dir = Path(tmp.name)
        self.key = fixture(self.run_dir)
        self.page = self.run_dir / "matrix.html"

    def read(self):
        page = self.page.read_text()
        blob = re.search(r'<template id="snapshot">(.*?)</template>', page).group(1)
        return page, json.loads(html.unescape(blob))

    def test_metadata_and_csp(self):
        result = subprocess.run([sys.executable, "-B", "-m", "research.matrix",
                                 "--run", self.run_dir, "--key", self.key],
                                cwd=Path(__file__).resolve().parents[1], capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.page.stat().st_mode & 0o777, 0o600)
        page, data = self.read()
        self.assertEqual(data["root"], ROOT)
        self.assertEqual(len(data["commits"]), 8)
        self.assertEqual(data["commits"][1]["parents"], ["10" * 20])
        self.assertEqual([e["label"] for e in data["episodes"]], ["assent", "challenge", "probe"])
        self.assertIsNone(data["episodes"][0]["day"])
        self.assertEqual(data["episodes"][1]["day"], "2025-11-02")
        self.assertEqual(data["episodes"][1]["links"], ["11" * 20])
        self.assertEqual(data["episodes"][1]["id"], "2"*12)
        self.assertFalse(data["metrics"])
        for bad in ("unknownInput", "d"*64, "f"*64, "2"*64, STAMP, keyfile(self.key).hex(),
                    str(self.run_dir), "innerHTML", "eval(", "https://", "http://"):
            self.assertNotIn(bad, page)
        self.assertIn("default-src 'none'", page)
        self.assertIn("connect-src 'none'", page)
        self.assertNotIn("unsafe-inline", page)
        for tag in ("style", "script"):
            sources = re.findall(f"<{tag}>(.*?)</{tag}>", page, re.S)
            self.assertEqual(len(sources), 1)
            digest = base64.b64encode(sha256(sources[0].encode()).digest()).decode()
            self.assertIn(f"{tag}-src 'sha256-{digest}'", page)

    def test_update_with_allowed_metrics_only(self):
        matrix.build(self.run_dir, self.key)
        scores = dict(train=41, test=8, test_probes=2, test_challenges=1, validation=False,
                      models={"prior": {"auroc": 0.5}, "mlx": {"brier": 0.2, "average_precision": 1.5},
                              "linear": {"auroc": UNTRUSTED}, "unknown": {"brier": 0.1}},
                      baseline_selected_on_validation="linear",
                      brier_improvement={"gain": 0.02, "interval95": [-0.01, 0.05]},
                      ignored=UNTRUSTED)
        (self.run_dir / "metrics.json").write_bytes(pack(scores))
        matrix.build(self.run_dir, self.key)
        page, data = self.read()
        self.assertNotIn("unknownInput", page)
        m = data["metrics"]
        self.assertEqual(m["models"], {"prior": {"auroc": 0.5}, "mlx": {"brier": 0.2}})
        self.assertEqual(m["comparison"]["bounds"], [-0.01, 0.05])
        self.assertEqual(m["test_probes"], 2)
        self.assertNotIn("validation", m)

    def test_reject_damaged_or_unrelated_inputs(self):
        wrong = self.run_dir / "different"
        keyfile(wrong, create=True)
        with self.assertRaises(InvalidTag):
            matrix.build(self.run_dir, wrong)
        self.assertFalse(self.page.exists())
        matrix.build(self.run_dir, self.key)
        before = self.page.read_bytes()
        observer = self.run_dir / "observer.ndjson"
        original = observer.read_bytes()
        rows = [json.loads(r) for r in original.splitlines()]
        for index, field, value in [(0, "scope", UNTRUSTED), (1, "parents", ["a"*40]),
                                    (-1, "parents", []), (-1, "evidence_sha256", "b"*64)]:
            with self.subTest(index=index, field=field):
                edited = rows.copy()
                edited[index] = dict(rows[index], **{field: value})
                observer.write_bytes(b"".join(pack(r)+b"\n" for r in edited))
                with self.assertRaises(ValueError):
                    matrix.build(self.run_dir, self.key)
                self.assertEqual(self.page.read_bytes(), before)
        observer.write_bytes(original)
        (self.run_dir / "receipt.json").write_bytes(pack({"root": UNTRUSTED}))
        with self.assertRaises(ValueError):
            matrix.build(self.run_dir, self.key)

    def test_reject_symlink_output(self):
        self.page.symlink_to(self.key)
        original = keyfile(self.key)
        with self.assertRaises(ValueError):
            matrix.build(self.run_dir, self.key)
        self.assertEqual(keyfile(self.key), original)


    @unittest.skipUnless(shutil.which("node"), "Optional DOM smoke test requires Node.js")
    def test_navigation(self):
        # A minimal in-memory DOM exercises the static script without networking
        # or a browser profile. Only the synthetic fixture enters this process.
        (self.run_dir / "metrics.json").write_bytes(pack({"train": 100, "models": {"prior": {"brier": 0.21}}}))
        matrix.build(self.run_dir, self.key)
        page, data = self.read()
        ids = re.findall(r'id="([^"]+)"', page)
        js = "const ids = " + json.dumps(ids) + ";const testData = " + json.dumps(data) + ";"
        js += r"""class Element {
  constructor(t){this.type=t;this.children=[];this.listeners={};this.textContent='';this.value='';}
  append(...kids){this.children.push(...kids)}
  replaceChildren(...kids){this.children=[...kids]}
  addEventListener(name,action){this.listeners[name]=action}
  setAttribute(name,value){this[name]=value}
  focus(){}
  closest(){return this}
  get all(){return this.children.filter(k=>k instanceof Element).flatMap(k=>[k,...k.all])}
}
const elements=new Map();
for(const id of ids)elements.set(id,new Element('div'));
elements.get('snapshot').content={textContent:JSON.stringify(testData)}
const document={createElement:tag=>new Element(tag),getElementById:id=>elements.get(id)};
const matchMedia=()=>({matches:false});
const assert=require('node:assert/strict');
"""
        js += matrix.SCRIPT
        js += r"""
assert.equal($('rows').children.length,3);
assert.equal($('evaluation').hidden,false);
$('moves').value='ris > prob';$('moves').listeners.input();assert.equal($('rows').children.length,3);
$('dated').value='yes'; $('dated').listeners.input(); assert.equal($('rows').children.length,2);
$('source').value='Codex'; $('source').listeners.input();assert.equal($('rows').children.length,1);
$('detail').all.find(e=>e.type==='button').onclick(); assert.equal(view,'history');assert.equal(selected.id,'11'.repeat(20));
$('detail').all.find(e=>e.type==='button').onclick(); assert.equal(selected.id,'10'.repeat(20));
$('back').onclick(); assert.equal(selected.id,'11'.repeat(20));
$('back').onclick(); assert.equal(view,'episodes'); assert.equal($('rows').children.length,1);
$('evaluation').onclick();assert.equal($('scores').hidden,false);
$('history').onclick();assert.equal($('rows').children.length,8);
$('repo').value='Nexum';$('repo').listeners.input();assert.equal($('rows').children.length,2);
$('episodes').onclick();$('reset').onclick();assert.equal($('rows').children.length,3);
$('label').value='probe';$('label').listeners.input();assert.equal($('rows').children.length,1);
console.log('Synthetic matrix controls and trace passed')
"""
        subprocess.run(["node"], input=js.encode(), check=True, capture_output=True, timeout=15)

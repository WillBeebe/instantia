"""Build a private, offline decision matrix from a local pilot snapshot."""
import argparse
import base64
from datetime import date
from hashlib import sha256
import html
import json
import math
import os
from pathlib import Path
import re
import tempfile

from .pilot import VOCAB
from .sealed import keyfile, pack, unseal

REPOS = {name.lower(): name for name in ("Nectere", "Nexum", "Comlink", "Instantia")}
SOURCES = {
    "codex": "Codex", "cursor": "Cursor", "cursor_markdown": "Cursor Markdown",
    "antigravity": "Antigravity", "chatgpt": "ChatGPT",
}
TOKENS = frozenset(VOCAB) | {"probe"}


def require(ok):
    if not ok:
        raise ValueError("Unexpected or inconsistent pilot data")


def day(timestamp):
    if timestamp is None:
        return None
    require(isinstance(timestamp, str) and re.match(r"^\d{4}-\d\d-\d\dT", timestamp))
    return date.fromisoformat(timestamp[:10]).isoformat()


def metrics(data):
    """Accept aggregate numbers under a fixed set of labels only."""
    out = {}
    for field in ("train", "validation", "test", "test_groups", "test_challenges", "test_probes"):
        value = data.get(field)
        if type(value) is int and 0 <= value < 2**53:
            out[field] = value
    models = data.get("models")
    if isinstance(models, dict):
        for name in ("prior", "linear", "mlx"):
            model = models.get(name)
            if not isinstance(model, dict):
                continue
            scores = {}
            for field in ("brier", "auroc", "average_precision"):
                value = model.get(field)
                if type(value) in (int, float) and 0 <= value <= 1 and math.isfinite(value):
                    scores[field] = value
            if scores:
                out.setdefault("models", {})[name] = scores
    delta = data.get("brier_improvement")
    baseline = data.get("baseline_selected_on_validation")
    if isinstance(delta, dict) and baseline in ("prior", "linear"):
        bounds = delta.get("interval95")
        if (isinstance(bounds, list) and len(bounds) == 2 and
                all(type(n) in (int, float) and -1 <= n <= 1 for n in [*bounds, delta.get("gain")])
                and bounds[0] <= bounds[1]):
            out["comparison"] = dict(baseline=baseline, gain=delta["gain"], bounds=bounds)
    return out


def project(run: Path, key: bytes):
    """Cross-check episode commitments. This does not authenticate a history root."""
    def file(name):
        p = run / name
        require(not p.is_symlink() and p.is_file())
        return p

    receipt = json.loads(file("receipt.json").read_bytes())
    root = receipt["root"]
    require(re.fullmatch("[0-9a-f]{64}", root))
    commits, known, decisions = [], set(), {}
    nodes = 0
    with file("observer.ndjson").open("rb") as f:
        for line in f:
            record = json.loads(line)
            nodes += 1
            oid, kind = record["id"], record["kind"]
            parents = record.get("parents", [])
            require(isinstance(parents, list) and all(p in known for p in parents))
            require(oid not in known)
            known.add(oid)
            if kind == "commit":
                require(re.fullmatch(r"[0-9a-f]{40}(?:[0-9a-f]{24})?", oid))
                repo = REPOS.get(record["scope"].lower())
                require(repo and all(p not in decisions for p in parents))
                commits.append(dict(id=oid, repo=repo, day=day(record["observed_at"]), parents=parents))
            else:
                require(kind in ("proposal", "decision", "objection"))
                decisions[oid] = (kind, parents, record["evidence_sha256"])
    require(receipt.get("nodes", nodes) == nodes)
    episodes = []
    for i, e in enumerate(unseal(file("episodes.enc"), key, "episodes"), 1):
        eid, label, prefix, links = e["id"], e["label"], e["prefix"], e["links"]
        require(re.fullmatch("[0-9a-f]{64}", eid) and label in ("assent", "challenge", "probe"))
        require(e["source"] in SOURCES and isinstance(prefix, list) and 1 <= len(prefix) <= 5)
        require(all(isinstance(step, list) and 1 <= len(step) <= len(TOKENS)
                    and all(word in TOKENS for word in step) for step in prefix))
        require(isinstance(links, list) and len(links) <= 64 and
                all(link in known and re.fullmatch(r"[0-9a-f]{40}(?:[0-9a-f]{24})?", link) for link in links))
        pid = eid + "-p"
        require(decisions.pop(pid, None) == ("proposal", [], e["proposal"]))
        kind = "decision" if label == "assent" else "objection"
        require(decisions.pop(eid, None) == (kind, [pid, *links], sha256(pack(e)).hexdigest()))
        episodes.append(dict(n=i, id=eid[:12], source=SOURCES[e["source"]], label=label,
                             start=day(e["start"]), day=day(e["end"]), prefix=prefix, links=links))
    require(not decisions)
    commit_ids = {c["id"] for c in commits}
    require(all(set(e["links"]) <= commit_ids for e in episodes))
    aggregate = {}
    if (run / "metrics.json").exists():
        aggregate = metrics(json.loads(file("metrics.json").read_bytes()))
    return dict(root=root, commits=commits, episodes=episodes, metrics=aggregate)


def csp_hash(block):
    return base64.b64encode(sha256(block.encode()).digest()).decode()


def render(data):
    # Hash only the static program. JSON stays in an inert template, never an
    # executable string. All dynamic DOM updates use text nodes.
    policy = ("default-src 'none'; base-uri 'none'; form-action 'none'; connect-src 'none'; "
              f"style-src 'sha256-{csp_hash(STYLE)}'; script-src 'sha256-{csp_hash(SCRIPT)}'")
    return ('<!doctype html><html lang="en"><head><meta charset="utf-8">'
            f'<meta http-equiv="Content-Security-Policy" content="{policy}">'
            '<meta name="viewport" content="width=device-width, initial-scale=1">'
            '<title>Decision matrix · Instantia</title><style>' + STYLE + '</style></head><body>'
            + BODY + '<template id="snapshot">' + html.escape(pack(data).decode(), quote=False)
            + '</template><script>' + SCRIPT + '</script></body></html>')


def build(run: Path, key_path: Path):
    require(run.is_dir() and not run.is_symlink())
    destination = run / "matrix.html"
    require(not destination.is_symlink() and destination.resolve() != key_path.resolve())
    content = render(project(run, keyfile(key_path))).encode()
    fd, name = tempfile.mkstemp(dir=run, prefix=".matrix-")
    try:
        with os.fdopen(fd, "wb") as stream:
            stream.write(content)
        os.replace(name, destination)
    finally:
        Path(name).unlink(missing_ok=True)


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--run", type=Path, required=True)
    cli.add_argument("--key", type=Path, required=True)
    args = cli.parse_args()
    try:
        build(args.run, args.key)
    except Exception:
        cli.exit(1, "Matrix generation failed. Check the private key and matching pilot files.\n")
    print("Created matrix.html with private, unencrypted metadata.")


BODY = """
<header><div class="wrap top">
  <div class="brand"><span class="mark" aria-hidden="true">◧</span> INSTANTIA</div>
  <span class="private">Offline · Private metadata</span>
</div></header>
<main class="wrap">
  <div class="intro"><div><h1>Decision matrix</h1>
    <p>See the decision tokens before each reply and follow commit mentions through Git history.</p></div>
    <details><summary>Receipt root</summary><code id="root"></code>
      <p>This identifier comes from the local receipt. Verify the history separately against an independently retained root.</p>
    </details>
  </div>
  <div id="overview" class="overview"></div>
  <nav aria-label="View"><button id="episodes">Episodes</button><button id="history">Commit history</button>
    <button id="evaluation" hidden>Evaluation</button></nav>
  <section id="episodeFilters" class="filters" aria-label="Episode filters">
    <label>Source<select id="source"><option value="">All sources</option></select></label>
    <label>Reply label<select id="label"><option value="">All labels</option>
      <option value="challenge">Challenge</option><option value="probe">Probe</option><option value="assent">Assent</option></select></label>
    <label class="grow">Decision tokens<input id="moves" type="search" placeholder="e.g. risk or risk > assent" list="tokens" autocomplete="off"></label>
    <datalist id="tokens"></datalist>
    <label>From (UTC)<input id="from" type="date"></label><label>Through (UTC)<input id="through" type="date"></label>
    <label>Commit mentions<select id="linked"><option value="">Any</option>
      <option value="yes">With mentions</option><option value="no">Without mentions</option></select></label>
    <label>Reply date<select id="dated"><option value="">All dates</option>
      <option value="yes">Dated</option><option value="no">Undated</option></select></label>
    <label class="grow">Episode ID<input id="episodeId" type="search" autocomplete="off" placeholder="First hexadecimal digits"></label>
    <button id="reset">Reset filters</button>
    <p>Type a token or its first letters. Use &gt; to match consecutive turns. Date ranges exclude undated replies.</p>
  </section>
  <section id="commitFilters" class="filters" aria-label="Commit filters" hidden>
    <label>Repository<select id="repo"><option value="">All repositories</option></select></label>
    <label class="grow">Commit ID<input id="oid" type="search" placeholder="First hexadecimal digits" autocomplete="off"></label>
    <label>Mentions<select id="cited"><option value="">Any</option><option value="yes">Mentioned</option><option value="no">Unmentioned</option></select></label>
    <button id="clear">Reset filters</button>
  </section>
  <section id="workspace">
    <div class="browse">
      <div class="bar"><strong id="count" aria-live="polite"></strong><div class="pager">
        <button id="prev" aria-label="Previous page">←</button><span id="page"></span><button id="next" aria-label="Next page">→</button></div>
      </div>
      <div class="scroll"><table><thead id="head"></thead><tbody id="rows"></tbody></table></div>
      <p id="empty" hidden>Nothing matches this selection. Clear a filter to see more history.</p>
    </div>
    <aside><div class="bar"><strong>Trace</strong><button id="back" disabled>← Back</button></div>
      <div id="detail" tabindex="-1"></div></aside>
  </section>
  <section id="scores" hidden></section>
  <footer>Labels come from reply wording. A probe asks for an explanation or verification. A challenge suggests pushback. A commit mention establishes no authorship, approval or causal link.
    This file contains unencrypted metadata. Keep it private.</footer>
  <noscript>Enable local JavaScript to explore this snapshot.</noscript>
</main>
"""

STYLE = """
:root{--ink:#172f33;--soft:#566a6e;--accent:#006353;--mint:#dcf4e9;--rust:#97411e;--sand:#ffeadb;--line:#d9e0df;--paper:#f6f7f4}
*{box-sizing:border-box}
[hidden]{display:none!important}
body{margin:0;background:var(--paper);color:var(--ink);font:15px/1.5 system-ui,sans-serif;font-variant-numeric:tabular-nums}
.wrap{width:min(1450px,94%);margin:auto}
header{background:#153737;color:white}
.top,.intro,.bar,.pager,nav,.brand,.links{display:flex;align-items:center;gap:12px}
.top,.intro,.bar{justify-content:space-between}
.top{padding:14px 0}
.brand{font-weight:730;letter-spacing:2px;font-size:14px}
.mark{font-size:23px;line-height:1;color:#9eeed0}
.private{color:#c2e9dd;font-size:13px}
.intro{padding:32px 0 24px;align-items:flex-start;flex-wrap:wrap}
h1{font:normal clamp(34px,4vw,50px)/1.1 Georgia,serif;letter-spacing:-1.5px;margin:0}
h2{font-size:21px;margin:0 0 8px}
h3{font-size:12px;letter-spacing:1px;color:var(--soft);text-transform:uppercase;margin:22px 0 9px}
p{margin:8px 0 0;color:var(--soft)}
code,.mono{font:13px/1.5 ui-monospace,monospace;overflow-wrap:anywhere}
details{max-width:400px;padding:8px 0}
summary{cursor:pointer;color:var(--accent);font-weight:600}
details p,.filters p,#detail p,.small,footer{font-size:13px;color:var(--soft)}
.overview{display:grid;grid-template-columns:repeat(4,1fr);gap:1px;background:var(--line);border:1px solid var(--line);overflow:hidden;border-radius:13px}
.stat{padding:16px 20px;background:white}
.stat strong{display:block;line-height:1.25;font-size:30px;font-weight:620}
.stat span{font-size:13px;color:var(--soft)}
nav{border-bottom:1px solid var(--line);gap:18px;margin:22px 0 14px;flex-wrap:wrap}
button,input,select{font:inherit;color:inherit;background:white;border:1px solid #bacac8;border-radius:7px;min-height:36px;padding:6px 11px}
button{cursor:pointer;font-size:14px;font-weight:550}
button:disabled{cursor:default;opacity:.5}
button:hover:not(:disabled),summary:hover{color:var(--accent);border-color:var(--accent)}
button:focus-visible,summary:focus-visible,input:focus-visible,select:focus-visible{outline:3px solid #3375ad;outline-offset:2px}
nav button{background:none;border:none;border-bottom:3px solid transparent;border-radius:0;padding:8px 2px 12px}
nav button[aria-pressed=true]{border-color:var(--accent);color:var(--accent)}
.filters{display:flex;gap:12px;align-items:flex-end;flex-wrap:wrap;margin:18px 0}
.filters label{display:grid;gap:5px;font-size:12px;font-weight:600;color:var(--soft);flex:1;min-width:150px}
.filters .grow{flex:1.6;min-width:200px}
input,select{height:38px;min-width:0;font-size:14px;font-weight:400;color:var(--ink);width:100%}
.filters p{width:100%;margin:0}
#workspace{display:grid;grid-template-columns:minmax(0,1fr) minmax(320px,31%);gap:18px;align-items:start}
aside,.browse,#scores{border-radius:12px;border:1px solid var(--line);background:white;min-width:0;overflow:hidden}
aside{position:sticky;top:12px;max-height:calc(100vh - 24px);overflow:auto}
.bar,#detail,#scores{padding:16px 19px}
.bar{min-height:64px;border-bottom:1px solid var(--line);flex-wrap:wrap}
.pager{font-size:13px}
.pager button{min-height:32px}
.scroll{overflow-x:auto}
table{border-collapse:collapse;width:100%;font-size:14px;text-align:left}
th{background:#edf1ee;color:var(--soft);font-size:12px;font-weight:650}
th,td{padding:12px;border-bottom:1px solid #e6eae7}
tbody tr:last-child td{border-bottom:none}
td:first-child,th:first-child{padding-left:18px}
tbody tr.chosen{background:#edf8f4;box-shadow:inset 4px 0 var(--accent)}
tbody tr:has(button):hover{background:#f3f9f7;cursor:pointer}
td button{color:var(--accent);border:none;background:transparent;padding:0;text-align:left;text-decoration:underline;text-underline-offset:3px}
.chip{font-size:12px;display:inline-block;border-radius:5px;padding:3px 7px;background:#edf0f1;margin:2px 3px 2px 0}
.assent{background:var(--mint);color:var(--accent)}
.challenge{background:var(--sand);color:var(--rust)}
.probe{background:#efe9ff;color:#5d4195}
.chip.assent,.chip.challenge,.chip.probe{text-transform:capitalize;font-weight:650}
ol{list-style:none;padding:0;margin:4px 0}
li{padding:0 0 15px 18px;border-left:1px solid #b5cdc7;position:relative}
li:last-child{border-color:transparent;padding-bottom:0}
li:before{content:'';width:9px;height:9px;background:#258077;border:3px solid white;border-radius:50%;position:absolute;left:-8px;top:4px}
.links{flex-wrap:wrap;gap:6px}
.links button{font-size:13px;min-height:32px;text-align:left;overflow-wrap:anywhere}
#empty{padding:28px}
#scores .overview{margin:16px 0 22px}
#scores table{margin:12px 0}
footer{padding:24px 0 38px}
@media(max-width:950px){#workspace{grid-template-columns:100%}aside{position:static;max-height:none}.overview{grid-template-columns:repeat(2,1fr)}}
@media(max-width:520px){.stat{padding:12px}.top{flex-wrap:wrap}.filters .grow{min-width:150px}nav{gap:11px}.bar{padding:12px}h1{letter-spacing:-1px}}
"""

SCRIPT = r"""
'use strict';
const $ = id => document.getElementById(id);
const data = JSON.parse($('snapshot').content.textContent);
const {episodes, commits, metrics} = data;
const fmt = n => n.toLocaleString('en-US');
const el = (tag, text, cls) => {
  const node = document.createElement(tag);
  if (text != null) node.textContent = text;
  if (cls) node.className = cls;
  return node;
};
const chip = word => el('span',word,'chip '+word);
const stat = (label, value) => {
  const box = el('div',null,'stat');
  box.append(el('strong',fmt(value)), el('span',label));
  return box;
};
const button = (label, click) => {
  const b = el('button', label);
  b.onclick = click;
  return b;
};
function group(box, label, nodes, fallback) {
  box.append(el('h3',label));
  const links = el('div',null,'links');
  if (nodes.length) links.append(...nodes);
  else links.append(el('span',fallback,'small'));
  box.append(links);
}
function row(table, cells, tag='td') {
  const tr = el('tr');
  for (const item of cells) {
    const td = el(tag);
    td.append(item);
    tr.append(td);
  }
  table.append(tr);
  return tr;
}
function choices(id, values) {
  for (const name of [...new Set(values)].sort()) {
    const option = el('option',name);
    option.value = name;
    $(id).append(option);
  }
}
const byID = new Map(commits.map(c => [c.id,c]));
const children = new Map(), mentions = new Map();
function index(map, key, item) {
  if (!map.has(key)) map.set(key,[]);
  map.get(key).push(item);
}
for (const c of commits) for (const parent of c.parents) index(children, parent, c.id);
for (const e of episodes) for (const id of e.links) index(mentions,id,e);
choices('source',episodes.map(e=>e.source));
choices('repo',commits.map(c=>c.repo));
choices('tokens',episodes.flatMap(e=>e.prefix.flat()));
$('root').textContent = data.root;
const episodeFilters = ['source','label','moves','from','through','linked','dated','episodeId'];
const historyFilters = ['repo','oid','cited'];
const filters = [...episodeFilters,...historyFilters];
const pageSize = 20, stack = [];
let view = 'episodes', page = 0, selected = null;

function list() {
  const val = id => $(id).value.trim().toLowerCase();
  const yes = (id, present) => !val(id) || Boolean(present) === (val(id)==='yes');
  if (view==='history') {
    return commits.filter(c => (!val('repo') || c.repo.toLowerCase()===val('repo')) &&
      c.id.startsWith(val('oid')) && yes('cited',mentions.has(c.id))).reverse();
  }
  const pattern = val('moves').split('>').map(x=>x.trim()).filter(Boolean);
  const from = val('from'), to = val('through');
  return episodes.filter(e => (!val('source') || e.source.toLowerCase()===val('source')) &&
    (!val('label') || e.label===val('label')) && yes('linked',e.links.length) && yes('dated',e.day) &&
    (!from || e.day && e.day >= from) && (!to || e.day && e.day <= to) &&
    e.id.startsWith(val('episodeId')) &&
    (!pattern.length || e.prefix.some((_,i) => pattern.every((q,j) =>
      e.prefix[i+j]?.some(word=>word.startsWith(q)))))).sort((a,b)=>
        (b.day||'').localeCompare(a.day||'') || b.n-a.n);
}
function clear(ids) { for (const id of ids) $(id).value=''; }
function jump(target,item) {
  stack.push({view,page,selected,values:filters.map(id=>$(id).value)});
  clear(target==='episodes'?episodeFilters:historyFilters);
  view=target;
  selected=item;
  render(true);
}
$('back').onclick = () => {
  const state=stack.pop();
  if (!state) return;
  ({view,page,selected}=state);
  filters.forEach((id,i)=>$(id).value=state.values[i]);
  render(true);
};
const commitLink = id => button(byID.get(id).repo+' · '+id.slice(0,12),()=>jump('history',byID.get(id)));
function trace(focus) {
  const box=$('detail');
  box.replaceChildren();
  $('back').disabled = !stack.length;
  if (!selected) {
    box.append(el('p','Select a row to inspect its history.'));
    return;
  }
  if (view==='episodes') {
    const e=selected;
    box.append(el('h2',e.source+' · #'+e.n),el('code',e.id),el('h3','Decision tokens'));
    const sequence=el('ol');
    e.prefix.forEach((step,i)=>{
      const last=i===e.prefix.length-1;
      const side = last?'Proposal':(e.prefix.length-i)%2?'Assistant':'Earlier reply';
      const line=el('li');
      line.append(el('div',side+(last && e.start?' · '+e.start:''),'small'),...step.map(chip));
      sequence.append(line);
    });
    const reply=el('li');
    reply.append(el('div','User reply · '+(e.day||'Undated'),'small'),chip(e.label));
    sequence.append(reply);
    box.append(sequence);
    group(box,'Commit mentions',e.links.map(commitLink),'No unique commit ID matched.');
    box.append(el('p','Either side of the exchange may mention a commit. Follow a hash to inspect its parents.'));
  } else {
    const c=selected;
    box.append(el('h2',c.repo+' · '+(c.day||'Undated')),el('code',c.id));
    group(box,'Parents',c.parents.map(commitLink),'Root commit');
    group(box,'Children',(children.get(c.id)||[]).map(commitLink),'No children in this snapshot.');
    const refs=mentions.get(c.id)||[];
    group(box,'Mentioned in '+fmt(refs.length)+' episodes',refs.map(e=>
      button('#'+e.n+' · '+e.source+' · '+e.label,()=>jump('episodes',e))),'No matched mentions.');
    box.append(el('p','Parent and child links follow Git history. Mentions are textual references only.'));
  }
  if (focus) {
    box.focus({preventScroll:true});
    box.closest('aside').scrollTop=0;
    if (matchMedia('(max-width:950px)').matches) box.closest('aside').scrollIntoView();
  }
}

function render(focus=false) {
  for (const id of ['episodes','history','evaluation']) $(id).setAttribute('aria-pressed',String(view===id));
  const ep = view==='episodes', model = view==='evaluation';
  $('episodeFilters').hidden=!ep;
  $('commitFilters').hidden=view!=='history';
  $('workspace').hidden=model;
  $('scores').hidden=!model;
  $('overview').hidden=model;
  if (model) return;
  const found = list();
  const pages=Math.max(1,Math.ceil(found.length/pageSize));
  const pos=found.indexOf(selected);
  if (pos>=0) page=Math.floor(pos/pageSize);
  page=Math.min(page,pages-1);
  const chunk=found.slice(page*pageSize,(page+1)*pageSize);
  if (pos<0) selected=chunk[0]||null;
  if (ep) {
    $('overview').replaceChildren(...['challenge','probe','assent'].map(label=>
      stat(({challenge:'Challenges',probe:'Probes',assent:'Approvals'})[label],found.filter(e=>e.label===label).length)),
      stat('Episodes with mentions',found.filter(e=>e.links.length).length));
  } else {
    const names=[...new Set(commits.map(c=>c.repo))].sort();
    $('overview').replaceChildren(...names.map(name=>stat(name,commits.filter(c=>c.repo===name).length)));
  }
  $('count').textContent=fmt(found.length)+' of '+fmt(ep?episodes.length:commits.length)+(ep?' episodes':' commits');
  $('prev').disabled=page===0;
  $('next').disabled=page+1>=pages;
  $('page').textContent=(page+1)+' / '+pages;
  $('empty').hidden=found.length>0;
  $('head').replaceChildren();
  row($('head'),ep?['Episode','Reply date','Label','Proposal tokens','Mentions']:
                    ['Commit','Repository','Day (UTC)','Parents','Mentions'],'th');
  $('rows').replaceChildren();
  for (const item of chunk) {
    const pick=()=>{selected=item;render(true);};
    const link=button(item.id.slice(0,12),pick);
    link.className='mono';
    const first=el('div');
    first.append(link);
    let tr;
    if (ep) {
      first.append(el('div',item.source,'small'));
      const words=el('div');
      words.append(...item.prefix.at(-1).map(chip));
      tr=row($('rows'),[first,item.day||'Undated',chip(item.label),words,String(item.links.length)]);
    } else {
      tr=row($('rows'),[first,item.repo,item.day||'Undated',String(item.parents.length),String(mentions.get(item.id)?.length||0)]);
    }
    tr.onclick=event=>{if(event.target!==link)pick();};
    if (selected===item) {
      tr.className='chosen';
      link.setAttribute('aria-current','true');
    }
  }
  trace(focus);
}
function refresh() { selected=null;page=0;render(); }
for (const id of filters) $(id).addEventListener('input', refresh);
for (const name of ['episodes','history','evaluation']) $(name).onclick=()=>{view=name;refresh();};
$('prev').onclick=()=>{selected=null;--page;render();};
$('next').onclick=()=>{selected=null;++page;render();};
$('reset').onclick=()=>{clear(episodeFilters);refresh();};
$('clear').onclick=()=>{clear(historyFilters);refresh();};
function showMetrics() {
  if (!Object.keys(metrics).length) return;
  $('evaluation').hidden=false;
  const box=$('scores');
  box.append(el('h2','Held-out evaluation'),el('p','The target is a request for review (challenge or probe) versus assent. Scores apply to the whole test split, regardless of the episode filters.'));
  const stats=el('div',null,'overview');
  const names={train:'Training',validation:'Validation',test:'Test',test_groups:'Test groups',test_challenges:'Test challenges',test_probes:'Test probes'};
  for(const [key,label] of Object.entries(names)) if (key in metrics) stats.append(stat(label,metrics[key]));
  if(stats.children.length) box.append(stats);
  if (metrics.comparison) {
    const {baseline,gain,bounds}=metrics.comparison;
    const [lo,hi]=bounds.map(n=>n.toFixed(4));
    box.append(el('h3','MLX versus the validation-selected '+baseline+' baseline'),
      el('p','Brier improvement '+gain.toFixed(4)+' · 95% group bootstrap interval '+lo+' to '+hi+'. Positive values favor MLX.'));
    if(bounds[0]<=0 && bounds[1]>=0) box.append(el('p','The interval includes zero. The direction of the difference remains uncertain.'));
  }
  if(metrics.models) {
    const scroll=el('div',null,'scroll'), table=el('table');
    const head=el('thead'),body=el('tbody');
    row(head,['Model','Brier ↓','AUROC ↑','Average precision ↑'],'th');
    for(const [model,label] of [['prior','Prior'],['linear','Linear'],['mlx','MLX']]) {
      const scores=metrics.models[model];
      if(scores) row(body,[label,...['brier','auroc','average_precision'].map(k=>scores[k]?.toFixed(4)??'—')]);
    }
    table.append(head,body);scroll.append(table);box.append(scroll);
    box.append(el('p','Lower Brier scores mean smaller probability errors. Higher AUROC and average precision indicate better ranking. A dash means the metric is unavailable.'));
  }
}
showMetrics();
render();
"""

if __name__ == "__main__":
    main()

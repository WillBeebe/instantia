package research

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	matrixRepos = map[string]string{
		"nectere":   "Nectere",
		"nexum":     "Nexum",
		"comlink":   "Comlink",
		"instantia": "Instantia",
	}
	matrixSources = map[string]string{
		"codex":           "Codex",
		"cursor":          "Cursor",
		"cursor_markdown": "Cursor Markdown",
		"antigravity":     "Antigravity",
		"chatgpt":         "ChatGPT",
	}
	matrixDayRe  = regexp.MustCompile(`^\d{4}-\d\d-\d\dT`)
	matrixOIDRe  = regexp.MustCompile(`^[0-9a-f]{40}(?:[0-9a-f]{24})?$`)
	matrixTokens = func() map[string]bool {
		m := make(map[string]bool, len(Vocab)+1)
		for _, w := range Vocab {
			m[w] = true
		}
		m["probe"] = true
		return m
	}()
)

var errMatrixInvalid = errors.New("unexpected or inconsistent pilot data")

func matrixDay(ts *string) (*string, error) {
	if ts == nil {
		return nil, nil
	}
	if !matrixDayRe.MatchString(*ts) {
		return nil, errMatrixInvalid
	}
	d := (*ts)[:10]
	if _, err := time.Parse("2006-01-02", d); err != nil {
		return nil, errMatrixInvalid
	}
	return &d, nil
}

func jsonInt64(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	s := n.String()
	if strings.ContainsAny(s, ".eE") {
		return 0, false
	}
	val, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return val, true
}

func jsonFloat64(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// ProjectMetrics filters an arbitrary metrics.json document down to strictly
// validated aggregate numbers under an allowlisted set of keys.
func ProjectMetrics(data map[string]any) map[string]any {
	out := make(map[string]any)
	for _, field := range []string{"train", "validation", "test", "test_groups", "test_challenges", "test_probes"} {
		if val, ok := jsonInt64(data[field]); ok && val >= 0 && val < (1<<53) {
			out[field] = val
		}
	}
	if models, ok := data["models"].(map[string]any); ok {
		modelOut := make(map[string]any)
		for _, name := range []string{"prior", "linear", "neural", "mlx"} {
			m, ok := models[name].(map[string]any)
			if !ok {
				continue
			}
			scores := make(map[string]float64)
			for _, field := range []string{"brier", "auroc", "average_precision"} {
				if f, ok := jsonFloat64(m[field]); ok && f >= 0 && f <= 1 {
					scores[field] = f
				}
			}
			if len(scores) > 0 {
				modelOut[name] = scores
			}
		}
		if len(modelOut) > 0 {
			out["models"] = modelOut
		}
	}
	delta, hasDelta := data["brier_improvement"].(map[string]any)
	baseline, _ := data["baseline_selected_on_validation"].(string)
	if hasDelta && (baseline == "prior" || baseline == "linear") {
		bounds, okBounds := delta["interval95"].([]any)
		gain, okGain := jsonFloat64(delta["gain"])
		if okBounds && okGain && len(bounds) == 2 && gain >= -1 && gain <= 1 {
			b0, ok0 := jsonFloat64(bounds[0])
			b1, ok1 := jsonFloat64(bounds[1])
			if ok0 && ok1 && b0 >= -1 && b0 <= 1 && b1 >= -1 && b1 <= 1 && b0 <= b1 {
				out["comparison"] = map[string]any{
					"baseline": baseline,
					"gain":     gain,
					"bounds":   []float64{b0, b1},
				}
			}
		}
	}
	return out
}

// MatrixCommit is a sanitized commit record embedded in matrix.html.
type MatrixCommit struct {
	ID      string   `json:"id"`
	Repo    string   `json:"repo"`
	Day     *string  `json:"day"`
	Parents []string `json:"parents"`
}

// MatrixEpisode is a sanitized episode record embedded in matrix.html.
type MatrixEpisode struct {
	N      int        `json:"n"`
	ID     string     `json:"id"`
	Source string     `json:"source"`
	Label  string     `json:"label"`
	Start  *string    `json:"start"`
	Day    *string    `json:"day"`
	Prefix [][]string `json:"prefix"`
	Links  []string   `json:"links"`
}

// MatrixSnapshot is the full sanitized snapshot serialized into <template id="snapshot">.
type MatrixSnapshot struct {
	Root     string          `json:"root"`
	Commits  []MatrixCommit  `json:"commits"`
	Episodes []MatrixEpisode `json:"episodes"`
	Metrics  map[string]any  `json:"metrics"`
}

func checkRegularFile(runDir, name string) (string, error) {
	p := filepath.Join(runDir, name)
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return "", errMatrixInvalid
	}
	return p, nil
}

// ProjectMatrix cross-checks receipt.json, observer.ndjson, episodes.enc, and optional metrics.json.
func ProjectMatrix(runDir string, key []byte) (MatrixSnapshot, error) {
	receiptPath, err := checkRegularFile(runDir, "receipt.json")
	if err != nil {
		return MatrixSnapshot{}, err
	}
	rawReceipt, err := os.ReadFile(receiptPath)
	if err != nil {
		return MatrixSnapshot{}, err
	}
	var receipt map[string]any
	dec := json.NewDecoder(bytes.NewReader(rawReceipt))
	dec.UseNumber()
	if err := dec.Decode(&receipt); err != nil {
		return MatrixSnapshot{}, errMatrixInvalid
	}
	root, ok := receipt["root"].(string)
	if !ok || !sha256HexRe.MatchString(root) {
		return MatrixSnapshot{}, errMatrixInvalid
	}

	obsPath, err := checkRegularFile(runDir, "observer.ndjson")
	if err != nil {
		return MatrixSnapshot{}, err
	}
	obsRaw, err := os.ReadFile(obsPath)
	if err != nil {
		return MatrixSnapshot{}, err
	}

	type decEntry struct {
		kind     string
		parents  []string
		evidence string
	}
	commits := make([]MatrixCommit, 0)
	known := make(map[string]bool)
	decisions := make(map[string]decEntry)
	nodes := 0

	for _, line := range bytes.Split(obsRaw, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var rec ObserverRow
		if err := json.Unmarshal(line, &rec); err != nil {
			return MatrixSnapshot{}, errMatrixInvalid
		}
		nodes++
		if rec.ID == "" || rec.Kind == "" || known[rec.ID] {
			return MatrixSnapshot{}, errMatrixInvalid
		}
		for _, p := range rec.Parents {
			if !known[p] {
				return MatrixSnapshot{}, errMatrixInvalid
			}
		}
		known[rec.ID] = true
		if rec.Kind == "commit" {
			if !matrixOIDRe.MatchString(rec.ID) {
				return MatrixSnapshot{}, errMatrixInvalid
			}
			repo, ok := matrixRepos[strings.ToLower(rec.Scope)]
			if !ok {
				return MatrixSnapshot{}, errMatrixInvalid
			}
			for _, p := range rec.Parents {
				if _, isDec := decisions[p]; isDec {
					return MatrixSnapshot{}, errMatrixInvalid
				}
			}
			obsTS := rec.ObservedAt
			d, err := matrixDay(&obsTS)
			if err != nil {
				return MatrixSnapshot{}, err
			}
			parents := rec.Parents
			if parents == nil {
				parents = []string{}
			}
			commits = append(commits, MatrixCommit{
				ID:      rec.ID,
				Repo:    repo,
				Day:     d,
				Parents: parents,
			})
		} else {
			if rec.Kind != "proposal" && rec.Kind != "decision" && rec.Kind != "objection" {
				return MatrixSnapshot{}, errMatrixInvalid
			}
			parents := rec.Parents
			if parents == nil {
				parents = []string{}
			}
			decisions[rec.ID] = decEntry{kind: rec.Kind, parents: parents, evidence: rec.EvidenceSHA256}
		}
	}

	if rawNodes, exists := receipt["nodes"]; exists {
		rn, ok := jsonInt64(rawNodes)
		if !ok || int(rn) != nodes {
			return MatrixSnapshot{}, errMatrixInvalid
		}
	}

	epPath, err := checkRegularFile(runDir, "episodes.enc")
	if err != nil {
		return MatrixSnapshot{}, err
	}
	rawEps, err := Unseal[map[string]any](epPath, key, "episodes")
	if err != nil {
		return MatrixSnapshot{}, err
	}

	commitIDs := make(map[string]bool, len(commits))
	for _, c := range commits {
		commitIDs[c.ID] = true
	}

	episodes := make([]MatrixEpisode, 0, len(rawEps))
	for i, rawMap := range rawEps {
		packed, err := Pack(rawMap)
		if err != nil {
			return MatrixSnapshot{}, errMatrixInvalid
		}
		sum := sha256.Sum256(packed)
		epDigest := hex.EncodeToString(sum[:])

		var e Episode
		if err := json.Unmarshal(packed, &e); err != nil {
			return MatrixSnapshot{}, errMatrixInvalid
		}
		if !sha256HexRe.MatchString(e.ID) || (e.Label != "assent" && e.Label != "challenge" && e.Label != "probe") {
			return MatrixSnapshot{}, errMatrixInvalid
		}
		srcLabel, ok := matrixSources[e.Source]
		if !ok || len(e.Prefix) < 1 || len(e.Prefix) > 5 {
			return MatrixSnapshot{}, errMatrixInvalid
		}
		for _, step := range e.Prefix {
			if len(step) < 1 || len(step) > len(matrixTokens) {
				return MatrixSnapshot{}, errMatrixInvalid
			}
			for _, w := range step {
				if !matrixTokens[w] {
					return MatrixSnapshot{}, errMatrixInvalid
				}
			}
		}
		if len(e.Links) > 64 {
			return MatrixSnapshot{}, errMatrixInvalid
		}
		for _, link := range e.Links {
			if !known[link] || !matrixOIDRe.MatchString(link) || !commitIDs[link] {
				return MatrixSnapshot{}, errMatrixInvalid
			}
		}

		pid := e.ID + "-p"
		propDec, ok := decisions[pid]
		if !ok || propDec.kind != "proposal" || len(propDec.parents) != 0 || propDec.evidence != e.Proposal {
			return MatrixSnapshot{}, errMatrixInvalid
		}
		delete(decisions, pid)

		wantKind := "objection"
		if e.Label == "assent" {
			wantKind = "decision"
		}
		wantParents := append([]string{pid}, e.Links...)
		outDec, ok := decisions[e.ID]
		if !ok || outDec.kind != wantKind || !equalStrings(outDec.parents, wantParents) || outDec.evidence != epDigest {
			return MatrixSnapshot{}, errMatrixInvalid
		}
		delete(decisions, e.ID)

		startDay, err := matrixDay(e.Start)
		if err != nil {
			return MatrixSnapshot{}, err
		}
		endDay, err := matrixDay(e.End)
		if err != nil {
			return MatrixSnapshot{}, err
		}
		links := e.Links
		if links == nil {
			links = []string{}
		}
		episodes = append(episodes, MatrixEpisode{
			N:      i + 1,
			ID:     e.ID[:12],
			Source: srcLabel,
			Label:  e.Label,
			Start:  startDay,
			Day:    endDay,
			Prefix: e.Prefix,
			Links:  links,
		})
	}
	if len(decisions) != 0 {
		return MatrixSnapshot{}, errMatrixInvalid
	}

	aggregate := make(map[string]any)
	metricsPath := filepath.Join(runDir, "metrics.json")
	if _, err := os.Lstat(metricsPath); err == nil {
		mp, err := checkRegularFile(runDir, "metrics.json")
		if err != nil {
			return MatrixSnapshot{}, err
		}
		rawMetrics, err := os.ReadFile(mp)
		if err != nil {
			return MatrixSnapshot{}, err
		}
		var mDoc map[string]any
		mDec := json.NewDecoder(bytes.NewReader(rawMetrics))
		mDec.UseNumber()
		if err := mDec.Decode(&mDoc); err != nil {
			return MatrixSnapshot{}, errMatrixInvalid
		}
		aggregate = ProjectMetrics(mDoc)
	}

	return MatrixSnapshot{
		Root:     root,
		Commits:  commits,
		Episodes: episodes,
		Metrics:  aggregate,
	}, nil
}

func cspHash(block string) string {
	sum := sha256.Sum256([]byte(block))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func escapeTemplateHTML(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// RenderMatrix builds the self-contained CSP-hashed HTML viewer for data.
func RenderMatrix(data MatrixSnapshot) (string, error) {
	packed, err := Pack(data)
	if err != nil {
		return "", err
	}
	policy := fmt.Sprintf(
		"default-src 'none'; base-uri 'none'; form-action 'none'; connect-src 'none'; style-src 'sha256-%s'; script-src 'sha256-%s'",
		cspHash(MatrixStyle),
		cspHash(MatrixScript),
	)
	return `<!doctype html><html lang="en"><head><meta charset="utf-8">` +
		`<meta http-equiv="Content-Security-Policy" content="` + policy + `">` +
		`<meta name="viewport" content="width=device-width, initial-scale=1">` +
		`<title>Decision matrix · Instantia</title><style>` + MatrixStyle + `</style></head><body>` +
		MatrixBody + `<template id="snapshot">` + escapeTemplateHTML(string(packed)) +
		`</template><script>` + MatrixScript + `</script></body></html>`, nil
}

// BuildMatrix verifies the pilot snapshot and atomically writes mode-0600 matrix.html.
func BuildMatrix(runDir, keyPath string) error {
	fi, err := os.Lstat(runDir)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return errMatrixInvalid
	}
	dest := filepath.Join(runDir, "matrix.html")
	if dfi, err := os.Lstat(dest); err == nil && dfi.Mode()&os.ModeSymlink != 0 {
		return errMatrixInvalid
	}
	destAbs, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	keyAbs, err := filepath.Abs(keyPath)
	if err != nil {
		return err
	}
	if destAbs == keyAbs {
		return errMatrixInvalid
	}
	key, err := Keyfile(keyPath, false)
	if err != nil {
		return err
	}
	snap, err := ProjectMatrix(runDir, key)
	if err != nil {
		return err
	}
	page, err := RenderMatrix(snap)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(runDir, ".matrix-")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(page); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, dest)
}

// MatrixBody, MatrixStyle, and MatrixScript are the static, CSP-hashed viewer assets.
const MatrixBody = `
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
    <label>Mentions<select id="cited"><option value="">Any</option>
      <option value="yes">Mentioned</option><option value="no">Unmentioned</option></select></label>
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
`

const MatrixStyle = `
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
`

const MatrixScript = `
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
    box.append(el('h3','Neural versus the validation-selected '+baseline+' baseline'),
      el('p','Brier improvement '+gain.toFixed(4)+' · 95% group bootstrap interval '+lo+' to '+hi+'. Positive values favor Neural.'));
    if(bounds[0]<=0 && bounds[1]>=0) box.append(el('p','The interval includes zero. The direction of the difference remains uncertain.'));
  }
  if(metrics.models) {
    const scroll=el('div',null,'scroll'), table=el('table');
    const head=el('thead'),body=el('tbody');
    row(head,['Model','Brier ↓','AUROC ↑','Average precision ↑'],'th');
    for(const [model,label] of [['prior','Prior'],['linear','Linear'],['neural','Neural'],['mlx','MLX']]) {
      const scores=metrics.models[model];
      if(scores) row(body,[label,...['brier','auroc','average_precision'].map(k=>scores[k]?.toFixed(4)??'—')]);
    }
    table.append(head,body);scroll.append(table);box.append(scroll);
    box.append(el('p','Lower Brier scores mean smaller probability errors. Higher AUROC and average precision indicate better ranking. A dash means the metric is unavailable.'));
  }
}
showMetrics();
render();
`

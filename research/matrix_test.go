package research

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	matrixTestStamp     = "2025-11-02T03:45:20Z"
	matrixTestUntrusted = "</template><script>unknownInput()</script>"
)

var matrixTestRoot = strings.Repeat("9", 64)

func buildMatrixFixture(t *testing.T, dir string) string {
	t.Helper()
	keyPath := filepath.Join(dir, "key")
	key, err := Keyfile(keyPath, true)
	if err != nil {
		t.Fatal(err)
	}
	var commits []ObserverRow
	repos := []string{"Nectere", "Nexum", "Comlink", "Instantia"}
	for i, repo := range repos {
		for j := 0; j < 2; j++ {
			id := strings.Repeat(fmt.Sprintf("%d%d", i+1, j), 20)
			var parents []string
			if j == 1 {
				parents = []string{strings.Repeat(fmt.Sprintf("%d0", i+1), 20)}
			} else {
				parents = []string{}
			}
			commits = append(commits, ObserverRow{
				Kind:           "commit",
				Scope:          repo,
				ID:             id,
				ObservedAt:     matrixTestStamp,
				EvidenceSHA256: strings.Repeat("c", 64),
				Parents:        parents,
			})
		}
	}

	sources := []string{"cursor", "codex", "antigravity"}
	labels := []string{"assent", "challenge", "probe"}
	rawSamples := make([]map[string]any, 3)
	for i, lbl := range labels {
		var end any
		links := []string{}
		if i > 0 {
			end = matrixTestStamp
			links = []string{commits[1].ID}
		}
		rawSamples[i] = map[string]any{
			"id":          strings.Repeat(fmt.Sprintf("%d", i+1), 64),
			"group":       strings.Repeat("d", 64),
			"fingerprint": strings.Repeat("c", 64),
			"source":      sources[i],
			"label":       lbl,
			"prefix":      [][]string{{"medium", "risk"}, {"probe"}, {"short", "reason"}},
			"proposal":    strings.Repeat("f", 64),
			"feedback":    strings.Repeat("e", 64),
			"start":       matrixTestStamp,
			"end":         end,
			"links":       links,
			"ignored":     matrixTestUntrusted,
		}
	}
	if err := Seal(filepath.Join(dir, "episodes.enc"), key, "episodes", rawSamples); err != nil {
		t.Fatal(err)
	}

	var rows []ObserverRow
	rows = append(rows, commits...)
	for i, raw := range rawSamples {
		packed, _ := Pack(raw)
		sum := sha256.Sum256(packed)
		eid := raw["id"].(string)
		pid := eid + "-p"
		endAt := matrixTestStamp
		kind := "objection"
		if labels[i] == "assent" {
			kind = "decision"
		}
		parents := []string{pid}
		if i > 0 {
			parents = append(parents, commits[1].ID)
		}
		rows = append(rows,
			ObserverRow{ID: pid, Parents: []string{}, Kind: "proposal", Scope: strings.Repeat("d", 64), ObservedAt: matrixTestStamp, EvidenceSHA256: strings.Repeat("f", 64)},
			ObserverRow{ID: eid, Parents: parents, Kind: kind, Scope: strings.Repeat("d", 64), ObservedAt: endAt, EvidenceSHA256: hex.EncodeToString(sum[:])},
		)
	}

	var obsBuf bytes.Buffer
	for _, r := range rows {
		b, _ := Pack(r)
		obsBuf.Write(b)
		obsBuf.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dir, "observer.ndjson"), obsBuf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	recBytes, _ := Pack(map[string]any{"root": matrixTestRoot, "nodes": len(rows), "ignored": matrixTestUntrusted})
	if err := os.WriteFile(filepath.Join(dir, "receipt.json"), recBytes, 0600); err != nil {
		t.Fatal(err)
	}
	return keyPath
}

func readMatrixPage(t *testing.T, pagePath string) (string, MatrixSnapshot) {
	t.Helper()
	raw, err := os.ReadFile(pagePath)
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	re := regexp.MustCompile(`<template id="snapshot">(.*?)</template>`)
	m := re.FindStringSubmatch(page)
	if len(m) != 2 {
		t.Fatalf("missing snapshot template")
	}
	var snap MatrixSnapshot
	if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &snap); err != nil {
		t.Fatal(err)
	}
	return page, snap
}

func TestMatrixMetadataAndCSP(t *testing.T) {
	runDir := t.TempDir()
	keyPath := buildMatrixFixture(t, runDir)
	if err := BuildMatrix(runDir, keyPath); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(runDir, "matrix.html")
	fi, err := os.Stat(pagePath)
	if err != nil || fi.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 matrix.html, got %v (%v)", fi.Mode(), err)
	}
	page, data := readMatrixPage(t, pagePath)
	if data.Root != matrixTestRoot || len(data.Commits) != 8 || !equalStrings(data.Commits[1].Parents, []string{strings.Repeat("10", 20)}) {
		t.Fatalf("unexpected commits/root: %+v", data)
	}
	if len(data.Episodes) != 3 || data.Episodes[0].Label != "assent" || data.Episodes[1].Label != "challenge" || data.Episodes[2].Label != "probe" {
		t.Fatalf("unexpected episodes: %+v", data.Episodes)
	}
	if data.Episodes[0].Day != nil || data.Episodes[1].Day == nil || *data.Episodes[1].Day != "2025-11-02" ||
		!equalStrings(data.Episodes[1].Links, []string{strings.Repeat("11", 20)}) || data.Episodes[1].ID != strings.Repeat("2", 12) {
		t.Fatalf("unexpected episode fields: %+v", data.Episodes)
	}
	if len(data.Metrics) != 0 {
		t.Fatalf("expected empty metrics, got %+v", data.Metrics)
	}
	key, _ := Keyfile(keyPath, false)
	for _, bad := range []string{
		"unknownInput", strings.Repeat("d", 64), strings.Repeat("f", 64), strings.Repeat("2", 64),
		matrixTestStamp, hex.EncodeToString(key), runDir, "innerHTML", "eval(", "https://", "http://",
	} {
		if strings.Contains(page, bad) {
			t.Fatalf("forbidden substring %q found in matrix.html", bad)
		}
	}
	if !strings.Contains(page, "default-src 'none'") || !strings.Contains(page, "connect-src 'none'") || strings.Contains(page, "unsafe-inline") {
		t.Fatalf("CSP header missing expected hardening")
	}
	for _, tag := range []string{"style", "script"} {
		re := regexp.MustCompile(`(?s)<` + tag + `>(.*?)</` + tag + `>`)
		matches := re.FindAllStringSubmatch(page, -1)
		if len(matches) != 1 {
			t.Fatalf("expected 1 <%s> tag, got %d", tag, len(matches))
		}
		sum := sha256.Sum256([]byte(matches[0][1]))
		want := fmt.Sprintf("%s-src 'sha256-%s'", tag, base64.StdEncoding.EncodeToString(sum[:]))
		if !strings.Contains(page, want) {
			t.Fatalf("CSP missing %s", want)
		}
	}
}

func TestMatrixUpdateWithAllowedMetricsOnly(t *testing.T) {
	runDir := t.TempDir()
	keyPath := buildMatrixFixture(t, runDir)
	if err := BuildMatrix(runDir, keyPath); err != nil {
		t.Fatal(err)
	}
	scores := map[string]any{
		"train": 41, "test": 8, "test_probes": 2, "test_challenges": 1, "validation": false,
		"models": map[string]any{
			"prior":   map[string]any{"auroc": 0.5},
			"neural":  map[string]any{"brier": 0.2, "average_precision": 1.5},
			"linear":  map[string]any{"auroc": matrixTestUntrusted},
			"unknown": map[string]any{"brier": 0.1},
		},
		"baseline_selected_on_validation": "linear",
		"brier_improvement":               map[string]any{"gain": 0.02, "interval95": []float64{-0.01, 0.05}},
		"ignored":                         matrixTestUntrusted,
	}
	raw, _ := Pack(scores)
	if err := os.WriteFile(filepath.Join(runDir, "metrics.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := BuildMatrix(runDir, keyPath); err != nil {
		t.Fatal(err)
	}
	page, data := readMatrixPage(t, filepath.Join(runDir, "matrix.html"))
	if strings.Contains(page, "unknownInput") {
		t.Fatalf("untrusted string leaked into page")
	}
	models := data.Metrics["models"].(map[string]any)
	if len(models) != 2 || models["prior"] == nil || models["neural"] == nil {
		t.Fatalf("unexpected projected models: %+v", models)
	}
	if _, hasVal := data.Metrics["validation"]; hasVal {
		t.Fatalf("boolean validation unexpectedly retained")
	}
}

func TestMatrixRejectDamagedInputsAndSymlink(t *testing.T) {
	runDir := t.TempDir()
	keyPath := buildMatrixFixture(t, runDir)
	wrongKey := filepath.Join(runDir, "different")
	if _, err := Keyfile(wrongKey, true); err != nil {
		t.Fatal(err)
	}
	if err := BuildMatrix(runDir, wrongKey); err == nil {
		t.Fatalf("expected wrong key to fail")
	}
	pagePath := filepath.Join(runDir, "matrix.html")
	if _, err := os.Stat(pagePath); err == nil {
		t.Fatalf("matrix.html should not exist after failure")
	}

	if err := BuildMatrix(runDir, keyPath); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(pagePath)

	obsPath := filepath.Join(runDir, "observer.ndjson")
	original, _ := os.ReadFile(obsPath)
	lines := bytes.Split(bytes.TrimSpace(original), []byte("\n"))
	var rows []map[string]any
	for _, ln := range lines {
		var m map[string]any
		_ = json.Unmarshal(ln, &m)
		rows = append(rows, m)
	}
	edits := []struct {
		index int
		field string
		value any
	}{
		{0, "scope", matrixTestUntrusted},
		{1, "parents", []string{strings.Repeat("a", 40)}},
		{len(rows) - 1, "parents", []string{}},
		{len(rows) - 1, "evidence_sha256", strings.Repeat("b", 64)},
	}
	for _, ed := range edits {
		clone := make([]map[string]any, len(rows))
		for i, r := range rows {
			m := make(map[string]any, len(r))
			for k, v := range r {
				m[k] = v
			}
			clone[i] = m
		}
		clone[ed.index][ed.field] = ed.value
		var buf bytes.Buffer
		for _, r := range clone {
			b, _ := Pack(r)
			buf.Write(b)
			buf.WriteByte('\n')
		}
		_ = os.WriteFile(obsPath, buf.Bytes(), 0600)
		if err := BuildMatrix(runDir, keyPath); err == nil {
			t.Fatalf("expected damaged observer (%s) to fail", ed.field)
		}
		after, _ := os.ReadFile(pagePath)
		if !bytes.Equal(before, after) {
			t.Fatalf("failed build modified existing matrix.html")
		}
	}
	_ = os.WriteFile(obsPath, original, 0600)

	// Symlink output rejection.
	_ = os.Remove(pagePath)
	if err := os.Symlink(keyPath, pagePath); err != nil {
		t.Fatal(err)
	}
	origKey, _ := os.ReadFile(keyPath)
	if err := BuildMatrix(runDir, keyPath); err == nil {
		t.Fatalf("expected symlink matrix.html to be rejected")
	}
	afterKey, _ := os.ReadFile(keyPath)
	if !bytes.Equal(origKey, afterKey) {
		t.Fatalf("symlink write corrupted key file")
	}
}

func TestMatrixNavigationWithNode(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Optional DOM smoke test requires Node.js")
	}
	runDir := t.TempDir()
	keyPath := buildMatrixFixture(t, runDir)
	mRaw, _ := Pack(map[string]any{"train": 100, "models": map[string]any{"prior": map[string]any{"brier": 0.21}}})
	if err := os.WriteFile(filepath.Join(runDir, "metrics.json"), mRaw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := BuildMatrix(runDir, keyPath); err != nil {
		t.Fatal(err)
	}
	page, data := readMatrixPage(t, filepath.Join(runDir, "matrix.html"))
	idRe := regexp.MustCompile(`id="([^"]+)"`)
	var ids []string
	for _, m := range idRe.FindAllStringSubmatch(page, -1) {
		ids = append(ids, m[1])
	}
	idsJSON, _ := json.Marshal(ids)
	dataJSON, _ := json.Marshal(data)

	js := "const ids = " + string(idsJSON) + ";const testData = " + string(dataJSON) + `;
class Element {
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
` + MatrixScript + `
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
`
	cmd := exec.Command("node")
	cmd.Stdin = strings.NewReader(js)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node DOM test failed: %v\n%s", err, out)
	}
}

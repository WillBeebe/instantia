package research

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/WillBeebe/instantia/research/internal/policy"
)

const (
	genesisEmail   = "example@instantia.invalid"
	genesisName    = "Instantia Example"
	genesisMarker  = "instantia/genesis/v1\n"
	genesisSetting = "example.json"
)

var (
	genesisPubRe  = regexp.MustCompile(`^ssh-ed25519 [A-Za-z0-9+/=]+ example@instantia\.invalid\n$`)
	genesisTreeRe = regexp.MustCompile(`^100644 blob [0-9a-f]{40}\texample\.json\n$`)
	sha256HexRe   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// GenesisChange represents one signed synthetic decision change.
type GenesisChange struct {
	Decision  string `json:"decision"`
	Objection string `json:"objection,omitempty"`
	Proposal  string `json:"proposal"`
	Value     int    `json:"value"`
	hasObj    bool
}

var genesisDefault = GenesisChange{
	Proposal: "Start with a batch size of eight.",
	Decision: "Adopt eight.",
	Value:    8,
}

// GenesisReport summarizes a verified prospective genesis snapshot.
type GenesisReport struct {
	Commits    int    `json:"commits"`
	Head       string `json:"head"`
	Nodes      int    `json:"nodes"`
	Objections int    `json:"objections"`
	Root       string `json:"root"`
	Value      int    `json:"value"`
}

func genesisDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func genesisCommand(cwd string, stdin []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = cwd
	pathEnv := os.Getenv("PATH")
	if pathEnv == "" {
		pathEnv = "/usr/bin:/bin"
	}
	cmd.Env = []string{
		"PATH=" + pathEnv,
		"LC_ALL=C",
		"TZ=UTC",
		"HOME=" + cwd,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL=",
	}
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		label := args[0]
		for _, a := range args[1:] {
			if a != "-c" && !strings.Contains(a, "=") {
				label = a
				break
			}
		}
		return nil, fmt.Errorf("%s %s failed: %w", filepath.Base(args[0]), label, err)
	}
	return stdout.Bytes(), nil
}

func genesisGit(repo string, args ...string) ([]byte, error) {
	base := []string{
		"git",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "gpg.format=ssh",
		"-c", "gpg.ssh.program=ssh-keygen",
		"-c", "gc.auto=0",
	}
	return genesisCommand(repo, nil, append(base, args...)...)
}

func isPrintableText(s string) bool {
	if s == "" || len([]rune(s)) > 256 || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func validateGenesisChange(c GenesisChange) error {
	if c.Value < 0 {
		return errors.New("value must be 1 through 1000")
	}
	ok, err := policy.ValidGenesisValue(uint64(c.Value))
	if err != nil || !ok {
		return errors.New("value must be 1 through 1000")
	}
	if !isPrintableText(c.Proposal) || !isPrintableText(c.Decision) {
		return errors.New("expected a short synthetic explanation")
	}
	if c.hasObj && !isPrintableText(c.Objection) {
		return errors.New("expected a short synthetic explanation")
	}
	return nil
}

func genesisChangeMap(c GenesisChange) map[string]any {
	m := map[string]any{
		"proposal": c.Proposal,
		"decision": c.Decision,
		"value":    c.Value,
	}
	if c.hasObj || c.Objection != "" {
		m["objection"] = c.Objection
	}
	return m
}

func genesisSubject(c GenesisChange) (string, error) {
	raw, err := Pack(genesisChangeMap(c))
	if err != nil {
		return "", err
	}
	return "Record example decision " + genesisDigest(raw), nil
}

func parseGenesisChangeJSON(body []byte) (GenesisChange, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return GenesisChange{}, errors.New("invalid change")
	}
	for k := range raw {
		if k != "proposal" && k != "decision" && k != "value" && k != "objection" {
			return GenesisChange{}, errors.New("invalid change")
		}
	}
	prop, ok1 := raw["proposal"].(string)
	decStr, ok2 := raw["decision"].(string)
	valNum, ok3 := raw["value"].(json.Number)
	if !ok1 || !ok2 || !ok3 || strings.ContainsAny(valNum.String(), ".eE") {
		return GenesisChange{}, errors.New("invalid change")
	}
	val, err := valNum.Int64()
	if err != nil {
		return GenesisChange{}, errors.New("invalid change")
	}
	c := GenesisChange{Proposal: prop, Decision: decStr, Value: int(val)}
	if objVal, exists := raw["objection"]; exists {
		objStr, ok := objVal.(string)
		if !ok {
			return GenesisChange{}, errors.New("invalid change")
		}
		c.Objection = objStr
		c.hasObj = true
	}
	if err := validateGenesisChange(c); err != nil {
		return GenesisChange{}, err
	}
	return c, nil
}

func initGenesisHome(home, observer string) error {
	if _, err := genesisCommand(home, nil, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", genesisEmail, "-f", "signer"); err != nil {
		return err
	}
	pub, err := os.ReadFile(filepath.Join(home, "signer.pub"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(home, "allowed_signers"), append([]byte(genesisEmail+" "), pub...), 0600); err != nil {
		return err
	}
	if _, err := genesisCommand(home, nil, observer, "keygen", "-key", "observer.key"); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(home, "format"), []byte(genesisMarker), 0600); err != nil {
		return err
	}
	return os.Mkdir(filepath.Join(home, "versions"), 0700)
}

func initGenesisRepo(repo, home string) error {
	if err := os.Mkdir(repo, 0700); err != nil {
		return err
	}
	if _, err := genesisGit(repo, "init", "--quiet", "--template=", "--initial-branch=main", "--object-format=sha1"); err != nil {
		return err
	}
	configs := [][2]string{
		{"user.name", genesisName},
		{"user.email", genesisEmail},
		{"user.signingkey", filepath.Join(home, "signer")},
		{"commit.gpgsign", "true"},
		{"gpg.format", "ssh"},
		{"gpg.ssh.allowedSignersFile", filepath.Join(home, "allowed_signers")},
	}
	for _, kv := range configs {
		if _, err := genesisGit(repo, "config", "--local", kv[0], kv[1]); err != nil {
			return err
		}
	}
	return nil
}

func replayGenesisRepo(home, repo string) ([]ObserverRow, GenesisReport, error) {
	gitInfo, err := os.Lstat(filepath.Join(repo, ".git"))
	if err != nil || !gitInfo.IsDir() || gitInfo.Mode()&os.ModeSymlink != 0 {
		return nil, GenesisReport{}, errors.New("missing local Git directory")
	}
	if sym, err := genesisGit(repo, "symbolic-ref", "HEAD"); err != nil || string(sym) != "refs/heads/main\n" {
		return nil, GenesisReport{}, errors.New("unexpected branch")
	}
	if rem, err := genesisGit(repo, "remote"); err != nil || len(bytes.TrimSpace(rem)) != 0 {
		return nil, GenesisReport{}, errors.New("unexpected Git remote")
	}
	if st, err := genesisGit(repo, "status", "--porcelain", "--untracked-files=all"); err != nil || len(st) != 0 {
		return nil, GenesisReport{}, errors.New("dirty example checkout")
	}
	pub, err := os.ReadFile(filepath.Join(home, "signer.pub"))
	if err != nil {
		return nil, GenesisReport{}, err
	}
	allowed, err := os.ReadFile(filepath.Join(home, "allowed_signers"))
	if err != nil {
		return nil, GenesisReport{}, err
	}
	if !genesisPubRe.Match(pub) || !bytes.Equal(allowed, append([]byte(genesisEmail+" "), pub...)) {
		return nil, GenesisReport{}, errors.New("unexpected signing identity")
	}

	commitBytes, err := genesisGit(repo, "rev-list", "--reverse", "HEAD")
	if err != nil {
		return nil, GenesisReport{}, err
	}
	commits := strings.Split(strings.TrimSpace(string(commitBytes)), "\n")
	if len(commits) == 0 || commits[0] == "" {
		return nil, GenesisReport{}, errors.New("empty history")
	}

	var rows []ObserverRow
	var prev string
	prevVal := -1
	objections := 0
	pubDigest := genesisDigest(pub)

	for _, oid := range commits {
		if _, err := genesisGit(repo, "-c", "gpg.ssh.allowedSignersFile="+filepath.Join(home, "allowed_signers"), "verify-commit", oid); err != nil {
			return nil, GenesisReport{}, errors.New("commit signature verification failed")
		}
		raw, err := genesisGit(repo, "cat-file", "commit", oid)
		if err != nil {
			return nil, GenesisReport{}, err
		}
		header, message, found := bytes.Cut(raw, []byte("\n\n"))
		if !found {
			return nil, GenesisReport{}, errors.New("malformed commit object")
		}
		hasSig := false
		var parents []string
		for _, line := range bytes.Split(header, []byte("\n")) {
			if bytes.Equal(line, []byte("gpgsig -----BEGIN SSH SIGNATURE-----")) {
				hasSig = true
			}
			if bytes.HasPrefix(line, []byte("parent ")) {
				parents = append(parents, string(line[7:]))
			}
		}
		if !hasSig {
			return nil, GenesisReport{}, errors.New("missing SSH signature")
		}
		var expectedParents []string
		if prev != "" {
			expectedParents = []string{prev}
		}
		if !equalStrings(parents, expectedParents) {
			return nil, GenesisReport{}, errors.New("expected an unbroken single-parent history")
		}

		whoBytes, err := genesisGit(repo, "show", "-s", "--format=%an <%ae>%n%cn <%ce>%n%cI", oid)
		if err != nil {
			return nil, GenesisReport{}, err
		}
		who := strings.Split(strings.TrimSuffix(string(whoBytes), "\n"), "\n")
		wantID := fmt.Sprintf("%s <%s>", genesisName, genesisEmail)
		if len(who) != 3 || who[0] != wantID || who[1] != wantID {
			return nil, GenesisReport{}, errors.New("unexpected Git identity")
		}
		tree, err := genesisGit(repo, "ls-tree", oid)
		if err != nil || !genesisTreeRe.Match(tree) {
			return nil, GenesisReport{}, errors.New("unexpected Git tree")
		}
		body, err := genesisGit(repo, "cat-file", "blob", oid+":"+genesisSetting)
		if err != nil {
			return nil, GenesisReport{}, err
		}
		change, err := parseGenesisChangeJSON(body)
		if err != nil {
			return nil, GenesisReport{}, err
		}
		canonChange, err := Pack(genesisChangeMap(change))
		if err != nil {
			return nil, GenesisReport{}, err
		}
		subj, err := genesisSubject(change)
		if err != nil {
			return nil, GenesisReport{}, err
		}
		if !bytes.Equal(body, append(canonChange, '\n')) || !bytes.Equal(message, []byte(subj+"\n")) {
			return nil, GenesisReport{}, errors.New("signed decision differs from expected format")
		}
		if prev == "" && (change.Proposal != genesisDefault.Proposal || change.Decision != genesisDefault.Decision || change.Value != genesisDefault.Value || change.hasObj) {
			return nil, GenesisReport{}, errors.New("unexpected genesis")
		}
		if prevVal == change.Value {
			return nil, GenesisReport{}, errors.New("no value change")
		}

		addRow := func(kind string, evidence []byte, links []string) string {
			recID := oid
			scope := "sample"
			if kind != "commit" {
				recID = kind + "-" + oid
				scope = "review"
			}
			if links == nil {
				links = []string{}
			}
			rows = append(rows, ObserverRow{
				Kind:           kind,
				Scope:          scope,
				ID:             recID,
				Parents:        links,
				ObservedAt:     who[2],
				EvidenceSHA256: genesisDigest(evidence),
			})
			return recID
		}

		propEvidence, err := Pack(map[string]any{
			"proposal": change.Proposal,
			"value":    change.Value,
			"signer":   pubDigest,
		})
		if err != nil {
			return nil, GenesisReport{}, err
		}
		proposalID := addRow("proposal", propEvidence, parents)
		links := []string{proposalID}
		if change.hasObj {
			objEvidence, err := Pack(change.Objection)
			if err != nil {
				return nil, GenesisReport{}, err
			}
			links = append(links, addRow("objection", objEvidence, []string{proposalID}))
			objections++
		}
		decisionID := addRow("decision", canonChange, links)
		commitLinks := append(append([]string(nil), parents...), decisionID)
		addRow("commit", raw, commitLinks)

		prev = oid
		prevVal = change.Value
	}

	return rows, GenesisReport{
		Head:       prev,
		Commits:    len(commits),
		Objections: objections,
		Value:      prevVal,
	}, nil
}

type observerResp struct {
	Root  string `json:"root"`
	Nodes int    `json:"nodes"`
	Added int    `json:"added"`
}

func invokeObserver(observer, home, versionDir, action string, rows []ObserverRow, root, exportDir string) (observerResp, error) {
	args := []string{observer, action, "-state", filepath.Join(versionDir, "state")}
	if action == "append" {
		args = append(args, "-key", filepath.Join(home, "observer.key"))
	}
	if root != "" {
		args = append(args, "-root", root)
	}
	if exportDir != "" {
		args = append(args, "-out", exportDir)
	}
	var stdin bytes.Buffer
	if len(rows) > 0 {
		args = append(args, "-in", "-")
		for _, r := range rows {
			raw, err := Pack(r)
			if err != nil {
				return observerResp{}, err
			}
			stdin.Write(raw)
			stdin.WriteByte('\n')
		}
	}
	out, err := genesisCommand(home, stdin.Bytes(), args...)
	if err != nil {
		return observerResp{}, err
	}
	var resp observerResp
	if err := json.Unmarshal(out, &resp); err != nil {
		return observerResp{}, err
	}
	return resp, nil
}

func verifyGenesisVersion(observer, home, versionDir, root string) (GenesisReport, error) {
	rows, summary, err := replayGenesisRepo(home, filepath.Join(versionDir, "repo"))
	if err != nil {
		return GenesisReport{}, err
	}
	checked, err := invokeObserver(observer, home, versionDir, "verify", rows, root, "")
	if err != nil {
		return GenesisReport{}, err
	}
	if checked.Root != root || checked.Nodes != len(rows) {
		return GenesisReport{}, errors.New("history mismatch")
	}
	tmp, err := os.MkdirTemp(home, ".verify-")
	if err != nil {
		return GenesisReport{}, err
	}
	defer os.RemoveAll(tmp)
	expDir := filepath.Join(tmp, "verified")
	if _, err := invokeObserver(observer, home, versionDir, "export", nil, root, expDir); err != nil {
		return GenesisReport{}, err
	}
	for _, name := range []string{"nodes.json", "pins.json"} {
		a, err := os.ReadFile(filepath.Join(expDir, name))
		if err != nil {
			return GenesisReport{}, err
		}
		b, err := os.ReadFile(filepath.Join(versionDir, "export", name))
		if err != nil {
			return GenesisReport{}, err
		}
		if !bytes.Equal(a, b) {
			return GenesisReport{}, errors.New("export differs from verified history")
		}
	}
	summary.Root = root
	summary.Nodes = len(rows)
	return summary, nil
}

func copyTreeWithoutExport(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "export" {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("refusing symlink in genesis snapshot")
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
}

func publishGenesis(observer, home string, change GenesisChange, root string) (GenesisReport, error) {
	if err := validateGenesisChange(change); err != nil {
		return GenesisReport{}, err
	}
	versions := filepath.Join(home, "versions")
	work, err := os.MkdirTemp(home, ".work-")
	if err != nil {
		return GenesisReport{}, err
	}
	defer os.RemoveAll(work)

	candidate := filepath.Join(work, "candidate")
	repo := filepath.Join(candidate, "repo")
	if root != "" {
		prior := filepath.Join(versions, root)
		checked, err := verifyGenesisVersion(observer, home, prior, root)
		if err != nil {
			return GenesisReport{}, err
		}
		if change.Value == checked.Value {
			return GenesisReport{}, errors.New("choose a new value")
		}
		if err := copyTreeWithoutExport(prior, candidate); err != nil {
			return GenesisReport{}, err
		}
	} else {
		if err := os.Mkdir(candidate, 0700); err != nil {
			return GenesisReport{}, err
		}
		if err := initGenesisRepo(repo, home); err != nil {
			return GenesisReport{}, err
		}
	}

	body, err := Pack(genesisChangeMap(change))
	if err != nil {
		return GenesisReport{}, err
	}
	if err := os.WriteFile(filepath.Join(repo, genesisSetting), append(body, '\n'), 0600); err != nil {
		return GenesisReport{}, err
	}
	if _, err := genesisGit(repo, "add", "--", genesisSetting); err != nil {
		return GenesisReport{}, err
	}
	subj, err := genesisSubject(change)
	if err != nil {
		return GenesisReport{}, err
	}
	if _, err := genesisGit(repo, "commit", "--quiet", "-S"+filepath.Join(home, "signer"), "-m", subj); err != nil {
		return GenesisReport{}, err
	}

	rows, _, err := replayGenesisRepo(home, repo)
	if err != nil {
		return GenesisReport{}, err
	}
	addedResp, err := invokeObserver(observer, home, candidate, "append", rows, root, filepath.Join(candidate, "export"))
	if err != nil {
		return GenesisReport{}, err
	}
	wantAdded, err := policy.ExpectedGenesisAdded(change.hasObj)
	if err != nil || uint64(addedResp.Added) != wantAdded {
		return GenesisReport{}, errors.New("unexpected event count")
	}
	report, err := verifyGenesisVersion(observer, home, candidate, addedResp.Root)
	if err != nil {
		return GenesisReport{}, err
	}
	if err := os.Rename(candidate, filepath.Join(versions, report.Root)); err != nil {
		return GenesisReport{}, err
	}
	ptrTmp := filepath.Join(work, "current")
	if err := os.WriteFile(ptrTmp, []byte(report.Root+"\n"), 0600); err != nil {
		return GenesisReport{}, err
	}
	if err := os.Rename(ptrTmp, filepath.Join(home, "current")); err != nil {
		return GenesisReport{}, err
	}
	return report, nil
}

// GenesisOptions drives RunGenesis ("start", "record", or "verify").
type GenesisOptions struct {
	Action    string
	Dir       string
	Observer  string
	Root      string
	Value     int
	Proposal  string
	Decision  string
	Objection *string
}

// RunGenesis executes the prospective SSH-signed Git + observer history exercise.
func RunGenesis(opts GenesisOptions) (GenesisReport, error) {
	obsAbs, err := filepath.EvalSymlinks(opts.Observer)
	if err != nil {
		return GenesisReport{}, err
	}
	obsAbs, err = filepath.Abs(obsAbs)
	if err != nil {
		return GenesisReport{}, err
	}
	if fi, err := os.Stat(obsAbs); err != nil || !fi.Mode().IsRegular() {
		return GenesisReport{}, errors.New("missing observer binary")
	}

	homeAbs, err := filepath.Abs(opts.Dir)
	if err != nil {
		return GenesisReport{}, err
	}
	if fi, err := os.Lstat(homeAbs); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return GenesisReport{}, errors.New("use a real exercise directory")
	}
	if insideGitRepo(homeAbs) {
		return GenesisReport{}, errors.New("use a location outside Git")
	}

	if opts.Action == "start" {
		if err := os.Mkdir(homeAbs, 0700); err != nil {
			return GenesisReport{}, err
		}
		if err := initGenesisHome(homeAbs, obsAbs); err != nil {
			return GenesisReport{}, err
		}
	}

	homeInfo, err := os.Stat(homeAbs)
	if err != nil || !homeInfo.IsDir() || homeInfo.Mode().Perm()&0o077 != 0 {
		return GenesisReport{}, errors.New("use a private exercise created with start")
	}
	markerBytes, err := os.ReadFile(filepath.Join(homeAbs, "format"))
	if err != nil || string(markerBytes) != genesisMarker {
		return GenesisReport{}, errors.New("use a private exercise created with start")
	}

	lockFile, err := os.Open(filepath.Join(homeAbs, "format"))
	if err != nil {
		return GenesisReport{}, err
	}
	defer lockFile.Close()
	if err := lockExclusive(lockFile); err != nil {
		return GenesisReport{}, err
	}
	defer unlockFile(lockFile)

	if opts.Action == "start" {
		return publishGenesis(obsAbs, homeAbs, genesisDefault, "")
	}
	if !sha256HexRe.MatchString(opts.Root) {
		return GenesisReport{}, errors.New("expected the current retained root")
	}
	curBytes, err := os.ReadFile(filepath.Join(homeAbs, "current"))
	if err != nil || string(curBytes) != opts.Root+"\n" {
		return GenesisReport{}, errors.New("expected the current retained root")
	}
	if opts.Action == "verify" {
		return verifyGenesisVersion(obsAbs, homeAbs, filepath.Join(homeAbs, "versions", opts.Root), opts.Root)
	}
	if opts.Action != "record" {
		return GenesisReport{}, errors.New("unknown genesis action")
	}
	change := GenesisChange{
		Value:    opts.Value,
		Proposal: opts.Proposal,
		Decision: opts.Decision,
	}
	if opts.Objection != nil {
		change.Objection = *opts.Objection
		change.hasObj = true
	}
	return publishGenesis(obsAbs, homeAbs, change, opts.Root)
}

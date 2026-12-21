// Command instantia-site checks and builds the dependency-free public Instantia site.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/WillBeebe/instantia/internal/sitepolicy"
)

const catenaBaseURL = "https://catena.fyi/instantia/"

var (
	pages       = []string{"."}
	sharedFiles = []string{"style.css", "identity.css", "site.js", "identity.js", "device-dark.svg", "device-light.svg", "favicon.ico", "robots.txt", "sitemap.xml"}
	perPage     = []string{"index.html", "agents.md", "logo.svg", "favicon.svg", "favicon.png"}
	configFile  = "vercel.json"

	briefRe     = regexp.MustCompile(`(?s)(<textarea id="agent-instructions"[^>]*>)(.*?)(</textarea>)`)
	linkRe      = regexp.MustCompile(`\b(?:href|src)="([^"#][^"]*)"`)
	canonicalRe = regexp.MustCompile(`<link rel="canonical" href="([^"]+)">`)
	locRe       = regexp.MustCompile(`<loc>(.*?)</loc>`)
)

func assets() []string {
	names := make([]string, 0, len(sharedFiles)+len(pages)*len(perPage))
	names = append(names, sharedFiles...)
	for _, page := range pages {
		for _, name := range perPage {
			if page == "." {
				names = append(names, name)
			} else {
				names = append(names, page+"/"+name)
			}
		}
	}
	return names
}

func escapeHTMLNoQuotes(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func isWithinRoot(rootAbs, targetAbs string) bool {
	rel, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func checkPage(root, page string, sync bool, out io.Writer) ([]string, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(rootAbs); err == nil {
		rootAbs = resolved
	}
	folder := filepath.Join(rootAbs, filepath.FromSlash(page))
	indexPath := filepath.Join(folder, "index.html")
	label := "index.html"
	if page != "." {
		label = page + "/index.html"
	}

	sourceBytes, err := os.ReadFile(indexPath)
	if err != nil {
		return nil, err
	}
	source := string(sourceBytes)

	agentsBytes, err := os.ReadFile(filepath.Join(folder, "agents.md"))
	if err != nil {
		return nil, err
	}
	brief := escapeHTMLNoQuotes(string(agentsBytes))

	var problems []string

	matches := briefRe.FindAllStringSubmatchIndex(source, -1)
	briefMatch := len(matches) == 1 && source[matches[0][4]:matches[0][5]] == brief
	status, err := sitepolicy.CheckBrief(uint64(len(matches)), briefMatch, sync)
	if err != nil {
		return nil, err
	}
	briefOK := false
	switch status {
	case sitepolicy.BriefStatusInvalidTextareaCount:
		problems = append(problems, fmt.Sprintf("%s: expected exactly one #agent-instructions textarea", label))
	case sitepolicy.BriefStatusNeedsSync:
		updated := source[:matches[0][4]] + brief + source[matches[0][5]:]
		if err := os.WriteFile(indexPath, []byte(updated), 0644); err != nil {
			return nil, err
		}
		source = updated
		fmt.Fprintf(out, "Synced the setup brief in %s\n", label)
		briefOK = true
	case sitepolicy.BriefStatusOutOfSync:
		problems = append(problems, fmt.Sprintf("%s: the inline setup brief differs from agents.md (run with --sync)", label))
	case sitepolicy.BriefStatusMatch:
		briefOK = true
	}

	brokenLinks := uint64(0)
	for _, m := range linkRe.FindAllStringSubmatch(source, -1) {
		target := m[1]
		if strings.HasPrefix(target, "https://") {
			continue
		}
		p := filepath.Join(folder, filepath.FromSlash(target))
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		} else {
			p = filepath.Clean(p)
		}
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			p = filepath.Join(p, "index.html")
		}
		info, err := os.Stat(p)
		if !isWithinRoot(rootAbs, p) || err != nil || !info.Mode().IsRegular() {
			brokenLinks++
			problems = append(problems, fmt.Sprintf("%s: broken local link %s", label, target))
		}
	}

	canonMatches := canonicalRe.FindAllStringSubmatch(source, -1)
	ogOK, routeOK, sitemapOK, robotsOK := false, false, true, true
	if len(canonMatches) != 1 {
		problems = append(problems, fmt.Sprintf("%s: expected exactly one canonical link", label))
	} else {
		url := canonMatches[0][1]
		sitemapBytes, err := os.ReadFile(filepath.Join(rootAbs, "sitemap.xml"))
		if err != nil {
			return nil, err
		}
		sitemap := string(sitemapBytes)

		ogOK = strings.Contains(source, fmt.Sprintf(`<meta property="og:url" content="%s">`, url))
		if !ogOK {
			problems = append(problems, fmt.Sprintf("%s: og:url differs from the canonical link", label))
		}

		expectedURL := catenaBaseURL
		if page != "." {
			expectedURL = catenaBaseURL + page + "/"
		}
		routeOK = url == expectedURL
		if !routeOK {
			problems = append(problems, fmt.Sprintf("%s: expected the public Catena route", label))
		}

		if page == "." {
			expected := make(map[string]bool, len(pages))
			for _, p := range pages {
				if p == "." {
					expected[catenaBaseURL] = true
				} else {
					expected[catenaBaseURL+p+"/"] = true
				}
			}
			got := make(map[string]bool)
			for _, lm := range locRe.FindAllStringSubmatch(sitemap, -1) {
				got[lm[1]] = true
			}
			if len(got) != len(expected) {
				sitemapOK = false
			} else {
				for k := range expected {
					if !got[k] {
						sitemapOK = false
						break
					}
				}
			}
			if !sitemapOK {
				problems = append(problems, "sitemap.xml: expected only public Catena routes")
			}

			robotsBytes, err := os.ReadFile(filepath.Join(rootAbs, "robots.txt"))
			if err != nil {
				return nil, err
			}
			if strings.Contains(string(robotsBytes), "Sitemap:") {
				robotsOK = false
				problems = append(problems, "robots.txt: Catena does not serve this standalone sitemap")
			}
		}
	}

	ready, err := sitepolicy.CatenaPageReady(briefOK, brokenLinks, uint64(len(canonMatches)), ogOK, routeOK, sitemapOK, robotsOK)
	if err != nil {
		return nil, err
	}
	if !ready && len(problems) == 0 {
		problems = append(problems, fmt.Sprintf("%s: page failed policy check", label))
	}
	return problems, nil
}

func runSite(root string, check, sync bool, stdout, stderr io.Writer) error {
	names := assets()
	allFiles := append(append([]string{}, names...), configFile)
	var missing []string
	for _, name := range allFiles {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing or empty site files: %s", strings.Join(missing, ", "))
	}

	cfgBytes, err := os.ReadFile(filepath.Join(root, configFile))
	if err != nil {
		return err
	}
	var cfg map[string]any
	dec := json.NewDecoder(bytes.NewReader(cfgBytes))
	if err := dec.Decode(&cfg); err != nil {
		return fmt.Errorf("invalid %s: %w", configFile, err)
	}

	var problems []string
	for _, page := range pages {
		p, err := checkPage(root, page, sync, stdout)
		if err != nil {
			return err
		}
		problems = append(problems, p...)
	}
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintf(stderr, "error: %s\n", p)
		}
		return errors.New("site check failed")
	}

	if check {
		fmt.Fprintf(stdout, "OK (%d files verified)\n", len(names))
		return nil
	}

	outDir := filepath.Join(root, "dist")
	if err := os.RemoveAll(outDir); err != nil {
		return err
	}
	for _, name := range names {
		src := filepath.Join(root, filepath.FromSlash(name))
		dst := filepath.Join(outDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0644); err != nil {
			return err
		}
	}
	fmt.Fprintf(stdout, "Built %s (%d files)\n", outDir, len(names))
	return nil
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("instantia-site", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "site", "path to the site directory")
	sync := fs.Bool("sync", false, "rewrite each inline setup brief from its agents.md")
	check := fs.Bool("check", false, "verify the files without writing dist/")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "error: unexpected positional arguments")
		return 2
	}
	if err := runSite(*dir, *check, *sync, stdout, stderr); err != nil {
		if err.Error() != "site check failed" {
			fmt.Fprintf(stderr, "error: %v\n", err)
		}
		return 1
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

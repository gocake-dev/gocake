// Command docscheck is the documentation gate. The site is a Hugo project in
// docs/ with its Markdown under docs/content/.
//
//	docscheck samples             every ```go block in the docs is an excerpt of
//	                              a Go file under examples/ or docs/samples/,
//	                              which the build and the tests compile and run
//	docscheck packages            every exported framework package is named, by
//	                              its import path, on some page
//	docscheck pages               the required documentation pages and navigation groups
//	docscheck links <site>        every internal link and anchor of the built
//	                              site resolves, and the search index is there
//	docscheck walkthrough         run the shell blocks of the installation page
//	                              in an empty directory, against this checkout
//	                              served as a Go module
//
// Run from the repository root. Each command prints what is wrong and exits 1,
// or exits 0.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

const (
	content = "docs/content"
	module  = "github.com/gocake-dev/gocake"
)

var failures []string

func failf(format string, args ...any) { failures = append(failures, fmt.Sprintf(format, args...)) }

func finish(what string, counted int) {
	if len(failures) == 0 {
		fmt.Printf("docscheck %s: ok (%d checked)\n", what, counted)
		return
	}
	fmt.Printf("docscheck %s: %d problems (%d checked)\n", what, len(failures), counted)
	for i, f := range failures {
		if i == 40 {
			fmt.Printf("  ... and %d more\n", len(failures)-40)
			break
		}
		fmt.Println("  " + f)
	}
	os.Exit(1)
}

func markdownFiles() []string {
	var out []string
	_ = filepath.WalkDir(content, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".md") {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	if len(out) == 0 {
		failf("%s has no Markdown pages yet", content)
	}
	return out
}

type block struct {
	file  string
	line  int
	lang  string
	note  string // the "<!-- docscheck: ... -->" comment above the block, if any
	lines []string
}

var (
	fence    = regexp.MustCompile("^\\s*```+\\s*([A-Za-z0-9_+-]*)")
	noteLine = regexp.MustCompile(`<!--\s*docscheck:\s*([a-z]+)\s*-->`)
)

func blocks(file string) []block {
	data, err := os.ReadFile(file)
	if err != nil {
		failf("%v", err)
		return nil
	}
	var out []block
	var cur *block
	note := ""
	for n, line := range strings.Split(string(data), "\n") {
		if m := fence.FindStringSubmatch(line); m != nil {
			if cur == nil {
				cur = &block{file: file, line: n + 1, lang: strings.ToLower(m[1]), note: note}
			} else {
				out = append(out, *cur)
				cur = nil
			}
			note = ""
			continue
		}
		if cur != nil {
			cur.lines = append(cur.lines, line)
			continue
		}
		if m := noteLine.FindStringSubmatch(line); m != nil {
			note = m[1]
		} else if strings.TrimSpace(line) != "" {
			note = ""
		}
	}
	return out
}

func normalise(lines []string) []string {
	var out []string
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func checkSamples() {
	type source struct {
		path string
		text string
	}
	var sources []source
	for _, root := range []string{"examples", "docs/samples"} {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".go") {
				if data, err := os.ReadFile(p); err == nil {
					sources = append(sources, source{p, "\n" + strings.Join(normalise(strings.Split(string(data), "\n")), "\n") + "\n"})
				}
			}
			return nil
		})
	}
	n := 0
	for _, file := range markdownFiles() {
		for _, b := range blocks(file) {
			if b.lang != "go" && b.lang != "golang" {
				continue
			}
			n++
			want := normalise(b.lines)
			if len(want) == 0 {
				failf("%s:%d: empty Go sample", file, b.line)
				continue
			}
			needle := "\n" + strings.Join(want, "\n") + "\n"
			found := false
			for _, s := range sources {
				if strings.Contains(s.text, needle) {
					found = true
					break
				}
			}
			if !found {
				failf("%s:%d: this Go sample is not an excerpt of any file under examples/ or docs/samples/ (first line: %s)", file, b.line, want[0])
			}
		}
	}
	if n == 0 {
		failf("the documentation has no Go samples")
	}
	finish("samples", n)
}

func checkPackages() {
	out, err := exec.Command("go", "list", "./...").Output()
	if err != nil {
		failf("go list ./...: %v", err)
		finish("packages", 0)
	}
	var all bytes.Buffer
	for _, file := range markdownFiles() {
		data, _ := os.ReadFile(file)
		all.Write(data)
	}
	text := all.String()
	n := 0
	for _, imp := range strings.Fields(string(out)) {
		rel := strings.TrimPrefix(strings.TrimPrefix(imp, module), "/")
		if rel == "" || strings.HasPrefix(rel, "examples") || strings.HasPrefix(rel, "docs") ||
			strings.Contains("/"+rel+"/", "/internal/") || strings.HasSuffix(rel, "/cmd") || strings.Contains(rel, "/cmd/") {
			continue
		}
		n++
		if !regexp.MustCompile(regexp.QuoteMeta(imp) + `([^A-Za-z0-9_/-]|$)`).MatchString(text) {
			failf("no page names the package %s (write its import path on the page that documents it)", imp)
		}
	}
	finish("packages", n)
}

func checkPages() {
	files := markdownFiles()
	have := func(name string) bool {
		for _, f := range files {
			base := strings.TrimSuffix(filepath.Base(f), ".md")
			if base == "_index" || base == "index" {
				base = filepath.Base(filepath.Dir(f))
			}
			if base == name {
				return true
			}
		}
		return false
	}
	required := []string{"installation", "quickstart", "tutorial", "scaffolding", "coming-from-cakephp", "not-ported"}
	for _, name := range required {
		if !have(name) {
			failf("the documentation needs a page named %q under %s", name, content)
		}
	}
	finish("pages", len(required))
}

var (
	attrRef  = regexp.MustCompile(`(?i)\s(?:href|src)\s*=\s*"([^"]*)"`)
	idAttr   = regexp.MustCompile(`(?i)\s(?:id|name)\s*=\s*"([^"]+)"`)
	navGroup = []string{"Getting Started", "Architecture", "The Basics", "Digging Deeper", "Security", "Database", "ORM", "Testing"}
)

func checkLinks(site string) {
	pages := map[string]string{}
	_ = filepath.WalkDir(site, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".html") {
			data, _ := os.ReadFile(p)
			pages[p] = string(data)
		}
		return nil
	})
	if len(pages) == 0 {
		failf("the built site in %s has no HTML pages", site)
		finish("links", 0)
	}
	ids := map[string]map[string]bool{}
	for p, html := range pages {
		ids[p] = map[string]bool{}
		for _, m := range idAttr.FindAllStringSubmatch(html, -1) {
			ids[p][m[1]] = true
		}
	}
	resolve := func(from, target string) string {
		var file string
		if strings.HasPrefix(target, "/") {
			file = filepath.Join(site, filepath.FromSlash(target))
		} else {
			file = filepath.Join(filepath.Dir(from), filepath.FromSlash(target))
		}
		if st, err := os.Stat(file); err == nil && st.IsDir() {
			file = filepath.Join(file, "index.html")
		}
		return file
	}
	n := 0
	for p, html := range pages {
		for _, m := range attrRef.FindAllStringSubmatch(html, -1) {
			ref := strings.TrimSpace(m[1])
			if ref == "" || strings.Contains(ref, "://") || strings.HasPrefix(ref, "//") || strings.HasPrefix(ref, "mailto:") ||
				strings.HasPrefix(ref, "data:") || strings.HasPrefix(ref, "javascript:") {
				continue
			}
			n++
			target, anchor, _ := strings.Cut(ref, "#")
			target, _, _ = strings.Cut(target, "?")
			file := p
			if target != "" {
				file = resolve(p, target)
				if _, err := os.Stat(file); err != nil {
					failf("%s: broken link %q", strings.TrimPrefix(p, site), ref)
					continue
				}
			}
			if anchor != "" && strings.HasSuffix(file, ".html") {
				if set, ok := ids[file]; ok && !set[anchor] {
					failf("%s: link %q points at an anchor that does not exist", strings.TrimPrefix(p, site), ref)
				}
			}
		}
	}

	home := pages[filepath.Join(site, "index.html")]
	if home == "" {
		failf("the site has no index.html")
	}
	for _, g := range navGroup {
		if !strings.Contains(home, g) {
			failf("the navigation should have the group %q", g)
		}
	}
	// search-index.json: a JSON array with one entry per page, each with at
	// least "title" and "url"; the search box reads it in the browser.
	var index []map[string]any
	data, err := os.ReadFile(filepath.Join(site, "search-index.json"))
	if err != nil || json.Unmarshal(data, &index) != nil {
		failf("the site should publish /search-index.json, a JSON array with an entry per page")
	} else {
		for _, e := range index {
			if e["title"] == nil || e["url"] == nil {
				failf("every entry of search-index.json needs \"title\" and \"url\"")
				break
			}
		}
		if len(index)*10 < len(pages)*8 {
			failf("search-index.json has %d entries for %d pages", len(index), len(pages))
		}
	}
	themed := false
	_ = filepath.WalkDir(site, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (strings.HasSuffix(p, ".css") || strings.HasSuffix(p, ".html")) {
			if data, _ := os.ReadFile(p); bytes.Contains(data, []byte("prefers-color-scheme")) {
				themed = true
			}
		}
		return nil
	})
	if !themed {
		failf("the site should follow the reader's light or dark preference (prefers-color-scheme) and let them switch")
	}
	finish("links", n)
}

// buildProxy serves this checkout as a version of the module through a
// file:// GOPROXY, so that `go get` in the walkthrough resolves without the
// module ever having been published.
func buildProxy(dir string) (version string, err error) {
	version = fmt.Sprintf("v0.1.%d", time.Now().Unix())
	base := filepath.Join(dir, filepath.FromSlash(module), "@v")
	if err = os.MkdirAll(base, 0o755); err != nil {
		return
	}
	gomod, err := os.ReadFile("go.mod")
	if err != nil {
		return
	}
	out, err := exec.Command("git", "ls-files", "-co", "--exclude-standard").Output()
	if err != nil {
		return
	}
	nested := map[string]bool{}
	files := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, f := range files {
		if path.Base(f) == "go.mod" && f != "go.mod" {
			nested[path.Dir(f)+"/"] = true
		}
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
files:
	for _, f := range files {
		for prefix := range nested {
			if strings.HasPrefix(f, prefix) {
				continue files
			}
		}
		data, rerr := os.ReadFile(f)
		if rerr != nil {
			continue
		}
		w, werr := zw.Create(module + "@" + version + "/" + f)
		if werr != nil {
			return version, werr
		}
		_, _ = w.Write(data)
	}
	if err = zw.Close(); err != nil {
		return
	}
	info := fmt.Sprintf(`{"Version":%q,"Time":%q}`, version, time.Now().UTC().Format(time.RFC3339))
	for name, data := range map[string][]byte{
		"list": []byte(version + "\n"), version + ".info": []byte(info), version + ".mod": gomod, version + ".zip": buf.Bytes(),
	} {
		if err = os.WriteFile(filepath.Join(base, name), data, 0o644); err != nil {
			return
		}
	}
	return
}

func checkWalkthrough() {
	var page string
	for _, f := range markdownFiles() {
		if strings.TrimSuffix(filepath.Base(f), ".md") == "installation" || filepath.Base(filepath.Dir(f)) == "installation" {
			page = f
			break
		}
	}
	if page == "" {
		failf("there is no installation page to walk through")
		finish("walkthrough", 0)
	}
	var script strings.Builder
	script.WriteString("set -euo pipefail\n")
	n := 0
	for _, b := range blocks(page) {
		if b.lang != "shell" && b.lang != "bash" && b.lang != "sh" {
			continue
		}
		body := strings.Join(b.lines, "\n")
		switch b.note {
		case "skip":
			continue
		case "background":
			// A long-running command, such as the server: start it, give it a
			// moment, and carry on. It is stopped when the walkthrough ends.
			fmt.Fprintf(&script, "echo '--- %s:%d (background)'\n( %s\n) &\nsleep 4\n", page, b.line, body)
		default:
			fmt.Fprintf(&script, "echo '--- %s:%d'\n%s\n", page, b.line, body)
		}
		n++
	}
	if n == 0 {
		failf("%s has no shell blocks to run", page)
		finish("walkthrough", 0)
	}

	tmp, err := os.MkdirTemp("", "gocake-walkthrough-")
	if err != nil {
		failf("%v", err)
		finish("walkthrough", n)
	}
	defer os.RemoveAll(tmp)
	proxyDir, workDir := filepath.Join(tmp, "proxy"), filepath.Join(tmp, "work")
	_ = os.MkdirAll(workDir, 0o755)
	if _, err := buildProxy(proxyDir); err != nil {
		failf("cannot package the checkout as a module: %v", err)
		finish("walkthrough", n)
	}
	upstream := os.Getenv("GOPROXY")
	if upstream == "" {
		upstream = "https://proxy.golang.org"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", script.String())
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(),
		"GOPROXY=file://"+proxyDir+","+upstream,
		"GONOSUMDB="+module, "GONOSUMCHECK=1", "GOFLAGS=-modcacherw",
		"HOME="+workDir, "TMPDIR="+tmp,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	out, err := cmd.CombinedOutput()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
	if err != nil {
		lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
		if len(lines) > 40 {
			lines = lines[len(lines)-40:]
		}
		failf("the installation walkthrough failed (%v). Its last output:\n    %s", err, strings.Join(lines, "\n    "))
	}
	finish("walkthrough", n)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: docscheck samples|packages|pages|links <site>|walkthrough")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "samples":
		checkSamples()
	case "packages":
		checkPackages()
	case "pages":
		checkPages()
	case "links":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: docscheck links <site directory>")
			os.Exit(2)
		}
		checkLinks(os.Args[2])
	case "walkthrough":
		checkWalkthrough()
	default:
		fmt.Fprintf(os.Stderr, "docscheck: unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
}

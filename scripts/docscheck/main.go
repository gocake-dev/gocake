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
//	docscheck llms [outDir] [--check-root] [--write-root]
//	                              generate compiled-sample-backed llms.txt,
//	                              llms-full.txt, and 6 topic slices into outDir
//	                              (default docs/public), enforce budgets, and
//	                              optionally verify/sync root llms.txt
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
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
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

func markdownFilesIn(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(p, ".md") {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil, fmt.Errorf("%s has no Markdown pages yet", dir)
	}
	return out, nil
}

func markdownFiles() []string {
	out, err := markdownFilesIn(content)
	if err != nil {
		failf("%v", err)
		return nil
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
	return blocksFromText(file, string(data))
}

func blocksFromText(name, text string) []block {
	var out []block
	var cur *block
	note := ""
	for n, line := range strings.Split(text, "\n") {
		if m := fence.FindStringSubmatch(line); m != nil {
			if cur == nil {
				cur = &block{file: name, line: n + 1, lang: strings.ToLower(m[1]), note: note}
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

type sampleSource struct {
	path string
	raw  string
	norm string
}

func loadSampleSources(roots ...string) []sampleSource {
	var sources []sampleSource
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".go") {
				if data, rerr := os.ReadFile(p); rerr == nil {
					raw := string(data)
					sources = append(sources, sampleSource{
						path: filepath.ToSlash(p),
						raw:  raw,
						norm: "\n" + strings.Join(normalise(strings.Split(raw, "\n")), "\n") + "\n",
					})
				}
			}
			return nil
		})
	}
	sort.Slice(sources, func(i, j int) bool {
		return sources[i].path < sources[j].path
	})
	return sources
}

func hasSampleExcerpt(sources []sampleSource, lines []string) bool {
	want := normalise(lines)
	if len(want) == 0 {
		return false
	}
	needle := "\n" + strings.Join(want, "\n") + "\n"
	for _, s := range sources {
		if strings.Contains(s.norm, needle) {
			return true
		}
	}
	return false
}

func checkSamples() {
	sources := loadSampleSources("examples", "docs/samples")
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
			if !hasSampleExcerpt(sources, b.lines) {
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
	defer func() { _ = os.RemoveAll(tmp) }()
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

const (
	defaultLLMsOutDir = "docs/public"
	maxLLMsTxtChars   = 5500
	maxLLMsTxtTokens  = 1500
)

type llmsOptions struct {
	ContentDir    string
	SampleRoots   []string
	DeviationsDir string
	OutDir        string
	RootIndexPath string
	BaseURL       string
	CheckRoot     bool
	WriteRoot     bool
}

type llmsSliceSpec struct {
	Filename    string
	Title       string
	Description string
	Slugs       []string
}

type llmsReport struct {
	OutDir       string
	FilesWritten int
	IndexChars   int
	IndexTokens  int
	SliceSizes   map[string]int
}

type docPage struct {
	Path        string
	Slug        string
	Title       string
	LinkTitle   string
	Group       string
	Weight      int
	Description string
	Rendered    string
}

var llmsTopicSlices = []llmsSliceSpec{
	{
		Filename:    "llms-scaffold.txt",
		Title:       "GoCake — Scaffolding, Routing, Controllers & Views",
		Description: "`gocake new`, `*scaffold.Scaffold[E]`, `cake bake`, routing, forms, validation, templates.",
		Slugs:       []string{"installation", "scaffolding", "controllers", "routing", "views", "front-end", "forms", "validation"},
	},
	{
		Filename:    "llms-orm.txt",
		Title:       "GoCake — Database, ORM & Migrations",
		Description: "`*orm.Table[E]`, `*orm.Query[E]`, associations, behaviors, application rules, query builder, migrations, pagination.",
		Slugs:       []string{"connections", "database-types", "query-builder", "migrations", "entities", "table-locator", "orm-saving", "application-rules", "orm-querying", "orm-associations", "orm-behaviors", "pagination"},
	},
	{
		Filename:    "llms-auth.txt",
		Title:       "GoCake — Auth, Authz & Security",
		Description: "`NewWebProvider`, `NewBearerProvider`, `NewPrefixRouterProvider`, OAuth2+PKCE, `TokenStore`, `FlowService`, policies, CSRF, rate limits.",
		Slugs:       []string{"security", "rate-limiting", "authentication", "authorization", "http"},
	},
	{
		Filename:    "llms-jobs.txt",
		Title:       "GoCake — Background Jobs, Cron & Mailer",
		Description: "Pure-Go DB `jobs.Queue`, `Scheduler`, `RunEmbedded`, `mailer` Resend/SendGrid/Postmark/Memory & `DeliverLater`.",
		Slugs:       []string{"jobs", "mailer"},
	},
	{
		Filename:    "llms-realtime.txt",
		Title:       "GoCake — Realtime SSE & WebSockets",
		Description: "`realtime.Hub`, Memory/Postgres/DBPoll brokers, SSE replay, hardened `coder/websocket` with CSWSH Origin defense.",
		Slugs:       []string{"realtime", "http"},
	},
	{
		Filename:    "llms-deploy.txt",
		Title:       "GoCake — Deployment, CLI & Operations",
		Description: "`cake deploy check/init/run`, Docker/Fly/Railway/Render/systemd, `/healthz` & `/readyz`, `TrustedProxies`, `cake inspect --json`, `cake dev`.",
		Slugs:       []string{"deployment", "console", "http", "configuration", "error-handling", "logging", "testing"},
	},
}

var (
	shortcodeRe   = regexp.MustCompile(`\{\{[<%][\s\S]*?[>%]\}\}`)
	shortcodeTag  = regexp.MustCompile(`\{\{[<%]\s*([A-Za-z0-9_-]+)([\s\S]*?)[>%]\}\}`)
	shortcodeAttr = regexp.MustCompile(`([A-Za-z0-9_-]+)\s*=\s*"([^"]*)"|"([^"]*)"`)
)

func defaultLLMsOptions(outDir string) llmsOptions {
	if outDir == "" {
		outDir = defaultLLMsOutDir
	}
	return llmsOptions{
		ContentDir:    content,
		SampleRoots:   []string{"examples", "docs/samples"},
		DeviationsDir: "docs/assets/deviations",
		OutDir:        outDir,
		RootIndexPath: "llms.txt",
	}
}

func parseLLMsArgs(args []string) (llmsOptions, error) {
	var outDir, baseURL string
	var checkRoot, writeRoot bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--check-root":
			checkRoot = true
		case arg == "--write-root":
			writeRoot = true
		case arg == "--base-url":
			if i+1 >= len(args) {
				return llmsOptions{}, fmt.Errorf("missing value for --base-url")
			}
			i++
			baseURL = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--base-url="):
			baseURL = strings.TrimSpace(strings.TrimPrefix(arg, "--base-url="))
		case strings.HasPrefix(arg, "-"):
			return llmsOptions{}, fmt.Errorf("unknown flag %q", arg)
		default:
			if outDir != "" {
				return llmsOptions{}, fmt.Errorf("unexpected extra argument %q", arg)
			}
			outDir = arg
		}
	}
	opts := defaultLLMsOptions(outDir)
	opts.BaseURL = strings.TrimRight(baseURL, "/")
	opts.CheckRoot = checkRoot
	opts.WriteRoot = writeRoot
	return opts, nil
}

func checkLLMs(args []string) {
	opts, err := parseLLMsArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "usage: docscheck llms [outDir] [--check-root] [--write-root] [--base-url <url>]\n%v\n", err)
		os.Exit(2)
	}
	report, err := generateLLMs(opts)
	if err != nil {
		failf("%v", err)
		finish("llms", report.FilesWritten)
		return
	}
	fmt.Printf("docscheck llms: ok (%d files in %s; llms.txt=%d chars ~%d tokens)\n",
		report.FilesWritten, report.OutDir, report.IndexChars, report.IndexTokens)
}

func generateLLMs(opts llmsOptions) (llmsReport, error) {
	report := llmsReport{
		OutDir:     opts.OutDir,
		SliceSizes: map[string]int{},
	}
	if opts.ContentDir == "" {
		opts.ContentDir = content
	}
	if len(opts.SampleRoots) == 0 {
		opts.SampleRoots = []string{"examples", "docs/samples"}
	}
	if opts.OutDir == "" {
		opts.OutDir = defaultLLMsOutDir
	}

	mdFiles, err := markdownFilesIn(opts.ContentDir)
	if err != nil {
		return report, err
	}
	sources := loadSampleSources(opts.SampleRoots...)
	if len(sources) == 0 {
		return report, fmt.Errorf("no Go sample files found under %v", opts.SampleRoots)
	}

	pagesBySlug := make(map[string]docPage, len(mdFiles))
	allPages := make([]docPage, 0, len(mdFiles))
	for _, p := range mdFiles {
		page, perr := renderDocPage(opts.ContentDir, p, sources, opts.DeviationsDir)
		if perr != nil {
			return report, perr
		}
		if _, dup := pagesBySlug[page.Slug]; dup {
			return report, fmt.Errorf("duplicate documentation slug %q (%s)", page.Slug, p)
		}
		pagesBySlug[page.Slug] = page
		allPages = append(allPages, page)
	}

	orderedPages := orderDocPages(allPages)
	if err := os.MkdirAll(opts.OutDir, 0o750); err != nil {
		return report, fmt.Errorf("create output directory %s: %w", opts.OutDir, err)
	}

	emitted := make(map[string]string, len(llmsTopicSlices)+2)

	// 1. Topic slices
	for _, spec := range llmsTopicSlices {
		var buf strings.Builder
		fmt.Fprintf(&buf, "# %s\n\n> %s\n\n", spec.Title, spec.Description)
		for i, slug := range spec.Slugs {
			page, ok := pagesBySlug[slug]
			if !ok {
				return report, fmt.Errorf("slice %s references missing documentation page %q", spec.Filename, slug)
			}
			if i > 0 {
				buf.WriteString("\n\n---\n\n")
			}
			buf.WriteString(page.Rendered)
		}
		body := strings.TrimSpace(buf.String()) + "\n"
		emitted[spec.Filename] = body
	}

	// 2. llms-full.txt
	var full strings.Builder
	full.WriteString("# GoCake — Full Documentation\n\n> Complete GoCake web and JSON API framework documentation with compiled, verified Go samples.\n\n")
	for i, page := range orderedPages {
		if i > 0 {
			full.WriteString("\n\n---\n\n")
		}
		full.WriteString(page.Rendered)
	}
	emitted["llms-full.txt"] = strings.TrimSpace(full.String()) + "\n"

	// 3. llms.txt
	rootIndexBody := buildLLMsIndex(pagesBySlug, "")
	indexBody := buildLLMsIndex(pagesBySlug, opts.BaseURL)
	emitted["llms.txt"] = indexBody

	// Write all files and validate every invariant.
	expectedNames := expectedLLMsFilenames()
	for _, name := range expectedNames {
		body := emitted[name]
		if err := validateEmittedLLMsFile(name, body); err != nil {
			return report, err
		}
		dest := filepath.Join(opts.OutDir, name)
		if err := os.WriteFile(dest, []byte(body), 0o600); err != nil {
			return report, fmt.Errorf("write %s: %w", dest, err)
		}
		report.FilesWritten++
		report.SliceSizes[name] = len(body)
	}

	if err := validateLLMsIndex(opts.OutDir, emitted["llms.txt"], opts.BaseURL, pagesBySlug); err != nil {
		return report, err
	}
	rootPath := opts.RootIndexPath
	if rootPath == "" {
		rootPath = "llms.txt"
	}
	if opts.WriteRoot {
		if err := os.WriteFile(rootPath, []byte(rootIndexBody), 0o600); err != nil {
			return report, fmt.Errorf("write root %s: %w", rootPath, err)
		}
	}
	if opts.CheckRoot {
		rootBytes, rerr := os.ReadFile(rootPath)
		if rerr != nil {
			return report, fmt.Errorf("read root %s for freshness check: %w (run: go run ./scripts/docscheck/main.go llms --write-root)", rootPath, rerr)
		}
		if !bytes.Equal(rootBytes, []byte(rootIndexBody)) {
			return report, fmt.Errorf("root %s is out of sync with generated %s/llms.txt (run: go run ./scripts/docscheck/main.go llms --write-root)", rootPath, opts.OutDir)
		}
	}
	report.IndexChars = len(emitted["llms.txt"])
	report.IndexTokens = estimateTokens(emitted["llms.txt"])
	return report, nil
}

func expectedLLMsFilenames() []string {
	out := make([]string, 0, len(llmsTopicSlices)+2)
	out = append(out, "llms.txt", "llms-full.txt")
	for _, s := range llmsTopicSlices {
		out = append(out, s.Filename)
	}
	return out
}

func renderDocPage(contentRoot, file string, sources []sampleSource, deviationsDir string) (docPage, error) {
	rawBytes, err := os.ReadFile(file)
	if err != nil {
		return docPage{}, fmt.Errorf("read %s: %w", file, err)
	}
	raw := strings.ReplaceAll(string(rawBytes), "\r\n", "\n")
	meta, body := splitFrontMatter(raw)
	slug := pageSlug(contentRoot, file)

	title := meta.Title
	if title == "" {
		if slug == "_index" {
			title = "Introduction"
		} else {
			title = slug
		}
	}

	resolved, err := resolvePageContent(file, body, sources, deviationsDir)
	if err != nil {
		return docPage{}, err
	}

	// Verify every Go code block in the rendered output comes from compiled samples.
	for _, b := range blocksFromText(file, resolved) {
		if b.lang != "go" && b.lang != "golang" {
			continue
		}
		if b.note == "skip" {
			continue
		}
		if !hasSampleExcerpt(sources, b.lines) {
			return docPage{}, fmt.Errorf("%s:%d: Go sample is not an excerpt of examples/ or docs/samples/", file, b.line)
		}
	}

	var out strings.Builder
	fmt.Fprintf(&out, "# %s\n\n", title)
	if meta.Description != "" {
		fmt.Fprintf(&out, "> %s\n\n", meta.Description)
	}
	out.WriteString(strings.TrimSpace(resolved))
	out.WriteString("\n")

	return docPage{
		Path:        file,
		Slug:        slug,
		Title:       title,
		LinkTitle:   meta.LinkTitle,
		Group:       meta.Group,
		Weight:      meta.Weight,
		Description: meta.Description,
		Rendered:    out.String(),
	}, nil
}

type frontMatter struct {
	Title       string
	LinkTitle   string
	Group       string
	Weight      int
	Description string
}

func splitFrontMatter(raw string) (frontMatter, string) {
	var fm frontMatter
	delim := ""
	var rest string
	switch {
	case strings.HasPrefix(raw, "---\n"):
		delim = "\n---\n"
		rest = strings.TrimPrefix(raw, "---\n")
	case strings.HasPrefix(raw, "+++\n"):
		delim = "\n+++\n"
		rest = strings.TrimPrefix(raw, "+++\n")
	default:
		return fm, raw
	}
	head, body, ok := strings.Cut(rest, delim)
	if !ok {
		return fm, raw
	}
	for _, line := range strings.Split(head, "\n") {
		var k, v string
		if strings.Contains(line, ":") {
			k, v, _ = strings.Cut(line, ":")
		} else if strings.Contains(line, "=") {
			k, v, _ = strings.Cut(line, "=")
		} else {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		switch k {
		case "title":
			fm.Title = v
		case "linkTitle":
			fm.LinkTitle = v
		case "group":
			fm.Group = v
		case "weight":
			if w, err := strconv.Atoi(v); err == nil {
				fm.Weight = w
			}
		case "description":
			fm.Description = v
		}
	}
	return fm, body
}

func pageSlug(contentRoot, file string) string {
	rel, err := filepath.Rel(contentRoot, file)
	if err != nil {
		rel = file
	}
	rel = filepath.ToSlash(rel)
	base := strings.TrimSuffix(rel, ".md")
	if base == "_index" || base == "index" {
		return "_index"
	}
	if strings.HasSuffix(base, "/_index") || strings.HasSuffix(base, "/index") {
		return path.Dir(base)
	}
	return base
}

func resolvePageContent(file, body string, sources []sampleSource, deviationsDir string) (string, error) {
	lines := strings.Split(body, "\n")
	var out []string
	inFence := false
	for _, line := range lines {
		if fence.MatchString(line) {
			inFence = !inFence
			out = append(out, line)
			continue
		}
		if inFence {
			out = append(out, line)
			continue
		}
		if noteLine.MatchString(strings.TrimSpace(line)) {
			continue
		}
		replaced := line
		if shortcodeRe.MatchString(line) {
			var rerr error
			replaced, rerr = replaceLineShortcodes(file, line, sources, deviationsDir)
			if rerr != nil {
				return "", rerr
			}
		}
		out = append(out, replaced)
	}
	return strings.Join(out, "\n"), nil
}

func replaceLineShortcodes(file, line string, sources []sampleSource, deviationsDir string) (string, error) {
	var firstErr error
	replaced := shortcodeTag.ReplaceAllStringFunc(line, func(match string) string {
		if firstErr != nil {
			return match
		}
		sub := shortcodeTag.FindStringSubmatch(match)
		if len(sub) < 3 {
			firstErr = fmt.Errorf("%s: malformed Hugo shortcode %q", file, match)
			return match
		}
		name := strings.ToLower(strings.TrimSpace(sub[1]))
		args := strings.TrimSpace(sub[2])
		switch name {
		case "deviations":
			summary, err := renderDeviationsSummary(deviationsDir)
			if err != nil {
				firstErr = fmt.Errorf("%s: resolve deviations shortcode: %w", file, err)
				return match
			}
			return summary
		case "sample":
			snippet, err := resolveSampleShortcode(args, sources)
			if err != nil {
				firstErr = fmt.Errorf("%s: resolve sample shortcode %q: %w", file, match, err)
				return match
			}
			return snippet
		default:
			firstErr = fmt.Errorf("%s: unsupported Hugo shortcode %q", file, match)
			return match
		}
	})
	if firstErr != nil {
		return "", firstErr
	}
	if strings.Contains(replaced, "{{<") || strings.Contains(replaced, "{{%") {
		return "", fmt.Errorf("%s: unresolved Hugo shortcode fragment in %q", file, line)
	}
	return replaced, nil
}

func renderDeviationsSummary(deviationsDir string) (string, error) {
	if deviationsDir == "" {
		return "Reference test deviations are declared under `docs/assets/deviations/*.tsv`.", nil
	}
	entries, err := os.ReadDir(deviationsDir)
	if err != nil {
		return "", err
	}
	type row struct {
		pkg   string
		file  string
		count int
	}
	var rows []row
	total := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".tsv") {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(deviationsDir, entry.Name()))
		if rerr != nil {
			return "", rerr
		}
		count := 0
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, "\t") && !strings.HasPrefix(line, "\t") {
				count++
			}
		}
		total += count
		rows = append(rows, row{
			pkg:   strings.TrimSuffix(entry.Name(), ".tsv"),
			file:  entry.Name(),
			count: count,
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].pkg < rows[j].pkg })

	var buf strings.Builder
	fmt.Fprintf(&buf, "%d reference test cases across %d packages are declared not to apply (source: `docs/assets/deviations/*.tsv`):\n\n", total, len(rows))
	buf.WriteString("| Package | Declared cases | Source |\n|---|---|---|\n")
	for _, r := range rows {
		fmt.Fprintf(&buf, "| %s | %d | `docs/assets/deviations/%s` |\n", r.pkg, r.count, r.file)
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

func resolveSampleShortcode(rawArgs string, sources []sampleSource) (string, error) {
	attrs := map[string]string{}
	var positional []string
	for _, m := range shortcodeAttr.FindAllStringSubmatch(rawArgs, -1) {
		if m[1] != "" {
			attrs[strings.ToLower(m[1])] = m[2]
		} else if m[3] != "" {
			positional = append(positional, m[3])
		}
	}
	target := attrs["path"]
	if target == "" {
		target = attrs["file"]
	}
	if target == "" && len(positional) > 0 {
		target = positional[0]
	}
	symbol := attrs["symbol"]
	if target != "" && strings.Contains(target, "#") {
		parts := strings.SplitN(target, "#", 2)
		target = parts[0]
		if symbol == "" {
			symbol = parts[1]
		}
	}
	region := attrs["region"]
	if target == "" {
		return "", fmt.Errorf("missing sample file path")
	}
	target = filepath.ToSlash(strings.TrimPrefix(target, "./"))

	var matched *sampleSource
	for i := range sources {
		p := sources[i].path
		if p == target || strings.HasSuffix(p, "/"+target) {
			matched = &sources[i]
			break
		}
	}
	if matched == nil {
		return "", fmt.Errorf("sample file %q not found under examples/ or docs/samples/", target)
	}

	code := strings.TrimSpace(matched.raw)
	switch {
	case region != "":
		extracted, ok := extractSampleRegion(matched.raw, region)
		if !ok {
			return "", fmt.Errorf("region %q not found in %s", region, matched.path)
		}
		code = extracted
	case symbol != "":
		extracted, ok := extractGoSymbol(matched.raw, symbol)
		if !ok {
			return "", fmt.Errorf("symbol %q not found in %s", symbol, matched.path)
		}
		code = extracted
	}
	return "```go\n" + strings.TrimSpace(code) + "\n```", nil
}

func extractSampleRegion(src, region string) (string, bool) {
	startMarker := "// " + region + ":start"
	endMarker := "// " + region + ":end"
	lines := strings.Split(src, "\n")
	var out []string
	capturing := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !capturing && trimmed == startMarker {
			capturing = true
			continue
		}
		if capturing && trimmed == endMarker {
			return strings.Join(out, "\n"), len(out) > 0
		}
		if capturing {
			out = append(out, line)
		}
	}
	return "", false
}

func extractGoSymbol(src, symbol string) (string, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.ParseComments)
	if err != nil {
		return "", false
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Name.Name != symbol {
				continue
			}
			return sliceASTDecl(fset, src, d.Doc, d.Pos(), d.End()), true
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Name.Name == symbol {
						return sliceASTDecl(fset, src, d.Doc, d.Pos(), d.End()), true
					}
				case *ast.ValueSpec:
					for _, id := range s.Names {
						if id.Name == symbol {
							return sliceASTDecl(fset, src, d.Doc, d.Pos(), d.End()), true
						}
					}
				}
			}
		}
	}
	return "", false
}

func sliceASTDecl(fset *token.FileSet, src string, doc *ast.CommentGroup, pos, end token.Pos) string {
	startPos := pos
	if doc != nil && doc.Pos() < startPos {
		startPos = doc.Pos()
	}
	startOff := fset.Position(startPos).Offset
	endOff := fset.Position(end).Offset
	if startOff < 0 || endOff > len(src) || startOff >= endOff {
		return ""
	}
	return strings.TrimSpace(src[startOff:endOff])
}

func orderDocPages(pages []docPage) []docPage {
	groupRank := make(map[string]int, len(navGroup))
	for i, g := range navGroup {
		groupRank[g] = i + 1
	}
	sorted := append([]docPage(nil), pages...)
	sort.Slice(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if a.Slug == "_index" {
			return true
		}
		if b.Slug == "_index" {
			return false
		}
		ga, gb := groupRank[a.Group], groupRank[b.Group]
		if ga == 0 {
			ga = len(navGroup) + 1
		}
		if gb == 0 {
			gb = len(navGroup) + 1
		}
		if ga != gb {
			return ga < gb
		}
		if a.Weight != b.Weight {
			return a.Weight < b.Weight
		}
		return a.Title < b.Title
	})
	return sorted
}

func buildLLMsIndex(pages map[string]docPage, baseURL string) string {
	prefix := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	fullURL := func(path string) string {
		return prefix + path
	}

	var buf strings.Builder
	buf.WriteString("# GoCake\n\n")
	buf.WriteString("> Batteries-included, convention-over-configuration web and JSON REST API framework for Go (CakePHP 5 port). Generic ORM (`*orm.Table[E]`), declarative `*scaffold.Scaffold[E]` HTML/JSON CRUD, split Web+Bearer auth & OAuth2+PKCE, pure-Go DB-backed `jobs` & cron, `mailer` HTTP transports, `realtime` SSE/WebSockets, and zero-lock-in `deploy`.\n\n")

	buf.WriteString("## Topic Slices\n\n")
	buf.WriteString("The slices are on the documentation site (https://gocake-dev.github.io/gocake/), not in the Go module. Offline, `go run ./cmd/cake capabilities show <topic>` covers `scaffold`, `orm`, `auth`, `migrations`, `client`, `jobs` and `errors`; realtime and deployment are on the site only.\n\n")
	fmt.Fprintf(&buf, "Load only the topic slice matching your task instead of `%s`:\n\n", fullURL("/llms-full.txt"))
	for _, spec := range llmsTopicSlices {
		fmt.Fprintf(&buf, "- [%s](%s): %s\n", strings.TrimPrefix(spec.Title, "GoCake — "), fullURL("/"+spec.Filename), spec.Description)
	}
	fmt.Fprintf(&buf, "- [Full Documentation](%s): complete GoCake guide concatenation with compiled Go samples.\n\n", fullURL("/llms-full.txt"))

	buf.WriteString("## Core Guides\n\n")
	coreSlugs := []string{
		"_index",
		"installation",
		"quickstart",
		"scaffolding",
		"routing",
		"http",
		"console",
		"orm-saving",
		"orm-querying",
		"migrations",
		"authentication",
		"authorization",
		"jobs",
		"mailer",
		"realtime",
		"deployment",
	}
	for _, slug := range coreSlugs {
		p, ok := pages[slug]
		if !ok {
			continue
		}
		link := fullURL("/" + slug + "/")
		if slug == "_index" {
			link = fullURL("/")
		}
		label := p.Title
		if slug == "_index" {
			label = "Introduction"
		}
		desc := truncateSummary(p.Description, 90)
		if desc != "" {
			fmt.Fprintf(&buf, "- [%s](%s): %s\n", label, link, desc)
		} else {
			fmt.Fprintf(&buf, "- [%s](%s)\n", label, link)
		}
	}

	buf.WriteString("\n## Agent Skill\n\n")
	buf.WriteString("- Official skill: `skills/gocake/SKILL.md` (`github.com/gocake-dev/gocake`)\n")
	buf.WriteString("- Discovery first: run `go run ./cmd/cake inspect --resource <Name>` for one resource, `go run ./cmd/cake capabilities show <topic>` for the framework API of the installed version, and `go run ./cmd/cake inspect --json` (or `--summary`) for the whole application; scaffold new apps with `gocake new <app>`, run isolated hot-reload with `cake dev`, and verify production readiness with `cake deploy check --strict`.\n")
	return buf.String()
}

func truncateSummary(s string, maxLen int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if len(s) <= maxLen {
		return s
	}
	cut := s[:maxLen]
	if idx := strings.LastIndexAny(cut, " ,;"); idx > maxLen/2 {
		cut = cut[:idx]
	}
	return strings.TrimRight(cut, " ,;:-") + "..."
}

func validateEmittedLLMsFile(name, body string) error {
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("%s is empty", name)
	}
	if strings.Contains(body, "{{<") || strings.Contains(body, "{{%") {
		return fmt.Errorf("%s contains unresolved Hugo shortcode syntax", name)
	}
	return nil
}

func validateLLMsIndex(outDir, indexBody, baseURL string, pages map[string]docPage) error {
	if len(indexBody) > maxLLMsTxtChars {
		return fmt.Errorf("llms.txt exceeds %d chars (%d chars)", maxLLMsTxtChars, len(indexBody))
	}
	tokens := estimateTokens(indexBody)
	if tokens >= maxLLMsTxtTokens {
		return fmt.Errorf("llms.txt exceeds %d-token budget (estimated %d tokens)", maxLLMsTxtTokens, tokens)
	}
	prefix := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	requiredPaths := []string{"/llms-full.txt"}
	for _, s := range llmsTopicSlices {
		requiredPaths = append(requiredPaths, "/"+s.Filename)
	}
	for _, relPath := range requiredPaths {
		link := prefix + relPath
		if !strings.Contains(indexBody, "("+link+")") {
			return fmt.Errorf("llms.txt is missing link to %s", link)
		}
		targetFile := filepath.Join(outDir, strings.TrimPrefix(relPath, "/"))
		info, err := os.Stat(targetFile)
		if err != nil || info.Size() == 0 {
			return fmt.Errorf("llms.txt target %s does not exist or is empty", targetFile)
		}
	}
	mdLinkRe := regexp.MustCompile(`\]\(([^)]+)\)`)
	for _, m := range mdLinkRe.FindAllStringSubmatch(indexBody, -1) {
		target := m[1]
		if prefix != "" {
			if !strings.HasPrefix(target, prefix+"/") {
				continue
			}
			target = strings.TrimPrefix(target, prefix)
		} else if !strings.HasPrefix(target, "/") {
			continue
		}
		if strings.HasSuffix(target, ".txt") {
			continue
		}
		slug := strings.Trim(target, "/")
		if slug == "" {
			slug = "_index"
		}
		if _, ok := pages[slug]; !ok {
			return fmt.Errorf("llms.txt links to unknown guide %q", target)
		}
	}
	return nil
}

// estimateTokens computes a conservative upper-bound token estimate for
// Markdown text with URLs and code identifiers.
func estimateTokens(text string) int {
	charBound := (len(text)*10 + 34) / 35 // ceil(len / 3.5)
	units := 0
	inWord := false
	for _, r := range text {
		if unicode.IsSpace(r) {
			inWord = false
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			if !inWord {
				units++
				inWord = true
			}
			continue
		}
		inWord = false
		units++
	}
	if charBound > units {
		return charBound
	}
	return units
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: docscheck samples|packages|pages|links <site>|llms [outDir] [--check-root] [--write-root]|walkthrough")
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
	case "llms":
		checkLLMs(os.Args[2:])
	case "walkthrough":
		checkWalkthrough()
	default:
		fmt.Fprintf(os.Stderr, "docscheck: unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
}

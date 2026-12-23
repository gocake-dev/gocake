package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/internal/testdb"
)

// guideBlock is a Go block of the API guide: the file its heading names and
// its code. A block that starts with a package clause is a whole new file;
// any other is an insertion into a file the application already has.
type guideBlock struct{ path, code string }

var guideHeading = regexp.MustCompile("^\\*\\*`([^`]+)`\\*\\*")

// guideBlocks returns the Go blocks of guide under the last file named above
// each.
func guideBlocks(t *testing.T, guide string) []guideBlock {
	t.Helper()
	var blocks []guideBlock
	path, code, in := "", "", false
	for line := range strings.Lines(guide) {
		switch {
		case in && strings.HasPrefix(line, "```"):
			if path == "" {
				t.Fatalf("a Go block names no file:\n%s", code)
			}
			blocks, code, in = append(blocks, guideBlock{path, code}), "", false
		case in:
			code += line
		case strings.HasPrefix(line, "```go"):
			in = true
		case strings.HasPrefix(line, "## "):
			path = ""
		default:
			if m := guideHeading.FindStringSubmatch(line); m != nil {
				path = m[1]
			}
		}
	}
	return blocks
}

func (b guideBlock) newFile() bool { return strings.HasPrefix(b.code, "package ") }

// newGuideApp generates an API application that builds offline against this
// checkout and returns its directory and its AGENTS.md.
func newGuideApp(t *testing.T) (dir, guide string) {
	t.Helper()
	t.Setenv(goCakeVersionEnv, "")
	dir = filepath.Join(t.TempDir(), "guideapp")
	var out, errOut bytes.Buffer
	if code := run([]string{"gocake", "new", "--api", dir}, &out, &errOut); code != 0 {
		t.Fatalf("gocake new --api: code=%d err=%s", code, errOut.String())
	}
	useCheckout(t, dir)
	return dir, readGuideFile(t, dir, "AGENTS.md")
}

func readGuideFile(t *testing.T, dir, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func writeGuideFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// insertBefore puts code in front of the one occurrence of anchor in the file.
func insertBefore(t *testing.T, dir, rel, anchor, code string) {
	t.Helper()
	src := readGuideFile(t, dir, rel)
	if strings.Count(src, anchor) != 1 {
		t.Fatalf("%s: want %q exactly once:\n%s", rel, anchor, src)
	}
	writeGuideFile(t, dir, rel, strings.Replace(src, anchor, code+anchor, 1))
}

// applyGuide follows the guide: it writes every new file and makes every
// insertion as printed.
func applyGuide(t *testing.T, dir, guide string) {
	t.Helper()
	inserts := map[string][]string{}
	for _, b := range guideBlocks(t, guide) {
		if !b.newFile() {
			inserts[b.path] = append(inserts[b.path], b.code)
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(b.path))); err == nil {
			t.Fatalf("the guide creates %s, which the application already has", b.path)
		}
		writeGuideFile(t, dir, b.path, b.code)
	}
	if len(inserts) != 3 || len(inserts["migrations/migrations.go"]) != 1 || len(inserts["config/routes.go"]) != 1 || len(inserts["application.go"]) != 2 {
		t.Fatalf("unexpected insertions: %v", inserts)
	}

	const authImport = "\t\"github.com/gocake-dev/gocake/authentication\"\n"
	src := readGuideFile(t, dir, "migrations/migrations.go")
	src = strings.Replace(src, "&CreateItems{})\n", "&CreateItems{}).\n"+inserts["migrations/migrations.go"][0], 1)
	src = strings.Replace(src, "import \"github.com/gocake-dev/gocake/migrations\"\n", "import (\n"+authImport+"\t\"github.com/gocake-dev/gocake/migrations\"\n)\n", 1)
	writeGuideFile(t, dir, "migrations/migrations.go", src)

	insertBefore(t, dir, "config/routes.go", "\t})\n}", inserts["config/routes.go"][0])

	const app = "application.go"
	insertBefore(t, dir, app, "\n\treturn &Application{\n", inserts[app][0])
	insertBefore(t, dir, app, "\t)\n}\n\n// Handle dispatches", inserts[app][1])
	insertBefore(t, dir, app, "\tdebug       bool\n}", "\tauth        *authentication.JWTFlow[model.User]\n")
	insertBefore(t, dir, app, "\t\tdebug:       debug,\n", "\t\tauth:        auth,\n")
	insertBefore(t, dir, app, "\t\"github.com/gocake-dev/gocake/cakeerror\"\n", authImport)
}

// goIn runs the go command in dir, offline, and returns its output.
func goIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// The guide's examples, copied as printed into a new application, are
// formatted, vet and pass their own tests, and the application behaves as the
// guide's rules say, on the three databases.
func TestAPIGuideExamplesPass(t *testing.T) {
	dir, guide := newGuideApp(t)
	applyGuide(t, dir, guide)
	if out, err := exec.Command("gofmt", "-l", dir).CombinedOutput(); err != nil || len(out) > 0 {
		t.Errorf("gofmt -l: %v\n%s", err, out)
	}
	goIn(t, dir, "vet", "./...")
	rules, err := os.ReadFile(filepath.Join("testdata", "guide_rules_test.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	writeGuideFile(t, dir, "zz_rules_test.go", string(rules))
	goIn(t, dir, "test", "-count=1", "-skip", "^TestGuideWithoutStrictJSON$", "./...")

	// "Without StrictJSON they are ignored, never stored."
	rooms := readGuideFile(t, dir, "controller/rooms_controller.go")
	writeGuideFile(t, dir, "controller/rooms_controller.go", strings.Replace(rooms, "\ts.StrictJSON = true\n", "", 1))
	goIn(t, dir, "test", "-count=1", "-run", "^TestGuideWithoutStrictJSON$", ".")
	writeGuideFile(t, dir, "controller/rooms_controller.go", rooms)

	handler := readGuideFile(t, dir, "testhandler_test.go")
	const sqlite = `"sqlite:///"+filepath.Join(t.TempDir(), "test.sqlite")`
	if strings.Count(handler, sqlite) != 1 {
		t.Fatalf("testhandler_test.go does not set %s", sqlite)
	}
	writeGuideFile(t, dir, "testhandler_test.go", strings.NewReplacer(
		sqlite, `os.Getenv("GUIDE_DSN")`, "\t\"path/filepath\"\n", "", "\t\"net/http\"\n", "\t\"net/http\"\n\t\"os\"\n",
	).Replace(handler))
	// Built once; each run is its own process on its own empty database.
	bin := filepath.Join(dir, "guide.test")
	goIn(t, dir, "test", "-c", "-o", bin, ".")
	for _, kind := range []string{"mysql", "postgres"} {
		for _, name := range []string{"TestRooms", "TestToolsBelongToATeam", "TestGuideRules", "TestGuideSecurity", "TestGuideRegisterRace", "TestGuideRegisterConflict"} {
			t.Run(kind+"/"+name, func(t *testing.T) {
				t.Parallel()
				cmd := exec.Command(bin, "-test.v", "-test.run", "^"+name+"$")
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "GUIDE_DSN="+testdb.New(t, kind))
				if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS: "+name) {
					t.Errorf("%v\n%s", err, out)
				}
			})
		}
	}
}

var (
	guideCode = regexp.MustCompile("`([^`\n]+)`")
	guideFile = regexp.MustCompile(`^[\w.-]+(?:/[\w.-]+)*(?:\.(?:go|md|txt|json|mod|sum|html)|/)$`)
	llmsFeed  = regexp.MustCompile(`llms-[a-z<]+`)
)

// Every file the guides cite exists in a new application or is created by the
// guide, and none is a documentation feed the module does not ship.
func TestAgentGuidesCiteOnlyExistingFiles(t *testing.T) {
	for _, api := range []bool{false, true} {
		t.Setenv(goCakeVersionEnv, "")
		dir := filepath.Join(t.TempDir(), "citeapp")
		args := []string{"gocake", "new", dir}
		if api {
			args = append(args, "--api")
		}
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 0 {
			t.Fatalf("%v: %s", args, errOut.String())
		}
		guide := readGuideFile(t, dir, "AGENTS.md")
		if feed := llmsFeed.FindString(guide); feed != "" {
			t.Errorf("api=%v: AGENTS.md sends the reader to %s*, which the module does not ship", api, feed)
		}
		created := map[string]bool{}
		if api {
			for _, b := range guideBlocks(t, guide) {
				created[b.path] = created[b.path] || b.newFile()
			}
		}
		cited := 0
		for _, m := range guideCode.FindAllStringSubmatch(guide, -1) {
			rel := m[1]
			if !guideFile.MatchString(rel) || created[rel] || rel == "tmp/" || strings.HasPrefix(rel, "tmp/") {
				continue
			}
			cited++
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
				// A file of the framework module is cited with the module's name.
				if _, ferr := os.Stat(filepath.Join("..", "..", filepath.FromSlash(rel))); ferr != nil || !strings.Contains(guide, rel+"` in `github.com/gocake-dev/gocake`") {
					t.Errorf("api=%v: AGENTS.md cites %s, which a new application does not have", api, rel)
				}
			}
		}
		if cited < 4 {
			t.Errorf("api=%v: only %d cited files were recognized", api, cited)
		}
	}
}

// maxAPIGuideBytes keeps the guide under 10,000 tokens: code like it measures
// between 2.09 and 2.35 bytes per token.
const maxAPIGuideBytes = 20000

func TestAPIGuideSizeAndContent(t *testing.T) {
	raw, err := templateFS.ReadFile("templates/AGENTS_api.md.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	// As generated for a module path of common length.
	guide := strings.NewReplacer("[[.AppName]]", "reservations-api", "[[.Module]]", "github.com/acme/reservations-api").Replace(string(raw))
	if len(guide) > maxAPIGuideBytes {
		t.Errorf("the API guide is %d bytes, over %d", len(guide), maxAPIGuideBytes)
	}
	if first := strings.Index(guide, "\n## "); !strings.HasPrefix(guide[first+1:], "## Start here") {
		t.Error("Start here must be the first section")
	}
	for _, want := range []string{
		"do not search the framework source", "capabilities show client", "inspect --openapi",
		"s.Writes", "s.Authorize", "read-only", "ScopeQuery", "LoadAuthorized", "orm.WriteZero", "IsUnique",
		"validation.Rule", "paging.Settings",
		// The warnings beside what weakens the secure defaults.
		"only for a local demo or a spec that wants anonymous writes", "Never use it to silence a 403", "require an invitation", "Import `authentication`",
		"orm.TimestampBehavior", "NewJWTFlow",
	} {
		if !strings.Contains(guide, want) {
			t.Errorf("the API guide misses %q", want)
		}
	}
	// The examples keep the secure default: writes are authorized, not public.
	for _, b := range guideBlocks(t, guide) {
		if strings.Contains(b.code, "AllowPublicWrites") {
			t.Errorf("%s enables public writes", b.path)
		}
	}
	// Agents are benchmarked on these resources; the guide must not hold
	// their solution.
	for _, taken := range []string{"/projects", "/notes", "budget_cents", "org_id", "webhook_url"} {
		if strings.Contains(strings.ToLower(guide), taken) {
			t.Errorf("the API guide uses the benchmark's %q", taken)
		}
	}
}

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/realtime"
)

// generatedAppMigration stands in for the CreateItems migration `gocake new`
// writes into a new application.
type generatedAppMigration struct{ migrations.BaseMigration }

func (m *generatedAppMigration) Change(context.Context) error { return nil }

// generatedMigrationVersion reads the version the scaffolded
// migrations/migrations.go registers CreateItems under.
func generatedMigrationVersion(t *testing.T) int64 {
	t.Helper()
	raw, err := templateFS.ReadFile("templates/migrations_migrations.go.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	matches := regexp.MustCompile(`Add\((\d{14}),`).FindAllSubmatch(raw, -1)
	if len(matches) != 1 {
		t.Fatalf("want exactly one Add(<version>, ...) in migrations_migrations.go.tmpl, got %d", len(matches))
	}
	version, err := strconv.ParseInt(string(matches[0][1]), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return version
}

// A generated application registers its own migration next to the framework's
// (jobs, realtime, authentication tokens) in one migrations.Source, which
// panics on a duplicate version: the scaffolded version must stay clear of
// every framework-reserved one.
func TestGeneratedMigrationVersionDoesNotCollideWithFrameworkMigrations(t *testing.T) {
	appVersion := generatedMigrationVersion(t)

	reserved := map[string]int64{
		"jobs.MigrationVersion":                jobs.MigrationVersion,
		"jobs.CronLocksMigrationVersion":       jobs.CronLocksMigrationVersion,
		"realtime.MigrationVersion":            realtime.MigrationVersion,
		"authentication.TokenMigrationVersion": authentication.TokenMigrationVersion,
	}
	frameworkCount := len(jobs.Migrations()) + len(realtime.Migrations()) + len(authentication.TokenMigrations())
	if frameworkCount != len(reserved) {
		t.Fatalf("framework ships %d migrations but this test knows %d reserved versions; add the new version constant here", frameworkCount, len(reserved))
	}
	seen := map[int64]string{appVersion: "generated app migration"}
	for name, version := range reserved {
		if other, dup := seen[version]; dup {
			t.Errorf("%s (%d) collides with %s", name, version, other)
		}
		seen[version] = name
	}

	src := migrations.NewSource()
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("registering the generated app migration (%d) with the framework migrations panicked: %v", appVersion, r)
			}
		}()
		src.Add(appVersion, &generatedAppMigration{})
		jobs.RegisterMigrations(src)
		realtime.RegisterMigrations(src)
		authentication.RegisterTokenMigrations(src)
	}()
	if got, want := len(src.Migrations()), frameworkCount+1; got != want {
		t.Fatalf("combined source holds %d migrations, want %d", got, want)
	}

	// The generated filename carries the same version in both project layouts.
	wantDest := fmt.Sprintf("migrations/%d_create_items.go", appVersion)
	for layout, files := range map[string][]fileMapping{"generatedFiles": generatedFiles, "generatedAPIFiles": generatedAPIFiles} {
		found := false
		for _, fm := range files {
			if fm.tmpl == "templates/migrations_create_items.go.tmpl" {
				found = true
				if fm.dest != wantDest {
					t.Errorf("%s: create_items destination = %q, want %q", layout, fm.dest, wantDest)
				}
			}
		}
		if !found {
			t.Errorf("%s: no create_items migration mapping", layout)
		}
	}
}

func TestResolveGoCakeVersion(t *testing.T) {
	cases := []struct {
		name                 string
		flag, env, build     string
		want                 string
		wantErr              bool
		wantErrMentionSource string
	}{
		{name: "unknown build falls back to the release default", build: "unknown", want: defaultGoCakeVersion},
		{name: "empty build falls back", build: "", want: defaultGoCakeVersion},
		{name: "devel build falls back", build: "(devel)", want: defaultGoCakeVersion},
		{name: "dirty build falls back", build: "v0.4.1-0.20261201000000-abcdef123456+dirty", want: defaultGoCakeVersion},
		{name: "released build is kept", build: "v0.5.2", want: "v0.5.2"},
		{name: "pseudo-version build is kept", build: "v0.4.1-0.20261201000000-abcdef123456", want: "v0.4.1-0.20261201000000-abcdef123456"},
		{name: "env overrides build", env: "v0.9.0", build: "v0.5.2", want: "v0.9.0"},
		{name: "flag overrides env and build", flag: "v1.0.0", env: "v0.9.0", build: "v0.5.2", want: "v1.0.0"},
		{name: "explicit v0.0.0 is honoured", flag: "v0.0.0", build: "unknown", want: "v0.0.0"},
		{name: "invalid flag is rejected", flag: "latest", wantErr: true, wantErrMentionSource: "--gocake-version"},
		{name: "invalid env is rejected", env: "0.4.0", wantErr: true, wantErrMentionSource: goCakeVersionEnv},
		{name: "malformed flag is rejected", flag: "v1..2", wantErr: true, wantErrMentionSource: "--gocake-version"},
		{name: "non-canonical flag is rejected", flag: "v1.2", wantErr: true, wantErrMentionSource: "--gocake-version"},
		{name: "mismatched major flag is rejected", flag: "v2.0.0", wantErr: true, wantErrMentionSource: "--gocake-version"},
		{name: "incompatible flag is rejected", flag: "v2.0.0+incompatible", wantErr: true, wantErrMentionSource: "--gocake-version"},
		{name: "build metadata env is rejected", env: "v0.4.0+meta", wantErr: true, wantErrMentionSource: goCakeVersionEnv},
		{name: "malformed env is rejected", env: "v1..2", wantErr: true, wantErrMentionSource: goCakeVersionEnv},
		{name: "mismatched major env is rejected", env: "v2.0.0", wantErr: true, wantErrMentionSource: goCakeVersionEnv},
		{name: "malformed build falls back", build: "v1..2", want: defaultGoCakeVersion},
		{name: "mismatched major build falls back", build: "v5.2.9", want: defaultGoCakeVersion},
		{name: "pre-release flag is kept", flag: "v0.5.0-rc.1", want: "v0.5.0-rc.1"},
	}
	for _, c := range cases {
		got, err := resolveGoCakeVersion(c.flag, c.env, c.build)
		if c.wantErr {
			if err == nil || !strings.Contains(err.Error(), c.wantErrMentionSource) {
				t.Errorf("%s: err = %v, want an error naming %s", c.name, err, c.wantErrMentionSource)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: resolveGoCakeVersion = %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	if defaultGoCakeVersion != "v0.6.0" {
		t.Fatalf("defaultGoCakeVersion = %q, want the v0.6.0 release", defaultGoCakeVersion)
	}
	if !usableModuleVersion(defaultGoCakeVersion) {
		t.Fatalf("defaultGoCakeVersion %q is not a usable module version", defaultGoCakeVersion)
	}
}

// In gocake's own tests core.Version() is unknown, the situation of a
// development checkout: the generated go.mod must still require a real
// release, never the unresolvable v0.0.0.
func TestGocakeNewWritesRequirableGoCakeVersion(t *testing.T) {
	requireLine := func(t *testing.T, args ...string) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "verapp")
		var out, errOut bytes.Buffer
		argv := append(append([]string{"gocake", "new"}, args...), dir)
		if code := run(argv, &out, &errOut); code != 0 {
			t.Fatalf("gocake %v failed: code=%d err=%q", argv[1:], code, errOut.String())
		}
		raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "require github.com/gocake-dev/gocake ") {
				return strings.TrimPrefix(line, "require github.com/gocake-dev/gocake ")
			}
		}
		t.Fatalf("no gocake require line in go.mod:\n%s", raw)
		return ""
	}

	t.Setenv(goCakeVersionEnv, "")
	if got := requireLine(t); got != defaultGoCakeVersion || got == "v0.0.0" {
		t.Errorf("default: go.mod requires gocake %q, want %q", got, defaultGoCakeVersion)
	}
	if got := requireLine(t, "--gocake-version", "v0.4.1"); got != "v0.4.1" {
		t.Errorf("--gocake-version v0.4.1: go.mod requires gocake %q", got)
	}
	if got := requireLine(t, "--api", "--gocake-version=v0.4.2"); got != "v0.4.2" {
		t.Errorf("--gocake-version=v0.4.2: go.mod requires gocake %q", got)
	}

	t.Setenv(goCakeVersionEnv, "v0.6.0")
	if got := requireLine(t); got != "v0.6.0" {
		t.Errorf("%s=v0.6.0: go.mod requires gocake %q", goCakeVersionEnv, got)
	}
	if got := requireLine(t, "--gocake-version", "v0.7.0"); got != "v0.7.0" {
		t.Errorf("flag over env: go.mod requires gocake %q, want v0.7.0", got)
	}

	t.Setenv(goCakeVersionEnv, "")
	for _, bad := range [][]string{{"--gocake-version"}, {"--gocake-version", "latest"}, {"--gocake-version="}} {
		dir := filepath.Join(t.TempDir(), "badapp")
		var out, errOut bytes.Buffer
		argv := append([]string{"gocake", "new", dir}, bad...)
		if code := run(argv, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "gocake-version") {
			t.Errorf("%v: code=%d err=%q, want a --gocake-version error", bad, code, errOut.String())
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%v: target directory was created despite the invalid version", bad)
		}
	}
}

// dirSnapshot maps every path under dir (relative, slash-separated) to its
// content; directories map to "<dir>".
func dirSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	snap := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			snap[filepath.ToSlash(rel)] = "<dir>"
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		snap[filepath.ToSlash(rel)] = string(raw)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func assertSnapshotUnchanged(t *testing.T, label string, before, after map[string]string) {
	t.Helper()
	for path, want := range before {
		got, ok := after[path]
		if !ok {
			t.Errorf("%s: %s was removed", label, path)
		} else if got != want {
			t.Errorf("%s: %s was modified", label, path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("%s: %s was created", label, path)
		}
	}
}

// An invalid version, from the flag or the environment, must fail before
// gocake touches the target: no new directory, and nothing written into an
// existing one even with --force.
func TestGocakeNewInvalidVersionLeavesTargetUntouched(t *testing.T) {
	for _, bad := range []string{"v1..2", "v2.0.0", "not-a-version"} {
		for _, source := range []string{"flag", "env"} {
			label := source + " " + bad
			var versionArgs []string
			wantMention := goCakeVersionEnv
			if source == "flag" {
				t.Setenv(goCakeVersionEnv, "")
				versionArgs = []string{"--gocake-version", bad}
				wantMention = "--gocake-version"
			} else {
				t.Setenv(goCakeVersionEnv, bad)
			}

			// A target that does not exist yet is not created.
			fresh := filepath.Join(t.TempDir(), "freshapp")
			var out, errOut bytes.Buffer
			argv := append([]string{"gocake", "new", fresh}, versionArgs...)
			if code := run(argv, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), wantMention) || !strings.Contains(errOut.String(), bad) {
				t.Errorf("%s: code=%d err=%q, want an error naming %s and %q", label, code, errOut.String(), wantMention, bad)
			}
			if _, err := os.Stat(fresh); !os.IsNotExist(err) {
				t.Errorf("%s: target directory was created despite the invalid version", label)
			}

			// An existing target is left exactly as it was, even with --force.
			existing := filepath.Join(t.TempDir(), "existingapp")
			if err := os.MkdirAll(filepath.Join(existing, "migrations"), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(existing, "go.mod"), []byte("module keepme\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := dirSnapshot(t, existing)
			out.Reset()
			errOut.Reset()
			argv = append([]string{"gocake", "new", "--force", existing}, versionArgs...)
			if code := run(argv, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), wantMention) {
				t.Errorf("%s --force: code=%d err=%q, want an error naming %s", label, code, errOut.String(), wantMention)
			}
			assertSnapshotUnchanged(t, label+" --force", before, dirSnapshot(t, existing))
		}
	}
}

// Earlier releases generated migrations/20260101000000_create_items.go.
// Regenerating over such an application would write the current
// 20260201000000_create_items.go beside it and declare CreateItems twice, so
// --force must refuse and leave the directory alone.
func TestGocakeNewForceRejectsLegacyCreateItemsMigration(t *testing.T) {
	t.Setenv(goCakeVersionEnv, "")
	for _, layout := range [][]string{nil, {"--api"}} {
		dir := filepath.Join(t.TempDir(), "legacyapp")
		if err := os.MkdirAll(filepath.Join(dir, "migrations"), 0o750); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"go.mod":                   "module legacyapp\n",
			"migrations/migrations.go": "package migrations // legacy\n",
			"migrations/" + legacyCreateItemsMigration: "package migrations\n\ntype CreateItems struct{}\n",
		}
		for rel, content := range files {
			if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		before := dirSnapshot(t, dir)

		var out, errOut bytes.Buffer
		argv := append(append([]string{"gocake", "new", "--force"}, layout...), dir)
		code := run(argv, &out, &errOut)
		if code == 0 {
			t.Fatalf("%v: --force over a legacy migration succeeded; stdout=%q", layout, out.String())
		}
		for _, want := range []string{legacyCreateItemsMigration, "20260201000000_create_items.go", "CreateItems", "Remove"} {
			if !strings.Contains(errOut.String(), want) {
				t.Errorf("%v: error %q does not mention %q", layout, errOut.String(), want)
			}
		}
		assertSnapshotUnchanged(t, fmt.Sprint(layout), before, dirSnapshot(t, dir))

		// Once the legacy file is gone, --force regenerates normally.
		if err := os.Remove(filepath.Join(dir, "migrations", legacyCreateItemsMigration)); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		errOut.Reset()
		if code := run(argv, &out, &errOut); code != 0 {
			t.Fatalf("%v: --force after removing the legacy migration failed: %q", layout, errOut.String())
		}
		if _, err := os.Stat(filepath.Join(dir, "migrations", "20260201000000_create_items.go")); err != nil {
			t.Errorf("%v: current migration was not generated: %v", layout, err)
		}
	}
}

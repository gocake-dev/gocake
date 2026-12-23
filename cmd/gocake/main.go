// Command gocake scaffolds new GoCake applications (`gocake new <app-name>`).
//
//	go run github.com/gocake-dev/gocake/cmd/gocake new myapp
package main

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"go/format"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"golang.org/x/mod/module"

	"github.com/gocake-dev/gocake/core"
)

//go:embed templates/*.tmpl
var templateFS embed.FS

// defaultGoCakeVersion is the GoCake release a generated go.mod requires when
// the running binary does not record a usable framework version (a development
// checkout, `go run ./cmd/gocake`, or a build with a replace directive). Bump
// it with every release.
const defaultGoCakeVersion = "v0.5.1"

// goCakeVersionEnv names the environment variable that overrides the GoCake
// version written to a generated go.mod (the --gocake-version flag wins).
const goCakeVersionEnv = "GOCAKE_VERSION"

// legacyCreateItemsMigration is the CreateItems migration file earlier gocake
// releases generated. It declares the same CreateItems type as the current
// migrations/20260201000000_create_items.go, so the two cannot coexist.
const legacyCreateItemsMigration = "20260101000000_create_items.go"

type appTemplateData struct {
	AppName       string
	Module        string
	GoCakeVersion string
}

type fileMapping struct {
	tmpl string
	dest string
}

var generatedFiles = []fileMapping{
	{"templates/go.mod.tmpl", "go.mod"},
	{"templates/gitignore.tmpl", ".gitignore"},
	{"templates/AGENTS.md.tmpl", "AGENTS.md"},
	{"templates/application.go.tmpl", "application.go"},
	{"templates/application_test.go.tmpl", "application_test.go"},
	{"templates/cmd_cake_main.go.tmpl", "cmd/cake/main.go"},
	{"templates/config_routes.go.tmpl", "config/routes.go"},
	{"templates/migrations_migrations.go.tmpl", "migrations/migrations.go"},
	{"templates/migrations_create_items.go.tmpl", "migrations/20260201000000_create_items.go"},
	{"templates/model_item.go.tmpl", "model/item.go"},
	{"templates/controller_home.go.tmpl", "controller/home_controller.go"},
	{"templates/controller_items.go.tmpl", "controller/items_controller.go"},
	{"templates/templates_layout_default.html.tmpl", "templates/layout/default.html"},
	{"templates/templates_home_index.html.tmpl", "templates/Home/index.html"},
	{"templates/webroot_css_style.css.tmpl", "webroot/css/style.css"},
}

var generatedAPIFiles = []fileMapping{
	{"templates/go.mod.tmpl", "go.mod"},
	{"templates/gitignore.tmpl", ".gitignore"},
	{"templates/AGENTS_api.md.tmpl", "AGENTS.md"},
	{"templates/application_api.go.tmpl", "application.go"},
	{"templates/application_api_test.go.tmpl", "application_test.go"},
	{"templates/testhandler_test.go.tmpl", "testhandler_test.go"},
	{"templates/cmd_cake_main.go.tmpl", "cmd/cake/main.go"},
	{"templates/config_routes_api.go.tmpl", "config/routes.go"},
	{"templates/migrations_migrations.go.tmpl", "migrations/migrations.go"},
	{"templates/migrations_create_items.go.tmpl", "migrations/20260201000000_create_items.go"},
	{"templates/model_item.go.tmpl", "model/item.go"},
	{"templates/controller_items_api.go.tmpl", "controller/items_controller.go"},
}

type newOptions struct {
	targetDir string
	module    string
	force     bool
	api       bool
	// gocakeVersion is the explicit --gocake-version override ("" when unset).
	gocakeVersion string
}

func run(argv []string, stdout, stderr io.Writer) int {
	if len(argv) < 2 {
		printUsage(stderr)
		return 2
	}
	switch argv[1] {
	case "help", "--help", "-h":
		printUsage(stdout)
		return 0
	case "version", "--version", "-v":
		_, _ = fmt.Fprintln(stdout, core.Version())
		return 0
	case "new":
		opts, showHelp, err := parseNewArgs(argv[2:])
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "Error: %v\n", err)
			return 1
		}
		if showHelp {
			printNewUsage(stdout)
			return 0
		}
		data, err := generateApp(opts)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "Error: %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "Created GoCake application %q (module %s) in %s\n", data.AppName, data.Module, opts.targetDir)
		_, _ = fmt.Fprintf(stdout, "Next steps:\n  cd %s\n  go mod tidy\n  go run ./cmd/cake dev\n  go run ./cmd/cake inspect --summary\n", opts.targetDir)
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "Unknown command %q\n\n", argv[1])
		printUsage(stderr)
		return 2
	}
}

func parseNewArgs(args []string) (newOptions, bool, error) {
	var opts newOptions
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "-h" || arg == "--help":
			return opts, true, nil
		case arg == "--force" || arg == "-f":
			opts.force = true
		case arg == "--api":
			opts.api = true
		case strings.HasPrefix(arg, "--module="):
			opts.module = strings.TrimPrefix(arg, "--module=")
		case arg == "--module" || arg == "-m":
			if len(args) == 0 {
				return opts, false, fmt.Errorf("%s requires a value", arg)
			}
			opts.module = args[0]
			args = args[1:]
		case strings.HasPrefix(arg, "--gocake-version="):
			opts.gocakeVersion = strings.TrimPrefix(arg, "--gocake-version=")
			if strings.TrimSpace(opts.gocakeVersion) == "" {
				return opts, false, errors.New("--gocake-version requires a value")
			}
		case arg == "--gocake-version":
			if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
				return opts, false, fmt.Errorf("%s requires a value", arg)
			}
			opts.gocakeVersion = args[0]
			args = args[1:]
		case strings.HasPrefix(arg, "-"):
			return opts, false, fmt.Errorf("unknown flag %q", arg)
		default:
			if opts.targetDir != "" {
				return opts, false, fmt.Errorf("unexpected extra argument %q", arg)
			}
			opts.targetDir = arg
		}
	}
	if opts.targetDir == "" {
		return opts, false, errors.New("missing <app-name> argument (usage: gocake new <app-name>)")
	}
	return opts, false, nil
}

func generateApp(opts newOptions) (appTemplateData, error) {
	cleanDir := filepath.Clean(opts.targetDir)
	appName := filepath.Base(cleanDir)
	if appName == "." || appName == ".." || appName == string(filepath.Separator) || appName == "" {
		return appTemplateData{}, fmt.Errorf("invalid application directory %q", opts.targetDir)
	}

	module := strings.TrimSpace(opts.module)
	if module == "" {
		if !filepath.IsAbs(opts.targetDir) && !strings.HasPrefix(opts.targetDir, ".") && !strings.ContainsRune(opts.targetDir, '\\') {
			module = filepath.ToSlash(cleanDir)
		} else {
			module = appName
		}
	}
	if strings.ContainsAny(module, " \t\r\n") {
		return appTemplateData{}, fmt.Errorf("invalid Go module path %q", module)
	}

	ver, err := resolveGoCakeVersion(opts.gocakeVersion, os.Getenv(goCakeVersionEnv), core.Version())
	if err != nil {
		return appTemplateData{}, err
	}

	if err := prepareTargetDir(cleanDir, opts.force); err != nil {
		return appTemplateData{}, err
	}
	if err := rejectLegacyMigration(cleanDir); err != nil {
		return appTemplateData{}, err
	}

	data := appTemplateData{
		AppName:       appName,
		Module:        module,
		GoCakeVersion: ver,
	}

	files := generatedFiles
	if opts.api {
		files = generatedAPIFiles
	}
	for _, fm := range files {
		raw, err := templateFS.ReadFile(fm.tmpl)
		if err != nil {
			return data, fmt.Errorf("reading template %s: %w", fm.tmpl, err)
		}
		tmpl, err := template.New(fm.tmpl).Delims("[[", "]]").Parse(string(raw))
		if err != nil {
			return data, fmt.Errorf("parsing template %s: %w", fm.tmpl, err)
		}
		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, data); err != nil {
			return data, fmt.Errorf("rendering template %s: %w", fm.tmpl, err)
		}
		content := buf.Bytes()
		if strings.HasSuffix(fm.dest, ".go") {
			formatted, err := format.Source(content)
			if err != nil {
				return data, fmt.Errorf("formatting %s: %w", fm.dest, err)
			}
			content = formatted
		}

		outPath := filepath.Join(cleanDir, filepath.FromSlash(fm.dest))
		if err := os.MkdirAll(filepath.Dir(outPath), 0o750); err != nil {
			return data, err
		}
		if err := os.WriteFile(outPath, content, 0o600); err != nil {
			return data, err
		}
	}
	return data, nil
}

// resolveGoCakeVersion picks the GoCake version a generated go.mod requires:
// the --gocake-version flag, then the GOCAKE_VERSION environment variable,
// then the version the running binary was built with, and finally
// defaultGoCakeVersion when the build records none (or one that cannot be
// required, such as a locally modified "+dirty" build). An explicit override
// must be a module version ("v1.2.3" or a pseudo-version).
func resolveGoCakeVersion(flagVersion, envVersion, buildVersion string) (string, error) {
	for _, override := range []struct{ source, value string }{
		{"--gocake-version", flagVersion},
		{goCakeVersionEnv, envVersion},
	} {
		v := strings.TrimSpace(override.value)
		if v == "" {
			continue
		}
		if !usableModuleVersion(v) {
			return "", fmt.Errorf("invalid %s %q: want a module version such as %s", override.source, v, defaultGoCakeVersion)
		}
		return v, nil
	}
	if usableModuleVersion(buildVersion) {
		return buildVersion, nil
	}
	return defaultGoCakeVersion, nil
}

// usableModuleVersion reports whether v can stand in a go.mod require
// directive for gocake: a canonical semantic version ("v1.2.3", a pre-release
// or a pseudo-version) whose major version matches the module path, with no
// "+" build metadata. gocake ships a go.mod, so "+incompatible" versions can
// never resolve and are rejected with the rest.
func usableModuleVersion(v string) bool {
	if strings.Contains(v, "+") {
		return false
	}
	return module.Check(core.ModulePath, v) == nil && module.CanonicalVersion(v) == v
}

// rejectLegacyMigration refuses to generate into a directory that still holds
// the CreateItems migration of an earlier gocake release: writing the current
// one next to it would leave two declarations of CreateItems in the package.
func rejectLegacyMigration(dir string) error {
	legacy := filepath.Join(dir, "migrations", legacyCreateItemsMigration)
	_, err := os.Lstat(legacy)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("checking for legacy migration %s: %w", legacy, err)
	}
	return fmt.Errorf("%s was generated by an earlier gocake release; regenerating would add migrations/20260201000000_create_items.go beside it and declare CreateItems twice. "+
		"Remove the legacy file (or rename it to 20260201000000_create_items.go and update the version in migrations/migrations.go; a database that already ran 20260101000000 needs its migration log updated to match), then run the command again", legacy)
}

func prepareTargetDir(dir string, force bool) error {
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return os.MkdirAll(dir, 0o750)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%q exists and is not a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) > 0 && !force {
		return fmt.Errorf("directory %q already exists and is not empty (pass --force to overwrite)", dir)
	}
	return nil
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "gocake scaffolds and manages GoCake applications.")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Usage:")
	_, _ = fmt.Fprintln(w, "  gocake new <app-name> [--module <path>] [--api] [--force] [--gocake-version <ver>]")
	_, _ = fmt.Fprintln(w, "  gocake version")
	_, _ = fmt.Fprintln(w, "  gocake help")
}

func printNewUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage:")
	_, _ = fmt.Fprintln(w, "  gocake new <app-name> [--module <path>] [--api] [--force] [--gocake-version <ver>]")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Flags:")
	_, _ = fmt.Fprintln(w, "  -m, --module string   Go module path for go.mod (defaults to <app-name>)")
	_, _ = fmt.Fprintln(w, "      --api             Generate a pure headless JSON API app (no HTML templates, webroot, or CSRF)")
	_, _ = fmt.Fprintln(w, "  -f, --force           Overwrite files in an existing non-empty directory")
	_, _ = fmt.Fprintln(w, "      --gocake-version  GoCake version required in go.mod (or set "+goCakeVersionEnv+"; defaults to the")
	_, _ = fmt.Fprintln(w, "                        version this binary was built with, else "+defaultGoCakeVersion+")")
}

func main() {
	os.Exit(run(os.Args, os.Stdout, os.Stderr))
}

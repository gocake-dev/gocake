package bake

import (
	"bytes"
	"context"
	"errors"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// classApp is an application with the five class-baking commands.
type classApp struct{}

func (classApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	for _, k := range []ClassKind{
		CommandKind, MiddlewareKind, ComponentKind, HelperKind, BehaviorKind,
		FormKind, MailerKind, CellKind, EnumKind, FixtureKind,
	} {
		commands.Add("bake "+k.Name, NewClassCommand(k))
	}
	return commands
}

// runBakeClass runs `cake bake <kind> <argv>` and returns the exit code,
// the output and the error the runner returned.
func runBakeClass(t *testing.T, kind string, argv ...string) (int, string, error) {
	t.Helper()
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	code, err := console.NewCommandRunner(classApp{}, "cake").Run(context.Background(), append([]string{"cake", "bake", kind}, argv...), io)
	return code, strings.Join(append(out.Messages(), errOut.Messages()...), "\n"), err
}

// Bake names a class by camelizing its argument and writes it to a file
// named after it and its kind, in the package named after the directory;
// the skeleton is formatted Go. CommandCommandTest's testMain and
// SimpleBakeCommandTest's testBake (Bake's tests compare PHP output, so
// they are not ported case by case): the class a user asks for lands where
// the application's code of that kind lives.
func TestClassCommandWritesSkeletons(t *testing.T) {
	cases := []struct {
		kind, arg, file string
		want            []string
	}{
		{"command", "stock_check", "stock_check_command.go", []string{
			"package command\n", "type StockCheckCommand struct", "console.BaseCommand",
			`commands.Add("stock_check", command.NewStockCheckCommand())`,
			`return "Command description here."`, "func (c *StockCheckCommand) Execute(ctx context.Context",
		}},
		{"middleware", "Timing", "timing_middleware.go", []string{
			"package middleware\n", "type TimingMiddleware struct{}",
			"func (m *TimingMiddleware) Process(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error)",
			"return next.Handle(req)",
		}},
		{"component", "Audit", "audit_component.go", []string{
			"package component\n", "type AuditComponentConfig struct{}",
			"func NewAuditComponent(ctrl *controller.BaseController, config AuditComponentConfig) *AuditComponent",
		}},
		{"helper", "MoneyFormat", "money_format_helper.go", []string{
			"package helper\n", "type MoneyFormatHelper struct",
			`templates.AddHelper("moneyFormat", helper.MoneyFormatHelperFactory(helper.MoneyFormatHelperConfig{}))`,
			"{{(moneyFormat).Method}}",
		}},
		{"behavior", "Sluggable", "sluggable_behavior.go", []string{
			"package model\n", "type SluggableBehavior struct",
			"func (b *SluggableBehavior) BeforeSave(ctx context.Context, ev *event.Event, entity any, isNew bool) error",
		}},
	}
	root := t.TempDir()
	for _, c := range cases {
		dir := filepath.Join(root, filepath.FromSlash(map[string]string{
			"command": CommandKind.Dir, "middleware": MiddlewareKind.Dir, "component": ComponentKind.Dir,
			"helper": HelperKind.Dir, "behavior": BehaviorKind.Dir,
		}[c.kind]))
		code, out, err := runBakeClass(t, c.kind, c.arg, "--path", dir)
		if err != nil || code != console.CodeSuccess {
			t.Fatalf("bake %s %s: exit %d, %v\n%s", c.kind, c.arg, code, err, out)
		}
		src, err := os.ReadFile(filepath.Join(dir, c.file))
		if err != nil {
			t.Fatalf("bake %s %s: %v\n%s", c.kind, c.arg, err, out)
		}
		if formatted, err := format.Source(src); err != nil || !bytes.Equal(formatted, src) {
			t.Errorf("%s is not gofmt'd (%v):\n%s", c.file, err, src)
		}
		for _, w := range c.want {
			if !strings.Contains(string(src), w) {
				t.Errorf("%s does not contain %q:\n%s", c.file, w, src)
			}
		}
	}
}

// --package names the package when the directory's name is not it, and
// the .gitkeep that kept an empty directory in git is removed once the
// directory has a file, as BakeCommand::deleteEmptyFile does.
func TestClassCommandPackageAndGitkeep(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "src", "Command")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, ".gitkeep")
	if err := os.WriteFile(keep, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, err := runBakeClass(t, "command", "Example", "--path", dir, "--package", "commands")
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("exit %d, %v\n%s", code, err, out)
	}
	if !strings.Contains(out, "<success>Deleted</success> `"+keep+"`") {
		t.Errorf("output does not report the deleted .gitkeep:\n%s", out)
	}
	if _, err := os.Stat(keep); !errors.Is(err, os.ErrNotExist) {
		t.Errorf(".gitkeep still exists: %v", err)
	}
	src, err := os.ReadFile(filepath.Join(dir, "example_command.go"))
	if err != nil || !strings.HasPrefix(string(src), "package commands\n") {
		t.Errorf("package: %v\n%s", err, src)
	}
}

// Without a name the command stops with Bake's message, and a name that
// is no Go identifier (a plugin's "Plugin.Name", a dash) is refused
// before anything is written.
func TestClassCommandNames(t *testing.T) {
	dir := t.TempDir()
	code, out, err := runBakeClass(t, "helper", "--path", dir)
	if err != nil || code != console.CodeError || !strings.Contains(out, "You must provide a name to bake a helper") {
		t.Errorf("no name: exit %d, %v\n%s", code, err, out)
	}
	for _, name := range []string{"Plugin.Money", "money-format", "1st", "Mönch"} {
		code, out, err := runBakeClass(t, "helper", name, "--path", dir)
		if code == console.CodeSuccess || (err == nil && !strings.Contains(out, "is not a name bake can make a type of")) {
			t.Errorf("%q: exit %d, %v\n%s", name, code, err, out)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("files written for refused names: %v %v", entries, err)
	}
	if _, err := ClassName("money_format"); err != nil {
		t.Error(err)
	}
}

// classesTest exercises the baked classes in a module of their own: the
// command runs and describes itself, the middleware passes the request
// on, the component belongs to its controller, the helper is reached
// from a template and the behavior attaches to a table.
var classesTests = map[string]string{
	"command/baked_test.go": `package command

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

type app struct{}

func (app) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.Add("stock_check", NewStockCheckCommand())
}

func TestBakedCommand(t *testing.T) {
	for _, argv := range [][]string{{"cake", "stock_check"}, {"cake", "stock_check", "--help"}, {"cake", "--help"}} {
		out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
		code, err := console.NewCommandRunner(app{}, "cake").Run(context.Background(), argv, console.NewConsoleIo(out, errOut, nil))
		if err != nil || code != console.CodeSuccess {
			t.Fatalf("%v: exit %d, %v %v", argv, code, err, errOut.Messages())
		}
		if len(argv) > 2 && !strings.Contains(strings.Join(out.Messages(), "\n"), "Command description here.") {
			t.Errorf("%v: %v", argv, out.Messages())
		}
	}
}
`,
	"middleware/baked_test.go": `package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func TestBakedMiddleware(t *testing.T) {
	want := cakehttp.NewResponse()
	req := cakehttp.NewServerRequest(httptest.NewRequest("GET", "/", nil))
	var _ cakehttp.Middleware = NewTimingMiddleware()
	got, err := NewTimingMiddleware().Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		if r != req {
			t.Error("the handler got another request")
		}
		return want, nil
	}))
	if err != nil || got != want {
		t.Errorf("Process returned %v, %v", got, err)
	}
}
`,
	"controller/component/baked_test.go": `package component

import (
	"testing"

	"github.com/gocake-dev/gocake/controller"
)

type articlesController struct {
	controller.BaseController
	Audit *AuditComponent
}

func TestBakedComponent(t *testing.T) {
	c := &articlesController{}
	c.Audit = NewAuditComponent(&c.BaseController, AuditComponentConfig{})
	if c.Audit.Controller() != &c.BaseController || c.Audit.Config() != (AuditComponentConfig{}) {
		t.Error("the component does not belong to its controller")
	}
}
`,
	"view/helper/baked_test.go": `package helper

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/view"
)

func (h *MoneyFormatHelper) Euro(amount string) string { return amount + " EUR" }

func TestBakedHelper(t *testing.T) {
	fsys := fstest.MapFS{"Pages/home.html": {Data: []byte(` + "`" + `{{(moneyFormat).Euro "5"}}` + "`" + `)}}
	set := view.NewTemplates(fsys, false).AddHelper("moneyFormat", MoneyFormatHelperFactory(MoneyFormatHelperConfig{}))
	v := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("home").DisableAutoLayout().Build(set, nil)
	got, err := v.Render(context.Background())
	if err != nil || got != "5 EUR" {
		t.Fatalf("rendered %q, %v", got, err)
	}
	if h, ok := v.Helper("moneyFormat").(*MoneyFormatHelper); !ok || h.View() != v {
		t.Error("the helper does not belong to its view")
	}
}
`,
	"model/baked_test.go": `package model

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/orm"
)

type Article struct {
	ID    int    ` + "`orm:\"id\"`" + `
	Title string ` + "`orm:\"title\"`" + `
}

func TestBakedBehavior(t *testing.T) {
	var _ orm.BeforeSaveHook = NewSluggableBehavior(SluggableBehaviorConfig{})
	table := orm.NewTable[Article](orm.TableConfig{Alias: "Articles"})
	table.AddBehavior("Sluggable", NewSluggableBehavior(SluggableBehaviorConfig{}))
	if !table.HasBehavior("Sluggable") {
		t.Error("the behavior is not attached")
	}
	if err := NewSluggableBehavior(SluggableBehaviorConfig{}).BeforeSave(context.Background(), nil, &Article{}, true); err != nil {
		t.Error(err)
	}
}
`,
}

// The baked classes are ordinary gocake code: baked into a module of
// their own, they pass go vet and the tests above, which use each the
// way an application does.
func TestBakedClassesBuildAndRun(t *testing.T) {
	dir := tempModule(t, classesTests)
	var generated []string
	for kind, name := range map[ClassKind]string{
		CommandKind: "StockCheck", MiddlewareKind: "Timing", ComponentKind: "Audit",
		HelperKind: "MoneyFormat", BehaviorKind: "Sluggable",
		FormKind: "Contact", MailerKind: "User", CellKind: "Inbox",
		EnumKind: "Status", FixtureKind: "Articles",
	} {
		path := filepath.Join(dir, filepath.FromSlash(kind.Dir))
		if code, out, err := runBakeClass(t, kind.Name, name, "--path", path); err != nil || code != console.CodeSuccess {
			t.Fatalf("bake %s %s: exit %d, %v\n%s", kind.Name, name, code, err, out)
		}
		// The class's test skeleton, baked with it, runs in the module too.
		tt, _ := LookupTestType(kind.Name)
		generated = append(generated, filepath.Join(path, kind.File(name)), filepath.Join(path, tt.File(name+kind.Suffix)))
	}
	for _, f := range generated {
		if _, err := os.Stat(f); err != nil {
			t.Fatal(err)
		}
	}
	goRun(t, dir, nil, generated)
}

package command_test

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/routing"
)

type stubCmd struct{ console.BaseCommand }

func (c *stubCmd) Execute(_ context.Context, _ *console.Arguments, _ *console.ConsoleIo) (int, error) {
	return console.CodeSuccess, nil
}

type hiddenStubCmd struct{ console.BaseCommand }

func (c *hiddenStubCmd) Hidden() bool { return true }
func (c *hiddenStubCmd) Execute(_ context.Context, _ *console.Arguments, _ *console.ConsoleIo) (int, error) {
	return console.CodeSuccess, nil
}

type i18nExtractStubCmd struct{ console.BaseCommand }

func (c *i18nExtractStubCmd) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.AddOptions(
		console.OptionConfig{Name: "plugin"},
		console.OptionConfig{Name: "app"},
	)
}
func (c *i18nExtractStubCmd) Execute(_ context.Context, _ *console.Arguments, _ *console.ConsoleIo) (int, error) {
	return console.CodeSuccess, nil
}

type completionTestPlugin struct {
	*core.BasePlugin
	cmds map[string]console.Command
}

func (p *completionTestPlugin) Commands() map[string]console.Command { return p.cmds }

type completionApp struct {
	plugins *core.PluginCollection
}

func newCompletionApp() *completionApp {
	plugins := core.NewPluginCollection(nil)

	// TestPlugin has "example", "sample", "sample sub"
	p1Example := &stubCmd{}
	p1Sample := &stubCmd{}
	p1SampleSub := &stubCmd{}
	if err := plugins.Add(&completionTestPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "TestPlugin"}),
		cmds: map[string]console.Command{
			"example":    p1Example,
			"sample":     p1Sample,
			"sample sub": p1SampleSub,
		},
	}); err != nil {
		panic(err)
	}

	// TestPluginTwo has "example" (different command!), "unique", "welcome", "welcome say_hello"
	p2Example := &stubCmd{}
	p2Unique := &stubCmd{}
	p2Welcome := &stubCmd{}
	p2WelcomeHello := &stubCmd{}
	if err := plugins.Add(&completionTestPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "TestPluginTwo"}),
		cmds: map[string]console.Command{
			"example":           p2Example,
			"unique":            p2Unique,
			"welcome":           p2Welcome,
			"welcome say_hello": p2WelcomeHello,
		},
	}); err != nil {
		panic(err)
	}

	return &completionApp{plugins: plugins}
}

func (a *completionApp) Plugins() *core.PluginCollection { return a.plugins }

func (a *completionApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	appSample := &stubCmd{}
	appSampleSub := &stubCmd{}
	return commands.
		Add("completion", &command.CompletionCommand{}).
		Add("cache list", &command.CacheListCommand{}).
		Add("cache clear", &command.CacheClearCommand{}).
		Add("cache clear_all", &command.CacheClearallCommand{}).
		Add("i18n", &stubCmd{}).
		Add("i18n extract", &i18nExtractStubCmd{}).
		Add("plugin loaded", &stubCmd{}).
		Add("routes", command.NewRoutesCommand(routing.NewRouteCollection())).
		Add("schema_cache build", &command.SchemaCacheBuildCommand{}).
		Add("schema_cache clear", &command.SchemaCacheClearCommand{}).
		Add("server", command.NewServerCommand(nil)).
		Add("version", &command.VersionCommand{}).
		Add("abort", &stubCmd{}).
		Add("auto_load_model", &stubCmd{}).
		Add("demo", &stubCmd{}).
		Add("integration", &stubCmd{}).
		Add("sample", appSample).
		Add("sample sub", appSampleSub).
		Add("hidden", &hiddenStubCmd{})
}

func execCompletion(t *testing.T, argv ...string) (int, string, string) {
	t.Helper()
	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, consoletest.NewStubInput())
	code, err := console.NewCommandRunner(newCompletionApp(), "cake").Run(context.Background(), append([]string{"cake"}, argv...), io)
	if err != nil {
		t.Fatalf("Run(%v): %v", argv, err)
	}
	return code, out.Output(), errOut.Output()
}

// Ports: Command/CompletionCommandTest::testStartup, Command/CompletionCommandTest::testHelp, Command/CompletionCommandTest::testCommands, Command/CompletionCommandTest::testCommandsExcludesPluginAliasesForDuplicates, Command/CompletionCommandTest::testCommandsIncludesPluginAliasesInVerboseMode
func TestCompletionCommandsAndStartup(t *testing.T) {
	// testStartup
	code, out, _ := execCompletion(t, "completion")
	if code != console.CodeError || strings.Contains(out, "Welcome to CakePHP") {
		t.Fatalf("completion = %d, out=%q", code, out)
	}

	// testHelp
	code, out, _ = execCompletion(t, "completion", "--help")
	if code != console.CodeSuccess ||
		!strings.Contains(out, "Output a list of available commands") ||
		!strings.Contains(out, "Output a list of available sub-commands") {
		t.Fatalf("completion --help = %d, out=%q", code, out)
	}

	// testCommands
	code, out, _ = execCompletion(t, "completion", "commands")
	if code != console.CodeSuccess {
		t.Fatalf("completion commands = %d", code)
	}
	for _, want := range []string{
		"example", "unique", "welcome", "cache", "i18n", "plugin",
		"routes", "schema_cache", "server", "version", "abort",
		"auto_load_model", "demo", "integration", "sample",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("commands output missing %q: %q", want, out)
		}
	}
	if strings.Contains(out, "hidden") {
		t.Errorf("hidden command should not appear: %q", out)
	}

	// testCommandsExcludesPluginAliasesForDuplicates
	for _, excluded := range []string{"test_plugin.example", "test_plugin_two.unique", "test_plugin_two.welcome"} {
		if strings.Contains(out, excluded) {
			t.Errorf("duplicate plugin alias %q should be excluded: %q", excluded, out)
		}
	}
	for _, included := range []string{"example", "test_plugin.sample", "test_plugin_two.example"} {
		if !strings.Contains(out, included) {
			t.Errorf("expected %q in commands output: %q", included, out)
		}
	}

	// testCommandsIncludesPluginAliasesInVerboseMode
	code, out, _ = execCompletion(t, "completion", "commands", "-v")
	if code != console.CodeSuccess {
		t.Fatalf("completion commands -v = %d", code)
	}
	for _, want := range []string{"test_plugin.example", "test_plugin.sample", "test_plugin_two.example"} {
		if !strings.Contains(out, want) {
			t.Errorf("verbose commands output missing %q: %q", want, out)
		}
	}
}

// Ports: Command/CompletionCommandTest::testOptionsNoArguments, Command/CompletionCommandTest::testOptionsNonExistentCommand, Command/CompletionCommandTest::testOptionsCommand, Command/CompletionCommandTest::testOptionsSubCommand, Command/CompletionCommandTest::testOptionsNestedCommand
func TestCompletionOptions(t *testing.T) {
	// testOptionsNoArguments
	code, out, _ := execCompletion(t, "completion", "options")
	if code != console.CodeSuccess || out != "" {
		t.Fatalf("options = %d, out=%q", code, out)
	}

	// testOptionsNonExistentCommand
	code, out, _ = execCompletion(t, "completion", "options", "foo")
	if code != console.CodeSuccess || out != "" {
		t.Fatalf("options foo = %d, out=%q", code, out)
	}

	// testOptionsCommand
	code, out, _ = execCompletion(t, "completion", "options", "schema_cache")
	if code != console.CodeSuccess {
		t.Fatalf("options schema_cache = %d", code)
	}
	for _, want := range []string{"--connection -c", "--help -h", "--quiet -q", "--verbose -v"} {
		if !strings.Contains(out, want) {
			t.Errorf("options schema_cache missing %q: %q", want, out)
		}
	}

	// testOptionsSubCommand
	code, out, _ = execCompletion(t, "completion", "options", "cache", "list")
	if code != console.CodeSuccess {
		t.Fatalf("options cache list = %d", code)
	}
	for _, want := range []string{"--help -h", "--quiet -q", "--verbose -v"} {
		if !strings.Contains(out, want) {
			t.Errorf("options cache list missing %q: %q", want, out)
		}
	}

	// testOptionsNestedCommand
	code, out, _ = execCompletion(t, "completion", "options", "i18n", "extract")
	if code != console.CodeSuccess {
		t.Fatalf("options i18n extract = %d", code)
	}
	for _, want := range []string{"--plugin", "--app"} {
		if !strings.Contains(out, want) {
			t.Errorf("options i18n extract missing %q: %q", want, out)
		}
	}
}

// Ports: Command/CompletionCommandTest::testSubCommands, Command/CompletionCommandTest::testSubCommandsCorePlugin, Command/CompletionCommandTest::testSubCommandsAppPlugin, Command/CompletionCommandTest::testSubCommandsCoreMultiwordCommand, Command/CompletionCommandTest::testSubCommandsPlugin
func TestCompletionSubCommandsCoreAndPlugin(t *testing.T) {
	// testSubCommands & testSubCommandsCorePlugin
	code, out, _ := execCompletion(t, "completion", "subcommands", "schema_cache")
	if code != console.CodeSuccess || !strings.Contains(out, "build clear") {
		t.Fatalf("subcommands schema_cache = %d, out=%q", code, out)
	}

	// testSubCommandsAppPlugin
	code, out, _ = execCompletion(t, "completion", "subcommands", "sample")
	if code != console.CodeSuccess || !strings.Contains(out, "sub") {
		t.Fatalf("subcommands sample = %d, out=%q", code, out)
	}

	// testSubCommandsCoreMultiwordCommand
	code, out, _ = execCompletion(t, "completion", "subcommands", "cache")
	if code != console.CodeSuccess {
		t.Fatalf("subcommands cache = %d", code)
	}
	for _, want := range []string{"list", "clear", "clear_all"} {
		if !strings.Contains(out, want) {
			t.Errorf("subcommands cache missing %q: %q", want, out)
		}
	}

	// testSubCommandsPlugin
	code, out, _ = execCompletion(t, "completion", "subcommands", "welcome")
	if code != console.CodeSuccess || !strings.Contains(out, "say_hello") {
		t.Fatalf("subcommands welcome = %d, out=%q", code, out)
	}
}

// Ports: Command/CompletionCommandTest::testSubCommandsPluginDotNotationBackwardCompatibility, Command/CompletionCommandTest::testSubCommandsAppDuplicatePluginNoDot, Command/CompletionCommandTest::testSubCommandsPluginDuplicateApp, Command/CompletionCommandTest::testSubCommandsNoArguments, Command/CompletionCommandTest::testSubCommandsNonExistentCommand
func TestCompletionSubCommandsDotNotationAndEdgeCases(t *testing.T) {
	// testSubCommandsPluginDotNotationBackwardCompatibility
	code, out, _ := execCompletion(t, "completion", "subcommands", "test_plugin_two.welcome")
	if code != console.CodeSuccess || !strings.Contains(out, "say_hello") {
		t.Fatalf("subcommands test_plugin_two.welcome = %d, out=%q", code, out)
	}

	// testSubCommandsAppDuplicatePluginNoDot
	code, out, _ = execCompletion(t, "completion", "subcommands", "sample")
	if code != console.CodeSuccess || !strings.Contains(out, "sub") {
		t.Fatalf("subcommands sample = %d, out=%q", code, out)
	}

	// testSubCommandsPluginDuplicateApp
	code, out, _ = execCompletion(t, "completion", "subcommands", "test_plugin.sample")
	if code != console.CodeSuccess || !strings.Contains(out, "sub") {
		t.Fatalf("subcommands test_plugin.sample = %d, out=%q", code, out)
	}

	// testSubCommandsNoArguments
	code, out, _ = execCompletion(t, "completion", "subcommands")
	if code != console.CodeSuccess || out != "" {
		t.Fatalf("subcommands (empty) = %d, out=%q", code, out)
	}

	// testSubCommandsNonExistentCommand
	code, out, _ = execCompletion(t, "completion", "subcommands", "foo")
	if code != console.CodeSuccess || out != "" {
		t.Fatalf("subcommands foo = %d, out=%q", code, out)
	}
}

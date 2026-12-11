package console_test

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// The compact listing shows the version header, single commands under
// "Available Commands:", the others under their first word with the first
// line of their description, and never the hidden help command.
//
// Ports: Console/Command/HelpCommandTest::testMainCompact
func TestHelpMainCompact(t *testing.T) {
	defer console.SetVersionForTest("v5.2.9")()
	code, output := run(t, coreApp(), "cake", "cake", "help")
	if code != console.CodeSuccess {
		t.Errorf("code = %d, want 0", code)
	}
	wantContains(t, output,
		"<info>gocake:</info> v5.2.9",
		"<info>Available Commands:</info>",
		"<info>routes:</info>",
		"<info>cache:</info>",
		"<comment>cache clear</comment>",
		"Clear all data in a single cache engine",
		"To run a command",
	)
	wantNotContains(t, output, "<info>app</info>:", "<comment>help</comment>", "<comment>hidden</comment>")
}

// Without a known version there is no header.
//
// Ports: Console/Command/HelpCommandTest::testMainCompactOmitsHeaderWhenVersionUnknown
func TestHelpMainCompactOmitsHeaderWhenVersionUnknown(t *testing.T) {
	defer console.SetVersionForTest("unknown")()
	code, output := run(t, coreApp(), "cake", "cake", "help")
	if code != console.CodeSuccess {
		t.Errorf("code = %d, want 0", code)
	}
	wantNotContains(t, output, "<info>gocake:</info>")
}

// The verbose listing groups commands: the application's first, then
// plugins, the framework's and custom groups, each with descriptions; a
// command registered under several names is listed once by its shortest name.
//
// Ports: Console/Command/HelpCommandTest::testMainVerbose
func TestHelpMainVerboseGroups(t *testing.T) {
	defer console.SetVersionForTest("v5.2.9")()
	code, output := run(t, coreApp(), "cake", "cake", "help", "-v")
	if code != console.CodeSuccess {
		t.Errorf("code = %d, want 0", code)
	}
	wantContains(t, output,
		"<info>gocake:</info> v5.2.9",
		"<info>Current Paths:</info>",
		"<info>app</info>:",
		"<info>test_plugin</info>:\n - <comment>sample</comment>",
		"<info>gocake</info>:\n - <comment>version</comment>\n<info> └─── Show the gocake version.</info>",
		"<comment>sample</comment>",
		"<comment>abort</comment>",
		"This is a demo command",
		"<info>custom_group</info>:\n - <comment>grouped</comment>",
		"To run a command", "To get help",
	)
	wantNotContains(t, output, "- test_plugin.sample", "<comment>hidden</comment>", "<comment>help</comment>")
	if strings.Index(output, "<info>app</info>:") > strings.Index(output, "<info>custom_group</info>:") {
		t.Errorf("app is not the first group:\n%s", output)
	}
}

// A prefix argument limits the listing to the commands under it.
//
// Ports: Console/Command/HelpCommandTest::testFilterByPrefixCompact, Console/Command/HelpCommandTest::testFilterByPrefixVerbose
func TestHelpFilterByPrefix(t *testing.T) {
	code, output := run(t, coreApp(), "cake", "cake", "help", "cache")
	if code != console.CodeSuccess {
		t.Errorf("code = %d, want 0", code)
	}
	wantContains(t, output, "<info>cache:</info>", "<comment>cache clear</comment>", "<comment>cache list</comment>")
	wantNotContains(t, output, "routes", "sample")

	code, output = run(t, coreApp(), "cake", "cake", "help", "cache", "-v")
	if code != console.CodeSuccess {
		t.Errorf("code = %d, want 0", code)
	}
	wantContains(t, output, "Available Commands", "<comment>cache clear</comment>", "Clear all data in a single cache engine")
	wantNotContains(t, output, "<comment>routes</comment>")
}

// --xml lists every visible name with the Go type that provides it.
//
// Ports: Console/Command/HelpCommandTest::testMainAsXml
func TestHelpMainAsXML(t *testing.T) {
	code, output := run(t, coreApp(), "cake", "cake", "help", "--xml")
	if code != console.CodeSuccess {
		t.Errorf("code = %d, want 0", code)
	}
	wantContains(t, output,
		`<?xml version="1.0"?>`+"\n<shells>",
		`<shell name="sample" call_as="sample" provider="github.com/gocake-dev/gocake/console_test.sampleCommand" help="sample -h"`,
		`<shell name="schema_cache build" call_as="schema_cache build" provider="github.com/gocake-dev/gocake/console_test.describedCommand" help="schema_cache build -h"`,
		`<shell name="test_plugin.sample" call_as="test_plugin.sample" provider="github.com/gocake-dev/gocake/console_test.sampleCommand" help="test_plugin.sample -h"`,
		`<shell name="version" call_as="version" provider="github.com/gocake-dev/gocake/command.VersionCommand" help="version -h"`,
	)
	wantNotContains(t, output, `<shell name="help"`, "HiddenCommand", `name="hidden"`)
}

// A hidden command is left out of the listing but runs by name.
//
// Ports: Console/Command/HelpCommandTest::testHiddenCommandStillExecutable
func TestHelpHiddenCommandStillExecutable(t *testing.T) {
	code, output := run(t, coreApp(), "cake", "cake", "hidden")
	if code != console.CodeSuccess {
		t.Errorf("code = %d, want 0", code)
	}
	wantContains(t, output, "Hidden Command Executed!")
}

// Long descriptions are cut at 200 bytes and wrapped beside the names
// within the terminal's width; a terminal too narrow for them shows names
// only.
func TestHelpCompactWrapsDescriptions(t *testing.T) {
	long := strings.Repeat("word ", 50)
	app := (&testApp{}).add("long", &describedCommand{description: long + "\nsecond line"})

	t.Setenv("COLUMNS", "60")
	_, output := run(t, app, "cake", "cake", "help")
	prefix := "  <comment>long</comment>" + strings.Repeat(" ", 11)
	wantContains(t, output, prefix+"word word")
	lines := strings.Split(output, "\n")
	var described []string
	for _, line := range lines {
		if strings.HasPrefix(line, prefix) || strings.HasPrefix(line, strings.Repeat(" ", 17)+"word") {
			described = append(described, line)
		}
	}
	text := ""
	for i, line := range described {
		stripped := strings.Replace(line, "<comment>", "", 1)
		stripped = strings.Replace(stripped, "</comment>", "", 1)
		if len(stripped) > 60 {
			t.Errorf("line %d is %d bytes, wider than 60: %q", i, len(stripped), stripped)
		}
		text += " " + strings.TrimSpace(stripped[17:])
	}
	if !strings.HasSuffix(text, "word wo...") || strings.Contains(text, "second line") {
		t.Errorf("description = %q, want the first line cut to 200 bytes", text)
	}

	t.Setenv("COLUMNS", "25")
	_, output = run(t, app, "cake", "cake", "help")
	wantContains(t, output, prefix+"\n")
	wantNotContains(t, output, "word")
}

// Without a collection the help command lists nothing and still succeeds.
func TestHelpWithoutCollection(t *testing.T) {
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, nil)
	help := &console.HelpCommand{}
	help.SetName("cake help")
	code, err := console.RunCommand(context.Background(), help, nil, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("RunCommand = %d, %v", code, err)
	}
	wantContains(t, out.Output(), "To run a command, type <info>`cake command_name [args|options]`</info>")
}

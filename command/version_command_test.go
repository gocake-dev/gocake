package command

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// versionApp is an application with only the version command.
type versionApp struct{}

func (versionApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.Add("version", &VersionCommand{})
}

// execVersion runs `cake <argv>` with gocake's version set to v and returns
// the exit code and the output.
func execVersion(t *testing.T, v string, argv ...string) (int, string) {
	t.Helper()
	old := version
	version = func() string { return v }
	defer func() { version = old }()
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, nil)
	code, err := console.NewCommandRunner(versionApp{}, "cake").Run(context.Background(), append([]string{"cake"}, argv...), io)
	if err != nil {
		t.Fatal(err)
	}
	return code, out.Output()
}

// The version command prints the version, which is what a bug report needs
// first.
//
// Ports: Command/VersionCommandTest::testVersion
func TestVersion(t *testing.T) {
	code, output := execVersion(t, version(), "version")
	if code != console.CodeSuccess || output != "unknown" {
		t.Errorf("version = %d, %q; want 0, %q (no release in gocake's own tests)", code, output, "unknown")
	}
	if code, output := execVersion(t, "v1.4.0", "--version"); code != console.CodeSuccess || output != "v1.4.0" {
		t.Errorf("--version = %d, %q", code, output)
	}
}

// --verbose adds the release page of a release or release candidate and
// the Go toolchain; a development version has no release page.
//
// Ports: Command/VersionCommandTest::testVerboseWithStableVersion, Command/VersionCommandTest::testVerboseWithRcVersion, Command/VersionCommandTest::testVerboseWithDevVersion
func TestVersionVerbose(t *testing.T) {
	goLine := "<info>Go:</info> " + runtime.Version() + " (" + runtime.GOOS + "/" + runtime.GOARCH + ")"
	for _, c := range []struct {
		version string
		release bool
	}{
		{"v5.2.9", true},
		{"v5.3.0-RC1", true},
		{"v5.3.0-dev", false},
		{"unknown", false},
	} {
		code, output := execVersion(t, c.version, "version", "--verbose")
		if code != console.CodeSuccess {
			t.Errorf("%s: code = %d", c.version, code)
		}
		lines := strings.Split(output, "\n")
		if lines[0] != c.version || lines[1] != "" {
			t.Errorf("%s: output starts %q", c.version, lines[:2])
		}
		link := "<info>Release:</info> https://github.com/gocake-dev/gocake/releases/tag/" + c.version
		if got := strings.Contains(output, link); got != c.release {
			t.Errorf("%s: release link shown = %v, want %v:\n%s", c.version, got, c.release, output)
		}
		if !c.release && strings.Contains(output, "/releases/tag/") {
			t.Errorf("%s: shows a release link:\n%s", c.version, output)
		}
		if !strings.Contains(output, goLine) {
			t.Errorf("%s: output lacks %q:\n%s", c.version, goLine, output)
		}
	}
}

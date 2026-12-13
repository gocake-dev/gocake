package command_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/deploy"
	"github.com/gocake-dev/gocake/migrations"
)

type deployApp struct {
	configure func(*console.CommandCollection) *console.CommandCollection
}

func (a deployApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	if a.configure != nil {
		return a.configure(commands)
	}
	return command.AddDefaultCommands(commands, nil, nil, nil)
}

func runCLI(t *testing.T, configure func(*console.CommandCollection) *console.CommandCollection, argv ...string) (int, string, string, error) {
	t.Helper()
	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	cio := console.NewConsoleIo(out, errOut, consoletest.NewStubInput())
	runner := console.NewCommandRunner(deployApp{configure: configure}, "cake")
	code, err := runner.Run(context.Background(), append([]string{"cake"}, argv...), cio)
	return code, out.Output(), errOut.Output(), err
}

func prodCheckOpts(env map[string]string) deploy.CheckOptions {
	return deploy.CheckOptions{
		LookupEnv: func(k string) (string, bool) {
			v, ok := env[k]
			return v, ok
		},
		PingDB: func(context.Context) error { return nil },
		PendingMigrations: func(context.Context) ([]string, error) {
			return nil, nil
		},
	}
}

func validDeployEnv() map[string]string {
	return map[string]string{
		"DEBUG":             "false",
		"SECURITY_SALT":     "3f9a1c5e7b2d4f6081a3c5e7f9b1d3f5a7c9e1b3d5f7a9c1e3b5d7f9a1c3e5f7",
		"APP_FULL_BASE_URL": "https://app.example.com",
		"DATABASE_URL":      "postgres://app:secret@db.example.com:5432/app?sslmode=require",
		"MAILER_URL":        "smtp://user:pass@smtp.example.com:587?tls=true",
	}
}

func TestDeployPrefixListsSubcommands(t *testing.T) {
	code, out, errOut, err := runCLI(t, nil, "deploy")
	if err != nil || code != console.CodeSuccess || errOut != "" {
		t.Fatalf("cake deploy: code=%d err=%v stderr=%q", code, err, errOut)
	}
	for _, sub := range []string{"deploy check", "deploy init", "deploy run"} {
		if !strings.Contains(out, sub) {
			t.Errorf("cake deploy help missing %q:\n%s", sub, out)
		}
	}
}

func TestDeployCheckCommandTextAndJSON(t *testing.T) {
	// Passing production config.
	checkCmd := command.NewDeployCheckCommand(nil)
	checkCmd.CheckOptions = prodCheckOpts(validDeployEnv())
	withCheck := func(cmd console.Command) func(*console.CommandCollection) *console.CommandCollection {
		return func(c *console.CommandCollection) *console.CommandCollection {
			return c.Add("deploy check", cmd)
		}
	}

	code, out, errOut, err := runCLI(t, withCheck(checkCmd), "deploy", "check")
	if err != nil || code != console.CodeSuccess || errOut != "" {
		t.Fatalf("deploy check pass: code=%d err=%v stderr=%q\nout=%s", code, err, errOut, out)
	}
	if !strings.Contains(out, "PASS") || !strings.Contains(out, "All production preflight checks passed") {
		t.Errorf("unexpected text output:\n%s", out)
	}

	// JSON output with debug mailer warning -> pass normally, fail under --strict.
	warnEnv := validDeployEnv()
	warnEnv["MAILER_URL"] = "debug://"
	warnCmd := command.NewDeployCheckCommand(nil)
	warnCmd.CheckOptions = prodCheckOpts(warnEnv)

	code, out, _, err = runCLI(t, withCheck(warnCmd), "deploy", "check", "--json")
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("deploy check --json warn non-strict: code=%d err=%v\nout=%s", code, err, out)
	}
	var payload struct {
		OK     bool               `json:"ok"`
		Strict bool               `json:"strict"`
		Items  []deploy.CheckItem `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, out)
	}
	if !payload.OK || payload.Strict || len(payload.Items) != 7 {
		t.Fatalf("unexpected JSON payload: %+v", payload)
	}

	code, out, _, err = runCLI(t, withCheck(warnCmd), "deploy", "check", "--strict", "--json")
	if err != nil || code != console.CodeError {
		t.Fatalf("deploy check --strict --json: code=%d err=%v, want CodeError", code, err)
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("invalid strict JSON output: %v\n%s", err, out)
	}
	if payload.OK || !payload.Strict {
		t.Fatalf("expected strict ok=false, strict=true, got %+v", payload)
	}

	// Failing DEBUG=true exits with CodeError and shows remediation.
	failEnv := validDeployEnv()
	failEnv["DEBUG"] = "true"
	failCmd := command.NewDeployCheckCommand(nil)
	failCmd.CheckOptions = prodCheckOpts(failEnv)

	code, out, errOut, err = runCLI(t, withCheck(failCmd), "deploy", "check")
	if err != nil || code != console.CodeError {
		t.Fatalf("deploy check fail: code=%d err=%v", code, err)
	}
	if !strings.Contains(out, "FAIL") || !strings.Contains(errOut, "Production preflight checks failed") {
		t.Errorf("expected FAIL and error summary, out=%q err=%q", out, errOut)
	}
}

func TestDeployInitCommand(t *testing.T) {
	dir := t.TempDir()

	code, out, errOut, err := runCLI(t, nil,
		"deploy", "init",
		"--target", "fly",
		"--app", "acme-web",
		"--dir", dir,
		"--port", "8081",
		"--worker",
	)
	if err != nil || code != console.CodeSuccess || errOut != "" {
		t.Fatalf("deploy init fly: code=%d err=%v stderr=%q\nout=%s", code, err, errOut, out)
	}
	if !strings.Contains(out, "fly.toml") {
		t.Errorf("expected fly.toml in output:\n%s", out)
	}
	flyData, err := os.ReadFile(filepath.Join(dir, "fly.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(flyData), `app = "acme-web"`) || !strings.Contains(string(flyData), `worker = "/app/app jobs work"`) {
		t.Errorf("unexpected fly.toml:\n%s", string(flyData))
	}

	// Refuses overwrite without --force.
	code, _, errOut, err = runCLI(t, nil, "deploy", "init", "--target", "fly", "--app", "acme-web", "--dir", dir)
	if err != nil || code != console.CodeError || !strings.Contains(errOut, "already exist") {
		t.Fatalf("expected overwrite error, code=%d err=%v stderr=%q", code, err, errOut)
	}

	// Succeeds with --force.
	code, _, errOut, err = runCLI(t, nil, "deploy", "init", "--target", "fly", "--app", "acme-web", "--dir", dir, "--force")
	if err != nil || code != console.CodeSuccess || errOut != "" {
		t.Fatalf("deploy init --force: code=%d err=%v stderr=%q", code, err, errOut)
	}

	// Invalid port reports error.
	code, _, errOut, err = runCLI(t, nil, "deploy", "init", "--target", "docker", "--dir", t.TempDir(), "--port", "99999")
	if err != nil || code != console.CodeError || !strings.Contains(errOut, "Invalid port") {
		t.Fatalf("expected invalid port error, code=%d err=%v stderr=%q", code, err, errOut)
	}
}

func TestDeployRunCommand(t *testing.T) {
	dir := t.TempDir()
	withRun := func(cmd console.Command) func(*console.CommandCollection) *console.CommandCollection {
		return func(c *console.CommandCollection) *console.CommandCollection {
			return c.Add("deploy run", cmd)
		}
	}

	// Dry-run prints command without calling runner.
	called := false
	dryCmd := command.NewDeployRunCommand(nil)
	dryCmd.RunOptions = deploy.RunOptions{
		CheckOptions: prodCheckOpts(validDeployEnv()),
		Runner: deploy.CommandRunnerFunc(func(context.Context, string, string, []string, io.Writer, io.Writer) error {
			called = true
			return nil
		}),
	}
	code, out, errOut, err := runCLI(t, withRun(dryCmd), "deploy", "run", "--target", "docker", "--dir", dir, "--tag", "acme/app:v1", "--dry-run")
	if err != nil || code != console.CodeSuccess || errOut != "" {
		t.Fatalf("deploy run --dry-run: code=%d err=%v stderr=%q\nout=%s", code, err, errOut, out)
	}
	if called {
		t.Fatal("runner called during --dry-run")
	}
	if !strings.Contains(out, "docker build -t acme/app:v1 .") {
		t.Errorf("dry-run output missing command:\n%s", out)
	}

	// Real invocation with mocked runner (fly).
	var gotBin string
	var gotArgs []string
	flyCmd := command.NewDeployRunCommand(migrations.NewSource())
	flyCmd.RunOptions = deploy.RunOptions{
		CheckOptions: prodCheckOpts(validDeployEnv()),
		Runner: deploy.CommandRunnerFunc(func(_ context.Context, _ string, bin string, args []string, stdout, _ io.Writer) error {
			gotBin = bin
			gotArgs = slices.Clone(args)
			_, _ = io.WriteString(stdout, "fly deploy done\n")
			return nil
		}),
	}
	code, out, errOut, err = runCLI(t, withRun(flyCmd), "deploy", "run", "--target", "fly", "--dir", dir)
	if err != nil || code != console.CodeSuccess || errOut != "" {
		t.Fatalf("deploy run fly: code=%d err=%v stderr=%q\nout=%s", code, err, errOut, out)
	}
	if gotBin != "flyctl" || !slices.Equal(gotArgs, []string{"deploy"}) {
		t.Errorf("got (%q, %v), want (flyctl, [deploy])", gotBin, gotArgs)
	}
	if !strings.Contains(out, "flyctl deploy") || !strings.Contains(out, "fly deploy done") {
		t.Errorf("unexpected output:\n%s", out)
	}

	// Preflight strict failure blocks runner.
	warnEnv := validDeployEnv()
	warnEnv["MAILER_URL"] = "debug://"
	strictCalled := false
	strictCmd := command.NewDeployRunCommand(nil)
	strictCmd.RunOptions = deploy.RunOptions{
		CheckOptions: prodCheckOpts(warnEnv),
		Runner: deploy.CommandRunnerFunc(func(context.Context, string, string, []string, io.Writer, io.Writer) error {
			strictCalled = true
			return nil
		}),
	}
	code, out, errOut, err = runCLI(t, withRun(strictCmd), "deploy", "run", "--target", "railway", "--dir", dir, "--strict")
	if err != nil || code != console.CodeError {
		t.Fatalf("deploy run --strict fail: code=%d err=%v", code, err)
	}
	if strictCalled {
		t.Fatal("runner called despite strict preflight failure")
	}
	if !strings.Contains(out, "mailer_transport") || !strings.Contains(errOut, "preflight checks failed") {
		t.Errorf("expected preflight table & error, out=%q err=%q", out, errOut)
	}
}

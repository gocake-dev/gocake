package deploy_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/deploy"
)

type recordedRunCall struct {
	dir  string
	bin  string
	args []string
}

func TestRunPreflightBlocksExecution(t *testing.T) {
	env := validProdEnv()
	env["DEBUG"] = "true"

	called := false
	var out bytes.Buffer
	err := deploy.Run(context.Background(), deploy.RunOptions{
		Target:       deploy.TargetDocker,
		Dir:          t.TempDir(),
		Image:        "myapp",
		Tag:          "v1",
		CheckOptions: validCheckOptions(env),
		Stdout:       &out,
		Runner: deploy.CommandRunnerFunc(func(context.Context, string, string, []string, io.Writer, io.Writer) error {
			called = true
			return nil
		}),
	})
	if !errors.Is(err, deploy.ErrPreflightFailed) {
		t.Fatalf("err = %v, want ErrPreflightFailed", err)
	}
	var pfErr *deploy.PreflightError
	if !errors.As(err, &pfErr) {
		t.Fatalf("expected *deploy.PreflightError, got %T", err)
	}
	if called {
		t.Fatal("CommandRunner was called despite preflight failure")
	}
}

func TestRunStrictPreflightBlocksWarning(t *testing.T) {
	env := validProdEnv()
	env["MAILER_URL"] = "debug://"
	opts := validCheckOptions(env)
	opts.Strict = true

	called := false
	err := deploy.Run(context.Background(), deploy.RunOptions{
		Target:       deploy.TargetFly,
		Dir:          t.TempDir(),
		CheckOptions: opts,
		Stdout:       io.Discard,
		Runner: deploy.CommandRunnerFunc(func(context.Context, string, string, []string, io.Writer, io.Writer) error {
			called = true
			return nil
		}),
	})
	if !errors.Is(err, deploy.ErrPreflightFailed) {
		t.Fatalf("err = %v, want ErrPreflightFailed", err)
	}
	if called {
		t.Fatal("CommandRunner was called despite strict preflight failure")
	}
}

func TestRunDryRunPrintsCommandWithoutExecuting(t *testing.T) {
	dir := t.TempDir()
	called := false
	var out bytes.Buffer
	err := deploy.Run(context.Background(), deploy.RunOptions{
		Target:       deploy.TargetDocker,
		Dir:          dir,
		Tag:          "myapp:v1.2.3",
		DryRun:       true,
		CheckOptions: validCheckOptions(validProdEnv()),
		Stdout:       &out,
		Runner: deploy.CommandRunnerFunc(func(context.Context, string, string, []string, io.Writer, io.Writer) error {
			called = true
			return nil
		}),
	})
	if err != nil {
		t.Fatalf("DryRun failed: %v", err)
	}
	if called {
		t.Fatal("CommandRunner was called during DryRun")
	}
	if !strings.Contains(out.String(), "docker build -t myapp:v1.2.3 .") {
		t.Errorf("DryRun output = %q, want docker build command", out.String())
	}
}

func TestRunTargetsInvokeExactCommands(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name     string
		opts     deploy.RunOptions
		wantBin  string
		wantArgs []string
	}{
		{
			name: "docker with tag",
			opts: deploy.RunOptions{
				Target: deploy.TargetDocker,
				Dir:    dir,
				Tag:    "ghcr.io/acme/app:v2",
			},
			wantBin:  "docker",
			wantArgs: []string{"build", "-t", "ghcr.io/acme/app:v2", "."},
		},
		{
			name: "docker with image and tag",
			opts: deploy.RunOptions{
				Target: deploy.TargetDocker,
				Dir:    dir,
				Image:  "acme/app",
				Tag:    "v3",
			},
			wantBin:  "docker",
			wantArgs: []string{"build", "-t", "acme/app:v3", "."},
		},
		{
			name: "fly",
			opts: deploy.RunOptions{
				Target: deploy.TargetFly,
				Dir:    dir,
			},
			wantBin:  "flyctl",
			wantArgs: []string{"deploy"},
		},
		{
			name: "railway",
			opts: deploy.RunOptions{
				Target: deploy.TargetRailway,
				Dir:    dir,
			},
			wantBin:  "railway",
			wantArgs: []string{"up"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []recordedRunCall
			var out bytes.Buffer
			opts := tc.opts
			opts.CheckOptions = validCheckOptions(validProdEnv())
			opts.Stdout = &out
			opts.Stderr = io.Discard
			opts.Runner = deploy.CommandRunnerFunc(func(_ context.Context, runDir, bin string, args []string, stdout, _ io.Writer) error {
				calls = append(calls, recordedRunCall{dir: runDir, bin: bin, args: slices.Clone(args)})
				_, _ = io.WriteString(stdout, "deployed\n")
				return nil
			})
			if err := deploy.Run(context.Background(), opts); err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(calls) != 1 {
				t.Fatalf("calls = %d, want 1", len(calls))
			}
			if calls[0].dir != dir || calls[0].bin != tc.wantBin || !slices.Equal(calls[0].args, tc.wantArgs) {
				t.Fatalf("call = %+v, want dir=%q bin=%q args=%v", calls[0], dir, tc.wantBin, tc.wantArgs)
			}
			wantCmd := tc.wantBin + " " + strings.Join(tc.wantArgs, " ")
			if !strings.Contains(out.String(), wantCmd) {
				t.Errorf("stdout %q missing %q", out.String(), wantCmd)
			}
		})
	}
}

func TestRunErrorPropagationAndValidation(t *testing.T) {
	dir := t.TempDir()
	boom := errors.New("exit status 1")
	err := deploy.Run(context.Background(), deploy.RunOptions{
		Target:       deploy.TargetFly,
		Dir:          dir,
		CheckOptions: validCheckOptions(validProdEnv()),
		Stdout:       io.Discard,
		Stderr:       io.Discard,
		Runner: deploy.CommandRunnerFunc(func(context.Context, string, string, []string, io.Writer, io.Writer) error {
			return boom
		}),
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}

	if err := deploy.Run(context.Background(), deploy.RunOptions{Target: deploy.TargetRender, Dir: dir}); !errors.Is(err, deploy.ErrUnsupportedTarget) {
		t.Errorf("render Run err = %v, want ErrUnsupportedTarget", err)
	}
	if err := deploy.Run(context.Background(), deploy.RunOptions{Target: "bogus", Dir: dir}); !errors.Is(err, deploy.ErrInvalidTarget) {
		t.Errorf("bogus Run err = %v, want ErrInvalidTarget", err)
	}
	if err := deploy.Run(context.Background(), deploy.RunOptions{Target: deploy.TargetDocker, Dir: dir, Tag: "-evil"}); !errors.Is(err, deploy.ErrInvalidOption) {
		t.Errorf("bad tag Run err = %v, want ErrInvalidOption", err)
	}
}

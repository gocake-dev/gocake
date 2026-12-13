package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

var (
	// ErrPreflightFailed is returned by Run when preflight checks do not pass.
	ErrPreflightFailed = errors.New("deploy: preflight checks failed")
	// ErrUnsupportedTarget is returned by Run for targets without a remote/build CLI runner.
	ErrUnsupportedTarget = errors.New("deploy: unsupported run target")
)

var (
	validImageRefPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,255}$`)
	validTagPartPattern  = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)
)

// PreflightError reports the CheckReport that blocked Run.
type PreflightError struct {
	Report CheckReport
}

func (e *PreflightError) Error() string {
	var failed []string
	for _, item := range e.Report.Items {
		if item.Status == StatusFail || item.Status == StatusWarn {
			failed = append(failed, fmt.Sprintf("%s (%s): %s", item.Name, item.Status, item.Message))
		}
	}
	if len(failed) == 0 {
		return ErrPreflightFailed.Error()
	}
	return fmt.Sprintf("%s: %s", ErrPreflightFailed.Error(), strings.Join(failed, "; "))
}

// Unwrap allows errors.Is(err, ErrPreflightFailed).
func (e *PreflightError) Unwrap() error { return ErrPreflightFailed }

// CommandRunner executes a deployment CLI command in dir.
type CommandRunner interface {
	Run(ctx context.Context, dir, bin string, args []string, stdout, stderr io.Writer) error
}

// CommandRunnerFunc adapts a function to CommandRunner.
type CommandRunnerFunc func(ctx context.Context, dir, bin string, args []string, stdout, stderr io.Writer) error

// Run invokes f.
func (f CommandRunnerFunc) Run(ctx context.Context, dir, bin string, args []string, stdout, stderr io.Writer) error {
	return f(ctx, dir, bin, args, stdout, stderr)
}

type execCommandRunner struct{}

func (execCommandRunner) Run(ctx context.Context, dir, bin string, args []string, stdout, stderr io.Writer) error {
	var cmd *exec.Cmd
	switch bin {
	case "docker":
		if len(args) != 4 || args[0] != "build" || args[1] != "-t" || args[3] != "." || !validImageRefPattern.MatchString(args[2]) {
			return fmt.Errorf("%w: invalid docker arguments", ErrInvalidOption)
		}
		imageRef := args[2]
		cmd = exec.CommandContext(ctx, "docker", "build", "-t", imageRef, ".") //nolint:gosec // static "docker" binary with imageRef validated by validImageRefPattern and no shell
	case "flyctl":
		if len(args) != 1 || args[0] != "deploy" {
			return fmt.Errorf("%w: invalid flyctl arguments", ErrInvalidOption)
		}
		cmd = exec.CommandContext(ctx, "flyctl", "deploy")
	case "railway":
		if len(args) != 1 || args[0] != "up" {
			return fmt.Errorf("%w: invalid railway arguments", ErrInvalidOption)
		}
		cmd = exec.CommandContext(ctx, "railway", "up")
	default:
		return fmt.Errorf("%w: %q", ErrUnsupportedTarget, bin)
	}
	cmd.Dir = dir
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

// ValidRunTargets returns the targets supported by Run.
func ValidRunTargets() []Target {
	return []Target{
		TargetDocker,
		TargetFly,
		TargetRailway,
	}
}

// RunOptions configures a preflight-gated deployment execution.
type RunOptions struct {
	// Target selects the deployment platform (docker, fly, railway).
	Target Target
	// Dir sets the working directory; defaults to "." when empty.
	Dir string
	// Image sets the Docker image name (and optional :tag) when Target is docker.
	Image string
	// Tag sets the Docker image tag (either full "name:tag" when Image is empty,
	// or appended to Image as "image:tag" when Image omits a tag).
	Tag string
	// DryRun runs preflight checks and prints the deployment command without executing it.
	DryRun bool
	// SkipCheck bypasses preflight validation (false by default).
	SkipCheck bool
	// CheckOptions configures the preflight validation run before deployment.
	CheckOptions CheckOptions
	// Runner executes the deployment command; defaults to os/exec when nil.
	Runner CommandRunner
	// Stdout receives the command preview and stdout; defaults to os.Stdout when nil.
	Stdout io.Writer
	// Stderr receives command stderr; defaults to os.Stderr when nil.
	Stderr io.Writer
}

// BuildRunCommand resolves and validates the binary and arguments for opts.
func BuildRunCommand(opts RunOptions) (bin string, args []string, err error) {
	raw := strings.ToLower(strings.TrimSpace(string(opts.Target)))
	target := Target(raw)
	if !slices.Contains(ValidRunTargets(), target) {
		if _, parseErr := ParseTarget(raw); parseErr == nil {
			return "", nil, fmt.Errorf("%w: %q (run supports docker, fly, railway)", ErrUnsupportedTarget, raw)
		}
		return "", nil, fmt.Errorf("%w: %q (run supports docker, fly, railway)", ErrInvalidTarget, opts.Target)
	}

	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		dir = "."
	}

	switch target {
	case TargetDocker:
		imageRef, err := resolveDockerImage(opts.Image, opts.Tag, dir)
		if err != nil {
			return "", nil, err
		}
		return "docker", []string{"build", "-t", imageRef, "."}, nil
	case TargetFly:
		return "flyctl", []string{"deploy"}, nil
	case TargetRailway:
		return "railway", []string{"up"}, nil
	default:
		return "", nil, fmt.Errorf("%w: %q", ErrUnsupportedTarget, target)
	}
}

func resolveDockerImage(image, tag, dir string) (string, error) {
	img := strings.TrimSpace(image)
	tg := strings.TrimSpace(tag)

	if img != "" && !validImageRefPattern.MatchString(img) {
		return "", fmt.Errorf("%w: image name %q contains invalid characters", ErrInvalidOption, img)
	}
	if tg != "" && (strings.HasPrefix(tg, "-") || strings.HasPrefix(tg, ".")) {
		return "", fmt.Errorf("%w: tag %q must not start with '-' or '.'", ErrInvalidOption, tg)
	}

	var ref string
	switch {
	case img != "" && tg != "":
		if strings.ContainsAny(img, ":@") {
			return "", fmt.Errorf("%w: cannot combine --image %q containing tag/digest with --tag %q", ErrInvalidOption, img, tg)
		}
		if !validTagPartPattern.MatchString(tg) {
			return "", fmt.Errorf("%w: tag %q contains invalid characters", ErrInvalidOption, tg)
		}
		ref = img + ":" + tg
	case img != "":
		if strings.ContainsAny(img, ":@") {
			ref = img
		} else {
			ref = img + ":latest"
		}
	case tg != "":
		if strings.ContainsAny(tg, ":/@") {
			ref = tg
		} else {
			if !validTagPartPattern.MatchString(tg) {
				return "", fmt.Errorf("%w: tag %q contains invalid characters", ErrInvalidOption, tg)
			}
			app, err := resolveAppName("", dir)
			if err != nil {
				return "", err
			}
			ref = app + ":" + tg
		}
	default:
		app, err := resolveAppName("", dir)
		if err != nil {
			return "", err
		}
		ref = app + ":latest"
	}

	if !validImageRefPattern.MatchString(ref) {
		return "", fmt.Errorf("%w: image reference %q contains invalid characters", ErrInvalidOption, ref)
	}
	return ref, nil
}

// Run validates options, runs preflight Check (unless SkipCheck is true), prints
// the exact deployment command to Stdout, and executes it unless DryRun is true.
func Run(ctx context.Context, opts RunOptions) error {
	bin, args, err := BuildRunCommand(opts)
	if err != nil {
		return err
	}

	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		dir = "."
	}
	st, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("deploy: stat directory %q: %w", dir, err)
	}
	if !st.IsDir() {
		return fmt.Errorf("%w: %q is not a directory", ErrInvalidOption, dir)
	}

	if !opts.SkipCheck {
		report := Check(ctx, opts.CheckOptions)
		if !report.OK(opts.CheckOptions.Strict) {
			return &PreflightError{Report: report}
		}
	}

	stdout := opts.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	cmdLine := bin + " " + strings.Join(args, " ")
	if opts.DryRun {
		_, err = fmt.Fprintf(stdout, "[dry-run] %s\n", cmdLine)
		return err
	}
	if _, err := fmt.Fprintf(stdout, "+ %s\n", cmdLine); err != nil {
		return err
	}

	runner := opts.Runner
	if runner == nil {
		runner = execCommandRunner{}
	}
	return runner.Run(ctx, dir, bin, args, stdout, stderr)
}

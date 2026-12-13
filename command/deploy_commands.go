package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/deploy"
	"github.com/gocake-dev/gocake/mailer"
	"github.com/gocake-dev/gocake/migrations"
)

// DeployCheckCommand runs preflight production checks (`cake deploy check`).
type DeployCheckCommand struct {
	console.BaseCommand
	migrationSource *migrations.Source
	// CheckOptions overrides preflight hooks and lookup behavior (primarily for
	// embedding and testing).
	CheckOptions deploy.CheckOptions
}

// NewDeployCheckCommand returns a DeployCheckCommand inspecting migrationSource
// when non-nil.
func NewDeployCheckCommand(migrationSource *migrations.Source) *DeployCheckCommand {
	return &DeployCheckCommand{migrationSource: migrationSource}
}

// Description describes the command in the help listing.
func (c *DeployCheckCommand) Description() string {
	return "Verify production deployment invariants before release."
}

// BuildOptionParser defines --strict and --json.
func (c *DeployCheckCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddOptions(
		console.OptionConfig{
			Name:    "strict",
			Boolean: true,
			Help:    "Fail on warning-level checks such as debug or memory mailer transport.",
		},
		console.OptionConfig{
			Name:    "json",
			Boolean: true,
			Help:    "Print the preflight check report as JSON.",
		},
	)
}

// Execute runs deploy.Check and renders the report in table or JSON format.
func (c *DeployCheckCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	strict, err := args.BooleanOption("strict")
	if err != nil {
		return console.CodeError, err
	}
	jsonOut, err := args.BooleanOption("json")
	if err != nil {
		return console.CodeError, err
	}

	opts := c.CheckOptions
	if strict {
		opts.Strict = true
	}
	if opts.MigrationSource == nil {
		opts.MigrationSource = c.migrationSource
	}
	if opts.TransportFactory == nil && opts.MailerTransport == "" && opts.LookupEnv == nil {
		opts.TransportFactory = mailer.DefaultTransportFactory
	}

	report := deploy.Check(ctx, opts)
	ok := report.OK(opts.Strict)

	if jsonOut {
		payload := struct {
			OK     bool               `json:"ok"`
			Strict bool               `json:"strict"`
			Items  []deploy.CheckItem `json:"items"`
		}{
			OK:     ok,
			Strict: opts.Strict,
			Items:  report.Items,
		}
		data, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return console.CodeError, err
		}
		io.SetOutputAs(console.Raw)
		io.Out(string(data))
	} else {
		if err := renderCheckReport(io, report, opts.Strict); err != nil {
			return console.CodeError, err
		}
	}

	if !ok {
		return console.CodeError, nil
	}
	return console.CodeSuccess, nil
}

func renderCheckReport(io *console.ConsoleIo, report deploy.CheckReport, strict bool) error {
	rows := make([][]string, 0, len(report.Items)+1)
	rows = append(rows, []string{"Check", "Status", "Message"})
	var remediations []string
	for _, item := range report.Items {
		status := styledCheckStatus(item.Status)
		rows = append(rows, []string{item.Name, status, item.Message})
		if item.Remediation != "" && (item.Status == deploy.StatusFail || item.Status == deploy.StatusWarn) {
			remediations = append(remediations, fmt.Sprintf("  %s: %s", item.Name, item.Remediation))
		}
	}
	if err := console.NewTableHelper(io).Output(rows); err != nil {
		return err
	}
	if len(remediations) > 0 {
		io.Out()
		io.Out("<comment>Remediation:</comment>")
		for _, line := range remediations {
			io.Out(line)
		}
	}
	io.Out()
	if report.OK(strict) {
		io.Success("All production preflight checks passed.")
	} else {
		io.Error("Production preflight checks failed.")
	}
	return nil
}

func styledCheckStatus(status deploy.CheckStatus) string {
	switch status {
	case deploy.StatusPass:
		return "<success>PASS</success>"
	case deploy.StatusWarn:
		return "<warning>WARN</warning>"
	case deploy.StatusFail:
		return "<error>FAIL</error>"
	case deploy.StatusSkip:
		return "<comment>SKIP</comment>"
	default:
		return strings.ToUpper(string(status))
	}
}

// DeployInitCommand generates production deployment files (`cake deploy init`).
type DeployInitCommand struct {
	console.BaseCommand
}

// NewDeployInitCommand returns a DeployInitCommand.
func NewDeployInitCommand() *DeployInitCommand {
	return &DeployInitCommand{}
}

// Description describes the command in the help listing.
func (c *DeployInitCommand) Description() string {
	return "Generate production deployment configuration files."
}

// BuildOptionParser defines --target, --app, --dir, --port, --worker, --force, and --domain.
func (c *DeployInitCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddOptions(
		console.OptionConfig{
			Name:    "target",
			Short:   "t",
			Default: string(deploy.TargetDocker),
			Choices: []string{
				string(deploy.TargetDocker),
				string(deploy.TargetFly),
				string(deploy.TargetRailway),
				string(deploy.TargetRender),
				string(deploy.TargetSystemd),
			},
			Help: "Deployment target platform.",
		},
		console.OptionConfig{
			Name:  "app",
			Short: "a",
			Help:  "Application name (defaults to directory name).",
		},
		console.OptionConfig{
			Name:    "dir",
			Short:   "d",
			Default: ".",
			Help:    "Output directory for generated deployment files.",
		},
		console.OptionConfig{
			Name:    "port",
			Short:   "p",
			Default: strconv.Itoa(deploy.DefaultPort),
			Help:    "HTTP port exposed by the application.",
		},
		console.OptionConfig{
			Name:    "worker",
			Short:   "w",
			Boolean: true,
			Help:    "Include a background jobs worker process or service definition.",
		},
		console.OptionConfig{
			Name:    "force",
			Short:   "f",
			Boolean: true,
			Help:    "Overwrite existing files.",
		},
		console.OptionConfig{
			Name: "domain",
			Help: "Domain name for Caddyfile automatic HTTPS (systemd target).",
		},
	)
}

// Execute generates deployment files via deploy.Init.
func (c *DeployInitCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	target, err := args.Option("target")
	if err != nil {
		return console.CodeError, err
	}
	app, err := args.Option("app")
	if err != nil {
		return console.CodeError, err
	}
	dir, err := args.Option("dir")
	if err != nil {
		return console.CodeError, err
	}
	portArg, err := args.Option("port")
	if err != nil {
		return console.CodeError, err
	}
	port, err := strconv.Atoi(portArg)
	if err != nil || port < 1 || port > 65535 {
		io.Error(fmt.Sprintf("Invalid port `%s`: it must be a number from 1 to 65535.", portArg))
		return console.CodeError, nil
	}
	worker, err := args.BooleanOption("worker")
	if err != nil {
		return console.CodeError, err
	}
	force, err := args.BooleanOption("force")
	if err != nil {
		return console.CodeError, err
	}
	domain, err := args.Option("domain")
	if err != nil {
		return console.CodeError, err
	}

	res, err := deploy.Init(deploy.InitOptions{
		Target: deploy.Target(target),
		Dir:    dir,
		App:    app,
		Port:   port,
		Worker: worker,
		Force:  force,
		Domain: domain,
	})
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}

	io.Success(fmt.Sprintf("Generated %s deployment files in %s:", res.Target, res.Dir))
	for _, file := range res.Files {
		io.Out("  " + file)
	}
	io.Info("Review .env.example and run `cake deploy check` before deploying.")
	return console.CodeSuccess, nil
}

// DeployRunCommand runs preflight checks and deploys (`cake deploy run`).
type DeployRunCommand struct {
	console.BaseCommand
	migrationSource *migrations.Source
	// RunOptions allows tests and callers to inject Runner, CheckOptions, and defaults.
	RunOptions deploy.RunOptions
}

// NewDeployRunCommand returns a DeployRunCommand using migrationSource for preflight checks.
func NewDeployRunCommand(migrationSource *migrations.Source) *DeployRunCommand {
	return &DeployRunCommand{migrationSource: migrationSource}
}

// Description describes the command in the help listing.
func (c *DeployRunCommand) Description() string {
	return "Run preflight checks and execute deployment for Docker, Fly.io, or Railway."
}

// BuildOptionParser defines --target, --tag, --image, --dir, --strict, and --dry-run.
func (c *DeployRunCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddOptions(
		console.OptionConfig{
			Name:    "target",
			Short:   "t",
			Default: string(deploy.TargetDocker),
			Choices: []string{
				string(deploy.TargetDocker),
				string(deploy.TargetFly),
				string(deploy.TargetRailway),
			},
			Help: "Deployment target platform.",
		},
		console.OptionConfig{
			Name:  "tag",
			Short: "T",
			Help:  "Docker image tag (e.g. myapp:v1 or v1).",
		},
		console.OptionConfig{
			Name:  "image",
			Short: "i",
			Help:  "Docker image name.",
		},
		console.OptionConfig{
			Name:    "dir",
			Short:   "d",
			Default: ".",
			Help:    "Application directory.",
		},
		console.OptionConfig{
			Name:    "strict",
			Boolean: true,
			Help:    "Fail preflight checks on warnings (such as debug or memory mailer transport).",
		},
		console.OptionConfig{
			Name:    "dry-run",
			Boolean: true,
			Help:    "Run preflight checks and print the deployment command without executing it.",
		},
	)
}

// Execute runs deploy.Run with the parsed CLI options.
func (c *DeployRunCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	target, err := args.Option("target")
	if err != nil {
		return console.CodeError, err
	}
	tag, err := args.Option("tag")
	if err != nil {
		return console.CodeError, err
	}
	image, err := args.Option("image")
	if err != nil {
		return console.CodeError, err
	}
	dir, err := args.Option("dir")
	if err != nil {
		return console.CodeError, err
	}
	strict, err := args.BooleanOption("strict")
	if err != nil {
		return console.CodeError, err
	}
	dryRun, err := args.BooleanOption("dry-run")
	if err != nil {
		return console.CodeError, err
	}

	opts := c.RunOptions
	opts.Target = deploy.Target(target)
	if tag != "" {
		opts.Tag = tag
	}
	if image != "" {
		opts.Image = image
	}
	if opts.Dir == "" || dir != "." {
		opts.Dir = dir
	}
	if strict {
		opts.CheckOptions.Strict = true
	}
	if dryRun {
		opts.DryRun = true
	}
	if opts.CheckOptions.MigrationSource == nil {
		opts.CheckOptions.MigrationSource = c.migrationSource
	}
	if opts.CheckOptions.TransportFactory == nil && opts.CheckOptions.MailerTransport == "" && opts.CheckOptions.LookupEnv == nil {
		opts.CheckOptions.TransportFactory = mailer.DefaultTransportFactory
	}

	var outWriter, errWriter *consoleLineWriter
	if opts.Stdout == nil {
		outWriter = newConsoleLineWriter(io, false)
		opts.Stdout = outWriter
	}
	if opts.Stderr == nil {
		errWriter = newConsoleLineWriter(io, true)
		opts.Stderr = errWriter
	}

	err = deploy.Run(ctx, opts)
	if outWriter != nil {
		outWriter.Flush()
	}
	if errWriter != nil {
		errWriter.Flush()
	}
	if err != nil {
		if pfErr, ok := errors.AsType[*deploy.PreflightError](err); ok {
			_ = renderCheckReport(io, pfErr.Report, opts.CheckOptions.Strict)
		}
		io.Error(err.Error())
		return console.CodeError, nil
	}
	return console.CodeSuccess, nil
}

type consoleLineWriter struct {
	io    *console.ConsoleIo
	isErr bool
	buf   bytes.Buffer
}

func newConsoleLineWriter(io *console.ConsoleIo, isErr bool) *consoleLineWriter {
	return &consoleLineWriter{io: io, isErr: isErr}
}

func (w *consoleLineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		idx := bytes.IndexByte(p, '\n')
		if idx < 0 {
			w.buf.Write(p)
			break
		}
		w.buf.Write(p[:idx])
		w.emit(strings.TrimSuffix(w.buf.String(), "\r"))
		w.buf.Reset()
		p = p[idx+1:]
	}
	return n, nil
}

func (w *consoleLineWriter) Flush() {
	if w.buf.Len() == 0 {
		return
	}
	w.emit(strings.TrimSuffix(w.buf.String(), "\r"))
	w.buf.Reset()
}

func (w *consoleLineWriter) emit(line string) {
	if w.isErr {
		w.io.Err(line)
	} else {
		w.io.Out(line)
	}
}

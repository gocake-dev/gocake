package deploy

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// DefaultPort is the default HTTP port exposed in generated deployment files.
const DefaultPort = 8080

// Target identifies a supported deployment platform.
type Target string

const (
	// TargetDocker generates Dockerfile, .dockerignore, and .env.example.
	TargetDocker Target = "docker"
	// TargetFly generates Docker files plus fly.toml for Fly.io.
	TargetFly Target = "fly"
	// TargetRailway generates Docker files plus railway.json for Railway.
	TargetRailway Target = "railway"
	// TargetRender generates Docker files plus render.yaml for Render.
	TargetRender Target = "render"
	// TargetSystemd generates .env.example, <app>.service, and Caddyfile.
	TargetSystemd Target = "systemd"
)

var (
	// ErrInvalidTarget is returned when an unknown or unsupported deployment target is provided.
	ErrInvalidTarget = errors.New("deploy: invalid target")
	// ErrInvalidOption is returned when an InitOptions or RunOptions value fails validation.
	ErrInvalidOption = errors.New("deploy: invalid option")
	// ErrFilesExist is returned when Init would overwrite existing files without Force.
	ErrFilesExist = errors.New("deploy: target files already exist")
)

var (
	validAppPattern    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	validDomainPattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]*[a-zA-Z0-9])?(:[0-9]{1,5})?$`)
	validCmdPkgPattern = regexp.MustCompile(`^[a-zA-Z0-9_./-]+$`)
)

// ValidTargets returns all supported Init targets in deterministic order.
func ValidTargets() []Target {
	return []Target{
		TargetDocker,
		TargetFly,
		TargetRailway,
		TargetRender,
		TargetSystemd,
	}
}

// ParseTarget validates and normalizes a target name.
func ParseTarget(raw string) (Target, error) {
	t := Target(strings.ToLower(strings.TrimSpace(raw)))
	if slices.Contains(ValidTargets(), t) {
		return t, nil
	}
	return "", fmt.Errorf("%w: %q (valid targets: docker, fly, railway, render, systemd)", ErrInvalidTarget, raw)
}

// InitOptions configures deployment file generation.
type InitOptions struct {
	// Target selects the deployment platform (docker, fly, railway, render, systemd).
	Target Target
	// Dir is the output directory; defaults to "." when empty.
	Dir string
	// App names the service and systemd unit; inferred from Dir when empty.
	App string
	// Port sets the exposed HTTP port; defaults to DefaultPort (8080) when 0.
	Port int
	// Worker adds a background jobs worker process/service when supported.
	Worker bool
	// Force allows overwriting existing files.
	Force bool
	// Domain sets the site address in the generated Caddyfile for systemd;
	// defaults to "app.example.com".
	Domain string
	// CmdPkg sets the Go package built in Dockerfile; defaults to "./cmd/cake"
	// when cmd/cake/main.go exists under Dir, otherwise ".".
	CmdPkg string
}

// InitResult reports the files written by Init.
type InitResult struct {
	Target Target   `json:"target"`
	Dir    string   `json:"dir"`
	App    string   `json:"app"`
	Port   int      `json:"port"`
	Files  []string `json:"files"`
}

type plannedFile struct {
	relPath string
	content string
}

// Init generates clean, editable deployment configuration files into opts.Dir
// without overwriting existing files unless opts.Force is true.
func Init(opts InitOptions) (InitResult, error) {
	target, err := ParseTarget(string(opts.Target))
	if err != nil {
		return InitResult{}, err
	}

	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		dir = "."
	}
	cleanDir := filepath.Clean(dir)

	port := opts.Port
	if port == 0 {
		port = DefaultPort
	}
	if port < 1 || port > 65535 {
		return InitResult{}, fmt.Errorf("%w: port %d must be between 1 and 65535", ErrInvalidOption, port)
	}

	app, err := resolveAppName(opts.App, cleanDir)
	if err != nil {
		return InitResult{}, err
	}

	domain, err := resolveDomain(opts.Domain)
	if err != nil {
		return InitResult{}, err
	}

	cmdPkg, err := resolveCmdPkg(opts.CmdPkg, cleanDir)
	if err != nil {
		return InitResult{}, err
	}

	files, err := buildTargetFiles(target, app, port, domain, cmdPkg, opts.Worker)
	if err != nil {
		return InitResult{}, err
	}

	if !opts.Force {
		if err := checkNoConflicts(cleanDir, files); err != nil {
			return InitResult{}, err
		}
	}

	if err := os.MkdirAll(cleanDir, 0o750); err != nil {
		return InitResult{}, fmt.Errorf("deploy: create output directory: %w", err)
	}

	written := make([]string, 0, len(files))
	for _, f := range files {
		dest := filepath.Join(cleanDir, f.relPath)
		if err := os.WriteFile(dest, []byte(f.content), 0o600); err != nil {
			return InitResult{}, fmt.Errorf("deploy: write %s: %w", f.relPath, err)
		}
		written = append(written, f.relPath)
	}

	return InitResult{
		Target: target,
		Dir:    cleanDir,
		App:    app,
		Port:   port,
		Files:  written,
	}, nil
}

func checkNoConflicts(dir string, files []plannedFile) error {
	var conflicts []string
	for _, f := range files {
		dest := filepath.Join(dir, f.relPath)
		_, err := os.Stat(dest)
		switch {
		case err == nil:
			conflicts = append(conflicts, f.relPath)
		case !errors.Is(err, os.ErrNotExist):
			return fmt.Errorf("deploy: stat %s: %w", f.relPath, err)
		}
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("%w: %s (pass --force to overwrite)", ErrFilesExist, strings.Join(conflicts, ", "))
	}
	return nil
}

func resolveAppName(raw, dir string) (string, error) {
	if raw != "" {
		if !validAppPattern.MatchString(raw) {
			return "", fmt.Errorf("%w: app name %q must match %s", ErrInvalidOption, raw, validAppPattern.String())
		}
		return raw, nil
	}
	abs, err := filepath.Abs(dir)
	base := filepath.Base(dir)
	if err == nil {
		base = filepath.Base(abs)
	}
	slug := sanitizeSlug(base)
	if slug == "" {
		slug = "gocake-app"
	}
	return slug, nil
}

func sanitizeSlug(s string) string {
	lower := strings.ToLower(s)
	var b strings.Builder
	prevDash := false
	for i := range len(lower) {
		c := lower[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 63 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func resolveDomain(raw string) (string, error) {
	if raw == "" {
		return "app.example.com", nil
	}
	if !validDomainPattern.MatchString(raw) {
		return "", fmt.Errorf("%w: domain %q contains invalid characters", ErrInvalidOption, raw)
	}
	return raw, nil
}

func resolveCmdPkg(raw, dir string) (string, error) {
	if raw == "" {
		if st, err := os.Stat(filepath.Join(dir, "cmd", "cake", "main.go")); err == nil && !st.IsDir() {
			return "./cmd/cake", nil
		}
		return ".", nil
	}
	if !validCmdPkgPattern.MatchString(raw) || strings.HasPrefix(raw, "-") {
		return "", fmt.Errorf("%w: cmd package %q contains invalid characters", ErrInvalidOption, raw)
	}
	return raw, nil
}

func buildTargetFiles(target Target, app string, port int, domain, cmdPkg string, worker bool) ([]plannedFile, error) {
	switch target {
	case TargetDocker:
		return []plannedFile{
			{relPath: "Dockerfile", content: renderDockerfile(port, cmdPkg)},
			{relPath: ".dockerignore", content: renderDockerignore()},
			{relPath: ".env.example", content: renderEnvExample(port)},
		}, nil
	case TargetFly:
		return []plannedFile{
			{relPath: "Dockerfile", content: renderDockerfile(port, cmdPkg)},
			{relPath: ".dockerignore", content: renderDockerignore()},
			{relPath: ".env.example", content: renderEnvExample(port)},
			{relPath: "fly.toml", content: renderFlyTOML(app, port, worker)},
		}, nil
	case TargetRailway:
		railwayJSON, err := renderRailwayJSON(port)
		if err != nil {
			return nil, err
		}
		return []plannedFile{
			{relPath: "Dockerfile", content: renderDockerfile(port, cmdPkg)},
			{relPath: ".dockerignore", content: renderDockerignore()},
			{relPath: ".env.example", content: renderEnvExample(port)},
			{relPath: "railway.json", content: railwayJSON},
		}, nil
	case TargetRender:
		return []plannedFile{
			{relPath: "Dockerfile", content: renderDockerfile(port, cmdPkg)},
			{relPath: ".dockerignore", content: renderDockerignore()},
			{relPath: ".env.example", content: renderEnvExample(port)},
			{relPath: "render.yaml", content: renderRenderYAML(app, port, worker)},
		}, nil
	case TargetSystemd:
		files := []plannedFile{
			{relPath: ".env.example", content: renderEnvExample(port)},
			{relPath: app + ".service", content: renderSystemdService(app, port)},
		}
		if worker {
			files = append(files, plannedFile{
				relPath: app + "-worker.service",
				content: renderSystemdWorkerService(app),
			})
		}
		files = append(files, plannedFile{
			relPath: "Caddyfile",
			content: renderCaddyfile(domain, port),
		})
		return files, nil
	default:
		return nil, fmt.Errorf("%w: %q", ErrInvalidTarget, target)
	}
}

func renderDockerfile(port int, cmdPkg string) string {
	p := strconv.Itoa(port)
	return fmt.Sprintf(`# syntax=docker/dockerfile:1

FROM golang:1.27 AS builder

WORKDIR /src

COPY go.mod go.sum* ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/app %s
RUN mkdir -p /out/templates /out/webroot && \
	([ ! -d templates ] || cp -r templates/. /out/templates/) && \
	([ ! -d webroot ] || cp -r webroot/. /out/webroot/)

FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app
COPY --from=builder --chown=nonroot:nonroot /out/app /app/app
COPY --from=builder --chown=nonroot:nonroot /out/templates /app/templates
COPY --from=builder --chown=nonroot:nonroot /out/webroot /app/webroot

ENV PORT=%s
ENV DEBUG=false

EXPOSE %s
USER nonroot:nonroot

CMD ["/app/app", "server", "-H", "0.0.0.0", "-p", "%s"]
`, cmdPkg, p, p, p)
}

func renderDockerignore() string {
	return `.git
.gitignore
.env
.env.*
!.env.example
.cache
.ralph
.worktrees
tmp
dist
bin
docs
*.sqlite
*.sqlite3
*.db
*.log
`
}

func renderEnvExample(port int) string {
	return fmt.Sprintf(`# Application & Security
DEBUG=false
SECURITY_SALT=replace-with-at-least-32-random-bytes
APP_FULL_BASE_URL=https://app.example.com
APP_BASE_PATH=

# HTTP Server & Trusted Proxies
PORT=%d
HOST=0.0.0.0
TRUST_PROXY=true
TRUSTED_PROXIES=127.0.0.1/32,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16
SERVER_READ_TIMEOUT=15s
SERVER_WRITE_TIMEOUT=30s
SERVER_IDLE_TIMEOUT=120s
MAX_REQUEST_BODY=10485760

# Database
DATABASE_URL=postgres://app:password@127.0.0.1:5432/app?sslmode=require
# DATABASE_URL=mysql://app:password@127.0.0.1:3306/app
# DATABASE_URL=sqlite:///data/app.sqlite

# Mailer
MAILER_URL=smtp://user:password@smtp.example.com:587?tls=true
# MAILER_URL=resend://?apiKey=re_example
MAIL_FROM=noreply@example.com

# Authentication & Sessions
SESSION_COOKIE_SECURE=true
OAUTH_CLIENT_ID=
OAUTH_CLIENT_SECRET=

# Background Jobs
JOBS_WORKER_CONCURRENCY=4
JOBS_POLL_INTERVAL=1s
JOBS_QUEUES=default,mailers
`, port)
}

func renderFlyTOML(app string, port int, worker bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, `app = %q
primary_region = "iad"

[build]
  dockerfile = "Dockerfile"

[env]
  DEBUG = "false"
  PORT = %q

[deploy]
  release_command = "/app/app migrations migrate"

[processes]
  app = %q
`, app, strconv.Itoa(port), fmt.Sprintf("/app/app server -H 0.0.0.0 -p %d", port))
	if worker {
		b.WriteString(`  worker = "/app/app jobs work"` + "\n")
	}
	fmt.Fprintf(&b, `
[http_service]
  internal_port = %d
  force_https = true
  auto_stop_machines = "stop"
  auto_start_machines = true
  min_machines_running = 1
  processes = ["app"]

  [[http_service.checks]]
    grace_period = "10s"
    interval = "15s"
    method = "GET"
    path = "/healthz"
    timeout = "5s"
`, port)
	return b.String()
}

type railwayConfig struct {
	Schema string        `json:"$schema"`
	Build  railwayBuild  `json:"build"`
	Deploy railwayDeploy `json:"deploy"`
}

type railwayBuild struct {
	Builder        string `json:"builder"`
	DockerfilePath string `json:"dockerfilePath"`
}

type railwayDeploy struct {
	StartCommand            string   `json:"startCommand"`
	PreDeployCommand        []string `json:"preDeployCommand"`
	HealthcheckPath         string   `json:"healthcheckPath"`
	HealthcheckTimeout      int      `json:"healthcheckTimeout"`
	RestartPolicyType       string   `json:"restartPolicyType"`
	RestartPolicyMaxRetries int      `json:"restartPolicyMaxRetries"`
}

func renderRailwayJSON(port int) (string, error) {
	cfg := railwayConfig{
		Schema: "https://railway.com/railway.schema.json",
		Build: railwayBuild{
			Builder:        "DOCKERFILE",
			DockerfilePath: "Dockerfile",
		},
		Deploy: railwayDeploy{
			StartCommand:            fmt.Sprintf("/app/app server -H 0.0.0.0 -p %d", port),
			PreDeployCommand:        []string{"/app/app", "migrations", "migrate"},
			HealthcheckPath:         "/healthz",
			HealthcheckTimeout:      60,
			RestartPolicyType:       "ON_FAILURE",
			RestartPolicyMaxRetries: 10,
		},
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", fmt.Errorf("deploy: marshal railway.json: %w", err)
	}
	return string(out) + "\n", nil
}

func renderRenderYAML(app string, port int, worker bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, `services:
  - type: web
    name: %s
    runtime: docker
    dockerfilePath: ./Dockerfile
    healthCheckPath: /healthz
    envVars:
      - key: DEBUG
        value: "false"
      - key: PORT
        value: %q
      - key: TRUST_PROXY
        value: "true"
      - key: SECURITY_SALT
        generateValue: true
      - key: APP_FULL_BASE_URL
        sync: false
      - key: DATABASE_URL
        sync: false
`, app, strconv.Itoa(port))
	if worker {
		fmt.Fprintf(&b, `
  - type: worker
    name: %s-worker
    runtime: docker
    dockerfilePath: ./Dockerfile
    dockerCommand: /app/app jobs work
    envVars:
      - key: DEBUG
        value: "false"
      - key: SECURITY_SALT
        sync: false
      - key: DATABASE_URL
        sync: false
`, app)
	}
	return b.String()
}

func renderSystemdService(app string, port int) string {
	return fmt.Sprintf(`[Unit]
Description=%s GoCake web server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=%s
Group=%s
DynamicUser=yes
WorkingDirectory=/opt/%s
EnvironmentFile=/etc/%s/%s.env
ExecStartPre=/opt/%s/%s migrations migrate
ExecStart=/opt/%s/%s server -H 127.0.0.1 -p %d
Restart=on-failure
RestartSec=5s
TimeoutStopSec=30s

# Security hardening
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
StateDirectory=%s
RestrictSUIDSGID=true
LockPersonality=true
MemoryDenyWriteExecute=true
CapabilityBoundingSet=
AmbientCapabilities=

[Install]
WantedBy=multi-user.target
`, app, app, app, app, app, app, app, app, app, app, port, app)
}

func renderSystemdWorkerService(app string) string {
	return fmt.Sprintf(`[Unit]
Description=%s GoCake background jobs worker
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=%s
Group=%s
DynamicUser=yes
WorkingDirectory=/opt/%s
EnvironmentFile=/etc/%s/%s.env
ExecStart=/opt/%s/%s jobs work
Restart=on-failure
RestartSec=5s
TimeoutStopSec=30s

# Security hardening
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
StateDirectory=%s
RestrictSUIDSGID=true
LockPersonality=true
MemoryDenyWriteExecute=true
CapabilityBoundingSet=
AmbientCapabilities=

[Install]
WantedBy=multi-user.target
`, app, app, app, app, app, app, app, app, app)
}

func renderCaddyfile(domain string, port int) string {
	return fmt.Sprintf(`%s {
	encode zstd gzip

	reverse_proxy 127.0.0.1:%d {
		header_up X-Forwarded-Proto {scheme}
		header_up X-Forwarded-Host {host}
		health_uri /healthz
		health_interval 15s
		health_timeout 5s
	}
}
`, domain, port)
}

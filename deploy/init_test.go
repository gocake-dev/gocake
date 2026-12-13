package deploy_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/deploy"
)

func readGenerated(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

func TestInitAllTargetsDeterministicAndValid(t *testing.T) {
	targets := []struct {
		target    deploy.Target
		worker    bool
		wantFiles []string
	}{
		{deploy.TargetDocker, false, []string{"Dockerfile", ".dockerignore", ".env.example"}},
		{deploy.TargetFly, false, []string{"Dockerfile", ".dockerignore", ".env.example", "fly.toml"}},
		{deploy.TargetFly, true, []string{"Dockerfile", ".dockerignore", ".env.example", "fly.toml"}},
		{deploy.TargetRailway, false, []string{"Dockerfile", ".dockerignore", ".env.example", "railway.json"}},
		{deploy.TargetRender, false, []string{"Dockerfile", ".dockerignore", ".env.example", "render.yaml"}},
		{deploy.TargetRender, true, []string{"Dockerfile", ".dockerignore", ".env.example", "render.yaml"}},
		{deploy.TargetSystemd, false, []string{".env.example", "myapp.service", "Caddyfile"}},
		{deploy.TargetSystemd, true, []string{".env.example", "myapp.service", "myapp-worker.service", "Caddyfile"}},
	}

	for _, tc := range targets {
		name := string(tc.target)
		if tc.worker {
			name += "+worker"
		}
		t.Run(name, func(t *testing.T) {
			dirA := t.TempDir()
			dirB := t.TempDir()

			resA, err := deploy.Init(deploy.InitOptions{
				Target: tc.target,
				Dir:    dirA,
				App:    "myapp",
				Worker: tc.worker,
			})
			if err != nil {
				t.Fatalf("Init(A): %v", err)
			}
			resB, err := deploy.Init(deploy.InitOptions{
				Target: tc.target,
				Dir:    dirB,
				App:    "myapp",
				Worker: tc.worker,
			})
			if err != nil {
				t.Fatalf("Init(B): %v", err)
			}

			if !slices.Equal(resA.Files, tc.wantFiles) {
				t.Fatalf("Files = %v, want %v", resA.Files, tc.wantFiles)
			}
			if !slices.Equal(resA.Files, resB.Files) {
				t.Fatalf("non-deterministic file list: %v vs %v", resA.Files, resB.Files)
			}
			for _, f := range resA.Files {
				a := readGenerated(t, dirA, f)
				b := readGenerated(t, dirB, f)
				if a != b {
					t.Errorf("file %s is non-deterministic", f)
				}
			}

			envExample := readGenerated(t, dirA, ".env.example")
			for _, key := range []string{
				"DEBUG=false",
				"SECURITY_SALT=",
				"APP_FULL_BASE_URL=",
				"TRUSTED_PROXIES=",
				"DATABASE_URL=",
				"MAILER_URL=",
				"SESSION_COOKIE_SECURE=",
				"JOBS_WORKER_CONCURRENCY=",
			} {
				if !strings.Contains(envExample, key) {
					t.Errorf(".env.example missing %q", key)
				}
			}
		})
	}
}

func TestInitTargetContents(t *testing.T) {
	t.Run("docker", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := deploy.Init(deploy.InitOptions{
			Target: deploy.TargetDocker,
			Dir:    dir,
			App:    "shop",
			Port:   9090,
		}); err != nil {
			t.Fatal(err)
		}
		df := readGenerated(t, dir, "Dockerfile")
		for _, want := range []string{
			"FROM golang:1.27 AS builder",
			"CGO_ENABLED=0",
			"mkdir -p /out/templates /out/webroot",
			"FROM gcr.io/distroless/static-debian12:nonroot",
			"COPY --from=builder --chown=nonroot:nonroot /out/templates /app/templates",
			"COPY --from=builder --chown=nonroot:nonroot /out/webroot /app/webroot",
			"EXPOSE 9090",
			"USER nonroot:nonroot",
			`CMD ["/app/app", "server", "-H", "0.0.0.0", "-p", "9090"]`,
		} {
			if !strings.Contains(df, want) {
				t.Errorf("Dockerfile missing %q:\n%s", want, df)
			}
		}
		di := readGenerated(t, dir, ".dockerignore")
		if !strings.Contains(di, ".env\n") || !strings.Contains(di, "*.sqlite\n") {
			t.Errorf(".dockerignore missing expected entries:\n%s", di)
		}
	})

	t.Run("fly", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := deploy.Init(deploy.InitOptions{
			Target: deploy.TargetFly,
			Dir:    dir,
			App:    "blog",
			Worker: true,
		}); err != nil {
			t.Fatal(err)
		}
		fly := readGenerated(t, dir, "fly.toml")
		for _, want := range []string{
			`app = "blog"`,
			`release_command = "/app/app migrations migrate"`,
			`internal_port = 8080`,
			`path = "/healthz"`,
			`worker = "/app/app jobs work"`,
		} {
			if !strings.Contains(fly, want) {
				t.Errorf("fly.toml missing %q:\n%s", want, fly)
			}
		}
	})

	t.Run("railway", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := deploy.Init(deploy.InitOptions{
			Target: deploy.TargetRailway,
			Dir:    dir,
			App:    "depot",
		}); err != nil {
			t.Fatal(err)
		}
		raw := readGenerated(t, dir, "railway.json")
		var parsed struct {
			Schema string `json:"$schema"`
			Build  struct {
				Builder        string `json:"builder"`
				DockerfilePath string `json:"dockerfilePath"`
			} `json:"build"`
			Deploy struct {
				HealthcheckPath   string `json:"healthcheckPath"`
				RestartPolicyType string `json:"restartPolicyType"`
			} `json:"deploy"`
		}
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			t.Fatalf("railway.json invalid JSON: %v\n%s", err, raw)
		}
		if parsed.Schema == "" || parsed.Build.Builder != "DOCKERFILE" ||
			parsed.Deploy.HealthcheckPath != "/healthz" || parsed.Deploy.RestartPolicyType != "ON_FAILURE" {
			t.Fatalf("unexpected railway.json: %+v", parsed)
		}
	})

	t.Run("render", func(t *testing.T) {
		dirNoWorker := t.TempDir()
		if _, err := deploy.Init(deploy.InitOptions{
			Target: deploy.TargetRender,
			Dir:    dirNoWorker,
			App:    "notes",
		}); err != nil {
			t.Fatal(err)
		}
		yNoWorker := readGenerated(t, dirNoWorker, "render.yaml")
		if !strings.Contains(yNoWorker, "healthCheckPath: /healthz") || strings.Contains(yNoWorker, "type: worker") {
			t.Errorf("unexpected render.yaml without worker:\n%s", yNoWorker)
		}

		dirWorker := t.TempDir()
		if _, err := deploy.Init(deploy.InitOptions{
			Target: deploy.TargetRender,
			Dir:    dirWorker,
			App:    "notes",
			Worker: true,
		}); err != nil {
			t.Fatal(err)
		}
		yWorker := readGenerated(t, dirWorker, "render.yaml")
		if !strings.Contains(yWorker, "type: worker") || !strings.Contains(yWorker, "name: notes-worker") {
			t.Errorf("render.yaml missing worker:\n%s", yWorker)
		}
	})

	t.Run("systemd", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := deploy.Init(deploy.InitOptions{
			Target: deploy.TargetSystemd,
			Dir:    dir,
			App:    "billing",
			Domain: "billing.example.com",
			Worker: true,
		}); err != nil {
			t.Fatal(err)
		}
		unit := readGenerated(t, dir, "billing.service")
		for _, want := range []string{
			"DynamicUser=yes",
			"User=billing",
			"EnvironmentFile=/etc/billing/billing.env",
			"Restart=on-failure",
			"NoNewPrivileges=true",
			"ExecStart=/opt/billing/billing server -H 127.0.0.1 -p 8080",
		} {
			if !strings.Contains(unit, want) {
				t.Errorf("billing.service missing %q:\n%s", want, unit)
			}
		}
		caddy := readGenerated(t, dir, "Caddyfile")
		if !strings.Contains(caddy, "billing.example.com {") || !strings.Contains(caddy, "reverse_proxy 127.0.0.1:8080") {
			t.Errorf("Caddyfile unexpected:\n%s", caddy)
		}
		workerUnit := readGenerated(t, dir, "billing-worker.service")
		if !strings.Contains(workerUnit, "ExecStart=/opt/billing/billing jobs work") {
			t.Errorf("billing-worker.service unexpected:\n%s", workerUnit)
		}
	})
}

func TestInitOverwriteProtection(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, ".env.example")
	if err := os.WriteFile(existing, []byte("KEEP_ME=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := deploy.Init(deploy.InitOptions{
		Target: deploy.TargetFly,
		Dir:    dir,
		App:    "myapp",
	})
	if !errors.Is(err, deploy.ErrFilesExist) {
		t.Fatalf("Init without Force: err = %v, want ErrFilesExist", err)
	}
	if !strings.Contains(err.Error(), ".env.example") {
		t.Errorf("error %q should name conflicting file .env.example", err.Error())
	}

	// Existing file untouched and no partial files written.
	if got := readGenerated(t, dir, ".env.example"); got != "KEEP_ME=1\n" {
		t.Errorf(".env.example was modified: %q", got)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "fly.toml")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("fly.toml should not exist after aborted Init, statErr=%v", statErr)
	}

	// Force: true overwrites cleanly.
	res, err := deploy.Init(deploy.InitOptions{
		Target: deploy.TargetFly,
		Dir:    dir,
		App:    "myapp",
		Force:  true,
	})
	if err != nil {
		t.Fatalf("Init with Force: %v", err)
	}
	if len(res.Files) != 4 {
		t.Fatalf("Files = %v, want 4 files", res.Files)
	}
	if got := readGenerated(t, dir, ".env.example"); got == "KEEP_ME=1\n" {
		t.Error(".env.example was not overwritten with Force=true")
	}
}

func TestInitCmdCakeAutoDetectionAndValidation(t *testing.T) {
	dir := t.TempDir()
	cakeDir := filepath.Join(dir, "cmd", "cake")
	if err := os.MkdirAll(cakeDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cakeDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := deploy.Init(deploy.InitOptions{
		Target: deploy.TargetDocker,
		Dir:    dir,
		App:    "cakeapp",
	}); err != nil {
		t.Fatal(err)
	}
	df := readGenerated(t, dir, "Dockerfile")
	if !strings.Contains(df, "go build -trimpath -ldflags=\"-s -w\" -o /out/app ./cmd/cake") {
		t.Errorf("Dockerfile did not auto-detect ./cmd/cake:\n%s", df)
	}

	for _, bad := range []deploy.InitOptions{
		{Target: "unknown", Dir: dir},
		{Target: deploy.TargetDocker, Dir: dir, Port: -1},
		{Target: deploy.TargetDocker, Dir: dir, Port: 70000},
		{Target: deploy.TargetSystemd, Dir: dir, App: "../evil"},
		{Target: deploy.TargetSystemd, Dir: dir, App: "bad\napp"},
		{Target: deploy.TargetSystemd, Dir: dir, App: "goodapp", Domain: "evil.com {\n}"},
	} {
		if _, err := deploy.Init(bad); err == nil {
			t.Errorf("Init(%+v) succeeded, want validation error", bad)
		}
	}
}

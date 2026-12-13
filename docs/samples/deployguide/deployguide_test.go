package deployguide

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/deploy"
)

func TestDeployGuideSamples(t *testing.T) {
	env := map[string]string{
		"DEBUG":             "false",
		"SECURITY_SALT":     "3f9a1c5e7b2d4f6081a3c5e7f9b1d3f5a7c9e1b3d5f7a9c1e3b5d7f9a1c3e5f7",
		"APP_FULL_BASE_URL": "https://app.example.com",
		"DATABASE_URL":      "postgres://app:secret@db.example.com:5432/app?sslmode=require",
		"MAILER_URL":        "smtp://user:pass@smtp.example.com:587?tls=true",
	}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	pingOK := func(context.Context) error { return nil }
	noPending := func(context.Context) ([]string, error) { return nil, nil }

	report, ok := CheckProductionConfig(context.Background(), lookup, pingOK, noPending)
	if !ok || len(report.Items) != 7 {
		t.Fatalf("CheckProductionConfig = (%v, %+v)", ok, report.Items)
	}

	dir := t.TempDir()
	res, err := GenerateDeploymentFiles(dir, "acme-app", deploy.TargetFly, true)
	if err != nil {
		t.Fatalf("GenerateDeploymentFiles: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "fly.toml")); err != nil {
		t.Fatalf("fly.toml missing: %v", err)
	}
	if len(res.Files) != 4 {
		t.Fatalf("Files = %v, want 4", res.Files)
	}

	var out bytes.Buffer
	checkOpts := deploy.CheckOptions{
		LookupEnv:         lookup,
		Strict:            true,
		PingDB:            pingOK,
		PendingMigrations: noPending,
	}
	if err := RunDeployment(context.Background(), dir, deploy.TargetDocker, "acme-app:v1", true, &out, checkOpts); err != nil {
		t.Fatalf("RunDeployment: %v", err)
	}
	if !strings.Contains(out.String(), "docker build -t acme-app:v1 .") {
		t.Fatalf("RunDeployment output = %q", out.String())
	}

	app := cakehttp.NewBaseApplication("", nil, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetBody("ok"), nil
	}))
	srv, queue, err := ProductionServerAndHealth(app, "127.0.0.1/32,10.0.0.0/8", pingOK)
	if err != nil {
		t.Fatalf("ProductionServerAndHealth: %v", err)
	}
	if srv == nil {
		t.Fatal("nil Server")
	}
	resp, err := cakehttp.NewRunner().Run(queue, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/readyz", nil)), cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetBody("ok"), nil
	}))
	if err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("/readyz = (%v, %v)", resp, err)
	}
}

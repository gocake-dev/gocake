package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewAPIGeneratesHeadlessProject(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "myapi")
	var out, errOut bytes.Buffer
	code := run([]string{"gocake", "new", "--api", dir}, &out, &errOut)
	if code != 0 {
		t.Fatalf("gocake new --api failed: code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	for _, mustExist := range []string{
		"go.mod",
		"application.go",
		"application_test.go",
		"config/routes.go",
		"controller/items_controller.go",
	} {
		if _, err := os.Stat(filepath.Join(dir, mustExist)); err != nil {
			t.Fatalf("expected generated file %s: %v", mustExist, err)
		}
	}
	for _, mustNotExist := range []string{
		"templates/layout/default.html",
		"webroot/css/style.css",
		"controller/home_controller.go",
	} {
		if _, err := os.Stat(filepath.Join(dir, mustNotExist)); !os.IsNotExist(err) {
			t.Fatalf("headless --api app should not generate %s", mustNotExist)
		}
	}
	appBytes, err := os.ReadFile(filepath.Join(dir, "application.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(appBytes), "RenderJSON: true") {
		t.Fatalf("expected RenderJSON: true in generated application.go")
	}
	agentsBytes, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(agentsBytes), "webroot") || !strings.Contains(string(agentsBytes), "headless JSON API") {
		t.Fatalf("unexpected AGENTS.md for --api app:\n%s", agentsBytes)
	}
	for _, webOnly := range []string{"templates/", "DevCsrfConfig", "cake dev"} {
		if strings.Contains(string(agentsBytes), webOnly) {
			t.Errorf("AGENTS.md of a headless app mentions %q", webOnly)
		}
	}
	assertAgentWorkflow(t, string(agentsBytes))
	var helpOut, helpErr bytes.Buffer
	if code := run([]string{"gocake", "new", "--help"}, &helpOut, &helpErr); code != 0 || !strings.Contains(helpOut.String(), "--api") {
		t.Fatalf("new --help missing --api flag: code=%d out=%s", code, helpOut.String())
	}
}

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
)

func TestStandaloneBakeCLI(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "app.sqlite")
	dsn := "sqlite:///" + dbPath

	cfg, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := database.NewConnection(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Execute(ctx, "CREATE TABLE widgets (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(100) NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	t.Cleanup(func() { datasource.Drop("default") })

	outDir := filepath.Join(dir, "model")
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	code, err := run(ctx, []string{"bake", "--dsn", dsn, "model", "Widgets", "--path", outDir, "--no-test", "--force"}, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("bake model failed: code=%d err=%v out=%s errOut=%s", code, err, out.Output(), errOut.Output())
	}

	tableSrc, err := os.ReadFile(filepath.Join(outDir, "widgets_table.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tableSrc), "NewWidgetsTable") {
		t.Fatalf("unexpected table file:\n%s", tableSrc)
	}

	// Standalone CLI also supports `bake form Contact`.
	formDir := filepath.Join(dir, "form")
	code, err = run(ctx, []string{"bake", "form", "Contact", "--path", formDir, "--no-test", "--force"}, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("bake form failed: code=%d err=%v", code, err)
	}
	formSrc, err := os.ReadFile(filepath.Join(formDir, "contact_form.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(formSrc), "type ContactForm struct") {
		t.Fatalf("unexpected form file:\n%s", formSrc)
	}
}

package settings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gocake-dev/gocake/core"
)

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadMergesTheLocalFile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "app.json", `{"App":{"pageSize":10,"name":"Blog"},"Email":{"default":{"from":"site@example.com"}}}`)
	config, err := Load(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := PageSize(config); got != 10 {
		t.Errorf("PageSize = %d", got)
	}

	writeFile(t, dir, "app_local.json", `{"App":{"pageSize":50}}`)
	config, err = Load(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := PageSize(config); got != 50 {
		t.Errorf("PageSize with app_local = %d", got)
	}
	if got := config.Read("App.name"); got != "Blog" {
		t.Errorf("App.name = %v, want it kept by the merge", got)
	}
	if from, err := MailFrom(config); err != nil || from != "site@example.com" {
		t.Errorf("MailFrom = %q, %v", from, err)
	}
}

func TestMissingSettings(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(context.Background(), dir); !errors.Is(err, core.ErrConfigFile) {
		t.Errorf("Load without app.json = %v", err)
	}
	writeFile(t, dir, "app.json", `{}`)
	config, err := Load(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := PageSize(config); got != 20 {
		t.Errorf("default PageSize = %d", got)
	}
	if _, err := MailFrom(config); !errors.Is(err, core.ErrConfigKeyNotFound) {
		t.Errorf("MailFrom without the setting = %v", err)
	}
}

func TestLoadLayered(t *testing.T) {
	dir := t.TempDir()
	config, err := LoadLayered(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if from, _ := MailFrom(config); from != "noreply@example.com" {
		t.Errorf("default MailFrom = %q", from)
	}

	writeFile(t, dir, "site.ini", "; this deployment's settings\n[Email]\ndefault.from = ops@example.com\n")
	config, err = LoadLayered(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if from, _ := MailFrom(config); from != "ops@example.com" {
		t.Errorf("MailFrom from site.ini = %q", from)
	}
	if got := config.Read("App.name"); got != "Blog" {
		t.Errorf("App.name = %v, want the default kept", got)
	}

	writeFile(t, dir, "site.ini", "[Email]\ndefault.from = \"unterminated\n")
	if _, err := LoadLayered(context.Background(), dir); !errors.Is(err, core.ErrConfigFile) {
		t.Errorf("a broken site.ini = %v", err)
	}
}

func TestNotifierNamed(t *testing.T) {
	if err := Notifiers.Set("ops", map[string]any{"channels.sms": true, "retries": 5}); err != nil {
		t.Fatal(err)
	}
	defer Notifiers.Drop("ops")
	n, err := NotifierNamed("ops")
	if err != nil {
		t.Fatal(err)
	}
	if n.GetConfig("retries") != 5 || n.GetConfig("channels.sms") != true || n.GetConfig("channels.mail") != true {
		t.Errorf("config = %v", n.Config())
	}
	if err := n.SetConfig("channels.mail", false); err != nil || n.GetConfig("channels.mail") != false {
		t.Errorf("SetConfig: %v, mail = %v", err, n.GetConfig("channels.mail"))
	}
	if _, err := NotifierNamed("missing"); !errors.Is(err, core.ErrConfigKeyNotFound) {
		t.Errorf("missing: err = %v", err)
	}
}

func TestPageSizeFromINI(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "site.ini", "[App]\npageSize = 50\n")
	config, err := LoadLayered(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := PageSize(config); got != 50 {
		t.Errorf("PageSize from INI = %d", got)
	}
	if err := config.Write("App.pageSize", "lots"); err != nil {
		t.Fatal(err)
	}
	if got := PageSize(config); got != 20 {
		t.Errorf("PageSize of a word = %d", got)
	}
}

func TestApplyEnvironment(t *testing.T) {
	config := core.NewConfigure()
	t.Setenv("DEBUG", "1")
	if err := ApplyEnvironment(config); err != nil {
		t.Fatal(err)
	}
	if got := config.Read("debug"); got != true {
		t.Errorf("debug = %v", got)
	}
	t.Setenv("DEBUG", "yes")
	if err := ApplyEnvironment(config); err == nil {
		t.Error("DEBUG=yes accepted")
	}
	t.Setenv("DEBUG", "")
	if err := os.Unsetenv("DEBUG"); err != nil {
		t.Fatal(err)
	}
	if err := ApplyEnvironment(config); err != nil || config.Read("debug") != true {
		t.Errorf("unset DEBUG changed debug: %v, %v", err, config.Read("debug"))
	}
}

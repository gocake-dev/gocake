package utility_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gocake-dev/gocake/utility"
)

func TestLoadOrCreateDevSalt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tmp", "security-salt")

	// When SECURITY_SALT is unset, creates a persisted salt and reuses it.
	t.Setenv("SECURITY_SALT", "")
	first, err := utility.LoadOrCreateDevSalt(path)
	if err != nil || len(first) != 64 {
		t.Fatalf("first LoadOrCreateDevSalt = %q, %v", first, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("salt file perms = %o, want 0600", info.Mode().Perm())
	}
	second, err := utility.LoadOrCreateDevSalt(path)
	if err != nil || second != first {
		t.Fatalf("second LoadOrCreateDevSalt = %q, %v; want %q", second, err, first)
	}

	// SECURITY_SALT takes precedence over the file.
	t.Setenv("SECURITY_SALT", "prod-secret-salt-value")
	envSalt, err := utility.LoadOrCreateDevSalt(path)
	if err != nil || envSalt != "prod-secret-salt-value" {
		t.Fatalf("env LoadOrCreateDevSalt = %q, %v", envSalt, err)
	}
}

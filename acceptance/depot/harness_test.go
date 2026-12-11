// Package acceptance is the black-box definition of "this application works".
//
// It builds one example application, migrates a fresh database, starts the
// server on a free port and then behaves like a browser or an API client. It
// knows nothing about gocake's Go API, only the HTTP and CLI contract the tests
// observe.
//
// The database is chosen by ACCEPTANCE_DB: sqlite (the default), mysql or
// postgres. For the two servers the harness creates a database named
// gocake_acc_<random> with the role made by scripts/db-setup.sh and drops it
// afterwards.
//
// harness_test.go and browser_test.go are shared across suites; the
// application under test is named in suite_test.go.
package acceptance

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var (
	baseURL   string   // for example http://127.0.0.1:54321
	dbKind    string   // sqlite, mysql or postgres
	dbName    string   // SQLite file, or the name of the server database
	cakeBin   string   // the built application binary
	appDir    string   // examples/<app>
	appEnv    []string // environment the application runs with
	serverLog = &syncBuffer{}
)

// Server limits configured by the test harness via environment variables.
const (
	maxBodyBytes     = 1 << 20 // MAX_REQUEST_BODY
	readTimeout      = 3 * time.Second
	idleTimeout      = 3 * time.Second
	loginMaxAttempts = 10
)

// syncBuffer collects server output while the process is still writing to it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestMain(m *testing.M) {
	flag.Parse()
	// `go test -list` only enumerates tests; it must not need a working app.
	if f := flag.Lookup("test.list"); f != nil && f.Value.String() != "" {
		os.Exit(m.Run())
	}
	os.Exit(run(m))
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func run(m *testing.M) int {
	wd, err := os.Getwd()
	if err != nil {
		return setupFailed("cannot determine the working directory: %v", err)
	}
	root := filepath.Dir(filepath.Dir(wd))
	appDir = filepath.Join(root, "examples", appName)
	pkg := "./examples/" + appName + "/cmd/cake"
	if _, err := os.Stat(filepath.Join(appDir, "cmd", "cake")); err != nil {
		return setupFailed("examples/%s/cmd/cake does not exist yet, so there is nothing to test", appName)
	}

	tmp, err := os.MkdirTemp("", "gocake-acceptance-")
	if err != nil {
		return setupFailed("cannot create a temporary directory: %v", err)
	}
	defer os.RemoveAll(tmp)

	cakeBin = filepath.Join(tmp, "cake")
	if out, err := command(root, nil, 10*time.Minute, "go", "build", "-o", cakeBin, pkg); err != nil {
		return setupFailed("go build %s failed: %v\n%s", pkg, err, out)
	}

	dbKind = env("ACCEPTANCE_DB", "sqlite")
	var databaseURL string
	switch dbKind {
	case "sqlite":
		dbName = filepath.Join(tmp, appName+".sqlite")
		// CakePHP DSN rule: the database is the URL path minus its first
		// slash, so an absolute path needs four slashes in total.
		databaseURL = "sqlite:///" + dbName
	case "mysql", "postgres":
		dbName = "gocake_acc_" + uniq()
		if out, err := adminSQL("CREATE DATABASE " + dbName); err != nil {
			return setupFailed("cannot create the %s database %s (run scripts/db-setup.sh once): %v\n%s", dbKind, dbName, err, out)
		}
		defer adminSQL("DROP DATABASE " + dbName)
		host, port := env("GOCAKE_PG_HOST", "127.0.0.1"), env("GOCAKE_PG_PORT", "5432")
		if dbKind == "mysql" {
			host, port = env("GOCAKE_MYSQL_HOST", "127.0.0.1"), env("GOCAKE_MYSQL_PORT", "3306")
		}
		databaseURL = dbKind + "://gocake:" + env("GOCAKE_DB_PASSWORD", "gocake") + "@" + host + ":" + port + "/" + dbName
	default:
		return setupFailed("ACCEPTANCE_DB must be sqlite, mysql or postgres, not %q", dbKind)
	}

	port, err := freePort()
	if err != nil {
		return setupFailed("cannot find a free port: %v", err)
	}
	baseURL = "http://127.0.0.1:" + strconv.Itoa(port)

	appEnv = append(os.Environ(),
		"DATABASE_URL="+databaseURL,
		"DEBUG=false",
		"SECURITY_SALT=3f9a1c5e7b2d4f6081a3c5e7f9b1d3f5a7c9e1b3d5f7a9c1e3b5d7f9a1c3e5f7",
		// The application builds absolute URLs from this, never from the
		// request's Host header.
		"APP_BASE_URL="+baseURL,
		// The harness plays a reverse proxy: X-Forwarded-Proto is trusted.
		"TRUST_PROXY=true",
		"MAX_REQUEST_BODY="+strconv.Itoa(maxBodyBytes),
		"SERVER_READ_TIMEOUT="+readTimeout.String(),
		"SERVER_WRITE_TIMEOUT=30s",
		"SERVER_IDLE_TIMEOUT="+idleTimeout.String(),
		"LOGIN_MAX_ATTEMPTS="+strconv.Itoa(loginMaxAttempts),
	)
	for i := 1; i <= 2; i++ {
		if out, err := command(appDir, appEnv, 2*time.Minute, cakeBin, "migrations", "migrate"); err != nil {
			return setupFailed("`cake migrations migrate` failed on run %d of 2 (it must be idempotent): %v\n%s", i, err, out)
		}
	}

	srv := exec.Command(cakeBin, "server", "-H", "127.0.0.1", "-p", strconv.Itoa(port))
	srv.Dir = appDir
	srv.Env = appEnv
	srv.Stdout = serverLog
	srv.Stderr = serverLog
	srv.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := srv.Start(); err != nil {
		return setupFailed("cannot start `cake server`: %v", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- srv.Wait() }()
	defer stopServer(srv, exited)

	if err := waitReady(baseURL, exited, 30*time.Second); err != nil {
		return setupFailed("`cake server -H 127.0.0.1 -p %d` did not come up: %v\n--- server output ---\n%s", port, err, serverLog.String())
	}

	code := m.Run()
	if code != 0 {
		fmt.Fprintf(os.Stderr, "\n--- last server output ---\n%s\n", lastLines(serverLog.String(), 60))
	}
	return code
}

func setupFailed(format string, args ...any) int {
	fmt.Fprintf(os.Stderr, "ACCEPTANCE SETUP FAILED: "+format+"\n", args...)
	return 1
}

// command runs a program to completion and returns its combined output.
func command(dir string, env []string, timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		err = fmt.Errorf("timed out after %s", timeout)
	}
	return string(out), err
}

// cake runs a console command of the application under test, in its
// directory and with its environment, and returns its output and exit code.
func cake(t *testing.T, args ...string) (string, int) {
	t.Helper()
	out, err := command(appDir, appEnv, time.Minute, cakeBin, args...)
	if err == nil {
		return out, 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out, exit.ExitCode()
	}
	t.Fatalf("cake %s: %v\n%s", strings.Join(args, " "), err, out)
	return out, -1
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func waitReady(base string, exited chan error, limit time.Duration) error {
	client := &http.Client{
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		select {
		case err := <-exited:
			// Hand the result back so that stopServer does not wait for it.
			exited <- err
			return fmt.Errorf("the server process exited early: %v", err)
		default:
		}
		resp, err := client.Get(base + "/")
		if err == nil {
			resp.Body.Close()
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return errors.New("no HTTP response within " + limit.String())
}

func stopServer(srv *exec.Cmd, exited chan error) {
	if srv.Process == nil {
		return
	}
	_ = syscall.Kill(-srv.Process.Pid, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		_ = syscall.Kill(-srv.Process.Pid, syscall.SIGKILL)
		<-exited
	}
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// sqlTool runs one statement with the command line client of the database in
// use and returns its output: one line per row, columns separated by "|".
func sqlTool(database, statement string) (string, error) {
	var cmd *exec.Cmd
	pw := env("GOCAKE_DB_PASSWORD", "gocake")
	switch dbKind {
	case "postgres":
		cmd = exec.Command("psql", "-h", env("GOCAKE_PG_HOST", "127.0.0.1"), "-p", env("GOCAKE_PG_PORT", "5432"),
			"-U", "gocake", "-d", database, "-v", "ON_ERROR_STOP=1", "-At", "-c", statement)
		cmd.Env = append(os.Environ(), "PGPASSWORD="+pw)
	case "mysql":
		args := []string{"-h", env("GOCAKE_MYSQL_HOST", "127.0.0.1"), "-P", env("GOCAKE_MYSQL_PORT", "3306"),
			"--protocol=tcp", "-u", "gocake", "-p" + pw, "-N", "-B", "-e", statement}
		if database != "" {
			args = append(args, database)
		}
		cmd = exec.Command("mysql", args...)
	default:
		cmd = exec.Command("sqlite3", "-readonly", database, statement)
	}
	out, err := cmd.CombinedOutput()
	return strings.ReplaceAll(strings.TrimSpace(string(out)), "\t", "|"), err
}

// adminSQL runs a statement that is not tied to the application's database.
func adminSQL(statement string) (string, error) {
	if dbKind == "postgres" {
		return sqlTool("postgres", statement)
	}
	return sqlTool("", statement)
}

// dbQuery reads the application's database directly. Statements must be
// plain SQL that all three databases understand.
func dbQuery(t *testing.T, query string) string {
	t.Helper()
	out, err := sqlTool(dbName, query)
	if err != nil {
		t.Fatalf("%s query %q: %v\n%s", dbKind, query, err, out)
	}
	return out
}

// mustBeAlive fails the test when the server no longer answers. Hostile-input
// tests end with it: a request must never take the process down.
func mustBeAlive(t *testing.T) {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("the server stopped answering: %v\n--- last server output ---\n%s", err, lastLines(serverLog.String(), 30))
	}
	resp.Body.Close()
	if resp.StatusCode >= 500 {
		t.Fatalf("GET / answers %d after the hostile request", resp.StatusCode)
	}
}

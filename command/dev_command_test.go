package command_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

func TestDevCommandOptionsAndInvalidInput(t *testing.T) {
	p := console.CommandOptionParser(command.NewDevCommand())
	hostOpt, ok := p.Option("host")
	if !ok || hostOpt.Short() != "H" || hostOpt.DefaultValue() != "localhost" {
		t.Errorf("host option: %+v", hostOpt)
	}
	portOpt, ok := p.Option("port")
	if !ok || portOpt.Short() != "p" || portOpt.DefaultValue() != "8765" {
		t.Errorf("port option: %+v", portOpt)
	}
	autoOpt, ok := p.Option("auto-port")
	if !ok || autoOpt.DefaultValue() != "true" {
		t.Errorf("auto-port option: %+v", autoOpt)
	}

	for _, argv := range [][]string{
		{"-p", "bad"},
		{"-p", "70000"},
		{"--auto-port=maybe"},
	} {
		errOut := consoletest.NewStubOutput()
		cio := console.NewConsoleIo(consoletest.NewStubOutput(), errOut, nil)
		code, err := console.RunCommand(context.Background(), command.NewDevCommand(), argv, cio)
		if code != console.CodeError || err != nil || errOut.Output() == "" {
			t.Errorf("dev %v: code=%d err=%v errOut=%q", argv, code, err, errOut.Output())
		}
	}
}

func TestWorktreeEnvAndCookieIsolation(t *testing.T) {
	base := t.TempDir()
	wtA := filepath.Join(base, "worktree-a")
	wtB := filepath.Join(base, "worktree-b")
	if err := os.MkdirAll(wtA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtB, 0o755); err != nil {
		t.Fatal(err)
	}

	envA := command.WorktreeEnv(wtA, 8765)
	envB := command.WorktreeEnv(wtB, 8766)

	if envA["DATABASE_URL"] == envB["DATABASE_URL"] || !strings.Contains(envA["DATABASE_URL"], "/tmp/dev-") || !strings.HasSuffix(envA["DATABASE_URL"], ".sqlite") {
		t.Fatalf("unexpected DATABASE_URL values: A=%q B=%q", envA["DATABASE_URL"], envB["DATABASE_URL"])
	}
	if len(envA["SECURITY_SALT"]) != 64 || len(envB["SECURITY_SALT"]) != 64 || envA["SECURITY_SALT"] == envB["SECURITY_SALT"] {
		t.Fatalf("expected distinct 64-char salts: A=%q B=%q", envA["SECURITY_SALT"], envB["SECURITY_SALT"])
	}
	// Calling WorktreeEnv again reuses the persisted salt in tmp/security-salt.
	envA2 := command.WorktreeEnv(wtA, 8765)
	if envA2["SECURITY_SALT"] != envA["SECURITY_SALT"] {
		t.Fatalf("expected persistent salt reuse, got %q then %q", envA["SECURITY_SALT"], envA2["SECURITY_SALT"])
	}
	if envA["GOCAKE_DEV_COOKIE_SUFFIX"] == "" || envA["GOCAKE_DEV_COOKIE_SUFFIX"] == envB["GOCAKE_DEV_COOKIE_SUFFIX"] {
		t.Fatalf("expected distinct cookie suffixes: A=%q B=%q", envA["GOCAKE_DEV_COOKIE_SUFFIX"], envB["GOCAKE_DEV_COOKIE_SUFFIX"])
	}

	// Verify CsrfConfig and SessionConfig isolation helpers produce distinct cookies.
	csrfA := cakehttp.CsrfConfig{HTTPOnly: true}.WithDevCookieSuffix(envA["GOCAKE_DEV_COOKIE_SUFFIX"])
	csrfB := cakehttp.CsrfConfig{HTTPOnly: true}.WithDevCookieSuffix(envB["GOCAKE_DEV_COOKIE_SUFFIX"])
	if csrfA.CookieName == csrfB.CookieName || !strings.HasPrefix(csrfA.CookieName, "csrfToken_") {
		t.Fatalf("expected distinct CSRF cookies: A=%q B=%q", csrfA.CookieName, csrfB.CookieName)
	}

	srvA, err := cakehttp.ServerConfigFromEnv(func(k string) (string, bool) { v, ok := envA[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	srvB, err := cakehttp.ServerConfigFromEnv(func(k string) (string, bool) { v, ok := envB[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	if srvA.Session.Cookie == srvB.Session.Cookie || !strings.HasPrefix(srvA.Session.Cookie, cakehttp.DefaultSessionCookie+"_") {
		t.Fatalf("expected distinct session cookies: A=%q B=%q", srvA.Session.Cookie, srvB.Session.Cookie)
	}
}

func TestFindFreePortAutoFallback(t *testing.T) {
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	occupied := l.Addr().(*net.TCPAddr).Port

	if _, err := command.FindFreePort(context.Background(), "localhost", occupied, false); err == nil {
		t.Fatalf("expected FindFreePort(..., false) to fail on occupied port %d", occupied)
	}
	picked, err := command.FindFreePort(context.Background(), "localhost", occupied, true)
	if err != nil {
		t.Fatalf("FindFreePort(..., true) failed: %v", err)
	}
	if picked <= occupied {
		t.Fatalf("expected fallback port > %d, got %d", occupied, picked)
	}
}

func TestSnapshotWatchedFilesFiltersAndHashes(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, ext := range []string{"main.go", "templates/index.html", "templates/part.tmpl", "webroot/app.css", "webroot/app.js"} {
		write(ext, "v1")
	}
	h0, err := command.SnapshotWatchedFiles(root)
	if err != nil {
		t.Fatal(err)
	}

	// Ignored directories and non-watched extensions do not alter the snapshot hash.
	for _, ignored := range []string{
		".git/HEAD",
		".cache/cache.go",
		"tmp/dev-server.json",
		"tmp/generated.go",
		"node_modules/pkg/index.js",
		"vendor/pkg/lib.go",
		"reference/ref.go",
		"README.md",
	} {
		write(ignored, "ignored-change")
	}
	h1, err := command.SnapshotWatchedFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if h1 != h0 {
		t.Fatalf("ignored files changed hash: %s -> %s", h0, h1)
	}

	// Each watched extension updates the hash.
	for _, watched := range []string{"main.go", "templates/index.html", "templates/part.tmpl", "webroot/app.css", "webroot/app.js"} {
		prev, err := command.SnapshotWatchedFiles(root)
		if err != nil {
			t.Fatal(err)
		}
		write(watched, "v2-"+watched+"-longer")
		next, err := command.SnapshotWatchedFiles(root)
		if err != nil {
			t.Fatal(err)
		}
		if next == prev {
			t.Errorf("modifying %s did not change watch hash", watched)
		}
	}
}

type syncStubOutput struct {
	mu sync.Mutex
	*consoletest.StubOutput
}

func newSyncStubOutput() *syncStubOutput {
	return &syncStubOutput{StubOutput: consoletest.NewStubOutput()}
}

func (s *syncStubOutput) WriteLines(lines []string, newlines int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.StubOutput.WriteLines(lines, newlines)
}

func (s *syncStubOutput) OutputAs() console.OutputMode {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.StubOutput.OutputAs()
}

func (s *syncStubOutput) SetOutputAs(mode console.OutputMode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.StubOutput.SetOutputAs(mode)
}

func (s *syncStubOutput) Style(name string) console.Style {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.StubOutput.Style(name)
}

func (s *syncStubOutput) SetStyle(name string, style console.Style) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.StubOutput.SetStyle(name, style)
}

func (s *syncStubOutput) Styles() map[string]console.Style {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.StubOutput.Styles()
}

func (s *syncStubOutput) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Output()
}

type stubDevProcess struct {
	pid     int
	stopped chan struct{}
	once    sync.Once
}

func newStubDevProcess(pid int) *stubDevProcess {
	return &stubDevProcess{pid: pid, stopped: make(chan struct{})}
}

func (p *stubDevProcess) PID() int { return p.pid }
func (p *stubDevProcess) Wait() error {
	<-p.stopped
	return nil
}
func (p *stubDevProcess) Stop(context.Context) error {
	p.once.Do(func() { close(p.stopped) })
	return nil
}

func TestDevCommandHookHotReloadAndEnvDefaults(t *testing.T) {
	root := t.TempDir()
	mainFile := filepath.Join(root, "main.go")
	if err := os.WriteFile(mainFile, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pre-occupy preferred port to verify auto-port fallback during Execute.
	var lc net.ListenConfig
	occupiedListener, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = occupiedListener.Close() }()
	occupiedPort := occupiedListener.Addr().(*net.TCPAddr).Port

	var builds atomic.Int32
	var starts atomic.Int32
	var failBuild atomic.Bool
	var capturedEnvs [][]string
	var envMu sync.Mutex
	readyCh := make(chan command.DevServerInfo, 4)

	cmd := command.NewDevCommand()
	cmd.Root = root
	cmd.PollInterval = 15 * time.Millisecond
	cmd.Debounce = 25 * time.Millisecond
	cmd.LookupEnv = func(k string) (string, bool) {
		if k == "DATABASE_URL" {
			return "postgres://custom/db", true
		}
		return "", false
	}
	cmd.Environ = func() []string {
		return []string{"DATABASE_URL=postgres://custom/db"}
	}
	cmd.Build = func(context.Context, string, string, *console.ConsoleIo) error {
		n := builds.Add(1)
		if failBuild.Load() && n == 2 {
			return fmt.Errorf("syntax error")
		}
		return nil
	}
	cmd.Start = func(_ context.Context, cfg command.DevStartConfig) (command.DevProcess, error) {
		n := int(starts.Add(1))
		envMu.Lock()
		capturedEnvs = append(capturedEnvs, cfg.Env)
		envMu.Unlock()
		return newStubDevProcess(10000 + n), nil
	}
	cmd.Ready = func(context.Context, string, int) error { return nil }
	cmd.OnReady = func(info command.DevServerInfo) {
		readyCh <- info
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out := newSyncStubOutput()
	errOut := newSyncStubOutput()
	cio := console.NewConsoleIo(out, errOut, nil)
	done := make(chan int, 1)
	go func() {
		code, _ := console.RunCommand(ctx, cmd, []string{"-H", "localhost", "-p", fmt.Sprintf("%d", occupiedPort)}, cio)
		done <- code
	}()

	var firstInfo command.DevServerInfo
	select {
	case firstInfo = <-readyCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for initial dev ready; out=%q err=%q", out.text(), errOut.text())
	}
	if firstInfo.Port <= occupiedPort || firstInfo.PID != 10001 {
		t.Fatalf("unexpected first DevServerInfo: %+v (occupied=%d)", firstInfo, occupiedPort)
	}

	// Verify tmp/dev-server.json on disk.
	statePath := filepath.Join(root, filepath.FromSlash(command.DevServerStateRelPath))
	stateBytes, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("expected %s to exist: %v", statePath, err)
	}
	var diskInfo command.DevServerInfo
	if err := json.Unmarshal(stateBytes, &diskInfo); err != nil || diskInfo != firstInfo {
		t.Fatalf("disk dev-server.json = %s (%+v), want %+v", stateBytes, diskInfo, firstInfo)
	}

	// Verify WorktreeEnv preserved ambient DATABASE_URL and injected salt + cookie suffix.
	envMu.Lock()
	env0 := strings.Join(capturedEnvs[0], "\n")
	envMu.Unlock()
	if !strings.Contains(env0, "DATABASE_URL=postgres://custom/db") ||
		!strings.Contains(env0, "SECURITY_SALT=") ||
		!strings.Contains(env0, "GOCAKE_DEV_COOKIE_SUFFIX=") {
		t.Fatalf("unexpected child env:\n%s", env0)
	}

	// Failed build keeps watching without tearing down or overwriting state; fixing recovers.
	failBuild.Store(true)
	if err := os.WriteFile(mainFile, []byte("package main\n// broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); builds.Load() < 2 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if builds.Load() < 2 || starts.Load() != 1 {
		t.Fatalf("expected build failure on build 2 without restarting: builds=%d starts=%d", builds.Load(), starts.Load())
	}

	failBuild.Store(false)
	if err := os.WriteFile(mainFile, []byte("package main\n// fixed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case secondInfo := <-readyCh:
		if secondInfo.PID != 10002 {
			t.Fatalf("expected second start PID 10002, got %+v", secondInfo)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for rebuild after fix; err=%q", errOut.text())
	}

	cancel()
	select {
	case code := <-done:
		if code != console.CodeSuccess {
			t.Fatalf("exit code = %d, want 0", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("dev command did not stop on cancel")
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be removed on shutdown, got err=%v", statePath, err)
	}
}

func TestDevCommandRealSubprocessRebuild(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module devfixture\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeMain := func(version string) {
		t.Helper()
		src := fmt.Sprintf(`package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	host, port := "127.0.0.1", "8765"
	for i := 0; i < len(os.Args); i++ {
		if (os.Args[i] == "-H" || os.Args[i] == "--host") && i+1 < len(os.Args) {
			host = os.Args[i+1]
		}
		if (os.Args[i] == "-p" || os.Args[i] == "--port") && i+1 < len(os.Args) {
			port = os.Args[i+1]
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(%q))
	})
	ln, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		os.Exit(1)
	}
	srv := &http.Server{Handler: mux}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		_ = srv.Shutdown(context.Background())
	}()
	_ = srv.Serve(ln)
}
`, version)
		if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeMain("v1")

	readyCh := make(chan command.DevServerInfo, 4)
	cmd := command.NewDevCommand()
	cmd.Root = root
	cmd.PollInterval = 25 * time.Millisecond
	cmd.Debounce = 40 * time.Millisecond
	cmd.OnReady = func(info command.DevServerInfo) {
		readyCh <- info
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out := newSyncStubOutput()
	errOut := newSyncStubOutput()
	cio := console.NewConsoleIo(out, errOut, nil)
	done := make(chan int, 1)
	go func() {
		code, _ := console.RunCommand(ctx, cmd, []string{"-H", "127.0.0.1", "-p", "0"}, cio)
		done <- code
	}()

	var info1 command.DevServerInfo
	select {
	case info1 = <-readyCh:
	case <-time.After(20 * time.Second):
		t.Fatalf("timed out waiting for initial subprocess; out=%q err=%q", out.text(), errOut.text())
	}

	resp, err := http.Get(info1.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body1, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body1) != "v1" {
		t.Fatalf("GET / = %q, want v1", body1)
	}

	writeMain("v2")
	var info2 command.DevServerInfo
	select {
	case info2 = <-readyCh:
	case <-time.After(20 * time.Second):
		t.Fatalf("timed out waiting for subprocess rebuild; out=%q err=%q", out.text(), errOut.text())
	}
	if info2.URL != info1.URL || info2.PID == info1.PID {
		t.Fatalf("expected same URL and new PID after restart: first=%+v second=%+v", info1, info2)
	}

	resp2, err := http.Get(info2.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if string(body2) != "v2" {
		t.Fatalf("GET / after reload = %q, want v2", body2)
	}

	cancel()
	select {
	case code := <-done:
		if code != console.CodeSuccess {
			t.Fatalf("exit code = %d, want 0", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("dev command subprocess did not exit cleanly")
	}
	statePath := filepath.Join(root, filepath.FromSlash(command.DevServerStateRelPath))
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be cleaned up, err=%v", statePath, err)
	}
}

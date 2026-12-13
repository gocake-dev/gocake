package command

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/utility"
)

const (
	// DevServerStateRelPath is the relative path where `cake dev` writes its
	// active server metadata JSON while listening.
	DevServerStateRelPath = "tmp/dev-server.json"

	defaultDevPollInterval = 200 * time.Millisecond
	defaultDevDebounce     = 250 * time.Millisecond
	defaultStopTimeout     = 3 * time.Second
	defaultReadyTimeout    = 5 * time.Second
)

var (
	watchedExtensions = map[string]bool{
		".go":   true,
		".html": true,
		".tmpl": true,
		".css":  true,
		".js":   true,
	}
	watchedSkipDirs = map[string]bool{
		".git":         true,
		".cache":       true,
		"tmp":          true,
		"node_modules": true,
		"vendor":       true,
		"reference":    true,
	}
)

// DevServerInfo is the JSON payload written to tmp/dev-server.json while
// `cake dev` is listening.
type DevServerInfo struct {
	URL      string `json:"url"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	PID      int    `json:"pid"`
	Worktree string `json:"worktree"`
}

// DevProcess represents a running dev server managed by DevCommand.
type DevProcess interface {
	PID() int
	Wait() error
	Stop(ctx context.Context) error
}

// DevStartConfig carries parameters passed to DevCommand.Start.
type DevStartConfig struct {
	Root    string
	BinPath string
	Host    string
	Port    int
	Env     []string
	IO      *console.ConsoleIo
	Stdout  io.Writer
	Stderr  io.Writer
}

// DevCommand runs a pure-Go hot-reloading development server (`cake dev`)
// with worktree-isolated SQLite/salt/cookies and automatic port fallback.
type DevCommand struct {
	console.BaseCommand
	// Root is the application directory to watch and build ("." when empty).
	Root string
	// PollInterval controls how often watched files are scanned (default 200ms).
	PollInterval time.Duration
	// Debounce waits after the last file change before rebuilding (default 250ms).
	Debounce time.Duration
	// Build compiles the app binary into binPath. Defaults to `go build`.
	Build func(ctx context.Context, root, binPath string, io *console.ConsoleIo) error
	// Start launches the compiled server. Defaults to running `<binPath> server`.
	Start func(ctx context.Context, cfg DevStartConfig) (DevProcess, error)
	// Ready waits until the server accepts connections on host:port.
	Ready func(ctx context.Context, host string, port int) error
	// OnReady is optionally invoked each time the dev server starts listening
	// and tmp/dev-server.json has been written.
	OnReady func(info DevServerInfo)
	// LookupEnv reads ambient environment variables (os.LookupEnv when nil).
	LookupEnv func(string) (string, bool)
	// Environ returns the ambient environment slice (os.Environ when nil).
	Environ func() []string
}

// NewDevCommand returns a DevCommand with default build, runner, and watcher settings.
func NewDevCommand() *DevCommand {
	return &DevCommand{}
}

// Description describes the command in the help listing.
func (c *DevCommand) Description() string {
	return "Start a hot-reloading development server with worktree isolation."
}

// BuildOptionParser defines --host, --port, --auto-port, and --no-auto-port.
func (c *DevCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddOptions(
		console.OptionConfig{
			Name:    "host",
			Short:   "H",
			Default: DefaultServerHost,
			Help:    "Host to bind the development server to.",
		},
		console.OptionConfig{
			Name:    "port",
			Short:   "p",
			Default: strconv.Itoa(DefaultServerPort),
			Help:    "Preferred port to listen on.",
		},
		console.OptionConfig{
			Name:    "auto-port",
			Default: "true",
			Help:    "Increment port to find a free port when --port is occupied (true/false).",
		},
		console.OptionConfig{
			Name:    "no-auto-port",
			Boolean: true,
			Help:    "Fail instead of picking the next free port when --port is occupied.",
		},
	)
}

// Execute starts the dev server, watches for file changes, and rebuilds/restarts
// until ctx is cancelled.
func (c *DevCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	host, err := args.Option("host")
	if err != nil {
		return console.CodeError, err
	}
	if host == "" {
		host = DefaultServerHost
	}
	portArg, err := args.Option("port")
	if err != nil {
		return console.CodeError, err
	}
	port, err := strconv.Atoi(portArg)
	if err != nil || port < 0 || port > 65535 {
		io.Error(fmt.Sprintf("Invalid port `%s`: it must be a number from 0 to 65535.", portArg))
		return console.CodeError, nil
	}
	autoPortArg, err := args.Option("auto-port")
	if err != nil {
		return console.CodeError, err
	}
	autoPort := true
	if autoPortArg != "" {
		parsed, parseErr := strconv.ParseBool(autoPortArg)
		if parseErr != nil {
			io.Error(fmt.Sprintf("Invalid --auto-port value `%s`: expected true or false.", autoPortArg))
			return console.CodeError, nil
		}
		autoPort = parsed
	}
	if noAuto, _ := args.BooleanOption("no-auto-port"); noAuto {
		autoPort = false
	}

	root := c.Root
	if root == "" {
		root = "."
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return console.CodeError, err
	}

	chosenPort, err := FindFreePort(ctx, host, port, autoPort)
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}
	if autoPort && port > 0 && chosenPort != port {
		io.Comment(fmt.Sprintf("Port %d is in use; falling back to port %d.", port, chosenPort))
	}

	lookup := c.LookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	environFn := c.Environ
	if environFn == nil {
		environFn = os.Environ
	}
	worktreeDefaults := WorktreeEnv(absRoot, chosenPort)
	childEnv := mergeWorktreeEnv(environFn(), lookup, worktreeDefaults)

	pollInterval := c.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultDevPollInterval
	}
	debounce := c.Debounce
	if debounce <= 0 {
		debounce = defaultDevDebounce
	}
	buildFn := c.Build
	if buildFn == nil {
		buildFn = defaultDevBuild
	}
	startFn := c.Start
	if startFn == nil {
		startFn = defaultDevStart
	}
	readyFn := c.Ready
	if readyFn == nil {
		readyFn = defaultDevReady
	}

	binName := "cake-dev"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(absRoot, "tmp", binName)
	nextBinPath := filepath.Join(absRoot, "tmp", binName+".next")

	var ioMu sync.Mutex
	sayOut := func(msg string) {
		ioMu.Lock()
		defer ioMu.Unlock()
		io.Out(msg)
	}
	sayErr := func(msg string) {
		ioMu.Lock()
		defer ioMu.Unlock()
		io.Err(msg)
	}
	sayComment := func(msg string) {
		ioMu.Lock()
		defer ioMu.Unlock()
		io.Comment(msg)
	}
	stdoutRelay := &consoleRelay{mu: &ioMu, io: io, isErr: false}
	stderrRelay := &consoleRelay{mu: &ioMu, io: io, isErr: true}

	var procMu sync.Mutex
	var currentProc *managedDevProcess

	stopCurrent := func() {
		procMu.Lock()
		p := currentProc
		currentProc = nil
		procMu.Unlock()
		if p == nil {
			return
		}
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultStopTimeout)
		defer cancel()
		p.stop(stopCtx)
	}

	defer func() {
		stopCurrent()
		_ = removeDevServerState(absRoot)
		_ = os.Remove(nextBinPath)
	}()

	var lastHash string
	buildAndStart := func() error {
		snap, snapErr := SnapshotWatchedFiles(absRoot)
		if snapErr == nil {
			lastHash = snap
		}
		if err := buildFn(ctx, absRoot, nextBinPath, io); err != nil {
			return fmt.Errorf("build failed: %w", err)
		}
		stopCurrent()
		if _, statErr := os.Stat(nextBinPath); statErr == nil {
			if err := os.MkdirAll(filepath.Dir(binPath), 0o750); err != nil {
				return err
			}
			if err := os.Rename(nextBinPath, binPath); err != nil {
				return err
			}
		}

		proc, err := startFn(ctx, DevStartConfig{
			Root:    absRoot,
			BinPath: binPath,
			Host:    host,
			Port:    chosenPort,
			Env:     childEnv,
			IO:      io,
			Stdout:  stdoutRelay,
			Stderr:  stderrRelay,
		})
		if err != nil {
			return fmt.Errorf("start failed: %w", err)
		}
		managed := startManagedDevProcess(proc)
		procMu.Lock()
		currentProc = managed
		procMu.Unlock()

		readyCtx, cancelReady := context.WithCancel(ctx)
		go func() {
			select {
			case <-managed.done:
				cancelReady()
			case <-readyCtx.Done():
			}
		}()
		readyErr := readyFn(readyCtx, host, chosenPort)
		cancelReady()
		if readyErr != nil {
			stopCurrent()
			if managed.exitErr() != nil {
				return fmt.Errorf("server exited before becoming ready: %w", managed.exitErr())
			}
			return fmt.Errorf("server did not become ready: %w", readyErr)
		}

		pid := proc.PID()
		if pid <= 0 {
			pid = os.Getpid()
		}
		info := DevServerInfo{
			URL:      fmt.Sprintf("http://%s", net.JoinHostPort(host, strconv.Itoa(chosenPort))),
			Host:     host,
			Port:     chosenPort,
			PID:      pid,
			Worktree: absRoot,
		}
		if err := writeDevServerState(absRoot, info); err != nil {
			return fmt.Errorf("writing %s: %w", DevServerStateRelPath, err)
		}
		sayOut(fmt.Sprintf("<info>gocake dev</info> listening at %s (worktree: %s)", info.URL, worktreeDefaults["GOCAKE_DEV_COOKIE_SUFFIX"]))
		if c.OnReady != nil {
			c.OnReady(info)
		}
		return nil
	}

	if err := buildAndStart(); err != nil && ctx.Err() == nil {
		sayErr(err.Error())
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	var pendingHash string
	var changedAt time.Time

	for {
		select {
		case <-ctx.Done():
			return console.CodeSuccess, nil
		case now := <-ticker.C:
			curHash, scanErr := SnapshotWatchedFiles(absRoot)
			if scanErr != nil {
				continue
			}
			if curHash == lastHash {
				pendingHash = ""
				continue
			}
			if curHash != pendingHash {
				pendingHash = curHash
				changedAt = now
			}
			if now.Sub(changedAt) >= debounce {
				pendingHash = ""
				sayComment("File change detected; rebuilding...")
				if err := buildAndStart(); err != nil && ctx.Err() == nil {
					sayErr(err.Error())
				}
			}
		}
	}
}

// WorktreeSlug returns a deterministic, filesystem- and cookie-safe slug
// identifying root.
func WorktreeSlug(root string) string {
	if root == "" {
		root = "."
	}
	abs, err := filepath.Abs(root)
	if err == nil {
		root = abs
	}
	base := strings.ToLower(filepath.Base(root))
	var clean strings.Builder
	for i := 0; i < len(base); i++ {
		ch := base[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' {
			clean.WriteByte(ch)
		} else {
			clean.WriteByte('-')
		}
	}
	prefix := strings.Trim(clean.String(), "-")
	if prefix == "" {
		prefix = "app"
	}
	if len(prefix) > 24 {
		prefix = strings.TrimRight(prefix[:24], "-")
	}
	sum := sha256.Sum256([]byte(root))
	return prefix + "-" + hex.EncodeToString(sum[:4])
}

// WorktreeEnv returns worktree-scoped environment defaults for parallel local
// development without collisions:
//   - DATABASE_URL: sqlite:///<root>/tmp/dev-<slug>.sqlite
//   - SECURITY_SALT: persistent salt stored in <root>/tmp/security-salt
//   - GOCAKE_DEV_COOKIE_SUFFIX: <slug> for CSRF and session cookie isolation
//   - GOCAKE_DEV_PORT: <port> (when port > 0)
func WorktreeEnv(root string, port int) map[string]string {
	if root == "" {
		root = "."
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		absRoot = root
	}
	slug := WorktreeSlug(absRoot)
	tmpDir := filepath.Join(absRoot, "tmp")
	dbPath := filepath.Join(tmpDir, "dev-"+slug+".sqlite")
	env := map[string]string{
		"DATABASE_URL":             "sqlite:///" + dbPath,
		"GOCAKE_DEV_COOKIE_SUFFIX": slug,
	}
	if salt, err := loadOrCreateWorktreeSalt(filepath.Join(tmpDir, "security-salt")); err == nil && salt != "" {
		env["SECURITY_SALT"] = salt
	}
	if port > 0 {
		env["GOCAKE_DEV_PORT"] = strconv.Itoa(port)
	}
	return env
}

func loadOrCreateWorktreeSalt(path string) (string, error) {
	if data, err := os.ReadFile(path); err == nil {
		if s := strings.TrimSpace(string(data)); s != "" {
			return s, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", err
	}
	salt, err := utility.RandomString(64)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			if data, rerr := os.ReadFile(path); rerr == nil {
				if s := strings.TrimSpace(string(data)); s != "" {
					return s, nil
				}
			}
		}
		return "", err
	}
	_, werr := f.WriteString(salt + "\n")
	cerr := f.Close()
	if werr != nil {
		return "", werr
	}
	if cerr != nil {
		return "", cerr
	}
	return salt, nil
}

func mergeWorktreeEnv(base []string, lookup func(string) (string, bool), defaults map[string]string) []string {
	out := slices.Clone(base)
	keys := make([]string, 0, len(defaults))
	for k := range defaults {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if cur, ok := lookup(k); ok && strings.TrimSpace(cur) != "" {
			continue
		}
		// Strip any existing empty placeholder key before appending the default.
		prefix := k + "="
		out = slices.DeleteFunc(out, func(entry string) bool {
			return strings.HasPrefix(entry, prefix)
		})
		out = append(out, k+"="+defaults[k])
	}
	return out
}

// FindFreePort checks whether preferred is available on host and, when autoPort
// is true, increments upward until an open TCP port is found. A preferred port
// of 0 picks an ephemeral port.
func FindFreePort(ctx context.Context, host string, preferred int, autoPort bool) (int, error) {
	if preferred < 0 || preferred > 65535 {
		return 0, fmt.Errorf("invalid port %d: must be between 0 and 65535", preferred)
	}
	if preferred == 0 {
		for range 16 {
			if p, err := probeFreePort(ctx, host, 0); err == nil {
				return p, nil
			}
		}
		return probeFreePort(ctx, host, 0)
	}
	var lastErr error
	for p := preferred; p <= 65535; p++ {
		assigned, err := probeFreePort(ctx, host, p)
		if err == nil {
			return assigned, nil
		}
		lastErr = err
		if !autoPort {
			return 0, fmt.Errorf("port %d is already in use: %w", preferred, err)
		}
	}
	return 0, fmt.Errorf("no free port found starting at %d: %w", preferred, lastErr)
}

func probeFreePort(ctx context.Context, host string, port int) (int, error) {
	var lc net.ListenConfig
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	l, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return 0, err
	}
	assigned := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	if strings.EqualFold(host, "localhost") {
		l4, err4 := lc.Listen(ctx, "tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(assigned)))
		if err4 != nil {
			return 0, err4
		}
		_ = l4.Close()
	}
	return assigned, nil
}

// SnapshotWatchedFiles walks root and returns a deterministic SHA-256 digest of
// all watched source files (.go, .html, .tmpl, .css, .js), skipping ignored
// directories (.git, .cache, tmp, node_modules, vendor, reference).
func SnapshotWatchedFiles(root string) (string, error) {
	if root == "" {
		root = "."
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	type fileStamp struct {
		rel   string
		size  int64
		mtime int64
	}
	var stamps []fileStamp
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != absRoot && watchedSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !watchedExtensions[strings.ToLower(filepath.Ext(d.Name()))] {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			rel = path
		}
		stamps = append(stamps, fileStamp{
			rel:   filepath.ToSlash(rel),
			size:  info.Size(),
			mtime: info.ModTime().UnixNano(),
		})
		return nil
	})
	if err != nil {
		return "", err
	}
	slices.SortFunc(stamps, func(a, b fileStamp) int {
		return strings.Compare(a.rel, b.rel)
	})
	h := sha256.New()
	for _, s := range stamps {
		_, _ = fmt.Fprintf(h, "%s:%d:%d\n", s.rel, s.size, s.mtime)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func defaultDevBuild(ctx context.Context, root, binPath string, _ *console.ConsoleIo) error {
	if err := os.MkdirAll(filepath.Dir(binPath), 0o750); err != nil {
		return err
	}
	target := "."
	if info, err := os.Stat(filepath.Join(root, "cmd", "cake")); err == nil && info.IsDir() {
		target = "./cmd/cake"
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-o", binPath, target) // #nosec G204 -- invokes go build with resolved dev binary output path
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%w\n%s", err, msg)
		}
		return err
	}
	return nil
}

type execDevProcess struct {
	cmd     *exec.Cmd
	done    chan struct{}
	mu      sync.Mutex
	waitErr error
}

func (p *execDevProcess) PID() int {
	if p.cmd != nil && p.cmd.Process != nil {
		return p.cmd.Process.Pid
	}
	return 0
}

func (p *execDevProcess) Wait() error {
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.waitErr
}

func (p *execDevProcess) Stop(ctx context.Context) error {
	if p.cmd == nil || p.cmd.Process == nil {
		return nil
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
		return p.Wait()
	case <-ctx.Done():
		_ = p.cmd.Process.Kill()
		<-p.done
		return p.Wait()
	}
}

func defaultDevStart(ctx context.Context, cfg DevStartConfig) (DevProcess, error) {
	cmd := exec.CommandContext(context.WithoutCancel(ctx), cfg.BinPath, "server", "-H", cfg.Host, "-p", strconv.Itoa(cfg.Port)) // #nosec G204 -- launches compiled application binary built by dev command
	cmd.Dir = cfg.Root
	cmd.Env = cfg.Env
	var fallbackMu sync.Mutex
	stdout := cfg.Stdout
	if stdout == nil {
		stdout = newConsoleRelay(&fallbackMu, cfg.IO, false)
	}
	stderr := cfg.Stderr
	if stderr == nil {
		stderr = newConsoleRelay(&fallbackMu, cfg.IO, true)
	}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	proc := &execDevProcess{cmd: cmd, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		proc.mu.Lock()
		proc.waitErr = err
		proc.mu.Unlock()
		close(proc.done)
	}()
	return proc, nil
}

type managedDevProcess struct {
	proc DevProcess
	done chan struct{}
	mu   sync.Mutex
	err  error
}

func startManagedDevProcess(proc DevProcess) *managedDevProcess {
	m := &managedDevProcess{proc: proc, done: make(chan struct{})}
	go func() {
		err := proc.Wait()
		m.mu.Lock()
		m.err = err
		m.mu.Unlock()
		close(m.done)
	}()
	return m
}

func (m *managedDevProcess) exitErr() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.err
}

func (m *managedDevProcess) stop(ctx context.Context) {
	_ = m.proc.Stop(ctx)
	<-m.done
}

func defaultDevReady(ctx context.Context, host string, port int) error {
	deadline := time.Now().Add(defaultReadyTimeout)
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := net.Dialer{Timeout: 100 * time.Millisecond}
	for {
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for %s: %w", addr, err)
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func writeDevServerState(root string, info DevServerInfo) error {
	path := filepath.Join(root, filepath.FromSlash(DevServerStateRelPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

func removeDevServerState(root string) error {
	path := filepath.Join(root, filepath.FromSlash(DevServerStateRelPath))
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

type consoleRelay struct {
	mu    *sync.Mutex
	io    *console.ConsoleIo
	isErr bool
}

func newConsoleRelay(mu *sync.Mutex, cio *console.ConsoleIo, isErr bool) io.Writer {
	return &consoleRelay{mu: mu, io: cio, isErr: isErr}
}

func (r *consoleRelay) Write(p []byte) (int, error) {
	if r.io == nil {
		return len(p), nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	text := strings.TrimRight(string(p), "\r\n")
	if text != "" {
		for _, line := range strings.Split(text, "\n") {
			if r.isErr {
				r.io.Err(line)
			} else {
				r.io.Out(line)
			}
		}
	}
	return len(p), nil
}

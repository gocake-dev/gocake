package cache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultFileMask and DefaultDirMask match CakePHP's FileEngine defaults.
const (
	DefaultFileMask os.FileMode = 0o664
	DefaultDirMask  os.FileMode = 0o777
)

// FileOptions configures a FileEngine.
type FileOptions struct {
	Path       string
	Prefix     string
	NoPrefix   bool
	Duration   time.Duration
	NoExpiry   bool
	Groups     []string
	NoLock     bool
	Mask       os.FileMode
	DirMask    os.FileMode
	Serialize  *bool
	Serializer string // "" or "gob" (default), or "json"
}

// FileEngine persists cache entries as individual files under a configured
// directory, porting CakePHP's Cache\Engine\FileEngine. Keys are RFC 3986
// percent-encoded and verified to stay within the configured directory to
// prevent path traversal. It is safe for concurrent use.
type FileEngine struct {
	mu         sync.RWMutex
	path       string
	prefix     string
	duration   time.Duration
	groups     []string
	lock       bool
	mask       os.FileMode
	dirMask    os.FileMode
	serialize  bool
	serializer string
	active     bool
	now        func() time.Time
	stripes    [64]sync.Mutex
}

var (
	_ Engine         = (*FileEngine)(nil)
	_ FullEngine     = (*FileEngine)(nil)
	_ Initializer    = (*FileEngine)(nil)
	_ fallbackCloner = (*FileEngine)(nil)
)

// NewFileEngine constructs and initializes a FileEngine with opts.
func NewFileEngine(opts FileOptions) (*FileEngine, error) {
	f := &FileEngine{}
	cfg := map[string]any{}
	if opts.Path != "" {
		cfg["path"] = opts.Path
	}
	if opts.NoPrefix {
		cfg["prefix"] = ""
	} else if opts.Prefix != "" {
		cfg["prefix"] = opts.Prefix
	}
	if opts.NoExpiry {
		cfg["duration"] = 0
	} else if opts.Duration > 0 {
		cfg["duration"] = opts.Duration
	}
	if len(opts.Groups) > 0 {
		cfg["groups"] = slices.Clone(opts.Groups)
	}
	if opts.NoLock {
		cfg["lock"] = false
	}
	if opts.Mask != 0 {
		cfg["mask"] = int(opts.Mask)
	}
	if opts.DirMask != 0 {
		cfg["dirMask"] = int(opts.DirMask)
	}
	if opts.Serialize != nil {
		cfg["serialize"] = *opts.Serialize
	}
	if opts.Serializer != "" {
		cfg["serializer"] = opts.Serializer
	}
	if err := f.Init(cfg); err != nil {
		return nil, err
	}
	return f, nil
}

func newFileEngineFromConfig(cfg map[string]any) (Engine, error) {
	f := &FileEngine{}
	if err := f.Init(cfg); err != nil {
		return nil, err
	}
	return f, nil
}

// Init configures the FileEngine and verifies its storage directory is writable.
func (f *FileEngine) Init(cfg map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.duration = DefaultDuration
	if d, ok := cfg["duration"]; ok {
		parsed, err := ParseDuration(d, DefaultDuration)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInitFailed, err)
		}
		f.duration = parsed
	}

	f.prefix = DefaultPrefix
	if p, ok := cfg["prefix"]; ok {
		if p == nil {
			f.prefix = ""
		} else if s, ok := p.(string); ok {
			f.prefix = s
		}
	}

	f.groups = nil
	if g, ok := cfg["groups"]; ok {
		groups := parseGroups(g)
		for _, grp := range groups {
			if err := validateGroupName(grp); err != nil {
				return fmt.Errorf("%w: %w", ErrInitFailed, err)
			}
		}
		f.groups = groups
	}

	f.lock = true
	if l, ok := cfg["lock"]; ok {
		f.lock = parseBool(l, true)
	}

	f.mask = DefaultFileMask
	if m, ok := cfg["mask"]; ok && m != nil {
		switch x := m.(type) {
		case os.FileMode:
			f.mask = x
		default:
			v, err := parseInt(m, int(DefaultFileMask))
			if err != nil || v < 0 || v > 0o7777 {
				return fmt.Errorf("%w: invalid mask %v", ErrInitFailed, m)
			}
			f.mask = os.FileMode(v)
		}
	}

	f.dirMask = DefaultDirMask
	if m, ok := cfg["dirMask"]; ok && m != nil {
		switch x := m.(type) {
		case os.FileMode:
			f.dirMask = x
		default:
			v, err := parseInt(m, int(DefaultDirMask))
			if err != nil || v < 0 || v > 0o7777 {
				return fmt.Errorf("%w: invalid dirMask %v", ErrInitFailed, m)
			}
			f.dirMask = os.FileMode(v)
		}
	}

	f.serialize = true
	if s, ok := cfg["serialize"]; ok {
		f.serialize = parseBool(s, true)
	}

	f.serializer = "gob"
	if s, ok := cfg["serializer"].(string); ok && s != "" {
		lower := strings.ToLower(s)
		if lower != "gob" && lower != "json" {
			return fmt.Errorf("%w: unsupported file serializer %q", ErrInitFailed, s)
		}
		f.serializer = lower
	}

	rawPath := filepath.Join(os.TempDir(), "cake_cache")
	if p, ok := cfg["path"].(string); ok && p != "" {
		rawPath = p
	}
	cleanPath := filepath.Clean(rawPath)
	if !strings.HasSuffix(cleanPath, string(filepath.Separator)) {
		cleanPath += string(filepath.Separator)
	}
	f.path = cleanPath

	if err := f.ensureWritableDir(); err != nil {
		f.active = false
		emitWarning(fmt.Sprintf("%s is not writable", f.path))
		return fmt.Errorf("%w: %s is not writable: %w", ErrInitFailed, f.path, err)
	}
	f.active = true
	return nil
}

func (f *FileEngine) ensureWritableDir() error {
	info, err := os.Stat(f.path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if mkErr := os.MkdirAll(f.path, f.dirMask); mkErr != nil {
			return mkErr
		}
		info, err = os.Stat(f.path)
		if err != nil {
			return err
		}
	}
	if !info.IsDir() {
		return fmt.Errorf("path %q is not a directory", f.path)
	}
	// Verify the directory is actually writable by creating and removing a probe file.
	probe, err := os.CreateTemp(f.path, ".gocake-write-probe-*")
	if err != nil {
		return err
	}
	probeName := probe.Name()
	_ = probe.Close()
	_ = os.Remove(probeName)
	return nil
}

func (f *FileEngine) cloneForFallback(prefix string, hasPrefix bool, groups []string) (Engine, error) {
	f.mu.RLock()
	cfg := map[string]any{
		"path":       f.path,
		"prefix":     f.prefix,
		"duration":   f.duration,
		"groups":     groups,
		"lock":       f.lock,
		"mask":       f.mask,
		"dirMask":    f.dirMask,
		"serialize":  f.serialize,
		"serializer": f.serializer,
	}
	f.mu.RUnlock()
	if hasPrefix {
		cfg["prefix"] = prefix
	}
	return newFileEngineFromConfig(cfg)
}

// SetClock overrides the clock used for entry expiration (nil uses time.Now).
func (f *FileEngine) SetClock(now func() time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = now
}

func (f *FileEngine) clock() time.Time {
	f.mu.RLock()
	fn := f.now
	f.mu.RUnlock()
	if fn == nil {
		return time.Now()
	}
	return fn()
}

// Config returns a snapshot of the engine's configuration.
func (f *FileEngine) Config() map[string]any {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return map[string]any{
		"duration":   durationSeconds(f.duration),
		"groups":     slices.Clone(f.groups),
		"lock":       f.lock,
		"mask":       int(f.mask),
		"dirMask":    int(f.dirMask),
		"path":       f.path,
		"prefix":     f.prefix,
		"serialize":  f.serialize,
		"serializer": f.serializer,
	}
}

// Groups returns the configured group names.
func (f *FileEngine) Groups() []string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return slices.Clone(f.groups)
}

func validateGroupName(group string) error {
	if group == "" || group == "." || group == ".." ||
		strings.ContainsAny(group, `/\`+"\x00") {
		return fmt.Errorf("%w: invalid cache group name %q", ErrInvalidArgument, group)
	}
	return nil
}

func (f *FileEngine) stripeFor(p string) *sync.Mutex {
	var h uint32 = 2166136261
	for i := range len(p) {
		h ^= uint32(p[i])
		h *= 16777619
	}
	return &f.stripes[h%uint32(len(f.stripes))]
}

// keyFilePath returns the directory and full safe file path for key.
func (f *FileEngine) keyFilePath(key string) (dir string, fullPath string, err error) {
	if err := ValidateKey(key); err != nil {
		return "", "", err
	}
	f.mu.RLock()
	base := f.path
	prefix := f.prefix
	groups := f.groups
	f.mu.RUnlock()

	dir = base
	for _, g := range groups {
		dir = filepath.Join(dir, g)
	}

	var grpHash string
	if len(groups) > 0 {
		grpHash = hashGroupTokens(groups)
	}
	encoded := rawURLEncode(prefix + grpHash + sanitizeKeyWhitespace(key))
	if encoded == "." || encoded == ".." {
		encoded = strings.ReplaceAll(encoded, ".", "%2E")
	}

	cleanBase := filepath.Clean(base)
	cleanDir := filepath.Clean(dir)
	fullPath = filepath.Join(cleanDir, encoded)

	// Verify path stays strictly inside cleanBase.
	rel, relErr := filepath.Rel(cleanBase, fullPath)
	if relErr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("%w: key %q resolves outside cache directory", ErrInvalidArgument, key)
	}
	return cleanDir, fullPath, nil
}

// Set writes value under key with ttl (or engine default duration when <= 0).
func (f *FileEngine) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	f.mu.RLock()
	active := f.active
	defDur := f.duration
	f.mu.RUnlock()
	if !active {
		return fmt.Errorf("%w: file cache engine is not active", ErrCacheWrite)
	}

	dir, fullPath, err := f.keyFilePath(key)
	if err != nil {
		return err
	}

	mu := f.stripeFor(fullPath)
	mu.Lock()
	defer mu.Unlock()

	return f.writeFileLocked(dir, fullPath, value, resolveDuration(ttl, defDur))
}

func (f *FileEngine) writeFileLocked(dir, fullPath string, value any, d time.Duration) error {
	f.mu.RLock()
	dirMask := f.dirMask
	mask := f.mask
	useLock := f.lock
	useSerialize := f.serialize
	serializer := f.serializer
	f.mu.RUnlock()

	if err := os.MkdirAll(dir, dirMask); err != nil {
		return fmt.Errorf("%w: create directory: %w", ErrCacheWrite, err)
	}

	var payload string
	if useSerialize {
		encoded, _, err := encodeValue(value, serializer, false)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrCacheWrite, err)
		}
		payload = encoded
	} else {
		switch v := value.(type) {
		case string:
			payload = v
		case []byte:
			payload = string(v)
		default:
			payload = fmt.Sprint(value)
		}
	}

	var expiresNano int64
	if d > 0 {
		expiresNano = f.clock().Add(d).UnixNano()
	}

	var buf bytes.Buffer
	buf.WriteString(strconv.FormatInt(expiresNano, 10))
	buf.WriteByte('\n')
	buf.WriteString(payload)
	buf.WriteByte('\n')

	_, statErr := os.Stat(fullPath)
	existed := statErr == nil

	file, err := os.OpenFile(fullPath, os.O_RDWR|os.O_CREATE, mask)
	if err != nil {
		return fmt.Errorf("%w: open cache file: %w", ErrCacheWrite, err)
	}
	defer func() { _ = file.Close() }()

	if !existed {
		if chErr := os.Chmod(fullPath, mask); chErr != nil {
			emitWarning(fmt.Sprintf("Could not apply permission mask `%#o` on cache file `%s`", mask, fullPath))
		}
	}

	if useLock {
		if err := lockFileExclusive(file); err != nil {
			return fmt.Errorf("%w: lock cache file: %w", ErrCacheWrite, err)
		}
		defer func() { _ = unlockFile(file) }()
	}

	if err := file.Truncate(0); err != nil {
		return fmt.Errorf("%w: truncate cache file: %w", ErrCacheWrite, err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("%w: seek cache file: %w", ErrCacheWrite, err)
	}
	if _, err := file.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("%w: write cache file: %w", ErrCacheWrite, err)
	}
	return nil
}

// Get reads the unexpired value stored under key.
func (f *FileEngine) Get(ctx context.Context, key string) (any, bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
	}
	f.mu.RLock()
	active := f.active
	f.mu.RUnlock()
	if !active {
		return nil, false, nil
	}

	_, fullPath, err := f.keyFilePath(key)
	if err != nil {
		return nil, false, err
	}

	mu := f.stripeFor(fullPath)
	mu.Lock()
	defer mu.Unlock()

	return f.readFileLocked(fullPath)
}

func (f *FileEngine) readFileLocked(fullPath string) (any, bool, error) {
	f.mu.RLock()
	useLock := f.lock
	useSerialize := f.serialize
	f.mu.RUnlock()

	file, err := os.Open(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	defer func() { _ = file.Close() }()

	if useLock {
		if err := lockFileShared(file); err != nil {
			return nil, false, err
		}
		defer func() { _ = unlockFile(file) }()
	}

	raw, err := io.ReadAll(file)
	if err != nil {
		return nil, false, err
	}

	idx := bytes.IndexByte(raw, '\n')
	if idx < 0 {
		return nil, false, nil
	}
	expStr := strings.TrimSpace(string(raw[:idx]))
	expiresNano, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		return nil, false, nil
	}
	if expiresNano > 0 && f.clock().UnixNano() >= expiresNano {
		return nil, false, nil
	}

	payload := string(raw[idx+1:])
	payload = strings.TrimSuffix(payload, "\n")

	if !useSerialize {
		return payload, true, nil
	}
	val, err := decodeValue(payload, false, AllowedTypesPolicy{Mode: "all"})
	if err != nil {
		return nil, false, err
	}
	return val, true, nil
}

// GetDefault returns the cached value for key, or defaultVal on miss.
func (f *FileEngine) GetDefault(ctx context.Context, key string, defaultVal any) (any, error) {
	v, ok, err := f.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	if !ok {
		return defaultVal, nil
	}
	return v, nil
}

// Has reports whether key exists and is unexpired.
func (f *FileEngine) Has(ctx context.Context, key string) (bool, error) {
	_, ok, err := f.Get(ctx, key)
	return ok, err
}

// Add writes value under key only if key does not exist or has expired.
func (f *FileEngine) Add(ctx context.Context, key string, value any) (bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	f.mu.RLock()
	active := f.active
	defDur := f.duration
	f.mu.RUnlock()
	if !active {
		return false, fmt.Errorf("%w: file cache engine is not active", ErrCacheWrite)
	}

	dir, fullPath, err := f.keyFilePath(key)
	if err != nil {
		return false, err
	}

	mu := f.stripeFor(fullPath)
	mu.Lock()
	defer mu.Unlock()

	if _, ok, err := f.readFileLocked(fullPath); err != nil {
		return false, err
	} else if ok {
		return false, nil
	}

	if err := f.writeFileLocked(dir, fullPath, value, defDur); err != nil {
		return false, err
	}
	return true, nil
}

// Increment is not supported on FileEngine, matching CakePHP's LogicException.
func (f *FileEngine) Increment(_ context.Context, _ string, _ int64) (int64, error) {
	return 0, fmt.Errorf("%w: files cannot be atomically incremented", ErrUnsupported)
}

// Decrement is not supported on FileEngine, matching CakePHP's LogicException.
func (f *FileEngine) Decrement(_ context.Context, _ string, _ int64) (int64, error) {
	return 0, fmt.Errorf("%w: files cannot be atomically decremented", ErrUnsupported)
}

// GetMultiple fetches multiple keys; missing keys map to defaultVal.
func (f *FileEngine) GetMultiple(ctx context.Context, keys []string, defaultVal any) (map[string]any, error) {
	for _, k := range keys {
		if err := ValidateKey(k); err != nil {
			return nil, err
		}
	}
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		v, ok, err := f.Get(ctx, k)
		if err != nil {
			return nil, err
		}
		if ok {
			out[k] = v
		} else {
			out[k] = defaultVal
		}
	}
	return out, nil
}

// SetMultiple stores multiple key-value pairs with ttl.
func (f *FileEngine) SetMultiple(ctx context.Context, values map[string]any, ttl time.Duration) error {
	for k := range values {
		if err := ValidateKey(k); err != nil {
			return err
		}
	}
	for k, v := range values {
		if err := f.Set(ctx, k, v, ttl); err != nil {
			return err
		}
	}
	return nil
}

// Delete removes key from disk. Missing keys are not an error.
func (f *FileEngine) Delete(ctx context.Context, key string) error {
	_, err := f.DeleteKey(ctx, key)
	return err
}

// DeleteKey removes key from disk and reports whether the file existed.
func (f *FileEngine) DeleteKey(ctx context.Context, key string) (bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	f.mu.RLock()
	active := f.active
	f.mu.RUnlock()
	if !active {
		return false, nil
	}

	_, fullPath, err := f.keyFilePath(key)
	if err != nil {
		return false, err
	}

	mu := f.stripeFor(fullPath)
	mu.Lock()
	defer mu.Unlock()

	if err := os.Remove(fullPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// DeleteMultiple attempts to delete every key and reports whether all existed
// and were removed.
func (f *FileEngine) DeleteMultiple(ctx context.Context, keys []string) (bool, error) {
	for _, k := range keys {
		if err := ValidateKey(k); err != nil {
			return false, err
		}
	}
	all := true
	var errs []error
	for _, k := range keys {
		ok, err := f.DeleteKey(ctx, k)
		if err != nil {
			all = false
			errs = append(errs, err)
		} else if !ok {
			all = false
		}
	}
	return all, errors.Join(errs...)
}

// Clear removes all cache files matching the engine's prefix within the
// configured directory (including group subdirectories).
func (f *FileEngine) Clear(ctx context.Context) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	f.mu.RLock()
	active := f.active
	base := filepath.Clean(f.path)
	prefix := f.prefix
	f.mu.RUnlock()
	if !active {
		return fmt.Errorf("%w: file cache engine is not active", ErrCacheWrite)
	}

	root, err := os.OpenRoot(base)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer func() { _ = root.Close() }()

	return fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			return nil
		}
		if prefix != "" && !strings.HasPrefix(d.Name(), prefix) {
			return nil
		}
		if err := root.Remove(rel); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	})
}

// ClearGroup recursively deletes all cache files matching the engine's prefix
// under any directory segment named group within the configured path.
func (f *FileEngine) ClearGroup(ctx context.Context, group string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if err := validateGroupName(group); err != nil {
		return err
	}
	f.mu.RLock()
	active := f.active
	base := filepath.Clean(f.path)
	prefix := f.prefix
	f.mu.RUnlock()
	if !active {
		return fmt.Errorf("%w: file cache engine is not active", ErrCacheWrite)
	}

	root, err := os.OpenRoot(base)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer func() { _ = root.Close() }()

	return fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			return nil
		}
		if prefix != "" && !strings.HasPrefix(d.Name(), prefix) {
			return nil
		}
		dir := filepath.Dir(rel)
		if dir == "." {
			return nil
		}
		segments := strings.Split(filepath.ToSlash(dir), "/")
		if !slices.Contains(segments, group) {
			return nil
		}
		if err := root.Remove(rel); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	})
}

// GC removes expired cache files matching the engine's prefix within the
// configured directory.
func (f *FileEngine) GC(ctx context.Context) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	f.mu.RLock()
	active := f.active
	base := filepath.Clean(f.path)
	prefix := f.prefix
	f.mu.RUnlock()
	if !active {
		return nil
	}

	nowNano := f.clock().UnixNano()
	root, err := os.OpenRoot(base)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer func() { _ = root.Close() }()

	return fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			return nil
		}
		if prefix != "" && !strings.HasPrefix(d.Name(), prefix) {
			return nil
		}
		if f.isRootFileExpired(root, rel, nowNano) {
			_ = root.Remove(rel)
		}
		return nil
	})
}

func (f *FileEngine) isRootFileExpired(root *os.Root, rel string, nowNano int64) bool {
	file, err := root.Open(rel)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	buf := make([]byte, 32)
	n, _ := file.Read(buf)
	line := string(buf[:n])
	idx := strings.IndexByte(line, '\n')
	if idx < 0 {
		return false
	}
	exp, err := strconv.ParseInt(strings.TrimSpace(line[:idx]), 10, 64)
	if err != nil {
		return false
	}
	return exp > 0 && nowNano >= exp
}

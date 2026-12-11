package cache

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bradfitz/gomemcache/memcache"
)

const (
	memcacheFlagCompressed uint32 = 1 << 0
	defaultMemcachePort           = 11211
	memcachedMaxRelSecs           = 60 * 60 * 24 * 30 // 30 days
)

// persistentMemcachedServers tracks server lists per persistent ID so
// conflicting persistent configurations fail, matching CakePHP's check.
var (
	persistentMemcachedMu      sync.Mutex
	persistentMemcachedServers = map[string][]string{}
)

// ResetPersistentMemcachedRegistry clears tracked persistent server lists.
// Primarily useful in tests.
func ResetPersistentMemcachedRegistry() {
	persistentMemcachedMu.Lock()
	defer persistentMemcachedMu.Unlock()
	clear(persistentMemcachedServers)
}

// MemcachedOptions configures a MemcachedEngine backed by
// github.com/bradfitz/gomemcache/memcache.
type MemcachedOptions struct {
	Servers    []string
	Host       string
	Port       int
	Prefix     string
	NoPrefix   bool
	Duration   time.Duration
	NoExpiry   bool
	Groups     []string
	Compress   bool
	Serialize  string // "" or "gob" (default), or "json"
	Persistent string
	Username   string
	Password   string
	Timeout    time.Duration
	Options    map[string]any
}

// MemcachedEngine stores cache entries in Memcached using
// github.com/bradfitz/gomemcache/memcache, porting CakePHP's
// Cache\Engine\MemcachedEngine. Integer values are stored uncompressed as bare
// ASCII decimal strings so Memcached incr/decr operate natively even when
// Compress is enabled. It is safe for concurrent use.
type MemcachedEngine struct {
	mu           sync.RWMutex
	client       *memcache.Client
	servers      []string
	dialAddrs    []memcachedAddr
	host         string
	port         int
	prefix       string
	duration     time.Duration
	groups       []string
	compress     bool
	serialize    string
	persistent   string
	username     string
	password     string
	timeout      time.Duration
	maxIdleConns int
	options      map[string]any
}

type memcachedAddr struct {
	network string
	addr    string
}

var (
	_ Engine         = (*MemcachedEngine)(nil)
	_ FullEngine     = (*MemcachedEngine)(nil)
	_ Initializer    = (*MemcachedEngine)(nil)
	_ fallbackCloner = (*MemcachedEngine)(nil)
)

// NewMemcachedEngine constructs and initializes a MemcachedEngine with opts.
func NewMemcachedEngine(opts MemcachedOptions) (*MemcachedEngine, error) {
	cfg := map[string]any{}
	if len(opts.Servers) > 0 {
		cfg["servers"] = slices.Clone(opts.Servers)
	}
	if opts.Host != "" {
		cfg["host"] = opts.Host
	}
	if opts.Port > 0 {
		cfg["port"] = opts.Port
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
	if opts.Compress {
		cfg["compress"] = true
	}
	if opts.Serialize != "" {
		cfg["serialize"] = opts.Serialize
	}
	if opts.Persistent != "" {
		cfg["persistent"] = opts.Persistent
	}
	if opts.Username != "" {
		cfg["username"] = opts.Username
	}
	if opts.Password != "" {
		cfg["password"] = opts.Password
	}
	if opts.Timeout > 0 {
		cfg["timeout"] = opts.Timeout
	}
	if len(opts.Options) > 0 {
		cfg["options"] = maps.Clone(opts.Options)
	}

	e := &MemcachedEngine{}
	if err := e.Init(cfg); err != nil {
		return nil, err
	}
	return e, nil
}

func newMemcachedEngineFromConfig(cfg map[string]any) (Engine, error) {
	e := &MemcachedEngine{}
	if err := e.Init(cfg); err != nil {
		return nil, err
	}
	return e, nil
}

// ParseServerString parses a CakePHP Memcached server string into host and port.
// Supports IPv4 ("127.0.0.1:11211", "127.0.0.1"), IPv6 ("[::1]:11211"),
// Unicode domains, and Unix sockets ("unix:///path/to/memcached.sock" -> port 0).
func (m *MemcachedEngine) ParseServerString(server string) (string, int) {
	return ParseMemcachedServerString(server)
}

// ParseMemcachedServerString parses a Memcached server string into host and port.
func ParseMemcachedServerString(server string) (string, int) {
	const unixPrefix = "unix://"
	if strings.HasPrefix(server, unixPrefix) {
		return server[len(unixPrefix):], 0
	}
	var pos int
	if strings.HasPrefix(server, "[") {
		idx := strings.Index(server, "]:")
		if idx >= 0 {
			pos = idx + 1
		} else {
			pos = -1
		}
	} else {
		pos = strings.IndexByte(server, ':')
	}
	if pos >= 0 {
		host := server[:pos]
		port, err := strconv.Atoi(server[pos+1:])
		if err != nil {
			port = defaultMemcachePort
		}
		return host, port
	}
	return server, defaultMemcachePort
}

// Init configures the MemcachedEngine and builds the underlying gomemcache client.
func (m *MemcachedEngine) Init(cfg map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.prefix = DefaultPrefix
	m.duration = DefaultDuration
	m.groups = nil
	m.compress = false
	m.serialize = "gob"
	m.persistent = ""
	m.username = ""
	m.password = ""
	m.host = ""
	m.port = 0
	m.timeout = 2 * time.Second
	m.maxIdleConns = memcache.DefaultMaxIdleConns
	m.options = map[string]any{}
	m.servers = []string{"127.0.0.1"}

	if p, ok := cfg["prefix"]; ok {
		if p == nil {
			m.prefix = ""
		} else if s, ok := p.(string); ok {
			m.prefix = s
		}
	}
	if d, ok := cfg["duration"]; ok {
		parsed, err := ParseDuration(d, DefaultDuration)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidArgument, err)
		}
		m.duration = parsed
	}
	if g, ok := cfg["groups"]; ok {
		m.groups = parseGroups(g)
	}
	if c, ok := cfg["compress"]; ok {
		m.compress = parseBool(c, false)
	}
	if s, ok := cfg["serialize"]; ok && s != nil {
		ser, ok := s.(string)
		if !ok {
			return fmt.Errorf("%w: invalid serializer %v", ErrInvalidArgument, s)
		}
		lower := strings.ToLower(strings.TrimSpace(ser))
		if lower != "gob" && lower != "json" {
			return fmt.Errorf("%w: `%s` is not a valid serializer engine for Memcached", ErrInvalidArgument, lower)
		}
		m.serialize = lower
	}
	if pers, ok := cfg["persistent"]; ok && pers != nil {
		switch x := pers.(type) {
		case string:
			m.persistent = x
		case bool:
			if x {
				m.persistent = "default"
			}
		}
	}

	if h, ok := cfg["host"].(string); ok && h != "" {
		m.host = h
		if p, hasPort := cfg["port"]; hasPort && p != nil {
			port, err := parseInt(p, 0)
			if err != nil {
				return fmt.Errorf("%w: %w", ErrInvalidArgument, err)
			}
			m.port = port
			if port > 0 {
				m.servers = []string{fmt.Sprintf("%s:%d", h, port)}
			} else {
				m.servers = []string{h}
			}
		} else {
			m.servers = []string{h}
		}
	}
	if srv, ok := cfg["servers"]; ok && srv != nil {
		list := parseStringList(srv)
		if len(list) > 0 {
			m.servers = list
		}
	}

	if u, ok := cfg["username"].(string); ok {
		m.username = u
	}
	if pw, ok := cfg["password"].(string); ok {
		m.password = pw
	}
	if m.username == "" {
		if login, ok := cfg["login"].(string); ok && login != "" {
			return fmt.Errorf("%w: please pass \"username\" instead of \"login\" for connecting to Memcached", ErrInvalidArgument)
		}
	}
	if m.username != "" && m.password != "" {
		return fmt.Errorf("%w: memcached client is not built with SASL support", ErrInvalidArgument)
	}

	if t, ok := cfg["timeout"]; ok && t != nil {
		if d, ok := t.(time.Duration); ok {
			m.timeout = d
		} else {
			secs, err := parseFloat(t, 2)
			if err != nil {
				return fmt.Errorf("%w: %w", ErrInvalidArgument, err)
			}
			m.timeout = time.Duration(secs * float64(time.Second))
		}
	}

	if optsMap, ok := cfg["options"].(map[string]any); ok {
		m.options = maps.Clone(optsMap)
		if t, ok := optsMap["timeout"]; ok && t != nil {
			if d, ok := t.(time.Duration); ok {
				m.timeout = d
			} else if secs, err := parseFloat(t, 2); err == nil {
				m.timeout = time.Duration(secs * float64(time.Second))
			}
		}
		if mic, ok := optsMap["max_idle_conns"]; ok && mic != nil {
			if n, err := parseInt(mic, memcache.DefaultMaxIdleConns); err == nil && n > 0 {
				m.maxIdleConns = n
			}
		}
	}

	// Build normalized server addresses for gomemcache and persistent conflict check.
	clientAddrs := make([]string, 0, len(m.servers))
	dialAddrs := make([]memcachedAddr, 0, len(m.servers))
	normalized := make([]string, 0, len(m.servers))
	for _, s := range m.servers {
		host, port := ParseMemcachedServerString(s)
		if port == 0 {
			clientAddrs = append(clientAddrs, host)
			dialAddrs = append(dialAddrs, memcachedAddr{network: "unix", addr: host})
			normalized = append(normalized, host+":0")
		} else {
			bareHost := strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
			joined := net.JoinHostPort(bareHost, strconv.Itoa(port))
			clientAddrs = append(clientAddrs, joined)
			dialAddrs = append(dialAddrs, memcachedAddr{network: "tcp", addr: joined})
			normalized = append(normalized, host+":"+strconv.Itoa(port))
		}
	}

	if m.persistent != "" {
		persistentMemcachedMu.Lock()
		if existing, ok := persistentMemcachedServers[m.persistent]; ok {
			for _, srv := range existing {
				if !slices.Contains(normalized, srv) {
					persistentMemcachedMu.Unlock()
					return fmt.Errorf(
						"%w: Invalid cache configuration. Multiple persistent cache configurations are detected with different `servers` values",
						ErrInvalidArgument,
					)
				}
			}
		} else {
			persistentMemcachedServers[m.persistent] = normalized
		}
		persistentMemcachedMu.Unlock()
	}

	client := memcache.New(clientAddrs...)
	client.Timeout = m.timeout
	client.MaxIdleConns = m.maxIdleConns

	m.client = client
	m.dialAddrs = dialAddrs
	return nil
}

func (m *MemcachedEngine) cloneForFallback(prefix string, hasPrefix bool, groups []string) (Engine, error) {
	cfg := m.Config()
	cfg["groups"] = groups
	if hasPrefix {
		cfg["prefix"] = prefix
	}
	return newMemcachedEngineFromConfig(cfg)
}

// Config returns a snapshot of the engine's configuration.
func (m *MemcachedEngine) Config() map[string]any {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var pers any = false
	if m.persistent != "" {
		pers = m.persistent
	}
	var user any
	if m.username != "" {
		user = m.username
	}
	var pass any
	if m.password != "" {
		pass = m.password
	}
	var host any
	if m.host != "" {
		host = m.host
	}
	var port any
	if m.port > 0 {
		port = m.port
	}
	return map[string]any{
		"prefix":     m.prefix,
		"duration":   durationSeconds(m.duration),
		"servers":    slices.Clone(m.servers),
		"persistent": pers,
		"compress":   m.compress,
		"username":   user,
		"password":   pass,
		"groups":     slices.Clone(m.groups),
		"serialize":  m.serialize,
		"options":    maps.Clone(m.options),
		"host":       host,
		"port":       port,
	}
}

// Option returns an engine or client option value (e.g. "compression",
// "serializer", "timeout", "max_idle_conns", or any key passed in Options).
func (m *MemcachedEngine) Option(name string) (any, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	switch strings.ToLower(name) {
	case "compression", "compress":
		return m.compress, true
	case "serializer", "serialize":
		return m.serialize, true
	case "timeout":
		return m.timeout, true
	case "max_idle_conns":
		return m.maxIdleConns, true
	}
	v, ok := m.options[name]
	return v, ok
}

// Groups returns the configured group names.
func (m *MemcachedEngine) Groups() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.groups)
}

// Ping verifies all configured Memcached servers are reachable.
func (m *MemcachedEngine) Ping(ctx context.Context) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	m.mu.RLock()
	c := m.client
	m.mu.RUnlock()
	if c == nil {
		return fmt.Errorf("%w: memcached client is not initialized", ErrInitFailed)
	}
	return c.Ping()
}

func (m *MemcachedEngine) getClient() (*memcache.Client, error) {
	m.mu.RLock()
	c := m.client
	m.mu.RUnlock()
	if c == nil {
		return nil, fmt.Errorf("%w: memcached client is not initialized", ErrInitFailed)
	}
	return c, nil
}

func (m *MemcachedEngine) groupTokens(client *memcache.Client) ([]string, error) {
	m.mu.RLock()
	groups := m.groups
	prefix := m.prefix
	m.mu.RUnlock()
	if len(groups) == 0 {
		return nil, nil
	}
	compiled := make([]string, len(groups))
	for i, g := range groups {
		compiled[i] = prefix + g
	}
	items, err := client.GetMulti(compiled)
	if err != nil {
		return nil, err
	}
	tokens := make([]string, len(groups))
	for i, g := range groups {
		gKey := compiled[i]
		item, ok := items[gKey]
		var val string
		if !ok || len(item.Value) == 0 {
			val = "1"
			if setErr := client.Set(&memcache.Item{
				Key:        gKey,
				Value:      []byte(val),
				Expiration: 0,
			}); setErr != nil {
				return nil, setErr
			}
		} else {
			val = strings.TrimSpace(string(item.Value))
		}
		tokens[i] = g + val
	}
	return tokens, nil
}

func (m *MemcachedEngine) storageKey(client *memcache.Client, key string) (string, error) {
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	m.mu.RLock()
	prefix := m.prefix
	hasGroups := len(m.groups) > 0
	m.mu.RUnlock()

	var grpHash string
	if hasGroups {
		tokens, err := m.groupTokens(client)
		if err != nil {
			return "", err
		}
		grpHash = hashGroupTokens(tokens)
	}
	return prefix + grpHash + sanitizeKeyWhitespace(key), nil
}

func memcachedExpiration(d time.Duration) int32 {
	if d <= 0 {
		return 0
	}
	secs := int64(d / time.Second)
	if secs <= 0 {
		secs = 1
	}
	if secs > memcachedMaxRelSecs {
		return int32(time.Now().Unix() + secs) //nolint:gosec // memcached protocol uses 32-bit unix timestamp for >30d
	}
	return int32(secs) //nolint:gosec // <= 30 days fits in int32
}

func (m *MemcachedEngine) encodeItem(key string, value any, ttl time.Duration) (*memcache.Item, error) {
	m.mu.RLock()
	serializer := m.serialize
	compress := m.compress
	defDur := m.duration
	m.mu.RUnlock()

	encoded, isInt, err := encodeValue(value, serializer, true)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCacheWrite, err)
	}
	payload := []byte(encoded)
	var flags uint32
	if !isInt && compress {
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		if _, err := zw.Write(payload); err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("%w: compress: %w", ErrCacheWrite, err)
		}
		if err := zw.Close(); err != nil {
			return nil, fmt.Errorf("%w: compress close: %w", ErrCacheWrite, err)
		}
		payload = buf.Bytes()
		flags |= memcacheFlagCompressed
	}

	return &memcache.Item{
		Key:        key,
		Value:      payload,
		Flags:      flags,
		Expiration: memcachedExpiration(resolveDuration(ttl, defDur)),
	}, nil
}

func decodeMemcacheItem(item *memcache.Item) (any, error) {
	data := item.Value
	if item.Flags&memcacheFlagCompressed != 0 {
		zr, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("cache memcached decompress: %w", err)
		}
		decompressed, readErr := io.ReadAll(zr)
		_ = zr.Close()
		if readErr != nil {
			return nil, fmt.Errorf("cache memcached decompress read: %w", readErr)
		}
		data = decompressed
	}
	return decodeValue(string(data), true, AllowedTypesPolicy{Mode: "all"})
}

// Set stores value under key with ttl (or engine default duration when <= 0).
func (m *MemcachedEngine) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	client, err := m.getClient()
	if err != nil {
		return err
	}
	sk, err := m.storageKey(client, key)
	if err != nil {
		return err
	}
	item, err := m.encodeItem(sk, value, ttl)
	if err != nil {
		return err
	}
	return client.Set(item)
}

// Get retrieves the cached value for key.
func (m *MemcachedEngine) Get(ctx context.Context, key string) (any, bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
	}
	client, err := m.getClient()
	if err != nil {
		return nil, false, err
	}
	sk, err := m.storageKey(client, key)
	if err != nil {
		return nil, false, err
	}
	item, err := client.Get(sk)
	if errors.Is(err, memcache.ErrCacheMiss) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	val, err := decodeMemcacheItem(item)
	if err != nil {
		return nil, false, err
	}
	return val, true, nil
}

// GetDefault returns the cached value for key, or defaultVal on miss.
func (m *MemcachedEngine) GetDefault(ctx context.Context, key string, defaultVal any) (any, error) {
	v, ok, err := m.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	if !ok {
		return defaultVal, nil
	}
	return v, nil
}

// Has reports whether key is present in Memcached.
func (m *MemcachedEngine) Has(ctx context.Context, key string) (bool, error) {
	_, ok, err := m.Get(ctx, key)
	return ok, err
}

// GetMultiple fetches multiple keys in one Memcached multi-get round-trip.
// Missing keys map to defaultVal; cached nil values are preserved as nil.
func (m *MemcachedEngine) GetMultiple(ctx context.Context, keys []string, defaultVal any) (map[string]any, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	for _, k := range keys {
		if err := ValidateKey(k); err != nil {
			return nil, err
		}
	}
	out := make(map[string]any, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	client, err := m.getClient()
	if err != nil {
		return nil, err
	}
	storageKeys := make([]string, len(keys))
	for i, k := range keys {
		sk, err := m.storageKey(client, k)
		if err != nil {
			return nil, err
		}
		storageKeys[i] = sk
	}
	items, err := client.GetMulti(storageKeys)
	if err != nil {
		return nil, err
	}
	for i, orig := range keys {
		item, exists := items[storageKeys[i]]
		if !exists {
			out[orig] = defaultVal
			continue
		}
		val, decErr := decodeMemcacheItem(item)
		if decErr != nil {
			return nil, decErr
		}
		out[orig] = val
	}
	return out, nil
}

// SetMultiple stores multiple key-value pairs with ttl.
func (m *MemcachedEngine) SetMultiple(ctx context.Context, values map[string]any, ttl time.Duration) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	for k := range values {
		if err := ValidateKey(k); err != nil {
			return err
		}
	}
	for k, v := range values {
		if err := m.Set(ctx, k, v, ttl); err != nil {
			return err
		}
	}
	return nil
}

// Add atomically stores value under key only if key does not already exist.
func (m *MemcachedEngine) Add(ctx context.Context, key string, value any) (bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	client, err := m.getClient()
	if err != nil {
		return false, err
	}
	sk, err := m.storageKey(client, key)
	if err != nil {
		return false, err
	}
	item, err := m.encodeItem(sk, value, 0)
	if err != nil {
		return false, err
	}
	err = client.Add(item)
	if errors.Is(err, memcache.ErrNotStored) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Increment atomically adds offset to an integer entry using Memcached incr.
func (m *MemcachedEngine) Increment(ctx context.Context, key string, offset int64) (int64, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	if offset < 0 {
		return 0, fmt.Errorf("%w: offset cannot be less than 0", ErrInvalidArgument)
	}
	client, err := m.getClient()
	if err != nil {
		return 0, err
	}
	sk, err := m.storageKey(client, key)
	if err != nil {
		return 0, err
	}
	n, err := client.Increment(sk, uint64(offset))
	if err != nil {
		return 0, err
	}
	return int64(n), nil //nolint:gosec // counter values in cache fit in int64
}

// Decrement atomically subtracts offset from an integer entry using Memcached decr.
func (m *MemcachedEngine) Decrement(ctx context.Context, key string, offset int64) (int64, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	if offset < 0 {
		return 0, fmt.Errorf("%w: offset cannot be less than 0", ErrInvalidArgument)
	}
	client, err := m.getClient()
	if err != nil {
		return 0, err
	}
	sk, err := m.storageKey(client, key)
	if err != nil {
		return 0, err
	}
	n, err := client.Decrement(sk, uint64(offset))
	if err != nil {
		return 0, err
	}
	return int64(n), nil //nolint:gosec // counter values in cache fit in int64
}

// Delete removes key from Memcached. Missing keys are not an error.
func (m *MemcachedEngine) Delete(ctx context.Context, key string) error {
	_, err := m.DeleteKey(ctx, key)
	return err
}

// DeleteKey removes key from Memcached and reports whether the key existed.
func (m *MemcachedEngine) DeleteKey(ctx context.Context, key string) (bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	client, err := m.getClient()
	if err != nil {
		return false, err
	}
	sk, err := m.storageKey(client, key)
	if err != nil {
		return false, err
	}
	err = client.Delete(sk)
	if errors.Is(err, memcache.ErrCacheMiss) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// DeleteMultiple removes all given keys and reports whether every key existed.
func (m *MemcachedEngine) DeleteMultiple(ctx context.Context, keys []string) (bool, error) {
	for _, k := range keys {
		if err := ValidateKey(k); err != nil {
			return false, err
		}
	}
	all := true
	var errs []error
	for _, k := range keys {
		ok, err := m.DeleteKey(ctx, k)
		if err != nil {
			all = false
			errs = append(errs, err)
		} else if !ok {
			all = false
		}
	}
	return all, errors.Join(errs...)
}

// Clear removes all keys matching the engine's prefix across configured
// Memcached servers using `lru_crawler metadump all` followed by per-key Delete,
// leaving keys with other prefixes untouched.
func (m *MemcachedEngine) Clear(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	client, err := m.getClient()
	if err != nil {
		return err
	}
	m.mu.RLock()
	addrs := slices.Clone(m.dialAddrs)
	prefix := m.prefix
	timeout := m.timeout
	m.mu.RUnlock()

	var matching []string
	for _, addr := range addrs {
		keys, err := dumpMemcachedKeys(ctx, addr, timeout)
		if err != nil {
			return err
		}
		for _, k := range keys {
			if prefix == "" || strings.HasPrefix(k, prefix) {
				matching = append(matching, k)
			}
		}
	}
	for _, k := range matching {
		if err := client.Delete(k); err != nil && !errors.Is(err, memcache.ErrCacheMiss) {
			return err
		}
	}
	return nil
}

func dumpMemcachedKeys(ctx context.Context, addr memcachedAddr, timeout time.Duration) ([]string, error) {
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, addr.network, addr.addr)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else if timeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}

	if _, err := io.WriteString(conn, "lru_crawler metadump all\r\n"); err != nil {
		return nil, err
	}

	var keys []string
	sc := bufio.NewScanner(conn)
	// Allow long metadata lines.
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "END" {
			break
		}
		if strings.HasPrefix(line, "ERROR") || strings.HasPrefix(line, "CLIENT_ERROR") || strings.HasPrefix(line, "SERVER_ERROR") {
			return nil, fmt.Errorf("memcached metadump failed: %s", line)
		}
		if rest, ok := strings.CutPrefix(line, "key="); ok {
			rawKey, _, _ := strings.Cut(rest, " ")
			if decoded, unescErr := url.QueryUnescape(rawKey); unescErr == nil {
				keys = append(keys, decoded)
			} else {
				keys = append(keys, rawKey)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return keys, nil
}

// ClearGroup increments the Memcached generation counter for group,
// invalidating all keys tagged with group.
func (m *MemcachedEngine) ClearGroup(ctx context.Context, group string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	client, err := m.getClient()
	if err != nil {
		return err
	}
	m.mu.RLock()
	prefix := m.prefix
	m.mu.RUnlock()

	gKey := prefix + group
	_, err = client.Increment(gKey, 1)
	if errors.Is(err, memcache.ErrCacheMiss) {
		return client.Set(&memcache.Item{
			Key:        gKey,
			Value:      []byte("2"),
			Expiration: 0,
		})
	}
	return err
}

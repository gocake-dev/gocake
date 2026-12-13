package cache

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisOptions configures a RedisEngine backed by github.com/redis/go-redis/v9.
type RedisOptions struct {
	Server           string
	Host             string
	Port             int
	Database         int
	Username         string
	Password         string
	UnixSocket       string
	Prefix           string
	NoPrefix         bool
	Duration         time.Duration
	NoExpiry         bool
	Groups           []string
	Persistent       *bool
	Timeout          time.Duration
	ReadTimeout      time.Duration
	ScanCount        int64
	ClearUsesFlushDB bool
	TLS              bool
	SSLCa            string
	SSLCert          string
	SSLKey           string
	VerifyPeer       *bool
	VerifyPeerName   *bool
	AllowSelfSigned  *bool
	AllowedTypes     AllowedTypesPolicy
}

// RedisEngine stores cache entries in Redis using github.com/redis/go-redis/v9,
// porting CakePHP's Cache\Engine\RedisEngine. Integer values are stored as bare
// decimal strings so Redis INCRBY/DECRBY operate natively on them. It is safe
// for concurrent use.
type RedisEngine struct {
	mu               sync.RWMutex
	client           *redis.Client
	clientOpts       *redis.Options
	server           string
	host             string
	scheme           string
	port             int
	database         int
	username         string
	password         string
	unixSocket       string
	prefix           string
	duration         time.Duration
	groups           []string
	persistent       bool
	timeout          time.Duration
	readTimeout      time.Duration
	scanCount        int64
	clearUsesFlushDB bool
	tlsEnabled       bool
	sslCa            string
	sslCert          string
	sslKey           string
	verifyPeer       *bool
	verifyPeerName   *bool
	allowSelfSigned  *bool
	allowedTypes     AllowedTypesPolicy
}

var (
	_ Engine         = (*RedisEngine)(nil)
	_ FullEngine     = (*RedisEngine)(nil)
	_ Initializer    = (*RedisEngine)(nil)
	_ fallbackCloner = (*RedisEngine)(nil)
)

// NewRedisEngine creates and connects a RedisEngine using opts.
func NewRedisEngine(opts RedisOptions) (*RedisEngine, error) {
	cfg := map[string]any{}
	if opts.Server != "" {
		cfg["server"] = opts.Server
	}
	if opts.Host != "" {
		cfg["host"] = opts.Host
	}
	if opts.Port > 0 {
		cfg["port"] = opts.Port
	}
	if opts.Database != 0 {
		cfg["database"] = opts.Database
	}
	if opts.Username != "" {
		cfg["username"] = opts.Username
	}
	if opts.Password != "" {
		cfg["password"] = opts.Password
	}
	if opts.UnixSocket != "" {
		cfg["unix_socket"] = opts.UnixSocket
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
	if opts.Persistent != nil {
		cfg["persistent"] = *opts.Persistent
	}
	if opts.Timeout > 0 {
		cfg["timeout"] = opts.Timeout
	}
	if opts.ReadTimeout > 0 {
		cfg["readTimeout"] = opts.ReadTimeout
	}
	if opts.ScanCount > 0 {
		cfg["scanCount"] = int(opts.ScanCount)
	}
	if opts.ClearUsesFlushDB {
		cfg["clearUsesFlushDb"] = true
	}
	if opts.TLS {
		cfg["tls"] = true
	}
	if opts.SSLCa != "" {
		cfg["ssl_ca"] = opts.SSLCa
	}
	if opts.SSLCert != "" {
		cfg["ssl_cert"] = opts.SSLCert
	}
	if opts.SSLKey != "" {
		cfg["ssl_key"] = opts.SSLKey
	}
	if opts.VerifyPeer != nil {
		cfg["verify_peer"] = *opts.VerifyPeer
	}
	if opts.VerifyPeerName != nil {
		cfg["verify_peer_name"] = *opts.VerifyPeerName
	}
	if opts.AllowSelfSigned != nil {
		cfg["allow_self_signed"] = *opts.AllowSelfSigned
	}
	if opts.AllowedTypes.Mode != "" {
		cfg["allowedClasses"] = opts.AllowedTypes
	}

	e := &RedisEngine{}
	if err := e.Init(cfg); err != nil {
		return nil, err
	}
	return e, nil
}

func newRedisEngineFromConfig(cfg map[string]any) (Engine, error) {
	e := &RedisEngine{}
	if err := e.Init(cfg); err != nil {
		return nil, err
	}
	return e, nil
}

// BuildRedisOptions parses a CakePHP-style Redis config map into go-redis
// client options (including TLS configuration when tls is enabled) without
// opening a network connection.
func BuildRedisOptions(cfg map[string]any) (*redis.Options, error) {
	e := &RedisEngine{}
	if err := e.applyConfig(cfg); err != nil {
		return nil, err
	}
	return e.buildClientOptions()
}

// Init applies cfg, builds go-redis options, and verifies connectivity via PING.
func (r *RedisEngine) Init(cfg map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.applyConfig(cfg); err != nil {
		return fmt.Errorf("%w: %w", ErrInitFailed, err)
	}

	opts, err := r.buildClientOptions()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInitFailed, err)
	}

	client := redis.NewClient(opts)
	pingTimeout := r.timeout
	if pingTimeout <= 0 {
		pingTimeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return fmt.Errorf("%w: redis ping failed: %w", ErrInitFailed, err)
	}

	if r.client != nil {
		_ = r.client.Close()
	}
	r.client = client
	r.clientOpts = opts
	return nil
}

func (r *RedisEngine) applyConfig(cfg map[string]any) error {
	r.server = "127.0.0.1"
	r.host = ""
	r.scheme = ""
	r.port = 6379
	r.database = 0
	r.username = ""
	r.password = ""
	r.unixSocket = ""
	r.prefix = DefaultPrefix
	r.duration = DefaultDuration
	r.groups = nil
	r.persistent = true
	r.timeout = 0
	r.readTimeout = 0
	r.scanCount = 10
	r.clearUsesFlushDB = false
	r.tlsEnabled = false
	r.sslCa = ""
	r.sslCert = ""
	r.sslKey = ""
	r.verifyPeer = nil
	r.verifyPeerName = nil
	r.allowSelfSigned = nil
	r.allowedTypes = AllowedTypesPolicy{Mode: "all"}

	if s, ok := cfg["scheme"].(string); ok && s != "" {
		r.scheme = s
		if strings.EqualFold(s, "rediss") || strings.EqualFold(s, "tls") {
			r.tlsEnabled = true
		}
	}
	if s, ok := cfg["server"].(string); ok && s != "" {
		r.server = s
	}
	if h, ok := cfg["host"].(string); ok && h != "" {
		r.host = h
		r.server = h
	}
	if p, ok := cfg["port"]; ok && p != nil {
		port, err := parseInt(p, 6379)
		if err != nil {
			return err
		}
		r.port = port
	}
	if pathVal, ok := cfg["path"].(string); ok && pathVal != "" {
		trimmed := strings.TrimPrefix(pathVal, "/")
		if trimmed != "" {
			if db, err := strconv.Atoi(trimmed); err == nil {
				r.database = db
			}
		}
	}
	if dbVal, ok := cfg["database"]; ok && dbVal != nil {
		db, err := parseInt(dbVal, r.database)
		if err != nil {
			return err
		}
		r.database = db
	}
	if u, ok := cfg["username"].(string); ok {
		r.username = u
	}
	if pw, ok := cfg["password"]; ok && pw != nil {
		if s, ok := pw.(string); ok {
			r.password = s
		}
	}
	if us, ok := cfg["unix_socket"].(string); ok && us != "" {
		r.unixSocket = us
	}
	if p, ok := cfg["prefix"]; ok {
		if p == nil {
			r.prefix = ""
		} else if s, ok := p.(string); ok {
			r.prefix = s
		}
	}
	if d, ok := cfg["duration"]; ok {
		parsed, err := ParseDuration(d, DefaultDuration)
		if err != nil {
			return err
		}
		r.duration = parsed
	}
	if g, ok := cfg["groups"]; ok {
		r.groups = parseGroups(g)
	}
	if pers, ok := cfg["persistent"]; ok {
		r.persistent = parseBool(pers, true)
	}
	if t, ok := cfg["timeout"]; ok && t != nil {
		if dur, ok := t.(time.Duration); ok {
			r.timeout = dur
		} else {
			secs, err := parseFloat(t, 0)
			if err != nil {
				return err
			}
			r.timeout = time.Duration(secs * float64(time.Second))
		}
	}
	if rt, ok := cfg["readTimeout"]; ok && rt != nil {
		if dur, ok := rt.(time.Duration); ok {
			r.readTimeout = dur
		} else {
			secs, err := parseFloat(rt, 0)
			if err != nil {
				return err
			}
			r.readTimeout = time.Duration(secs * float64(time.Second))
		}
	}
	if sc, ok := cfg["scanCount"]; ok && sc != nil {
		n, err := parseInt(sc, 10)
		if err != nil {
			return err
		}
		if n > 0 {
			r.scanCount = int64(n)
		}
	}
	if fdb, ok := cfg["clearUsesFlushDb"]; ok {
		r.clearUsesFlushDB = parseBool(fdb, false)
	}
	if tlsVal, ok := cfg["tls"]; ok {
		r.tlsEnabled = parseBool(tlsVal, false)
	}
	if v, ok := cfg["ssl_ca"].(string); ok {
		r.sslCa = v
	}
	if v, ok := cfg["ssl_cert"].(string); ok {
		r.sslCert = v
	}
	if v, ok := cfg["ssl_key"].(string); ok {
		r.sslKey = v
	}
	if v, ok := cfg["verify_peer"]; ok && v != nil {
		b := parseBool(v, true)
		r.verifyPeer = &b
	}
	if v, ok := cfg["verify_peer_name"]; ok && v != nil {
		b := parseBool(v, true)
		r.verifyPeerName = &b
	}
	if v, ok := cfg["allow_self_signed"]; ok && v != nil {
		b := parseBool(v, false)
		r.allowSelfSigned = &b
	}
	if ac, ok := cfg["allowedClasses"]; ok {
		policy, err := parseAllowedTypes(ac)
		if err != nil {
			return err
		}
		r.allowedTypes = policy
	}
	return nil
}

func (r *RedisEngine) buildClientOptions() (*redis.Options, error) {
	opts := &redis.Options{
		Username: r.username,
		Password: r.password,
		DB:       r.database,
	}
	if r.unixSocket != "" {
		opts.Network = "unix"
		opts.Addr = r.unixSocket
	} else {
		opts.Network = "tcp"
		opts.Addr = net.JoinHostPort(r.server, strconv.Itoa(r.port))
	}
	if r.timeout > 0 {
		opts.DialTimeout = r.timeout
	}
	if r.readTimeout > 0 {
		opts.ReadTimeout = r.readTimeout
	}
	if !r.persistent {
		// Transient mode keeps no idle connections pooled between commands.
		opts.MinIdleConns = 0
		opts.MaxIdleConns = 0
		opts.PoolSize = 1
	}

	if r.tlsEnabled {
		tlsCfg := &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: r.server,
		}
		if r.sslCa != "" {
			pemBytes, err := os.ReadFile(r.sslCa)
			if err != nil {
				return nil, fmt.Errorf("read ssl_ca %q: %w", r.sslCa, err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pemBytes) {
				return nil, fmt.Errorf("invalid PEM data in ssl_ca %q", r.sslCa)
			}
			tlsCfg.RootCAs = pool
		}
		if r.sslCert != "" && r.sslKey != "" {
			cert, err := tls.LoadX509KeyPair(r.sslCert, r.sslKey)
			if err != nil {
				return nil, fmt.Errorf("load ssl_cert/ssl_key: %w", err)
			}
			tlsCfg.Certificates = []tls.Certificate{cert}
		}
		if (r.allowSelfSigned != nil && *r.allowSelfSigned) ||
			(r.verifyPeer != nil && !*r.verifyPeer) ||
			(r.verifyPeerName != nil && !*r.verifyPeerName) {
			tlsCfg.InsecureSkipVerify = true //nolint:gosec // caller explicitly disabled TLS peer/hostname verification
		}
		opts.TLSConfig = tlsCfg
	}

	return opts, nil
}

func (r *RedisEngine) cloneForFallback(prefix string, hasPrefix bool, groups []string) (Engine, error) {
	cfg := r.Config()
	cfg["groups"] = groups
	if hasPrefix {
		cfg["prefix"] = prefix
	}
	return newRedisEngineFromConfig(cfg)
}

// ClientOptions returns a copy of the underlying go-redis client options.
func (r *RedisEngine) ClientOptions() *redis.Options {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.clientOpts == nil {
		return nil
	}
	cp := *r.clientOpts
	return &cp
}

// Close closes the underlying go-redis client connection pool.
func (r *RedisEngine) Close() error {
	r.mu.Lock()
	client := r.client
	r.client = nil
	r.mu.Unlock()
	if client != nil {
		return client.Close()
	}
	return nil
}

// Config returns a snapshot of the engine's configuration.
func (r *RedisEngine) Config() map[string]any {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := map[string]any{
		"prefix":           r.prefix,
		"duration":         durationSeconds(r.duration),
		"groups":           slices.Clone(r.groups),
		"server":           r.server,
		"port":             r.port,
		"tls":              r.tlsEnabled,
		"timeout":          r.timeout.Seconds(),
		"persistent":       r.persistent,
		"password":         r.password,
		"database":         r.database,
		"unix_socket":      r.unixSocket,
		"host":             r.host,
		"scanCount":        int(r.scanCount),
		"readTimeout":      r.readTimeout.Seconds(),
		"clearUsesFlushDb": r.clearUsesFlushDB,
		"allowedClasses":   r.allowedTypes.configValue(),
	}
	if r.scheme != "" {
		out["scheme"] = r.scheme
	}
	if r.sslCa != "" {
		out["ssl_ca"] = r.sslCa
	}
	if r.sslCert != "" {
		out["ssl_cert"] = r.sslCert
	}
	if r.sslKey != "" {
		out["ssl_key"] = r.sslKey
	}
	return out
}

// Groups returns the configured group names.
func (r *RedisEngine) Groups() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.groups)
}

func (r *RedisEngine) getClient() (*redis.Client, error) {
	r.mu.RLock()
	c := r.client
	r.mu.RUnlock()
	if c == nil {
		return nil, fmt.Errorf("%w: redis client is not initialized", ErrInitFailed)
	}
	return c, nil
}

func (r *RedisEngine) groupTokens(ctx context.Context, client *redis.Client) ([]string, error) {
	r.mu.RLock()
	groups := r.groups
	prefix := r.prefix
	r.mu.RUnlock()
	if len(groups) == 0 {
		return nil, nil
	}
	tokens := make([]string, len(groups))
	for i, g := range groups {
		gKey := prefix + g
		val, err := client.Get(ctx, gKey).Result()
		if errors.Is(err, redis.Nil) || val == "" {
			val = "1"
			if setErr := client.Set(ctx, gKey, val, 0).Err(); setErr != nil {
				return nil, setErr
			}
		} else if err != nil {
			return nil, err
		}
		tokens[i] = g + val
	}
	return tokens, nil
}

func (r *RedisEngine) storageKey(ctx context.Context, client *redis.Client, key string) (string, error) {
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	r.mu.RLock()
	prefix := r.prefix
	hasGroups := len(r.groups) > 0
	r.mu.RUnlock()

	var grpHash string
	if hasGroups {
		tokens, err := r.groupTokens(ctx, client)
		if err != nil {
			return "", err
		}
		grpHash = hashGroupTokens(tokens)
	}
	return prefix + grpHash + sanitizeKeyWhitespace(key), nil
}

// Set stores value under key with ttl (or engine default duration when <= 0).
func (r *RedisEngine) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	client, err := r.getClient()
	if err != nil {
		return err
	}
	sk, err := r.storageKey(ctx, client, key)
	if err != nil {
		return err
	}
	encoded, _, err := encodeValue(value, "gob", true)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCacheWrite, err)
	}
	r.mu.RLock()
	defDur := r.duration
	r.mu.RUnlock()
	d := resolveDuration(ttl, defDur)
	if d < 0 {
		d = 0
	}
	return client.Set(ctx, sk, encoded, d).Err()
}

// Get retrieves the cached value for key.
func (r *RedisEngine) Get(ctx context.Context, key string) (any, bool, error) {
	client, err := r.getClient()
	if err != nil {
		return nil, false, err
	}
	sk, err := r.storageKey(ctx, client, key)
	if err != nil {
		return nil, false, err
	}
	raw, err := client.Get(ctx, sk).Result()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	r.mu.RLock()
	policy := r.allowedTypes
	r.mu.RUnlock()
	val, err := decodeValue(raw, true, policy)
	if err != nil {
		return nil, false, err
	}
	return val, true, nil
}

// GetDefault returns the cached value for key, or defaultVal on miss.
func (r *RedisEngine) GetDefault(ctx context.Context, key string, defaultVal any) (any, error) {
	v, ok, err := r.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	if !ok {
		return defaultVal, nil
	}
	return v, nil
}

// Has checks key presence using Redis EXISTS.
func (r *RedisEngine) Has(ctx context.Context, key string) (bool, error) {
	client, err := r.getClient()
	if err != nil {
		return false, err
	}
	sk, err := r.storageKey(ctx, client, key)
	if err != nil {
		return false, err
	}
	n, err := client.Exists(ctx, sk).Result()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// Add atomically stores value under key only if key does not exist (SET NX).
func (r *RedisEngine) Add(ctx context.Context, key string, value any) (bool, error) {
	client, err := r.getClient()
	if err != nil {
		return false, err
	}
	sk, err := r.storageKey(ctx, client, key)
	if err != nil {
		return false, err
	}
	encoded, _, err := encodeValue(value, "gob", true)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrCacheWrite, err)
	}
	r.mu.RLock()
	d := r.duration
	r.mu.RUnlock()
	if d < 0 {
		d = 0
	}
	return client.SetNX(ctx, sk, encoded, d).Result()
}

// Increment atomically adds offset using Redis INCRBY and refreshes TTL when
// the engine has a positive duration.
func (r *RedisEngine) Increment(ctx context.Context, key string, offset int64) (int64, error) {
	client, err := r.getClient()
	if err != nil {
		return 0, err
	}
	sk, err := r.storageKey(ctx, client, key)
	if err != nil {
		return 0, err
	}
	val, err := client.IncrBy(ctx, sk, offset).Result()
	if err != nil {
		return 0, err
	}
	r.mu.RLock()
	d := r.duration
	r.mu.RUnlock()
	if d > 0 {
		if expErr := client.PExpire(ctx, sk, d).Err(); expErr != nil {
			return val, expErr
		}
	}
	return val, nil
}

// Decrement atomically subtracts offset using Redis DECRBY and refreshes TTL
// when the engine has a positive duration.
func (r *RedisEngine) Decrement(ctx context.Context, key string, offset int64) (int64, error) {
	client, err := r.getClient()
	if err != nil {
		return 0, err
	}
	sk, err := r.storageKey(ctx, client, key)
	if err != nil {
		return 0, err
	}
	val, err := client.DecrBy(ctx, sk, offset).Result()
	if err != nil {
		return 0, err
	}
	r.mu.RLock()
	d := r.duration
	r.mu.RUnlock()
	if d > 0 {
		if expErr := client.PExpire(ctx, sk, d).Err(); expErr != nil {
			return val, expErr
		}
	}
	return val, nil
}

// GetMultiple fetches multiple keys in one Redis MGET round-trip.
func (r *RedisEngine) GetMultiple(ctx context.Context, keys []string, defaultVal any) (map[string]any, error) {
	for _, k := range keys {
		if err := ValidateKey(k); err != nil {
			return nil, err
		}
	}
	out := make(map[string]any, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	client, err := r.getClient()
	if err != nil {
		return nil, err
	}
	storageKeys := make([]string, len(keys))
	for i, k := range keys {
		sk, err := r.storageKey(ctx, client, k)
		if err != nil {
			return nil, err
		}
		storageKeys[i] = sk
	}
	vals, err := client.MGet(ctx, storageKeys...).Result()
	if err != nil {
		return nil, err
	}
	r.mu.RLock()
	policy := r.allowedTypes
	r.mu.RUnlock()
	for i, k := range keys {
		if i >= len(vals) || vals[i] == nil {
			out[k] = defaultVal
			continue
		}
		s, ok := vals[i].(string)
		if !ok {
			out[k] = vals[i]
			continue
		}
		decoded, decErr := decodeValue(s, true, policy)
		if decErr != nil {
			return nil, decErr
		}
		out[k] = decoded
	}
	return out, nil
}

// SetMultiple stores multiple key-value pairs using a Redis pipeline.
func (r *RedisEngine) SetMultiple(ctx context.Context, values map[string]any, ttl time.Duration) error {
	for k := range values {
		if err := ValidateKey(k); err != nil {
			return err
		}
	}
	if len(values) == 0 {
		return nil
	}
	client, err := r.getClient()
	if err != nil {
		return err
	}
	r.mu.RLock()
	defDur := r.duration
	r.mu.RUnlock()
	d := resolveDuration(ttl, defDur)
	if d < 0 {
		d = 0
	}

	pipe := client.Pipeline()
	for k, v := range values {
		sk, err := r.storageKey(ctx, client, k)
		if err != nil {
			return err
		}
		encoded, _, err := encodeValue(v, "gob", true)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrCacheWrite, err)
		}
		pipe.Set(ctx, sk, encoded, d)
	}
	_, err = pipe.Exec(ctx)
	return err
}

// Delete removes key from Redis.
func (r *RedisEngine) Delete(ctx context.Context, key string) error {
	_, err := r.DeleteKey(ctx, key)
	return err
}

// DeleteKey removes key using Redis DEL and reports whether the key existed.
func (r *RedisEngine) DeleteKey(ctx context.Context, key string) (bool, error) {
	client, err := r.getClient()
	if err != nil {
		return false, err
	}
	sk, err := r.storageKey(ctx, client, key)
	if err != nil {
		return false, err
	}
	n, err := client.Del(ctx, sk).Result()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// DeleteAsync removes key asynchronously using Redis UNLINK and reports whether
// the key existed.
func (r *RedisEngine) DeleteAsync(ctx context.Context, key string) (bool, error) {
	client, err := r.getClient()
	if err != nil {
		return false, err
	}
	sk, err := r.storageKey(ctx, client, key)
	if err != nil {
		return false, err
	}
	n, err := client.Unlink(ctx, sk).Result()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// DeleteMultiple deletes all given keys and reports whether every key existed.
func (r *RedisEngine) DeleteMultiple(ctx context.Context, keys []string) (bool, error) {
	for _, k := range keys {
		if err := ValidateKey(k); err != nil {
			return false, err
		}
	}
	all := true
	var errs []error
	for _, k := range keys {
		ok, err := r.DeleteKey(ctx, k)
		if err != nil {
			all = false
			errs = append(errs, err)
		} else if !ok {
			all = false
		}
	}
	return all, errors.Join(errs...)
}

// Clear removes all keys matching the engine's prefix using SCAN + UNLINK, or
// FLUSHDB ASYNC when ClearUsesFlushDB is enabled. Never calls FLUSHALL.
func (r *RedisEngine) Clear(ctx context.Context) error {
	return r.clearKeys(ctx, true)
}

// ClearBlocking removes all keys matching the engine's prefix using SCAN + DEL,
// or synchronous FLUSHDB when ClearUsesFlushDB is enabled. Never calls FLUSHALL.
func (r *RedisEngine) ClearBlocking(ctx context.Context) error {
	return r.clearKeys(ctx, false)
}

func (r *RedisEngine) clearKeys(ctx context.Context, async bool) error {
	client, err := r.getClient()
	if err != nil {
		return err
	}
	r.mu.RLock()
	useFlushDB := r.clearUsesFlushDB
	pattern := r.prefix + "*"
	scanCount := r.scanCount
	r.mu.RUnlock()

	if useFlushDB {
		if async {
			return client.FlushDBAsync(ctx).Err()
		}
		return client.FlushDB(ctx).Err()
	}

	var cursor uint64
	for {
		keys, next, err := client.Scan(ctx, cursor, pattern, scanCount).Result()
		if err != nil {
			return err
		}
		if len(keys) > 0 {
			if async {
				if err := client.Unlink(ctx, keys...).Err(); err != nil {
					return err
				}
			} else {
				if err := client.Del(ctx, keys...).Err(); err != nil {
					return err
				}
			}
		}
		cursor = next
		if cursor == 0 {
			break
		}
	}
	return nil
}

// ClearGroup increments the Redis generation counter for group, invalidating
// all keys tagged with group.
func (r *RedisEngine) ClearGroup(ctx context.Context, group string) error {
	client, err := r.getClient()
	if err != nil {
		return err
	}
	r.mu.RLock()
	prefix := r.prefix
	r.mu.RUnlock()
	return client.Incr(ctx, prefix+group).Err()
}

package cache_test

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
)

var redisPrefixSeq atomic.Int64

func redisTestAddr(t *testing.T) (host string, port int) {
	t.Helper()
	raw := os.Getenv("GOCAKE_TEST_REDIS_URL")
	if raw == "" {
		raw = "redis://127.0.0.1:6390/0"
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("invalid GOCAKE_TEST_REDIS_URL %q: %v", raw, err)
	}
	host = u.Hostname()
	if host == "" {
		host = "127.0.0.1"
	}
	port = 6390
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil {
			t.Fatalf("invalid port in GOCAKE_TEST_REDIS_URL %q: %v", raw, err)
		}
		port = n
	}
	return host, port
}

func uniqueRedisPrefix() string {
	return fmt.Sprintf("gcrd%d_%d_", os.Getpid(), redisPrefixSeq.Add(1))
}

func setupRedisPool(t *testing.T, name string, extra map[string]any) (*cache.RedisEngine, string) {
	t.Helper()
	host, port := redisTestAddr(t)
	prefix := uniqueRedisPrefix()
	cfg := map[string]any{
		"className": "Redis",
		"server":    host,
		"port":      port,
		"prefix":    prefix,
		"duration":  3600,
	}
	for k, v := range extra {
		cfg[k] = v
	}
	if p, ok := cfg["prefix"].(string); ok {
		prefix = p
	}
	cache.Drop(name)
	if err := cache.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	pool, err := cache.Pool(name)
	if err != nil {
		t.Fatalf("Redis server at %s:%d unreachable or init failed: %v", host, port, err)
	}
	re, ok := pool.(*cache.RedisEngine)
	if !ok {
		t.Fatalf("expected *RedisEngine (is Redis reachable at %s:%d?), got %T", host, port, pool)
	}
	t.Cleanup(func() {
		_ = re.Clear(context.Background())
		_ = re.Close()
		cache.Drop(name)
	})
	return re, prefix
}

// startTestTLSRedis starts a minimal in-process TLS RESP server that replies
// PONG to PING/HELLO/CLIENT so RedisEngine.Init can verify real TLS handshakes.
func startTestTLSRedis(t *testing.T) (port int, caFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:              []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	caFile = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{tlsCert},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveMinimalRESP(conn)
		}
	}()

	return ln.Addr().(*net.TCPAddr).Port, caFile
}

func serveMinimalRESP(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "*") {
			continue
		}
		argc, err := strconv.Atoi(line[1:])
		if err != nil || argc <= 0 {
			return
		}
		args := make([]string, 0, argc)
		for range argc {
			lenLine, err := r.ReadString('\n')
			if err != nil {
				return
			}
			n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(lenLine, "$")))
			if err != nil {
				return
			}
			buf := make([]byte, n+2)
			if _, err := io.ReadFull(r, buf); err != nil {
				return
			}
			args = append(args, string(buf[:n]))
		}
		cmd := strings.ToUpper(args[0])
		switch cmd {
		case "HELLO":
			_, _ = io.WriteString(conn, "-ERR unknown command 'HELLO'\r\n")
		case "PING":
			_, _ = io.WriteString(conn, "+PONG\r\n")
		default:
			_, _ = io.WriteString(conn, "+OK\r\n")
		}
	}
}

// RedisEngine exposes normalized configuration defaults, parses Redis DSN URLs
// (including database, prefix, and SSL parameters), and connects cleanly.
// Ports: Cache/Engine/RedisEngineTest::testConfig, Cache/Engine/RedisEngineTest::testConfigDsn, Cache/Engine/RedisEngineTest::testConfigDsnSSLContext, Cache/Engine/RedisEngineTest::testConnect
func TestRedisEngineConfigDSNAndConnect(t *testing.T) {
	cleanCache(t)
	host, port := redisTestAddr(t)

	re, prefix := setupRedisPool(t, "redis_cfg", nil)
	cfg := re.Config()
	if cfg["prefix"] != prefix || cfg["duration"] != 3600 || cfg["server"] != host ||
		cfg["port"] != port || cfg["tls"] != false || cfg["persistent"] != true ||
		cfg["database"] != 0 || cfg["scanCount"] != 10 || cfg["clearUsesFlushDb"] != false ||
		cfg["allowedClasses"] != true {
		t.Fatalf("unexpected Redis config: %#v", cfg)
	}

	// DSN with database and prefix.
	dsnPref := uniqueRedisPrefix()
	if err := cache.SetConfig("redis_dsn", map[string]any{
		"url": fmt.Sprintf("redis://%s:%d?database=1&prefix=%s", host, port, dsnPref),
	}); err != nil {
		t.Fatal(err)
	}
	pool, err := cache.Pool("redis_dsn")
	if err != nil {
		t.Fatalf("redis_dsn Pool failed: %v", err)
	}
	reDSN := pool.(*cache.RedisEngine)
	t.Cleanup(func() { _ = reDSN.Close() })
	dsnCfg := reDSN.Config()
	if dsnCfg["prefix"] != dsnPref || dsnCfg["database"] != 1 || dsnCfg["server"] != host ||
		dsnCfg["port"] != port || dsnCfg["scheme"] != "redis" {
		t.Fatalf("unexpected DSN config: %#v", dsnCfg)
	}

	// DSN with SSL query args (TLS disabled, so nonexistent paths are stored without error).
	if err := cache.SetConfig("redis_dsn_ssl", map[string]any{
		"url": fmt.Sprintf("redis://%s:%d?ssl_ca=/tmp/cert.crt&ssl_key=/tmp/local.key&ssl_cert=/tmp/local.crt", host, port),
	}); err != nil {
		t.Fatal(err)
	}
	poolSSL, err := cache.Pool("redis_dsn_ssl")
	if err != nil {
		t.Fatalf("redis_dsn_ssl Pool failed: %v", err)
	}
	reSSL := poolSSL.(*cache.RedisEngine)
	t.Cleanup(func() { _ = reSSL.Close() })
	sslCfg := reSSL.Config()
	if sslCfg["ssl_ca"] != "/tmp/cert.crt" || sslCfg["ssl_key"] != "/tmp/local.key" || sslCfg["ssl_cert"] != "/tmp/local.crt" || sslCfg["tls"] != false {
		t.Fatalf("unexpected SSL DSN config: %#v", sslCfg)
	}

	// Direct Init connect succeeds against the live test server.
	direct := &cache.RedisEngine{}
	if err := direct.Init(cfg); err != nil {
		t.Fatalf("direct RedisEngine.Init failed: %v", err)
	}
	_ = direct.Close()
}

// RedisEngine configures transient and persistent connection options cleanly,
// ignores SSL context files when TLS is disabled, and loads CA roots for real
// TLS handshakes when TLS is enabled.
// Ports: Cache/Engine/RedisEngineTest::testConnectTransient, Cache/Engine/RedisEngineTest::testConnectTransientContext, Cache/Engine/RedisEngineTest::testConnectTransientContextWithTLS, Cache/Engine/RedisEngineTest::testConnectPersistent, Cache/Engine/RedisEngineTest::testConnectPersistentContext, Cache/Engine/RedisEngineTest::testConnectPersistentContextWithTLS
func TestRedisEngineConnectModesAndTLS(t *testing.T) {
	cleanCache(t)
	host, port := redisTestAddr(t)
	tlsPort, caFile := startTestTLSRedis(t)

	// Transient without TLS connects to live Redis and has TLSConfig == nil.
	tr, err := cache.NewRedisEngine(cache.RedisOptions{
		Server: host, Port: port, Prefix: uniqueRedisPrefix(),
		Persistent: ptrBool(false),
	})
	if err != nil {
		t.Fatalf("transient connect failed: %v", err)
	}
	if opts := tr.ClientOptions(); opts.TLSConfig != nil || opts.PoolSize != 1 {
		t.Fatalf("transient opts unexpected: TLS=%v PoolSize=%d", opts.TLSConfig, opts.PoolSize)
	}
	_ = tr.Close()

	// Transient with ssl_ca but tls=false ignores ssl_ca (no TLSConfig).
	trCtxNoTLS, err := cache.NewRedisEngine(cache.RedisOptions{
		Server: host, Port: port, Prefix: uniqueRedisPrefix(),
		Persistent: ptrBool(false),
		SSLCa:      "/nonexistent/ignored-when-tls-false.pem",
	})
	if err != nil {
		t.Fatalf("transient with ignored ssl_ca failed: %v", err)
	}
	if trCtxNoTLS.ClientOptions().TLSConfig != nil {
		t.Fatal("expected nil TLSConfig when tls=false")
	}
	_ = trCtxNoTLS.Close()

	// Transient with tls=true and ssl_ca completes a real TLS handshake.
	trTLS, err := cache.NewRedisEngine(cache.RedisOptions{
		Server: "127.0.0.1", Port: tlsPort, Prefix: uniqueRedisPrefix(),
		Persistent: ptrBool(false),
		TLS:        true,
		SSLCa:      caFile,
	})
	if err != nil {
		t.Fatalf("transient TLS connect failed: %v", err)
	}
	if trTLS.ClientOptions().TLSConfig == nil || trTLS.ClientOptions().TLSConfig.RootCAs == nil {
		t.Fatal("expected TLSConfig with RootCAs loaded")
	}
	_ = trTLS.Close()

	// Persistent without TLS connects with pooling enabled and TLSConfig == nil.
	pr, err := cache.NewRedisEngine(cache.RedisOptions{
		Server: host, Port: port, Prefix: uniqueRedisPrefix(),
		Persistent: ptrBool(true),
	})
	if err != nil {
		t.Fatalf("persistent connect failed: %v", err)
	}
	if opts := pr.ClientOptions(); opts.TLSConfig != nil || opts.PoolSize == 1 {
		t.Fatalf("persistent opts unexpected: TLS=%v PoolSize=%d", opts.TLSConfig, opts.PoolSize)
	}
	_ = pr.Close()

	// Persistent with ssl_ca but tls=false ignores ssl_ca.
	prCtxNoTLS, err := cache.NewRedisEngine(cache.RedisOptions{
		Server: host, Port: port, Prefix: uniqueRedisPrefix(),
		Persistent: ptrBool(true),
		SSLCa:      "/nonexistent/ignored-when-tls-false.pem",
	})
	if err != nil {
		t.Fatalf("persistent with ignored ssl_ca failed: %v", err)
	}
	if prCtxNoTLS.ClientOptions().TLSConfig != nil {
		t.Fatal("expected nil TLSConfig when tls=false")
	}
	_ = prCtxNoTLS.Close()

	// Persistent with tls=true and ssl_ca completes a real TLS handshake.
	prTLS, err := cache.NewRedisEngine(cache.RedisOptions{
		Server: "127.0.0.1", Port: tlsPort, Prefix: uniqueRedisPrefix(),
		Persistent: ptrBool(true),
		TLS:        true,
		SSLCa:      caFile,
	})
	if err != nil {
		t.Fatalf("persistent TLS connect failed: %v", err)
	}
	if prTLS.ClientOptions().TLSConfig == nil || prTLS.ClientOptions().TLSConfig.RootCAs == nil {
		t.Fatal("expected TLSConfig with RootCAs loaded")
	}
	_ = prTLS.Close()

	// BuildRedisOptions builds TLSConfig without dialing when tls=true.
	built, err := cache.BuildRedisOptions(map[string]any{
		"server": "127.0.0.1", "port": port, "tls": true, "ssl_ca": caFile,
	})
	if err != nil || built.TLSConfig == nil || built.TLSConfig.RootCAs == nil {
		t.Fatalf("BuildRedisOptions TLS: %v %v", built, err)
	}
}

func ptrBool(b bool) *bool { return &b }

// RedisEngine isolates keys across Redis databases, round-trips integers,
// scalars, arrays, booleans, and nil, checks Has/GetDefault, and supports
// synchronous and asynchronous key deletion.
// Ports: Cache/Engine/RedisEngineTest::testMultiDatabaseOperations, Cache/Engine/RedisEngineTest::testWriteNumbers, Cache/Engine/RedisEngineTest::testReadAndWriteCache, Cache/Engine/RedisEngineTest::testGetDefaultValue, Cache/Engine/RedisEngineTest::testHas, Cache/Engine/RedisEngineTest::testDeleteCache
func TestRedisEngineMultiDBTypesAndBasics(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	// Multi-database isolation (DB 0 vs DB 1).
	sharedPref := uniqueRedisPrefix()
	setupRedisPool(t, "redis_db0", map[string]any{"database": 0, "prefix": sharedPref, "persistent": false})
	setupRedisPool(t, "redis_db1", map[string]any{"database": 1, "prefix": sharedPref, "persistent": false})

	if err := cache.Write(ctx, "save_in_0", true, "redis_db0"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "save_in_0", "redis_db0"); !ok || v != true {
		t.Fatalf("db0 read: %v %v", v, ok)
	}
	if err := cache.Write(ctx, "save_in_1", true, "redis_db1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "save_in_0", "redis_db1"); ok {
		t.Fatal("key from db0 must not be visible in db1")
	}
	if v, ok, _ := cache.Read(ctx, "save_in_1", "redis_db1"); !ok || v != true {
		t.Fatalf("db1 read: %v %v", v, ok)
	}

	// Write numbers (positive, zero, negative).
	re, _ := setupRedisPool(t, "redis_basic", nil)
	for _, n := range []int64{1, 0, -1} {
		if err := cache.Write(ctx, "counter", n, "redis_basic"); err != nil {
			t.Fatal(err)
		}
		if v, ok, err := cache.Read(ctx, "counter", "redis_basic"); err != nil || !ok || v != n {
			t.Fatalf("write number %d: got (%#v, %v, %v)", n, v, ok, err)
		}
	}

	// Read and write strings, slices, false, nil.
	if _, ok, _ := cache.Read(ctx, "missing", "redis_basic"); ok {
		t.Fatal("missing key should not exist")
	}
	strVal := "this is a test of the emergency broadcasting system"
	if err := cache.Write(ctx, "str", strVal, "redis_basic"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "str", "redis_basic"); !ok || v != strVal {
		t.Fatalf("str mismatch: %v %v", v, ok)
	}
	sliceVal := []int{1, 2, 3}
	if err := cache.Write(ctx, "arr", sliceVal, "redis_basic"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "arr", "redis_basic"); !ok || !reflect.DeepEqual(v, sliceVal) {
		t.Fatalf("slice mismatch: %#v %v", v, ok)
	}
	if err := cache.Write(ctx, "bool_f", false, "redis_basic"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "bool_f", "redis_basic"); !ok || v != false {
		t.Fatalf("false mismatch: %#v %v", v, ok)
	}
	if err := cache.Write(ctx, "nil_v", nil, "redis_basic"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "nil_v", "redis_basic"); !ok || v != nil {
		t.Fatalf("nil mismatch: %#v %v", v, ok)
	}

	// GetDefault and Has.
	if v, err := re.GetDefault(ctx, "nope", false); err != nil || v != false {
		t.Fatalf("GetDefault false: %v %v", v, err)
	}
	if v, err := re.GetDefault(ctx, "nope", true); err != nil || v != true {
		t.Fatalf("GetDefault true: %v %v", v, err)
	}
	if err := re.Set(ctx, "yep", 0, 0); err != nil {
		t.Fatal(err)
	}
	if v, err := re.GetDefault(ctx, "yep", false); err != nil || v != int64(0) {
		t.Fatalf("GetDefault existing 0: %#v %v", v, err)
	}
	if has, err := re.Has(ctx, "nope"); err != nil || has {
		t.Fatalf("Has nope: %v %v", has, err)
	}
	if has, err := re.Has(ctx, "yep"); err != nil || !has {
		t.Fatalf("Has yep: %v %v", has, err)
	}

	// Delete.
	if deleted, err := cache.Delete(ctx, "str", "redis_basic"); err != nil || !deleted {
		t.Fatalf("Delete: %v %v", deleted, err)
	}
	if _, ok, _ := cache.Read(ctx, "str", "redis_basic"); ok {
		t.Fatal("deleted key should miss")
	}
}

type allowedSampleA struct{ Foo string }
type allowedSampleB struct{ Bar int }

// RedisEngine enforces AllowedTypes (allowedClasses) policies on deserialized
// structs while preserving scalar, slice, and map round-trips.
// Ports: Cache/Engine/RedisEngineTest::testAllowedClassesDefaultAllowsObjects, Cache/Engine/RedisEngineTest::testAllowedClassesFalseBlocksObjects, Cache/Engine/RedisEngineTest::testAllowedClassesWhitelist, Cache/Engine/RedisEngineTest::testAllowedClassesPreservesScalars
func TestRedisEngineAllowedClasses(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()
	cache.RegisterType(allowedSampleA{})
	cache.RegisterType(allowedSampleB{})

	// Default (allowedClasses: true) allows structs.
	setupRedisPool(t, "redis_ac_all", nil)
	if err := cache.Write(ctx, "obj", allowedSampleA{Foo: "bar"}, "redis_ac_all"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := cache.Read(ctx, "obj", "redis_ac_all"); err != nil || !ok || v != (allowedSampleA{Foo: "bar"}) {
		t.Fatalf("allowedClasses=true: got (%#v, %v, %v)", v, ok, err)
	}

	// allowedClasses: false blocks structs and preserves scalars/maps.
	setupRedisPool(t, "redis_ac_none", map[string]any{"allowedClasses": false})
	if err := cache.Write(ctx, "obj", allowedSampleA{Foo: "bar"}, "redis_ac_none"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := cache.Read(ctx, "obj", "redis_ac_none"); !errors.Is(err, cache.ErrBlockedType) {
		t.Fatalf("allowedClasses=false: got %v, want ErrBlockedType", err)
	}
	if err := cache.Write(ctx, "int_k", 42, "redis_ac_none"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := cache.Read(ctx, "int_k", "redis_ac_none"); err != nil || !ok || v != int64(42) {
		t.Fatalf("scalar int under allowedClasses=false: %#v %v %v", v, ok, err)
	}
	m := map[string]int{"a": 1, "b": 2}
	if err := cache.Write(ctx, "map_k", m, "redis_ac_none"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := cache.Read(ctx, "map_k", "redis_ac_none"); err != nil || !ok || !reflect.DeepEqual(v, m) {
		t.Fatalf("map under allowedClasses=false: %#v %v %v", v, ok, err)
	}

	// Whitelist permits listed struct types and blocks unlisted ones.
	setupRedisPool(t, "redis_ac_wl", map[string]any{
		"allowedClasses": []string{cache.TypeName(allowedSampleA{})},
	})
	if err := cache.Write(ctx, "ok_obj", allowedSampleA{Foo: "bar"}, "redis_ac_wl"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := cache.Read(ctx, "ok_obj", "redis_ac_wl"); err != nil || !ok || v != (allowedSampleA{Foo: "bar"}) {
		t.Fatalf("whitelisted type failed: %#v %v %v", v, ok, err)
	}
	if err := cache.Write(ctx, "bad_obj", allowedSampleB{Bar: 7}, "redis_ac_wl"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := cache.Read(ctx, "bad_obj", "redis_ac_wl"); !errors.Is(err, cache.ErrBlockedType) {
		t.Fatalf("non-whitelisted type: got %v, want ErrBlockedType", err)
	}
}

// RedisEngine expires entries according to configured durations and per-call
// TTLs, persists entries indefinitely when duration is zero, and supports async
// UNLINK deletion.
// Ports: Cache/Engine/RedisEngineTest::testExpiry, Cache/Engine/RedisEngineTest::testSetWithTtl, Cache/Engine/RedisEngineTest::testDeleteCacheAsync, Cache/Engine/RedisEngineTest::testZeroDuration
func TestRedisEngineExpiryTTLZeroAndAsyncDelete(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	// Short configured duration expires automatically.
	setupRedisPool(t, "redis_exp", map[string]any{"duration": 150 * time.Millisecond})
	if err := cache.Write(ctx, "short", "bye", "redis_exp"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(250 * time.Millisecond)
	if _, ok, _ := cache.Read(ctx, "short", "redis_exp"); ok {
		t.Fatal("expected short-duration key to expire")
	}

	// Relative string duration "+29 days" stays alive.
	setupRedisPool(t, "redis_long", map[string]any{"duration": "+29 days"})
	if err := cache.Write(ctx, "long_k", "stay", "redis_long"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "long_k", "redis_long"); !ok || v != "stay" {
		t.Fatalf("long_k should stay alive: %v %v", v, ok)
	}

	// Per-call Set TTL overrides default duration.
	re, _ := setupRedisPool(t, "redis_ttl", map[string]any{"duration": 99})
	if err := re.Set(ctx, "default_ttl", "keep", 0); err != nil {
		t.Fatal(err)
	}
	if err := re.Set(ctx, "short_ttl", "gone", 150*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(250 * time.Millisecond)
	if _, ok, _ := re.Get(ctx, "short_ttl"); ok {
		t.Fatal("short_ttl should expire")
	}
	if v, ok, _ := re.Get(ctx, "default_ttl"); !ok || v != "keep" {
		t.Fatalf("default_ttl should stay alive: %v %v", v, ok)
	}

	// Zero duration writes without expiry.
	setupRedisPool(t, "redis_zero", map[string]any{"duration": 0})
	if err := cache.Write(ctx, "forever", "written!", "redis_zero"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "forever", "redis_zero"); !ok || v != "written!" {
		t.Fatalf("zero duration read: %v %v", v, ok)
	}

	// Async delete (UNLINK).
	if err := re.Set(ctx, "async_k", "bye", 0); err != nil {
		t.Fatal(err)
	}
	if deleted, err := re.DeleteAsync(ctx, "async_k"); err != nil || !deleted {
		t.Fatalf("DeleteAsync: %v %v", deleted, err)
	}
	if _, ok, _ := re.Get(ctx, "async_k"); ok {
		t.Fatal("async deleted key should miss")
	}
}

// RedisEngine supports atomic Increment and Decrement (from absent keys,
// after Write, without expiry on duration=0, and with TTL expiry on positive
// duration).
// Ports: Cache/Engine/RedisEngineTest::testDecrement, Cache/Engine/RedisEngineTest::testIncrement, Cache/Engine/RedisEngineTest::testIncrementAfterWrite, Cache/Engine/RedisEngineTest::testIncrementDecrementForvever, Cache/Engine/RedisEngineTest::testIncrementDecrementExpiring
func TestRedisEngineIncrementDecrement(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	setupRedisPool(t, "redis_cnt", nil)

	// Decrement after Write.
	if err := cache.Write(ctx, "dec_k", 5, "redis_cnt"); err != nil {
		t.Fatal(err)
	}
	if n, err := cache.Decrement(ctx, "dec_k", 1, "redis_cnt"); err != nil || n != 4 {
		t.Fatalf("dec 1: %d %v", n, err)
	}
	if n, err := cache.Decrement(ctx, "dec_k", 2, "redis_cnt"); err != nil || n != 2 {
		t.Fatalf("dec 2: %d %v", n, err)
	}
	if v, ok, _ := cache.Read(ctx, "dec_k", "redis_cnt"); !ok || v != int64(2) {
		t.Fatalf("read dec_k: %#v %v", v, ok)
	}

	// Increment from absent key.
	if n, err := cache.Increment(ctx, "inc_k", 1, "redis_cnt"); err != nil || n != 1 {
		t.Fatalf("inc 1: %d %v", n, err)
	}
	if n, err := cache.Increment(ctx, "inc_k", 2, "redis_cnt"); err != nil || n != 3 {
		t.Fatalf("inc 2: %d %v", n, err)
	}

	// Increment after Write.
	if err := cache.Write(ctx, "inc_w", 1, "redis_cnt"); err != nil {
		t.Fatal(err)
	}
	if n, err := cache.Increment(ctx, "inc_w", 2, "redis_cnt"); err != nil || n != 3 {
		t.Fatalf("inc after write: %d %v", n, err)
	}

	// Forever (duration=0).
	setupRedisPool(t, "redis_cnt_0", map[string]any{"duration": 0})
	if n, err := cache.Increment(ctx, "f_inc", 1, "redis_cnt_0"); err != nil || n != 1 {
		t.Fatalf("forever inc: %d %v", n, err)
	}
	if n, err := cache.Decrement(ctx, "f_dec", 1, "redis_cnt_0"); err != nil || n != -1 {
		t.Fatalf("forever dec: %d %v", n, err)
	}
	if v, ok, _ := cache.Read(ctx, "f_inc", "redis_cnt_0"); !ok || v != int64(1) {
		t.Fatalf("forever read inc: %#v %v", v, ok)
	}
	if v, ok, _ := cache.Read(ctx, "f_dec", "redis_cnt_0"); !ok || v != int64(-1) {
		t.Fatalf("forever read dec: %#v %v", v, ok)
	}

	// Expiring increment/decrement.
	setupRedisPool(t, "redis_cnt_exp", map[string]any{"duration": 150 * time.Millisecond})
	if n, err := cache.Increment(ctx, "e_inc", 1, "redis_cnt_exp"); err != nil || n != 1 {
		t.Fatalf("exp inc: %d %v", n, err)
	}
	if n, err := cache.Decrement(ctx, "e_dec", 1, "redis_cnt_exp"); err != nil || n != -1 {
		t.Fatalf("exp dec: %d %v", n, err)
	}
	time.Sleep(250 * time.Millisecond)
	if _, ok, _ := cache.Read(ctx, "e_inc", "redis_cnt_exp"); ok {
		t.Fatal("expiring increment key should expire")
	}
	if _, ok, _ := cache.Read(ctx, "e_dec", "redis_cnt_exp"); ok {
		t.Fatal("expiring decrement key should expire")
	}
}

// RedisEngine clears only keys matching its prefix by default (both async and
// blocking), and flushes the selected Redis DB (never FLUSHALL) when
// clearUsesFlushDb is enabled.
// Ports: Cache/Engine/RedisEngineTest::testClear, Cache/Engine/RedisEngineTest::testClearWithFlush, Cache/Engine/RedisEngineTest::testClearBlocking, Cache/Engine/RedisEngineTest::testClearBlockingWithFlush
func TestRedisEngineClearModes(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	// Prefix-isolated Clear (UNLINK) and ClearBlocking (DEL).
	setupRedisPool(t, "redis_c1", nil)
	re2, _ := setupRedisPool(t, "redis_c2", nil)

	if err := cache.Write(ctx, "k", "v1", "redis_c1"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "k", "v2", "redis_c2"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Clear(ctx, "redis_c1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "k", "redis_c1"); ok {
		t.Fatal("redis_c1 should be cleared")
	}
	if v, ok, _ := cache.Read(ctx, "k", "redis_c2"); !ok || v != "v2" {
		t.Fatalf("redis_c2 should survive redis_c1 Clear: %v %v", v, ok)
	}

	if err := cache.Write(ctx, "k", "v1", "redis_c1"); err != nil {
		t.Fatal(err)
	}
	if err := re2.ClearBlocking(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "k", "redis_c2"); ok {
		t.Fatal("redis_c2 should be cleared by ClearBlocking")
	}
	if v, ok, _ := cache.Read(ctx, "k", "redis_c1"); !ok || v != "v1" {
		t.Fatalf("redis_c1 should survive redis_c2 ClearBlocking: %v %v", v, ok)
	}

	// Clear and ClearBlocking with clearUsesFlushDb=true on dedicated DB 15 (FLUSHDB only, never FLUSHALL).
	setupRedisPool(t, "redis_f_other", map[string]any{"database": 15})
	reFlush, _ := setupRedisPool(t, "redis_f_flush", map[string]any{"database": 15, "clearUsesFlushDb": true})

	if err := cache.Write(ctx, "k", "other", "redis_f_other"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "k", "mine", "redis_f_flush"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Clear(ctx, "redis_f_flush"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "k", "redis_f_other"); ok {
		t.Fatal("FLUSHDB should clear all prefixes in DB 15")
	}

	if err := cache.Write(ctx, "k", "other2", "redis_f_other"); err != nil {
		t.Fatal(err)
	}
	if err := reFlush.ClearBlocking(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "k", "redis_f_other"); ok {
		t.Fatal("blocking FLUSHDB should clear all prefixes in DB 15")
	}
}

// RedisEngine supports group key invalidation via generation counters, group
// key deletion, ClearGroup, and atomic SET NX Add.
// Ports: Cache/Engine/RedisEngineTest::testGroupReadWrite, Cache/Engine/RedisEngineTest::testGroupDelete, Cache/Engine/RedisEngineTest::testGroupClear, Cache/Engine/RedisEngineTest::testAdd
func TestRedisEngineGroupsAndAdd(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	grpPref := uniqueRedisPrefix()
	setupRedisPool(t, "redis_grp", map[string]any{
		"prefix": grpPref,
		"groups": []string{"group_a", "group_b"},
	})
	setupRedisPool(t, "redis_grp_helper", map[string]any{
		"prefix": grpPref,
	})

	// Group read/write + external counter increment invalidates group.
	if err := cache.Write(ctx, "test_groups", "value", "redis_grp"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "test_groups", "redis_grp"); !ok || v != "value" {
		t.Fatalf("group read: %v %v", v, ok)
	}
	if _, err := cache.Increment(ctx, "group_a", 1, "redis_grp_helper"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "test_groups", "redis_grp"); ok {
		t.Fatal("incrementing group_a should invalidate grouped key")
	}
	if err := cache.Write(ctx, "test_groups", "value2", "redis_grp"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "test_groups", "redis_grp"); !ok || v != "value2" {
		t.Fatalf("group read 2: %v %v", v, ok)
	}

	// Group delete.
	if deleted, err := cache.Delete(ctx, "test_groups", "redis_grp"); err != nil || !deleted {
		t.Fatalf("group delete: %v %v", deleted, err)
	}
	if _, ok, _ := cache.Read(ctx, "test_groups", "redis_grp"); ok {
		t.Fatal("deleted grouped key should miss")
	}

	// ClearGroup invalidates each group independently.
	if err := cache.Write(ctx, "tg", "v1", "redis_grp"); err != nil {
		t.Fatal(err)
	}
	if err := cache.ClearGroup(ctx, "group_a", "redis_grp"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "tg", "redis_grp"); ok {
		t.Fatal("ClearGroup(group_a) should invalidate tg")
	}
	if err := cache.Write(ctx, "tg", "v2", "redis_grp"); err != nil {
		t.Fatal(err)
	}
	if err := cache.ClearGroup(ctx, "group_b", "redis_grp"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "tg", "redis_grp"); ok {
		t.Fatal("ClearGroup(group_b) should invalidate tg")
	}

	// Add (SET NX).
	if added, err := cache.Add(ctx, "add_k", "test data", "redis_grp_helper"); err != nil || !added {
		t.Fatalf("first Add: %v %v", added, err)
	}
	if added, err := cache.Add(ctx, "add_k", "test data 2", "redis_grp_helper"); err != nil || added {
		t.Fatalf("second Add: %v %v", added, err)
	}
	if v, ok, _ := cache.Read(ctx, "add_k", "redis_grp_helper"); !ok || v != "test data" {
		t.Fatalf("Add preserved value: %v %v", v, ok)
	}
}

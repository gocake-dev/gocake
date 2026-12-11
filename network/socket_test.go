package network_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/network"
)

type stubResolver struct {
	hosts map[string][]string
	addrs map[string][]string
}

func (r stubResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	if v, ok := r.hosts[host]; ok {
		return v, nil
	}
	return nil, errors.New("unknown host")
}

func (r stubResolver) LookupAddr(_ context.Context, addr string) ([]string, error) {
	if v, ok := r.addrs[addr]; ok {
		return v, nil
	}
	return nil, errors.New("unknown addr")
}

func startPlainTCP(t *testing.T, handler func(net.Conn)) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go handler(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() { _ = ln.Close() }
}

func selfSignedTLS(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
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
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return cert, certPEM
}

func startTLSServer(t *testing.T) (int, []byte, func()) {
	t.Helper()
	cert, certPEM := selfSignedTLS(t)
	cfg := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				buf := make([]byte, 64)
				_, _ = conn.Read(buf)
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, certPEM, func() { _ = ln.Close() }
}

// Ports: Network/SocketTest::testConstruct, Network/SocketTest::testReset, Network/SocketTest::testLastError
//
// Socket initializes with CakePHP defaults, Reset restores defaults, and
// LastError formats the recorded error number and message.
func TestSocketConstructResetAndLastError(t *testing.T) {
	s := network.NewSocket(nil)
	want := map[string]any{
		"persistent": false,
		"host":       "localhost",
		"protocol":   "tcp",
		"port":       80,
		"timeout":    30,
	}
	if !reflect.DeepEqual(s.Config(), want) {
		t.Fatalf("default config = %#v, want %#v", s.Config(), want)
	}

	s2 := network.NewSocket(map[string]any{"host": "www.cakephp.org", "port": 23, "protocol": "udp"})
	if s2.GetConfig("host") != "www.cakephp.org" || s2.GetConfig("port") != 23 || s2.GetConfig("protocol") != "udp" {
		t.Fatalf("custom config = %#v", s2.Config())
	}

	s3 := network.NewSocket(map[string]any{"persistent": true, "host": "127.0.0.1", "protocol": "udp", "port": 80, "timeout": 20})
	if err := s3.Reset(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s3.Config(), want) {
		t.Errorf("after Reset config = %#v, want %#v", s3.Config(), want)
	}

	s.SetLastError(4, "some error here")
	if got := s.LastError(); got != "4: some error here" {
		t.Errorf("LastError = %q, want %q", got, "4: some error here")
	}
}

// Ports: Network/SocketTest::testHost, Network/SocketTest::testAddresses, Network/SocketTest::testSocketHost
//
// Host resolves an IP literal to its reverse hostname and Addresses returns
// IP literals directly or resolves hostnames via the resolver.
func TestSocketHostAndAddresses(t *testing.T) {
	ctx := context.Background()
	res := stubResolver{
		hosts: map[string][]string{"localhost": {"127.0.0.1"}},
		addrs: map[string][]string{"1.1.1.1": {"one.one.one.one."}, "127.0.0.1": {"localhost."}},
	}

	s := network.NewSocket(map[string]any{"host": "1.1.1.1"}).SetResolver(res)
	if host, err := s.Host(ctx); err != nil || host != "one.one.one.one" {
		t.Errorf("Host(1.1.1.1) = %q, %v", host, err)
	}

	sLocal := network.NewSocket(nil).SetResolver(res)
	addrs, err := sLocal.Addresses(ctx)
	if err != nil || !slices.Contains(addrs, "127.0.0.1") {
		t.Errorf("Addresses(localhost) = %v, %v", addrs, err)
	}

	sIP := network.NewSocket(map[string]any{"host": "8.8.8.8"}).SetResolver(res)
	addrs, err = sIP.Addresses(ctx)
	if err != nil || !slices.Equal(addrs, []string{"8.8.8.8"}) {
		t.Errorf("Addresses(8.8.8.8) = %v, %v", addrs, err)
	}

	port, stop := startPlainTCP(t, func(c net.Conn) { defer func() { _ = c.Close() }(); time.Sleep(200 * time.Millisecond) })
	defer stop()
	for _, host := range []string{"localhost", "127.0.0.1"} {
		sc := network.NewSocket(map[string]any{"host": host, "port": port, "timeout": 1}).SetResolver(res)
		if err := sc.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		if addr, err := sc.Address(ctx); err != nil || addr != "127.0.0.1" {
			t.Errorf("Address(%s) = %q, %v", host, addr, err)
		}
		if h, err := sc.Host(ctx); err != nil || h != "localhost" {
			t.Errorf("Host(%s) = %q, %v", host, h, err)
		}
		if sc.LastError() != "" {
			t.Errorf("LastError = %q, want empty", sc.LastError())
		}
		_ = sc.Disconnect()
	}
}

// Ports: Network/SocketTest::testSocketConnection, Network/SocketTest::testInvalidConnection, Network/SocketTest::testSocketWriting, Network/SocketTest::testSocketReading, Network/SocketTest::testTimeOutConnection
//
// Socket connects, reconnects, rejects invalid ports/hosts, writes data,
// and reports "2: Connection timed out" when a read times out.
func TestSocketConnectReadWriteAndTimeout(t *testing.T) {
	ctx := context.Background()
	received := make(chan string, 1)
	port, stop := startPlainTCP(t, func(c net.Conn) {
		defer func() { _ = c.Close() }()
		buf := make([]byte, 128)
		_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		n, _ := c.Read(buf)
		if n > 0 {
			received <- string(buf[:n])
		}
		time.Sleep(400 * time.Millisecond)
	})
	defer stop()

	s := network.NewSocket(map[string]any{"host": "127.0.0.1", "port": port, "timeout": 1})
	if s.IsConnected() {
		t.Fatal("connected before Connect")
	}
	if err := s.Disconnect(); err != nil || s.IsConnected() {
		t.Fatalf("Disconnect on closed socket: %v", err)
	}
	if err := s.Connect(ctx); err != nil || !s.IsConnected() {
		t.Fatalf("Connect: %v", err)
	}
	// Reconnecting closes and reopens cleanly.
	if err := s.Connect(ctx); err != nil || !s.IsConnected() {
		t.Fatalf("second Connect: %v", err)
	}
	_ = s.Disconnect()

	// Persistent option also connects cleanly.
	sp := network.NewSocket(map[string]any{"host": "127.0.0.1", "port": port, "persistent": true, "timeout": 1})
	if err := sp.Connect(ctx); err != nil || !sp.IsConnected() {
		t.Fatalf("persistent Connect: %v", err)
	}
	_ = sp.Disconnect()

	// Invalid connections return ErrSocket.
	for _, cfg := range []map[string]any{
		{"host": "127.0.0.1", "port": "70000", "timeout": 1},
		{"host": "127.0.0.1", "port": 1, "timeout": 1},
	} {
		bad := network.NewSocket(cfg)
		if err := bad.Connect(ctx); !errors.Is(err, network.ErrSocket) {
			t.Errorf("Connect(%v) = %v, want ErrSocket", cfg, err)
		}
	}

	// Write auto-connects and delivers bytes.
	sw := network.NewSocket(map[string]any{"host": "127.0.0.1", "port": port, "timeout": 1})
	req := "GET / HTTP/1.1\r\nConnection: close\r\n\r\n"
	if n, err := sw.Write(ctx, []byte(req)); err != nil || n != len(req) {
		t.Fatalf("Write = %d, %v", n, err)
	}
	select {
	case got := <-received:
		if got != req {
			t.Errorf("received %q, want %q", got, req)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for written payload")
	}
	_ = sw.Disconnect()

	// Read timeout records "2: Connection timed out" and returns nil, nil.
	st := network.NewSocket(map[string]any{"host": "127.0.0.1", "port": port, "timeout": 100 * time.Millisecond})
	if err := st.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	data, err := st.Read(ctx, 1024)
	if err != nil || data != nil {
		t.Fatalf("Read on timeout = %q, %v; want nil, nil", data, err)
	}
	if got := st.LastError(); got != "2: Connection timed out" {
		t.Errorf("LastError = %q, want %q", got, "2: Connection timed out")
	}
	_ = st.Disconnect()
}

// Ports: Network/SocketTest::testEnableCryptoSocketExceptionNoSsl, Network/SocketTest::testEnableCryptoSocketExceptionNoTls, Network/SocketTest::testEnableCryptoBadMode, Network/SocketTest::testEnableCrypto, Network/SocketTest::testEnableCryptoEnableStatus, Network/SocketTest::testEnableCryptoEnableTls12
//
// EnableCrypto fails against non-TLS peers and unknown modes, upgrades
// a plain TCP connection against a TLS peer, and updates IsEncrypted.
func TestSocketEnableCrypto(t *testing.T) {
	ctx := context.Background()
	plainPort, stopPlain := startPlainTCP(t, func(c net.Conn) {
		defer func() { _ = c.Close() }()
		_, _ = c.Write([]byte("NOT-TLS\r\n"))
	})
	defer stopPlain()

	for _, mode := range []string{"tlsv10", "tls"} {
		s := network.NewSocket(map[string]any{"host": "127.0.0.1", "port": plainPort, "timeout": 1})
		if err := s.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		if err := s.EnableCrypto(ctx, mode, "client"); !errors.Is(err, network.ErrSocket) {
			t.Errorf("EnableCrypto(%s) on plain TCP = %v, want ErrSocket", mode, err)
		}
		_ = s.Disconnect()
	}

	tlsPort, certPEM, stopTLS := startTLSServer(t)
	defer stopTLS()
	caPool := x509.NewCertPool()
	caPool.AppendCertsFromPEM(certPEM)
	clientTLS := &tls.Config{RootCAs: caPool, ServerName: "localhost", MinVersion: tls.VersionTLS12}

	// Bad mode returns ErrInvalidCryptoMode.
	sBad := network.NewSocket(map[string]any{"host": "127.0.0.1", "port": tlsPort, "timeout": 1}).SetTLSConfig(clientTLS)
	if err := sBad.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := sBad.EnableCrypto(ctx, "doesntExistMode", "server"); !errors.Is(err, network.ErrInvalidCryptoMode) {
		t.Errorf("bad mode = %v, want ErrInvalidCryptoMode", err)
	}
	_ = sBad.Disconnect()

	// Valid TLS and TLS 1.2 upgrades mark the socket encrypted.
	for _, mode := range []string{"tls", "tlsv12"} {
		s := network.NewSocket(map[string]any{"host": "127.0.0.1", "port": tlsPort, "timeout": 1}).SetTLSConfig(clientTLS)
		if err := s.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		if s.IsEncrypted() {
			t.Fatal("encrypted before EnableCrypto")
		}
		if err := s.EnableCrypto(ctx, mode, "client", true); err != nil {
			t.Fatalf("EnableCrypto(%s): %v", mode, err)
		}
		if !s.IsEncrypted() {
			t.Errorf("not encrypted after EnableCrypto(%s)", mode)
		}
		if err := s.Disconnect(); err != nil {
			t.Fatal(err)
		}
	}
}

// Ports: Network/SocketTest::testEnableCryptoExceptionEnableTwice, Network/SocketTest::testEnableCryptoExceptionDisableTwice, Network/SocketTest::testConnectProtocolInHost, Network/SocketTest::testGetContext, Network/SocketTest::testConfigContext, Network/SocketTest::testConnectToUnixFileSocket
//
// Double-enabling or disabling unencrypted crypto fails, scheme://host
// splits protocol from host, flat ssl_* options populate Context()["ssl"],
// and unix:// sockets dial the Unix domain path without a port.
func TestSocketCryptoErrorsContextAndUnix(t *testing.T) {
	ctx := context.Background()
	tlsPort, certPEM, stopTLS := startTLSServer(t)
	defer stopTLS()
	caPool := x509.NewCertPool()
	caPool.AppendCertsFromPEM(certPEM)
	clientTLS := &tls.Config{RootCAs: caPool, ServerName: "localhost", MinVersion: tls.VersionTLS12}

	// Enable twice fails.
	s1 := network.NewSocket(map[string]any{"host": "127.0.0.1", "port": tlsPort, "timeout": 1}).SetTLSConfig(clientTLS)
	if err := s1.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s1.EnableCrypto(ctx, "tls", "client", true); err != nil {
		t.Fatal(err)
	}
	if err := s1.EnableCrypto(ctx, "tls", "client", true); !errors.Is(err, network.ErrSocket) {
		t.Errorf("second EnableCrypto = %v, want ErrSocket", err)
	}
	_ = s1.Disconnect()

	// Disable when unencrypted fails.
	s2 := network.NewSocket(map[string]any{"host": "127.0.0.1", "port": tlsPort, "timeout": 1}).SetTLSConfig(clientTLS)
	if err := s2.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s2.EnableCrypto(ctx, "tls", "client", false); !errors.Is(err, network.ErrSocket) {
		t.Errorf("disable unencrypted = %v, want ErrSocket", err)
	}
	_ = s2.Disconnect()

	// Protocol in host ("ssl://localhost") splits protocol and host and connects with TLS.
	sProto := network.NewSocket(map[string]any{
		"host":    "ssl://localhost",
		"port":    tlsPort,
		"timeout": 2,
		"context": map[string]any{"ssl": map[string]any{"capture_peer": true, "ca_pem": certPEM}},
	})
	if err := sProto.Connect(ctx); err != nil {
		t.Fatalf("Connect ssl://localhost: %v", err)
	}
	if sProto.GetConfig("host") != "localhost" || sProto.GetConfig("protocol") != "ssl" {
		t.Errorf("host=%v protocol=%v", sProto.GetConfig("host"), sProto.GetConfig("protocol"))
	}
	sslMap, _ := sProto.Context()["ssl"].(map[string]any)
	if sslMap["capture_peer"] != true {
		t.Errorf("context ssl = %#v", sslMap)
	}
	_ = sProto.Disconnect()

	// Flat ssl_* config keys move into Context()["ssl"] and are removed from top-level config.
	sFlat := network.NewSocket(map[string]any{
		"host":                  "ssl://localhost",
		"port":                  tlsPort,
		"timeout":               2,
		"ssl_verify_peer":       true,
		"ssl_allow_self_signed": false,
		"ssl_verify_depth":      5,
		"ssl_verify_host":       true,
		"context":               map[string]any{"ssl": map[string]any{"ca_pem": certPEM}},
	})
	if err := sFlat.Connect(ctx); err != nil {
		t.Fatalf("Connect flat ssl_*: %v", err)
	}
	flatSSL, _ := sFlat.Context()["ssl"].(map[string]any)
	if flatSSL["verify_peer"] != true || flatSSL["allow_self_signed"] != false || flatSSL["verify_depth"] != 5 || flatSSL["CN_match"] != "localhost" {
		t.Errorf("flat ssl context = %#v", flatSSL)
	}
	for _, removed := range []string{"ssl_verify_peer", "ssl_allow_self_signed", "ssl_verify_host", "ssl_verify_depth"} {
		if _, exists := sFlat.Config()[removed]; exists {
			t.Errorf("flat key %s still in Config()", removed)
		}
	}
	_ = sFlat.Disconnect()

	// Unix domain socket connects using unix network without port.
	sockDir, err := os.MkdirTemp("/tmp", "gc-sock-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "s.sock")
	uln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = uln.Close() }()
	go func() {
		c, err := uln.Accept()
		if err == nil {
			_ = c.Close()
		}
	}()
	sUnix := network.NewSocket(map[string]any{
		"host":       "unix://" + sockPath,
		"port":       nil,
		"timeout":    1,
		"persistent": true,
	})
	if err := sUnix.Connect(ctx); err != nil || !sUnix.IsConnected() {
		t.Fatalf("unix Connect: %v", err)
	}
	_ = sUnix.Disconnect()
}

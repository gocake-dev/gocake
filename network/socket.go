// Package network ports CakePHP's Network\Socket over Go's net and crypto/tls.
package network

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gocake-dev/gocake/core"
)

// ErrSocket is returned for socket connection, I/O and TLS errors
// (CakePHP's SocketException).
var ErrSocket = errors.New("network: socket error")

// ErrInvalidCryptoMode is returned when EnableCrypto receives an unknown
// TLS mode or role (CakePHP's InvalidArgumentException).
var ErrInvalidCryptoMode = errors.New("network: invalid encryption mode")

// Resolver abstracts DNS lookups for Host and Addresses so callers and
// tests can substitute deterministic offline resolution.
type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
	LookupAddr(ctx context.Context, addr string) ([]string, error)
}

// Socket is a network socket connection with CakePHP's Socket configuration,
// read/write/timeout semantics and TLS upgrade support.
type Socket struct {
	*core.InstanceConfig

	mu          sync.Mutex
	conn        net.Conn
	encrypted   bool
	lastError   string
	streamCtx   map[string]any
	tlsConfig   *tls.Config
	resolver    Resolver
	dialContext func(ctx context.Context, network, addr string) (net.Conn, error)
}

func defaultSocketConfig() map[string]any {
	return map[string]any{
		"persistent": false,
		"host":       "localhost",
		"protocol":   "tcp",
		"port":       80,
		"timeout":    30,
	}
}

// NewSocket returns a Socket configured with defaults merged with config.
func NewSocket(config map[string]any) *Socket {
	s := &Socket{
		InstanceConfig: core.NewInstanceConfig(defaultSocketConfig()),
	}
	if len(config) > 0 {
		_ = s.MergeConfig(config)
	}
	return s
}

// SetResolver replaces the DNS resolver used by Host and Addresses.
func (s *Socket) SetResolver(r Resolver) *Socket {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolver = r
	return s
}

// SetTLSConfig supplies an explicit *tls.Config (for custom CAs or tests)
// that takes precedence over flat ssl_* options.
func (s *Socket) SetTLSConfig(cfg *tls.Config) *Socket {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tlsConfig = cfg
	return s
}

// SetDialer replaces the underlying dialer function (useful for tests).
func (s *Socket) SetDialer(fn func(ctx context.Context, network, addr string) (net.Conn, error)) *Socket {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dialContext = fn
	return s
}

// Reset closes any active connection and restores default configuration
// and state.
func (s *Socket) Reset(state ...map[string]any) error {
	if err := s.Disconnect(); err != nil {
		return err
	}
	s.mu.Lock()
	s.lastError = ""
	s.streamCtx = nil
	s.encrypted = false
	s.mu.Unlock()
	s.InstanceConfig = core.NewInstanceConfig(defaultSocketConfig())
	if len(state) > 0 && len(state[0]) > 0 {
		return s.MergeConfig(state[0])
	}
	return nil
}

// IsConnected reports whether the socket currently holds an open connection.
func (s *Socket) IsConnected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil
}

// IsEncrypted reports whether TLS is active on the current connection.
func (s *Socket) IsEncrypted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.encrypted
}

// LastError returns the formatted last error ("<num>: <msg>") or "".
func (s *Socket) LastError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastError
}

// SetLastError records the last error number and message.
func (s *Socket) SetLastError(num int, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastError = fmt.Sprintf("%d: %s", num, msg)
}

// Context returns the stream/SSL context options built for the socket.
func (s *Socket) Context() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streamCtx != nil {
		return s.streamCtx
	}
	if ctxMap, ok := s.GetConfig("context").(map[string]any); ok {
		return ctxMap
	}
	return map[string]any{}
}

func (s *Socket) timeoutDuration() time.Duration {
	switch v := s.GetConfig("timeout").(type) {
	case time.Duration:
		if v > 0 {
			return v
		}
	case int:
		if v > 0 {
			return time.Duration(v) * time.Second
		}
	case int64:
		if v > 0 {
			return time.Duration(v) * time.Second
		}
	case float64:
		if v > 0 {
			return time.Duration(v * float64(time.Second))
		}
	}
	return 30 * time.Second
}

func (s *Socket) portInt() (int, error) {
	v := s.GetConfig("port")
	if v == nil {
		return 0, nil
	}
	switch p := v.(type) {
	case int:
		return p, nil
	case int64:
		return int(p), nil
	case float64:
		return int(p), nil
	case string:
		if p == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return 0, fmt.Errorf("%w: invalid port %q", ErrSocket, p)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("%w: invalid port %v", ErrSocket, v)
	}
}

func (s *Socket) buildSSLContext(host string) map[string]any {
	var ctxMap map[string]any
	if existing, ok := s.GetConfig("context").(map[string]any); ok {
		ctxMap = make(map[string]any, len(existing))
		for k, v := range existing {
			ctxMap[k] = v
		}
	} else {
		ctxMap = map[string]any{}
	}
	var sslMap map[string]any
	if existing, ok := ctxMap["ssl"].(map[string]any); ok {
		sslMap = make(map[string]any, len(existing))
		for k, v := range existing {
			sslMap[k] = v
		}
	} else {
		sslMap = map[string]any{}
	}
	flatKeys := []string{
		"ssl_verify_peer",
		"ssl_verify_peer_name",
		"ssl_verify_depth",
		"ssl_allow_self_signed",
		"ssl_verify_host",
		"ssl_cafile",
	}
	hasFlat := false
	for _, k := range flatKeys {
		val := s.GetConfig(k)
		if val == nil {
			continue
		}
		hasFlat = true
		switch k {
		case "ssl_verify_host":
			if b, ok := val.(bool); ok && b {
				sslMap["CN_match"] = host
			}
		default:
			sslMap[strings.TrimPrefix(k, "ssl_")] = val
		}
		_ = s.DeleteConfig(k)
	}
	if hasFlat || len(sslMap) > 0 {
		ctxMap["ssl"] = sslMap
	}
	return ctxMap
}

func (s *Socket) makeTLSConfig(host string, minVer uint16) *tls.Config {
	s.mu.Lock()
	base := s.tlsConfig
	sslCtx := s.streamCtx
	s.mu.Unlock()

	var cfg *tls.Config
	if base != nil {
		cfg = base.Clone()
	} else {
		cfg = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	if cfg.ServerName == "" && host != "" {
		cfg.ServerName = host
	}
	if minVer != 0 {
		cfg.MinVersion = minVer
	}
	if sslMap, ok := sslCtx["ssl"].(map[string]any); ok {
		if vp, ok := sslMap["verify_peer"].(bool); ok && !vp {
			cfg.InsecureSkipVerify = true //nolint:gosec // caller explicitly disabled TLS peer verification
		}
		if allowSelf, ok := sslMap["allow_self_signed"].(bool); ok && allowSelf {
			cfg.InsecureSkipVerify = true //nolint:gosec // caller explicitly allowed self-signed TLS certificates
		}
		if cn, ok := sslMap["CN_match"].(string); ok && cn != "" {
			cfg.ServerName = cn
		}
		if pemBytes, ok := sslMap["ca_pem"].([]byte); ok && len(pemBytes) > 0 {
			pool := x509.NewCertPool()
			if pool.AppendCertsFromPEM(pemBytes) {
				cfg.RootCAs = pool
			}
		}
	}
	return cfg
}

// Connect opens the socket connection according to the current config.
func (s *Socket) Connect(ctx context.Context) error {
	if s.IsConnected() {
		if err := s.Disconnect(); err != nil {
			return err
		}
	}

	host, _ := s.GetConfig("host").(string)
	proto, _ := s.GetConfig("protocol").(string)
	if idx := strings.Index(host, "://"); idx >= 0 {
		proto = host[:idx]
		host = host[idx+3:]
		_ = s.SetConfig("protocol", proto)
		_ = s.SetConfig("host", host)
	}
	if proto == "" {
		proto = "tcp"
	}

	port, err := s.portInt()
	if err != nil {
		s.SetLastError(0, err.Error())
		return err
	}
	if port < 0 || port > 65535 {
		msg := fmt.Sprintf("invalid port %d", port)
		s.SetLastError(0, msg)
		return fmt.Errorf("%w: %s", ErrSocket, msg)
	}

	ctxMap := s.buildSSLContext(host)
	s.mu.Lock()
	s.streamCtx = ctxMap
	customDial := s.dialContext
	s.mu.Unlock()

	timeout := s.timeoutDuration()
	dialer := &net.Dialer{Timeout: timeout}
	dialFn := dialer.DialContext
	if customDial != nil {
		dialFn = customDial
	}

	var network, target string
	useTLS := false
	switch strings.ToLower(proto) {
	case "unix":
		network = "unix"
		target = host
	case "udp", "udp4", "udp6":
		network = strings.ToLower(proto)
		target = net.JoinHostPort(host, strconv.Itoa(port))
	case "ssl", "tls":
		network = "tcp"
		target = net.JoinHostPort(host, strconv.Itoa(port))
		useTLS = true
	default:
		network = strings.ToLower(proto)
		if port > 0 {
			target = net.JoinHostPort(host, strconv.Itoa(port))
		} else {
			target = host
		}
	}

	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var conn net.Conn
	if useTLS && customDial == nil {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: s.makeTLSConfig(host, 0)}
		conn, err = tlsDialer.DialContext(dialCtx, network, target)
	} else {
		conn, err = dialFn(dialCtx, network, target)
	}
	if err != nil {
		s.SetLastError(0, err.Error())
		return fmt.Errorf("%w: %w", ErrSocket, err)
	}

	s.mu.Lock()
	s.conn = conn
	s.encrypted = useTLS && customDial == nil
	s.lastError = ""
	s.mu.Unlock()
	return nil
}

// Disconnect closes the underlying connection if open.
func (s *Socket) Disconnect() error {
	s.mu.Lock()
	conn := s.conn
	s.conn = nil
	s.encrypted = false
	s.mu.Unlock()
	if conn == nil {
		return nil
	}
	if err := conn.Close(); err != nil {
		return fmt.Errorf("%w: %w", ErrSocket, err)
	}
	return nil
}

// Write writes data to the socket, connecting first if needed.
func (s *Socket) Write(ctx context.Context, data []byte) (int, error) {
	if !s.IsConnected() {
		if err := s.Connect(ctx); err != nil {
			return 0, err
		}
	}
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return 0, fmt.Errorf("%w: not connected", ErrSocket)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(s.timeoutDuration()))
	n, err := conn.Write(data)
	if err != nil {
		s.SetLastError(0, err.Error())
		return n, fmt.Errorf("%w: %w", ErrSocket, err)
	}
	return n, nil
}

// Read reads up to length bytes (default 1024) from the socket. On a read
// timeout it records "2: Connection timed out" in LastError and returns nil, nil
// (matching CakePHP's Socket::read returning null on timeout).
func (s *Socket) Read(ctx context.Context, length int) ([]byte, error) {
	if !s.IsConnected() {
		if err := s.Connect(ctx); err != nil {
			return nil, err
		}
	}
	if length <= 0 {
		length = 1024
	}
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return nil, fmt.Errorf("%w: not connected", ErrSocket)
	}
	deadline := time.Now().Add(s.timeoutDuration())
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetReadDeadline(deadline)
	buf := make([]byte, length)
	n, err := conn.Read(buf)
	if n > 0 {
		return buf[:n], nil
	}
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			s.SetLastError(2, "Connection timed out")
			return nil, nil
		}
		s.SetLastError(0, err.Error())
		return nil, fmt.Errorf("%w: %w", ErrSocket, err)
	}
	return nil, nil
}

// EnableCrypto upgrades the open socket to TLS (or rejects disabling when
// not encrypted or enabling twice), matching CakePHP's Socket::enableCrypto.
func (s *Socket) EnableCrypto(ctx context.Context, method, role string, enable ...bool) error {
	wantEnable := true
	if len(enable) > 0 {
		wantEnable = enable[0]
	}
	minVer, ok := cryptoMinVersion(method, role)
	if !ok {
		return fmt.Errorf("%w: %s_%s", ErrInvalidCryptoMode, method, role)
	}
	s.mu.Lock()
	conn := s.conn
	enc := s.encrypted
	s.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("%w: not connected", ErrSocket)
	}
	if wantEnable && enc {
		return fmt.Errorf("%w: Unable to perform enableCrypto operation on the current socket", ErrSocket)
	}
	if !wantEnable && !enc {
		return fmt.Errorf("%w: Unable to perform enableCrypto operation on the current socket", ErrSocket)
	}
	if !wantEnable {
		return fmt.Errorf("%w: disabling TLS on an active stream is not supported", ErrSocket)
	}
	host, _ := s.GetConfig("host").(string)
	cfg := s.makeTLSConfig(host, minVer)
	var tlsConn *tls.Conn
	if role == "server" {
		tlsConn = tls.Server(conn, cfg)
	} else {
		tlsConn = tls.Client(conn, cfg)
	}
	hsCtx, cancel := context.WithTimeout(ctx, s.timeoutDuration())
	defer cancel()
	if err := tlsConn.HandshakeContext(hsCtx); err != nil {
		s.SetLastError(0, err.Error())
		return fmt.Errorf("%w: %w", ErrSocket, err)
	}
	s.mu.Lock()
	s.conn = tlsConn
	s.encrypted = true
	s.mu.Unlock()
	return nil
}

func cryptoMinVersion(method, role string) (uint16, bool) {
	if role != "client" && role != "server" {
		return 0, false
	}
	switch strings.ToLower(method) {
	case "sslv23", "tls":
		return tls.VersionTLS12, true
	case "tlsv10":
		return tls.VersionTLS10, true
	case "tlsv11":
		return tls.VersionTLS11, true
	case "tlsv12":
		return tls.VersionTLS12, true
	case "tlsv13":
		return tls.VersionTLS13, true
	default:
		return 0, false
	}
}

func (s *Socket) dns() Resolver {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.resolver != nil {
		return s.resolver
	}
	return net.DefaultResolver
}

// Address returns the first resolved IP address of the configured host.
func (s *Socket) Address(ctx context.Context) (string, error) {
	addrs, err := s.Addresses(ctx)
	if err != nil || len(addrs) == 0 {
		return "", err
	}
	return addrs[0], nil
}

// Addresses returns all IP addresses for the configured host (or the IP
// itself when host is already an IP literal).
func (s *Socket) Addresses(ctx context.Context) ([]string, error) {
	host, _ := s.GetConfig("host").(string)
	if ip := net.ParseIP(host); ip != nil {
		return []string{host}, nil
	}
	return s.dns().LookupHost(ctx, host)
}

// Host returns the hostname for the configured host (performing a reverse
// lookup when host is an IP literal).
func (s *Socket) Host(ctx context.Context) (string, error) {
	host, _ := s.GetConfig("host").(string)
	if net.ParseIP(host) == nil {
		return host, nil
	}
	names, err := s.dns().LookupAddr(ctx, host)
	if err != nil || len(names) == 0 {
		return "", err
	}
	return strings.TrimSuffix(names[0], "."), nil
}

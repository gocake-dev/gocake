package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/routing"
)

const (
	// DefaultWebSocketMaxMessageBytes is the default maximum incoming WebSocket
	// message size (64 KiB).
	DefaultWebSocketMaxMessageBytes int64 = 64 * 1024

	// DefaultWebSocketWriteTimeout is the default per-write timeout for
	// WebSocket frames.
	DefaultWebSocketWriteTimeout = 10 * time.Second

	// DefaultWebSocketPingInterval is the default automatic ping interval for
	// WebSocket keepalive and dead-peer eviction.
	DefaultWebSocketPingInterval = 30 * time.Second

	// DefaultWebSocketPongTimeout is the default maximum wait for a pong frame
	// before evicting an unresponsive peer.
	DefaultWebSocketPongTimeout = 10 * time.Second

	defaultWebSocketCloseGrace = 200 * time.Millisecond
	defaultWebSocketReadBuffer = 16
)

// MessageType represents the payload type of a WebSocket message.
type MessageType = websocket.MessageType

const (
	// MessageText is for UTF-8 encoded text messages such as JSON.
	MessageText MessageType = websocket.MessageText
	// MessageBinary is for opaque binary messages.
	MessageBinary MessageType = websocket.MessageBinary
)

// CloseStatus represents an RFC 6455 WebSocket close status code.
type CloseStatus = websocket.StatusCode

// RFC 6455 WebSocket close status codes.
const (
	StatusNormalClosure           CloseStatus = websocket.StatusNormalClosure
	StatusGoingAway               CloseStatus = websocket.StatusGoingAway
	StatusProtocolError           CloseStatus = websocket.StatusProtocolError
	StatusUnsupportedData         CloseStatus = websocket.StatusUnsupportedData
	StatusNoStatusRcvd            CloseStatus = websocket.StatusNoStatusRcvd
	StatusAbnormalClosure         CloseStatus = websocket.StatusAbnormalClosure
	StatusInvalidFramePayloadData CloseStatus = websocket.StatusInvalidFramePayloadData
	StatusPolicyViolation         CloseStatus = websocket.StatusPolicyViolation
	StatusMessageTooBig           CloseStatus = websocket.StatusMessageTooBig
	StatusMandatoryExtension      CloseStatus = websocket.StatusMandatoryExtension
	StatusInternalError           CloseStatus = websocket.StatusInternalError
	StatusServiceRestart          CloseStatus = websocket.StatusServiceRestart
	StatusTryAgainLater           CloseStatus = websocket.StatusTryAgainLater
	StatusBadGateway              CloseStatus = websocket.StatusBadGateway
)

// CloseError is returned when a WebSocket connection closes with an RFC 6455
// status code and reason.
type CloseError = websocket.CloseError

// ErrMessageTooBig is returned when an incoming WebSocket message exceeds
// MaxMessageBytes.
var ErrMessageTooBig = websocket.ErrMessageTooBig

// CloseCode extracts the WebSocket CloseStatus from err, returning -1 if err
// does not contain a CloseError.
func CloseCode(err error) CloseStatus {
	return websocket.CloseStatus(err)
}

// WebSocketHandler handles an upgraded WebSocket connection. Returning from the
// handler cleanly closes the connection and releases all subscriptions created
// via Conn.Subscribe.
type WebSocketHandler func(ctx context.Context, conn *Conn) error

// WebSocketOptions configures Hub.ServeWebSocket.
type WebSocketOptions struct {
	// AllowedOrigins lists explicit allowed browser origins (e.g.
	// "https://app.example.com"). Hosts are matched case-insensitively with
	// normalized default ports (80 for http, 443 for https), and schemes must
	// match exactly. When non-empty, only origins in this list are accepted.
	AllowedOrigins []string

	// FullBaseURL optionally overrides GoCake's configured routing.FullBaseURL()
	// / App.fullBaseUrl when AllowedOrigins is empty.
	FullBaseURL string

	// InsecureSkipOriginVerify disables Origin validation when explicitly set to
	// true. Leave false (the default) to protect against Cross-Site WebSocket
	// Hijacking (CSWSH).
	InsecureSkipOriginVerify bool

	// MaxMessageBytes sets the maximum incoming WebSocket message size in bytes.
	// Zero defaults to DefaultWebSocketMaxMessageBytes (64 KiB); negative
	// values disable the read limit.
	MaxMessageBytes int64

	// ReadTimeout sets an optional per-Read timeout. Zero disables per-read
	// timeouts.
	ReadTimeout time.Duration

	// WriteTimeout sets the per-Write timeout. Zero defaults to
	// DefaultWebSocketWriteTimeout (10s); negative values disable write timeouts.
	WriteTimeout time.Duration

	// PingInterval controls automatic WebSocket ping/pong keepalives. Zero
	// defaults to DefaultWebSocketPingInterval (30s); negative values disable
	// pings.
	PingInterval time.Duration

	// PongTimeout controls how long a ping waits for a pong before evicting the
	// peer. Zero defaults to min(DefaultWebSocketPongTimeout, PingInterval).
	PongTimeout time.Duration

	// Subprotocols lists acceptable WebSocket subprotocols in preference order.
	Subprotocols []string

	// BufferSize sets the default channel buffer capacity for Conn.Subscribe and
	// the internal incoming message queue. Zero uses the Hub's default.
	BufferSize int
}

type resolvedWSOptions struct {
	maxMessageBytes int64
	readTimeout     time.Duration
	writeTimeout    time.Duration
	pingInterval    time.Duration
	pongTimeout     time.Duration
	subprotocols    []string
	bufferSize      int
}

func (h *Hub) resolveWSOptions(opts WebSocketOptions) resolvedWSOptions {
	maxBytes := opts.MaxMessageBytes
	if maxBytes == 0 {
		maxBytes = DefaultWebSocketMaxMessageBytes
	} else if maxBytes < 0 {
		maxBytes = -1
	}

	readTimeout := max(opts.ReadTimeout, 0)

	writeTimeout := opts.WriteTimeout
	if writeTimeout == 0 {
		writeTimeout = DefaultWebSocketWriteTimeout
	} else if writeTimeout < 0 {
		writeTimeout = 0
	}

	pingInterval := opts.PingInterval
	if pingInterval == 0 {
		pingInterval = DefaultWebSocketPingInterval
	} else if pingInterval < 0 {
		pingInterval = 0
	}

	var pongTimeout time.Duration
	if pingInterval > 0 {
		pongTimeout = opts.PongTimeout
		if pongTimeout <= 0 {
			pongTimeout = min(DefaultWebSocketPongTimeout, pingInterval)
		}
	}

	bufSize := h.bufferSize
	if opts.BufferSize > 0 {
		bufSize = opts.BufferSize
	}

	return resolvedWSOptions{
		maxMessageBytes: maxBytes,
		readTimeout:     readTimeout,
		writeTimeout:    writeTimeout,
		pingInterval:    pingInterval,
		pongTimeout:     pongTimeout,
		subprotocols:    slices.Clone(opts.Subprotocols),
		bufferSize:      bufSize,
	}
}

// ServeWebSocket configures resp for a post-middleware WebSocket upgrade via
// cakehttp's SetUpgrade handoff, validating the Origin header before upgrading.
func (h *Hub) ServeWebSocket(
	req *cakehttp.ServerRequest,
	resp *cakehttp.Response,
	opts WebSocketOptions,
	handler WebSocketHandler,
) error {
	if h == nil || h.closed.Load() {
		return ErrHubClosed
	}
	if req == nil {
		return ErrNilRequest
	}
	if resp == nil {
		return ErrNilResponse
	}
	if handler == nil {
		return ErrNilHandler
	}

	if err := validateWebSocketOrigin(req, opts); err != nil {
		return err
	}

	cfg := h.resolveWSOptions(opts)
	resp.Header().Del("Content-Type")
	resp.SetDisableWriteTimeout(true)

	resp.SetUpgrade(func(streamCtx context.Context, w http.ResponseWriter, r *http.Request) error {
		if r == nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return ErrNilRequest
		}
		if h.closed.Load() {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return ErrHubClosed
		}
		if streamCtx.Err() != nil {
			return streamCtx.Err()
		}

		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			InsecureSkipVerify: true, // Origin already strictly validated in ServeWebSocket before upgrade.
			Subprotocols:       cfg.subprotocols,
		})
		if err != nil {
			return err
		}
		ws.SetReadLimit(cfg.maxMessageBytes)

		connCtx, connCancel := context.WithCancel(context.WithoutCancel(streamCtx))
		pumpCtx, pumpCancel := context.WithCancel(context.WithoutCancel(streamCtx))
		conn := newWSConn(h, req, ws, connCtx, connCancel, pumpCancel, cfg)
		conn.startLoops(streamCtx, pumpCtx)

		handlerErr := runWebSocketHandler(streamCtx, connCtx, conn, handler)

		if handlerErr == nil {
			return nil
		}
		if isGracefulWebSocketExit(handlerErr, streamCtx, h) {
			if streamCtx.Err() != nil {
				return streamCtx.Err()
			}
			return nil
		}
		return handlerErr
	})
	return nil
}

func runWebSocketHandler(streamCtx, connCtx context.Context, conn *Conn, handler WebSocketHandler) error {
	defer func() {
		code := StatusNormalClosure
		reason := ""
		if streamCtx.Err() != nil || conn.hub.closed.Load() {
			code = StatusGoingAway
			reason = "server shutting down"
		}
		_ = conn.Close(code, reason)
		conn.wg.Wait()
	}()
	return handler(connCtx, conn)
}

// ServeWebSocketHandler creates a new *cakehttp.Response configured for a
// WebSocket upgrade via Hub.ServeWebSocket.
func (h *Hub) ServeWebSocketHandler(
	req *cakehttp.ServerRequest,
	opts WebSocketOptions,
	handler WebSocketHandler,
) (*cakehttp.Response, error) {
	resp := cakehttp.NewResponse()
	if err := h.ServeWebSocket(req, resp, opts, handler); err != nil {
		return nil, err
	}
	return resp, nil
}

// WebSocketHandler returns a cakehttp.HandlerFunc that upgrades matching
// requests to WebSockets via Hub.ServeWebSocketHandler.
func (h *Hub) WebSocketHandler(opts WebSocketOptions, handler WebSocketHandler) cakehttp.HandlerFunc {
	return func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return h.ServeWebSocketHandler(req, opts, handler)
	}
}

func isGracefulWebSocketExit(err error, streamCtx context.Context, h *Hub) bool {
	if streamCtx.Err() != nil || h.closed.Load() {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	code := CloseCode(err)
	return code == StatusNormalClosure || code == StatusGoingAway
}

type normalizedOrigin struct {
	scheme string
	host   string
	port   string
}

func validateWebSocketOrigin(req *cakehttp.ServerRequest, opts WebSocketOptions) error {
	if opts.InsecureSkipOriginVerify {
		return nil
	}

	allowed, err := resolveAllowedOrigins(req, opts)
	if err != nil {
		return err
	}

	httpReq := req.HTTPRequest()
	if httpReq == nil {
		return nil
	}
	originVals := httpReq.Header.Values("Origin")
	if len(originVals) == 0 {
		if strings.EqualFold(strings.TrimSpace(req.HeaderLine("Sec-Fetch-Site")), "cross-site") {
			return originForbiddenError("cross-site websocket request missing Origin header")
		}
		return nil
	}
	if len(originVals) > 1 {
		return originForbiddenError("multiple Origin headers are not allowed")
	}

	rawOrigin := strings.TrimSpace(originVals[0])
	if rawOrigin == "" || strings.EqualFold(rawOrigin, "null") {
		return originForbiddenError("origin header is not allowed")
	}

	got, err := parseOriginURL(rawOrigin, false)
	if err != nil {
		return originForbiddenError("invalid Origin header")
	}

	if slices.Contains(allowed, got) {
		return nil
	}
	return originForbiddenError("origin not allowed")
}

func originForbiddenError(msg string) error {
	return fmt.Errorf("%w: %w", ErrOriginNotAllowed, cakehttp.NewForbiddenError(msg))
}

func resolveAllowedOrigins(req *cakehttp.ServerRequest, opts WebSocketOptions) ([]normalizedOrigin, error) {
	if len(opts.AllowedOrigins) > 0 {
		allowed := make([]normalizedOrigin, 0, len(opts.AllowedOrigins))
		for _, entry := range opts.AllowedOrigins {
			trimmed := strings.TrimRight(strings.TrimSpace(entry), "/")
			origin, err := parseOriginURL(trimmed, false)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid AllowedOrigins entry %q: %w", ErrInvalidWebSocketOption, entry, err)
			}
			allowed = append(allowed, origin)
		}
		return allowed, nil
	}

	baseURL := strings.TrimSpace(opts.FullBaseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(routing.FullBaseURL())
	}
	if baseURL == "" {
		if v, ok := core.AppConfig().Read("App.fullBaseUrl").(string); ok {
			baseURL = strings.TrimSpace(v)
		}
	}
	if baseURL != "" {
		origin, err := parseOriginURL(baseURL, true)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid App.fullBaseUrl %q: %w", ErrInvalidWebSocketOption, baseURL, err)
		}
		return []normalizedOrigin{origin}, nil
	}

	scheme := strings.ToLower(strings.TrimSpace(req.Scheme()))
	host := strings.TrimSpace(req.Host())
	if host == "" || (scheme != "http" && scheme != "https") {
		return nil, nil
	}
	sameOrigin, err := parseOriginURL(scheme+"://"+host, false)
	if err != nil {
		return nil, originForbiddenError("invalid request host")
	}
	return []normalizedOrigin{sameOrigin}, nil
}

func parseOriginURL(raw string, allowPath bool) (normalizedOrigin, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return normalizedOrigin{}, errors.New("empty origin")
	}
	if strings.ContainsAny(raw, "*\r\n\x00") {
		return normalizedOrigin{}, errors.New("invalid character in origin")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return normalizedOrigin{}, err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return normalizedOrigin{}, fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	if u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return normalizedOrigin{}, errors.New("origin must contain only scheme and host")
	}
	if !allowPath && (u.Path != "" || u.RawPath != "") {
		return normalizedOrigin{}, fmt.Errorf("unexpected path %q in origin", u.Path)
	}
	host, port, err := normalizeHostPort(u.Host, scheme)
	if err != nil {
		return normalizedOrigin{}, err
	}
	return normalizedOrigin{
		scheme: scheme,
		host:   host,
		port:   port,
	}, nil
}

func normalizeHostPort(hostPort, scheme string) (string, string, error) {
	var host, port string
	if strings.HasPrefix(hostPort, "[") {
		if strings.HasSuffix(hostPort, "]") {
			host = hostPort[1 : len(hostPort)-1]
			if net.ParseIP(host) == nil {
				return "", "", fmt.Errorf("invalid IPv6 host %q", hostPort)
			}
		} else {
			h, p, err := net.SplitHostPort(hostPort)
			if err != nil {
				return "", "", err
			}
			if p == "" {
				return "", "", errors.New("empty port")
			}
			if net.ParseIP(h) == nil {
				return "", "", fmt.Errorf("invalid IPv6 host %q", hostPort)
			}
			host, port = h, p
		}
	} else if strings.Contains(hostPort, ":") {
		h, p, err := net.SplitHostPort(hostPort)
		if err != nil {
			return "", "", err
		}
		if p == "" {
			return "", "", errors.New("empty port")
		}
		host, port = h, p
	} else {
		host = hostPort
	}
	if host == "" {
		return "", "", errors.New("empty host")
	}
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	} else {
		for i := range len(port) {
			if port[i] < '0' || port[i] > '9' {
				return "", "", fmt.Errorf("invalid port %q", port)
			}
		}
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", "", fmt.Errorf("invalid port %q", port)
		}
		port = strconv.Itoa(n)
	}
	return strings.ToLower(host), port, nil
}

type wsMessage struct {
	typ  MessageType
	data []byte
}

// Conn wraps an upgraded WebSocket connection with mutex-serialized writes,
// JSON framing, Hub pub/sub integration, automatic ping/pong keepalives, and
// clean shutdown draining.
type Conn struct {
	hub          *Hub
	req          *cakehttp.ServerRequest
	ws           *websocket.Conn
	ctx          context.Context
	cancel       context.CancelFunc
	pumpCancel   context.CancelFunc
	readTimeout  time.Duration
	writeTimeout time.Duration
	pingInterval time.Duration
	pongTimeout  time.Duration
	bufferSize   int

	incoming  chan wsMessage
	readDone  chan struct{}
	readErrMu sync.RWMutex
	readErr   error

	writeMu sync.Mutex

	subsMu     sync.Mutex
	subsClosed bool
	subSeq     uint64
	subs       map[uint64]func()

	closeOnce sync.Once
	closeErr  error
	closed    chan struct{}

	wg sync.WaitGroup
}

func newWSConn(
	hub *Hub,
	req *cakehttp.ServerRequest,
	ws *websocket.Conn,
	connCtx context.Context,
	connCancel context.CancelFunc,
	pumpCancel context.CancelFunc,
	cfg resolvedWSOptions,
) *Conn {
	readCap := max(cfg.bufferSize, defaultWebSocketReadBuffer)

	return &Conn{
		hub:          hub,
		req:          req,
		ws:           ws,
		ctx:          connCtx,
		cancel:       connCancel,
		pumpCancel:   pumpCancel,
		readTimeout:  cfg.readTimeout,
		writeTimeout: cfg.writeTimeout,
		pingInterval: cfg.pingInterval,
		pongTimeout:  cfg.pongTimeout,
		bufferSize:   cfg.bufferSize,
		incoming:     make(chan wsMessage, readCap),
		readDone:     make(chan struct{}),
		subs:         make(map[uint64]func()),
		closed:       make(chan struct{}),
	}
}

func (c *Conn) startLoops(streamCtx, pumpCtx context.Context) {
	c.wg.Add(1)
	go c.readPumpWithCancel(pumpCtx)

	if c.pingInterval > 0 {
		c.wg.Add(1)
		go c.pingLoop(pumpCtx)
	}

	c.wg.Add(1)
	go c.shutdownWatcher(streamCtx)
}

func (c *Conn) readPump(ctx context.Context) {
	defer close(c.readDone)
	defer close(c.incoming)

	for {
		typ, data, err := c.ws.Read(ctx)
		if err != nil {
			c.setReadErrIfNil(err)
			if errors.Is(err, ErrMessageTooBig) {
				// coder/websocket already flushed StatusMessageTooBig (1009); close transport immediately
				// so oversized payloads do not stall waiting for drain.
				_ = c.ws.CloseNow()
			}
			return
		}
		select {
		case c.incoming <- wsMessage{typ: typ, data: data}:
		case <-c.closed:
			c.setReadErrIfNil(net.ErrClosed)
			return
		case <-ctx.Done():
			c.setReadErrIfNil(net.ErrClosed)
			return
		}
	}
}

func (c *Conn) readPumpWithCancel(ctx context.Context) {
	defer c.wg.Done()
	// readPump closes incoming & readDone in its defers before this defer cancels c.ctx.
	defer c.cancel()
	c.readPump(ctx)
}

func (c *Conn) pingLoop(ctx context.Context) {
	defer c.wg.Done()

	timer := time.NewTimer(c.pingInterval)
	defer timer.Stop()

	for {
		select {
		case <-c.closed:
			return
		case <-c.readDone:
			return
		case <-timer.C:
			pingCtx, pingCancel := context.WithTimeout(ctx, c.pongTimeout)
			err := c.ws.Ping(pingCtx)
			pingCancel()
			if err != nil {
				select {
				case <-c.closed:
					return
				case <-c.readDone:
					return
				default:
				}
				c.setReadErrIfNil(fmt.Errorf("%w: %w", ErrPingTimeout, err))
				_ = c.Close(StatusGoingAway, "ping timeout")
				return
			}
			timer.Reset(c.pingInterval)
		}
	}
}

func (c *Conn) shutdownWatcher(streamCtx context.Context) {
	defer c.wg.Done()

	select {
	case <-c.closed:
		return
	case <-streamCtx.Done():
	case <-c.hub.hubDone():
	}
	_ = c.Close(StatusGoingAway, "server shutting down")
}

func (c *Conn) setReadErrIfNil(err error) {
	if err == nil {
		return
	}
	c.readErrMu.Lock()
	if c.readErr == nil {
		c.readErr = err
	}
	c.readErrMu.Unlock()
}

func (c *Conn) getReadErr() error {
	c.readErrMu.RLock()
	err := c.readErr
	c.readErrMu.RUnlock()
	if err != nil {
		return err
	}
	return io.EOF
}

// Context returns the connection context, which is cancelled when the client
// disconnects, a ping times out, Hub.Close runs, or the HTTP server shuts down.
func (c *Conn) Context() context.Context {
	return c.ctx
}

// Request returns the *cakehttp.ServerRequest associated with the WebSocket
// handshake.
func (c *Conn) Request() *cakehttp.ServerRequest {
	return c.req
}

// Subprotocol returns the negotiated WebSocket subprotocol, or "" if none was
// negotiated.
func (c *Conn) Subprotocol() string {
	return c.ws.Subprotocol()
}

// Read reads the next complete WebSocket message from the peer. When
// WebSocketOptions.ReadTimeout is positive, each Read call is bounded by it.
func (c *Conn) Read(ctx context.Context) (MessageType, []byte, error) {
	if ctx == nil {
		return 0, nil, errors.New("realtime: nil context")
	}
	if ctx != c.ctx && ctx.Err() != nil {
		return 0, nil, ctx.Err()
	}

	// Always drain any already-queued incoming messages before observing c.ctx cancellation.
	select {
	case msg, ok := <-c.incoming:
		if !ok {
			return 0, nil, c.getReadErr()
		}
		return msg.typ, msg.data, nil
	default:
	}

	var (
		timer   *time.Timer
		timeout <-chan time.Time
	)
	if c.readTimeout > 0 {
		timer = time.NewTimer(c.readTimeout)
		defer timer.Stop()
		timeout = timer.C
	}

	select {
	case msg, ok := <-c.incoming:
		if !ok {
			return 0, nil, c.getReadErr()
		}
		return msg.typ, msg.data, nil
	case <-timeout:
		return 0, nil, context.DeadlineExceeded
	case <-ctx.Done():
		select {
		case msg, ok := <-c.incoming:
			if !ok {
				return 0, nil, c.getReadErr()
			}
			return msg.typ, msg.data, nil
		default:
		}
		return 0, nil, ctx.Err()
	}
}

// Write writes a single WebSocket message frame of type typ, serialized by an
// internal mutex so concurrent writers never race.
func (c *Conn) Write(ctx context.Context, typ MessageType, data []byte) error {
	if ctx == nil {
		return errors.New("realtime: nil context")
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	if c.writeTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.writeTimeout)
		defer cancel()
	}
	return c.ws.Write(ctx, typ, data)
}

// ReadJSON reads the next WebSocket message and JSON-unmarshals it into dst.
func (c *Conn) ReadJSON(ctx context.Context, dst any) error {
	_, data, err := c.Read(ctx)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

// WriteJSON JSON-marshals v and writes it as a UTF-8 WebSocket text message,
// serialized by Conn's internal write mutex.
func (c *Conn) WriteJSON(ctx context.Context, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.Write(ctx, MessageText, data)
}

// WriteEvent writes a realtime.Event as a JSON WebSocket text message.
func (c *Conn) WriteEvent(ctx context.Context, ev Event) error {
	return c.WriteJSON(ctx, ev)
}

// Subscribe subscribes to topic on the Hub using the connection's context and
// buffer settings. Returned subscriptions are automatically unsubscribed when
// the connection closes, and the returned unsub func is safe to call early and
// multiple times.
func (c *Conn) Subscribe(topic string) (<-chan Event, func(), error) {
	if c == nil || c.hub == nil || c.hub.closed.Load() {
		return nil, nil, ErrHubClosed
	}
	select {
	case <-c.closed:
		return nil, nil, net.ErrClosed
	default:
	}

	ch, rawUnsub, err := c.hub.subscribeWithBuffer(c.ctx, topic, c.bufferSize)
	if err != nil {
		return nil, nil, err
	}

	c.subsMu.Lock()
	if c.subsClosed {
		c.subsMu.Unlock()
		if rawUnsub != nil {
			rawUnsub()
		}
		return nil, nil, net.ErrClosed
	}
	c.subSeq++
	id := c.subSeq
	var once sync.Once
	unsub := func() {
		once.Do(func() {
			c.subsMu.Lock()
			delete(c.subs, id)
			c.subsMu.Unlock()
			if rawUnsub != nil {
				rawUnsub()
			}
		})
	}
	c.subs[id] = unsub
	c.subsMu.Unlock()
	return ch, unsub, nil
}

// ForwardTopic subscribes to topic and forwards every delivered Event to the
// WebSocket peer as JSON until ctx is cancelled, the connection closes, or
// writing fails.
func (c *Conn) ForwardTopic(ctx context.Context, topic string) error {
	if ctx == nil {
		return errors.New("realtime: nil context")
	}
	ch, unsub, err := c.Subscribe(topic)
	if err != nil {
		return err
	}
	defer unsub()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-c.ctx.Done():
			return nil
		case ev, ok := <-ch:
			if !ok {
				return nil
			}
			if err := c.WriteEvent(ctx, ev); err != nil {
				return err
			}
		}
	}
}

// Publish publishes ev to topic via the Hub.
func (c *Conn) Publish(ctx context.Context, topic string, ev Event) error {
	if c == nil || c.hub == nil {
		return ErrHubClosed
	}
	if ctx == nil {
		return errors.New("realtime: nil context")
	}
	return c.hub.Publish(ctx, topic, ev)
}

// Close closes the WebSocket connection with RFC 6455 status code and reason,
// unsubscribes all active topic subscriptions, and cancels Conn.Context(). Close
// is idempotent and safe to call concurrently.
func (c *Conn) Close(code CloseStatus, reason string) error {
	if c == nil {
		return nil
	}
	if code == 0 {
		code = StatusNormalClosure
	}
	c.closeOnce.Do(func() {
		close(c.closed)
		c.unsubscribeAll()
		c.closeErr = c.closeWithGrace(code, reason, defaultWebSocketCloseGrace)
		<-c.readDone
		c.cancel()
	})
	return c.closeErr
}

func (c *Conn) closeWithGrace(code CloseStatus, reason string, grace time.Duration) error {
	done := make(chan error, 1)
	go func() {
		done <- c.ws.Close(code, reason)
	}()

	timer := time.NewTimer(grace)
	defer timer.Stop()

	select {
	case err := <-done:
		c.pumpCancel()
		return err
	case <-timer.C:
		c.pumpCancel()
		return <-done
	}
}

func (c *Conn) unsubscribeAll() {
	c.subsMu.Lock()
	if c.subsClosed {
		c.subsMu.Unlock()
		return
	}
	c.subsClosed = true
	pending := make([]func(), 0, len(c.subs))
	for _, fn := range c.subs {
		pending = append(pending, fn)
	}
	clear(c.subs)
	c.subsMu.Unlock()

	for _, fn := range pending {
		fn()
	}
}

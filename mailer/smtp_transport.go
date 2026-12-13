package mailer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gocake-dev/gocake/network"
)

// SMTP authentication mechanism constants (CakePHP's SmtpTransport::AUTH_*).
const (
	AuthPlain   = "PLAIN"
	AuthLogin   = "LOGIN"
	AuthXoauth2 = "XOAUTH2"
)

// SupportedAuthTypes lists the SMTP AUTH mechanisms supported by SmtpTransport
// in preference order.
var SupportedAuthTypes = []string{
	AuthPlain,
	AuthLogin,
	AuthXoauth2,
}

var smtpResponseLineRegexp = regexp.MustCompile(`^(\d{3})(?:[ -]+(.*))?$`)

// Socket is the network connection interface used by SmtpTransport.
// *network.Socket satisfies this interface directly.
type Socket interface {
	Connect(ctx context.Context) error
	Disconnect() error
	IsConnected() bool
	Write(ctx context.Context, data []byte) (int, error)
	Read(ctx context.Context, length int) ([]byte, error)
	EnableCrypto(ctx context.Context, method, role string, enable ...bool) error
}

// ResponseLine represents a single parsed SMTP response line (code + optional message).
type ResponseLine struct {
	Code    string
	Message *string
}

// SmtpTransport sends email messages over the SMTP protocol using network.Socket
// (CakePHP's Cake\Mailer\Transport\SmtpTransport).
type SmtpTransport struct {
	*BaseTransport

	mu            sync.Mutex
	socket        Socket
	customSocket  bool
	socketFactory func(config map[string]any) Socket
	content       SendResult
	lastResponse  []ResponseLine
	authType      string
}

func defaultSmtpConfig() map[string]any {
	return map[string]any{
		"host":      "localhost",
		"port":      25,
		"timeout":   30,
		"username":  nil,
		"password":  nil,
		"client":    nil,
		"tls":       false,
		"keepAlive": false,
		"authType":  nil,
	}
}

// NewSmtpTransport creates an SmtpTransport with CakePHP's defaults merged with config.
func NewSmtpTransport(config ...map[string]any) *SmtpTransport {
	var cfg map[string]any
	if len(config) > 0 {
		cfg = config[0]
	}
	return &SmtpTransport{
		BaseTransport: NewBaseTransport(defaultSmtpConfig(), cfg),
	}
}

// SetSocket injects a Socket implementation (e.g. a configured *network.Socket
// or a test double). Passing nil restores default socket creation.
func (t *SmtpTransport) SetSocket(s Socket) *SmtpTransport {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.socket = s
	t.customSocket = s != nil
	return t
}

// SetSocketFactory sets a factory used to construct a Socket on each new connection.
func (t *SmtpTransport) SetSocketFactory(fn func(config map[string]any) Socket) *SmtpTransport {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.socketFactory = fn
	return t
}

// AuthType returns the detected or configured SMTP authentication type.
func (t *SmtpTransport) AuthType() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.authType
}

// SetAuthType explicitly sets the current authentication type (for testing or overrides).
func (t *SmtpTransport) SetAuthType(authType string) *SmtpTransport {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.authType = authType
	return t
}

// Connected reports whether an open connection to the SMTP server is available.
func (t *SmtpTransport) Connected() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.connectedLocked()
}

func (t *SmtpTransport) connectedLocked() bool {
	return t.socket != nil && t.socket.IsConnected()
}

// Connect establishes a connection to the SMTP server and authenticates if credentials are set.
// It is a no-op if already connected.
func (t *SmtpTransport) Connect(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.connectedLocked() {
		if err := t.connectLocked(ctx); err != nil {
			return err
		}
		if err := t.authLocked(ctx); err != nil {
			return err
		}
	}
	return nil
}

// Disconnect sends QUIT and closes the SMTP socket if connected.
func (t *SmtpTransport) Disconnect(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.connectedLocked() {
		return nil
	}
	return t.disconnectLocked(ctx)
}

// Close implements io.Closer by disconnecting with a background context.
func (t *SmtpTransport) Close() error {
	return t.Disconnect(context.Background())
}

// GetLastResponse returns the parsed response lines of the last SMTP command.
func (t *SmtpTransport) GetLastResponse() []ResponseLine {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.lastResponse)
}

// BufferResponseLines parses SMTP response lines and appends them to lastResponse.
func (t *SmtpTransport) BufferResponseLines(lines []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.bufferResponseLinesLocked(lines)
}

func (t *SmtpTransport) bufferResponseLinesLocked(lines []string) {
	for _, line := range lines {
		m := smtpResponseLineRegexp.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		var msg *string
		if len(line) > 3 {
			s := m[2]
			msg = &s
		}
		t.lastResponse = append(t.lastResponse, ResponseLine{
			Code:    m[1],
			Message: msg,
		})
	}
}

// Send delivers message over SMTP.
func (t *SmtpTransport) Send(ctx context.Context, message *Message) (SendResult, error) {
	if err := ctx.Err(); err != nil {
		return SendResult{}, err
	}
	if err := t.CheckRecipient(message); err != nil {
		return SendResult{}, err
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	err := func() error {
		if !t.connectedLocked() {
			if err := t.connectLocked(ctx); err != nil {
				return err
			}
			if err := t.authLocked(ctx); err != nil {
				return err
			}
		} else {
			if _, err := t.smtpSendLocked(ctx, strPtr("RSET"), "250"); err != nil {
				return err
			}
		}
		if err := t.sendRcptLocked(ctx, message); err != nil {
			return err
		}
		return t.sendDataLocked(ctx, message)
	}()
	if err != nil {
		t.abortConnectionLocked()
		return SendResult{}, err
	}

	keepAlive, _ := t.GetConfig("keepAlive").(bool)
	if !keepAlive {
		if err := t.disconnectLocked(ctx); err != nil {
			return SendResult{}, err
		}
	}

	return t.content, nil
}

// Auth performs SMTP authentication on an already-connected socket.
func (t *SmtpTransport) Auth(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.authLocked(ctx)
}

// SendRcpt sends MAIL FROM and RCPT TO commands for message.
func (t *SmtpTransport) SendRcpt(ctx context.Context, message *Message) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sendRcptLocked(ctx, message)
}

// SendData sends the DATA command followed by headers and dot-stuffed message body.
func (t *SmtpTransport) SendData(ctx context.Context, message *Message) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sendDataLocked(ctx, message)
}

func (t *SmtpTransport) generateSocketLocked() {
	if t.customSocket && t.socket != nil {
		return
	}
	cfg := t.allConfigMap()
	if t.socketFactory != nil {
		t.socket = t.socketFactory(cfg)
		return
	}
	t.socket = network.NewSocket(cfg)
}

func (t *SmtpTransport) allConfigMap() map[string]any {
	raw := t.Config()
	if raw == nil {
		return defaultSmtpConfig()
	}
	return maps.Clone(raw)
}

func (t *SmtpTransport) timeoutDuration() time.Duration {
	switch v := t.GetConfig("timeout").(type) {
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

func (t *SmtpTransport) connectLocked(ctx context.Context) error {
	t.generateSocketLocked()
	if err := t.socket.Connect(ctx); err != nil {
		return fmt.Errorf("%w: Unable to connect to SMTP server: %w", ErrSMTP, err)
	}
	if _, err := t.smtpSendLocked(ctx, nil, "220"); err != nil {
		return err
	}

	host := "localhost"
	if clientVal := t.GetConfig("client"); clientVal != nil {
		clientStr, _ := clientVal.(string)
		if clientStr == "" {
			return fmt.Errorf("%w: cannot use an empty client name", ErrSMTP)
		}
		host = clientStr
	} else if httpHost := os.Getenv("HTTP_HOST"); httpHost != "" {
		host, _, _ = strings.Cut(httpHost, ":")
	}

	useTLS, _ := t.GetConfig("tls").(bool)
	ehloErr := func() error {
		if _, err := t.smtpSendLocked(ctx, strPtr("EHLO "+host), "250"); err != nil {
			return err
		}
		if useTLS {
			if _, err := t.smtpSendLocked(ctx, strPtr("STARTTLS"), "220"); err != nil {
				return err
			}
			if err := t.socket.EnableCrypto(ctx, "tls", "client"); err != nil {
				return fmt.Errorf("%w: %w", ErrSMTP, err)
			}
			if _, err := t.smtpSendLocked(ctx, strPtr("EHLO "+host), "250"); err != nil {
				return err
			}
		}
		return nil
	}()
	if ehloErr != nil {
		if useTLS {
			return fmt.Errorf("SMTP server did not accept the connection or trying to connect to non TLS SMTP server using TLS.: %w", ehloErr)
		}
		if _, heloErr := t.smtpSendLocked(ctx, strPtr("HELO "+host), "250"); heloErr != nil {
			return fmt.Errorf("SMTP server did not accept the connection.: %w", heloErr)
		}
	}

	return t.parseAuthTypeLocked()
}

func (t *SmtpTransport) parseAuthTypeLocked() error {
	if rawAuth := t.GetConfig("authType"); rawAuth != nil {
		authType, _ := rawAuth.(string)
		if !slices.Contains(SupportedAuthTypes, authType) {
			return fmt.Errorf("%w: Unsupported auth type. Available types are: %s", ErrAuth, strings.Join(SupportedAuthTypes, ", "))
		}
		t.authType = authType
		return nil
	}

	user, hasUser := t.GetConfig("username").(string)
	pass, hasPass := t.GetConfig("password").(string)
	if !hasUser || !hasPass || (user == "" && pass == "") {
		return nil
	}

	authLine := ""
	for _, line := range t.lastResponse {
		if line.Message == nil {
			continue
		}
		if *line.Message == "" || strings.HasPrefix(*line.Message, "AUTH ") {
			authLine = *line.Message
			break
		}
	}
	if authLine == "" {
		return nil
	}

	for _, typ := range SupportedAuthTypes {
		if strings.Contains(authLine, typ) {
			t.authType = typ
			return nil
		}
	}

	return fmt.Errorf("%w: Unsupported auth type: %s", ErrAuth, authLine[5:])
}

func (t *SmtpTransport) authLocked(ctx context.Context) error {
	user, hasUser := t.GetConfig("username").(string)
	pass, hasPass := t.GetConfig("password").(string)
	if !hasUser || !hasPass {
		return nil
	}

	switch t.authType {
	case AuthPlain:
		_, err := t.authPlainLocked(ctx, user, pass)
		return err
	case AuthLogin:
		return t.authLoginLocked(ctx, user, pass)
	case AuthXoauth2:
		return t.authXoauth2Locked(ctx, user, pass)
	default:
		replyCode, err := t.authPlainLocked(ctx, user, pass)
		if err != nil {
			return err
		}
		if replyCode == "235" {
			return nil
		}
		return t.authLoginLocked(ctx, user, pass)
	}
}

func (t *SmtpTransport) authPlainLocked(ctx context.Context, username, password string) (string, error) {
	encoded := base64.StdEncoding.EncodeToString([]byte("\x00" + username + "\x00" + password))
	return t.smtpSendLocked(ctx, strPtr("AUTH PLAIN "+encoded), "235|504|534|535")
}

func (t *SmtpTransport) authLoginLocked(ctx context.Context, username, password string) error {
	replyCode, err := t.smtpSendLocked(ctx, strPtr("AUTH LOGIN"), "334|500|502|504")
	if err != nil {
		return err
	}
	switch replyCode {
	case "334":
		if _, err := t.smtpSendLocked(ctx, strPtr(base64.StdEncoding.EncodeToString([]byte(username))), "334"); err != nil {
			return fmt.Errorf("SMTP server did not accept the username.: %w", err)
		}
		if _, err := t.smtpSendLocked(ctx, strPtr(base64.StdEncoding.EncodeToString([]byte(password))), "235"); err != nil {
			return fmt.Errorf("SMTP server did not accept the password.: %w", err)
		}
		return nil
	case "504":
		return fmt.Errorf("%w: SMTP authentication method not allowed, check if SMTP server requires TLS", ErrSMTP)
	default:
		return fmt.Errorf("%w: AUTH command not recognized or not implemented, SMTP server may not require authentication", ErrSMTP)
	}
}

func (t *SmtpTransport) authXoauth2Locked(ctx context.Context, username, token string) error {
	authStr := base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("user=%s\x01auth=Bearer %s\x01\x01", username, token)))
	_, err := t.smtpSendLocked(ctx, strPtr("AUTH XOAUTH2 "+authStr), "235")
	return err
}

func prepareFromAddress(message *Message) string {
	if len(message.returnPath) > 0 {
		return message.returnPath[0].Email
	}
	if len(message.from) > 0 {
		return message.from[0].Email
	}
	return ""
}

func prepareRecipientAddresses(message *Message) []string {
	out := make([]string, 0, len(message.to)+len(message.cc)+len(message.bcc))
	for _, a := range message.to {
		out = append(out, a.Email)
	}
	for _, a := range message.cc {
		out = append(out, a.Email)
	}
	for _, a := range message.bcc {
		out = append(out, a.Email)
	}
	return out
}

func prepareSmtpMessage(message *Message) string {
	lines := message.GetBody()
	out := make([]string, len(lines))
	for i, line := range lines {
		if strings.HasPrefix(line, ".") {
			out[i] = "." + line
		} else {
			out[i] = line
		}
	}
	return strings.Join(out, "\r\n")
}

func (t *SmtpTransport) sendRcptLocked(ctx context.Context, message *Message) error {
	from := prepareFromAddress(message)
	if _, err := t.smtpSendLocked(ctx, strPtr("MAIL FROM:<"+from+">"), "250"); err != nil {
		return err
	}
	for _, rcpt := range prepareRecipientAddresses(message) {
		if _, err := t.smtpSendLocked(ctx, strPtr("RCPT TO:<"+rcpt+">"), "250"); err != nil {
			return err
		}
	}
	return nil
}

func (t *SmtpTransport) sendDataLocked(ctx context.Context, message *Message) error {
	if _, err := t.smtpSendLocked(ctx, strPtr("DATA"), "354"); err != nil {
		return err
	}
	headers := message.GetHeadersString(
		[]string{
			"from",
			"sender",
			"replyTo",
			"readReceipt",
			"to",
			"cc",
			"subject",
			"returnPath",
		},
		"\r\n",
		stripCRLF,
	)
	body := prepareSmtpMessage(message)
	if _, err := t.smtpSendLocked(ctx, strPtr(headers+"\r\n\r\n"+body+"\r\n\r\n\r\n."), "250"); err != nil {
		return err
	}
	t.content = SendResult{Headers: headers, Message: body}
	return nil
}

func (t *SmtpTransport) disconnectLocked(ctx context.Context) error {
	_, _ = t.smtpSendLocked(ctx, strPtr("QUIT"), "")
	err := t.socket.Disconnect()
	t.authType = ""
	return err
}

func (t *SmtpTransport) abortConnectionLocked() {
	if t.socket != nil {
		_ = t.socket.Disconnect()
	}
	t.authType = ""
}

func (t *SmtpTransport) smtpSendLocked(ctx context.Context, data *string, checkCode string) (string, error) {
	t.lastResponse = nil

	if data != nil {
		if _, err := t.socket.Write(ctx, []byte(*data+"\r\n")); err != nil {
			return "", fmt.Errorf("%w: %w", ErrSMTP, err)
		}
	}

	if checkCode == "" {
		return "", nil
	}

	codeRe, err := regexp.Compile(`^(` + checkCode + `)(.)`)
	if err != nil {
		return "", fmt.Errorf("%w: invalid response check %q: %w", ErrSMTP, checkCode, err)
	}

	timeout := t.timeoutDuration()

	for {
		var resp strings.Builder
		deadline := time.Now().Add(timeout)
		for !strings.HasSuffix(resp.String(), "\r\n") && time.Now().Before(deadline) {
			chunk, readErr := t.socket.Read(ctx, 1024)
			if readErr != nil {
				return "", fmt.Errorf("%w: %w", ErrSMTP, readErr)
			}
			if len(chunk) == 0 {
				break
			}
			resp.Write(chunk)
		}

		raw := resp.String()
		if !strings.HasSuffix(raw, "\r\n") {
			if raw != "" {
				return "", fmt.Errorf("%w: %s", ErrSMTP, raw)
			}
			return "", fmt.Errorf("%w: SMTP timeout", ErrSMTP)
		}

		trimmed := strings.TrimSuffix(raw, "\r\n")
		lines := strings.Split(trimmed, "\r\n")
		lastLine := lines[len(lines)-1]

		t.bufferResponseLinesLocked(lines)

		if m := codeRe.FindStringSubmatch(lastLine); m != nil {
			if m[2] == "-" {
				continue
			}
			return m[1], nil
		}
		return "", fmt.Errorf("%w: SMTP Error: %s", ErrSMTP, lastLine)
	}
}

// MarshalJSON serializes SmtpTransport's configuration while omitting any active
// socket connection (CakePHP's SmtpTransport::__serialize).
func (t *SmtpTransport) MarshalJSON() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	cfg := t.allConfigMap()
	if pw, ok := cfg["password"].(string); ok && pw != "" {
		cfg["password"] = "[REDACTED]"
	}
	return json.Marshal(cfg)
}

// UnmarshalJSON restores SmtpTransport configuration with no active socket
// connection (CakePHP's SmtpTransport::__unserialize).
func (t *SmtpTransport) UnmarshalJSON(data []byte) error {
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.BaseTransport = NewBaseTransport(defaultSmtpConfig(), cfg)
	t.socket = nil
	t.customSocket = false
	t.authType = ""
	t.lastResponse = nil
	t.content = SendResult{}
	return nil
}

func strPtr(s string) *string { return &s }

// Ensure *network.Socket satisfies Socket at compile time.
var _ Socket = (*network.Socket)(nil)

package mailer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultResendBaseURL is the default base URL for ResendTransport.
	DefaultResendBaseURL = "https://api.resend.com"
	// DefaultResendEndpoint is the default endpoint URL for ResendTransport.
	DefaultResendEndpoint = "https://api.resend.com/emails"

	// DefaultSendGridBaseURL is the default base URL for SendGridTransport.
	DefaultSendGridBaseURL = "https://api.sendgrid.com"
	// DefaultSendGridEndpoint is the default endpoint URL for SendGridTransport.
	DefaultSendGridEndpoint = "https://api.sendgrid.com/v3/mail/send"

	// DefaultPostmarkBaseURL is the default base URL for PostmarkTransport.
	DefaultPostmarkBaseURL = "https://api.postmarkapp.com"
	// DefaultPostmarkEndpoint is the default endpoint URL for PostmarkTransport.
	DefaultPostmarkEndpoint = "https://api.postmarkapp.com/email"

	// DefaultHTTPTimeout is the default timeout applied when an HTTP transport
	// creates its own *http.Client.
	DefaultHTTPTimeout = 30 * time.Second

	defaultResendPath    = "/emails"
	defaultSendGridPath  = "/v3/mail/send"
	defaultPostmarkPath  = "/email"
	maxHTTPResponseBytes = 1 << 20 // 1 MiB
)

var defaultSharedHTTPClient = &http.Client{Timeout: DefaultHTTPTimeout}

// ResendTransport delivers emails over the Resend HTTP API
// (POST https://api.resend.com/emails with Authorization: Bearer <apiKey>).
type ResendTransport struct {
	*BaseTransport
	APIKey     string `json:"-"`
	BaseURL    string
	HTTPClient *http.Client `json:"-"`
}

// NewResendTransport constructs a ResendTransport configured from optional config maps
// (supporting "apiKey", "baseUrl", "timeout", "httpClient", or parsed DSN keys).
func NewResendTransport(config ...map[string]any) *ResendTransport {
	normCfg, apiKey, baseURL, client := parseHTTPTransportConfig(DefaultResendEndpoint, "api.resend.com", config...)
	return &ResendTransport{
		BaseTransport: NewBaseTransport(map[string]any{
			"baseUrl": DefaultResendEndpoint,
			"timeout": DefaultHTTPTimeout,
		}, normCfg),
		APIKey:     apiKey,
		BaseURL:    baseURL,
		HTTPClient: client,
	}
}

// Send delivers message through the Resend HTTP API.
func (t *ResendTransport) Send(ctx context.Context, message *Message) (SendResult, error) {
	if err := checkHTTPPreconditions(ctx, t.BaseTransport, message); err != nil {
		return SendResult{}, err
	}

	payload, err := buildResendPayload(message)
	if err != nil {
		return SendResult{}, err
	}

	res, respBody, _, err := executeHTTPJSON(ctx, httpSendSpec{
		provider:       "resend",
		defaultBaseURL: DefaultResendBaseURL,
		defaultPath:    defaultResendPath,
		authHeader:     "Authorization",
		authPrefix:     "Bearer ",
		apiKey:         t.APIKey,
		baseURL:        t.BaseURL,
		client:         t.HTTPClient,
		base:           t.BaseTransport,
	}, message, payload)
	if err != nil {
		return SendResult{}, err
	}

	var parsed struct {
		ID string `json:"id"`
	}
	if len(respBody) > 0 && json.Unmarshal(respBody, &parsed) == nil && parsed.ID != "" {
		res.Extra["id"] = parsed.ID
	}
	return res, nil
}

// SendContext delivers message through the Resend HTTP API using ctx.
func (t *ResendTransport) SendContext(ctx context.Context, message *Message) (SendResult, error) {
	return t.Send(ctx, message)
}

// SendGridTransport delivers emails over the SendGrid v3 Mail Send HTTP API
// (POST https://api.sendgrid.com/v3/mail/send with Authorization: Bearer <apiKey>).
type SendGridTransport struct {
	*BaseTransport
	APIKey     string `json:"-"`
	BaseURL    string
	HTTPClient *http.Client `json:"-"`
}

// NewSendGridTransport constructs a SendGridTransport configured from optional config maps
// (supporting "apiKey", "baseUrl", "timeout", "httpClient", or parsed DSN keys).
func NewSendGridTransport(config ...map[string]any) *SendGridTransport {
	normCfg, apiKey, baseURL, client := parseHTTPTransportConfig(DefaultSendGridEndpoint, "api.sendgrid.com", config...)
	return &SendGridTransport{
		BaseTransport: NewBaseTransport(map[string]any{
			"baseUrl": DefaultSendGridEndpoint,
			"timeout": DefaultHTTPTimeout,
		}, normCfg),
		APIKey:     apiKey,
		BaseURL:    baseURL,
		HTTPClient: client,
	}
}

// Send delivers message through the SendGrid v3 Mail Send HTTP API.
func (t *SendGridTransport) Send(ctx context.Context, message *Message) (SendResult, error) {
	if err := checkHTTPPreconditions(ctx, t.BaseTransport, message); err != nil {
		return SendResult{}, err
	}

	payload, err := buildSendGridPayload(message)
	if err != nil {
		return SendResult{}, err
	}

	res, _, respHeaders, err := executeHTTPJSON(ctx, httpSendSpec{
		provider:       "sendgrid",
		defaultBaseURL: DefaultSendGridBaseURL,
		defaultPath:    defaultSendGridPath,
		authHeader:     "Authorization",
		authPrefix:     "Bearer ",
		apiKey:         t.APIKey,
		baseURL:        t.BaseURL,
		client:         t.HTTPClient,
		base:           t.BaseTransport,
	}, message, payload)
	if err != nil {
		return SendResult{}, err
	}

	if msgID := respHeaders.Get("X-Message-Id"); msgID != "" {
		res.Extra["messageId"] = msgID
	}
	return res, nil
}

// SendContext delivers message through the SendGrid HTTP API using ctx.
func (t *SendGridTransport) SendContext(ctx context.Context, message *Message) (SendResult, error) {
	return t.Send(ctx, message)
}

// PostmarkTransport delivers emails over the Postmark Email HTTP API
// (POST https://api.postmarkapp.com/email with X-Postmark-Server-Token: <apiKey>).
type PostmarkTransport struct {
	*BaseTransport
	APIKey     string `json:"-"`
	BaseURL    string
	HTTPClient *http.Client `json:"-"`
}

// NewPostmarkTransport constructs a PostmarkTransport configured from optional config maps
// (supporting "apiKey", "baseUrl", "timeout", "httpClient", or parsed DSN keys).
func NewPostmarkTransport(config ...map[string]any) *PostmarkTransport {
	normCfg, apiKey, baseURL, client := parseHTTPTransportConfig(DefaultPostmarkEndpoint, "api.postmarkapp.com", config...)
	return &PostmarkTransport{
		BaseTransport: NewBaseTransport(map[string]any{
			"baseUrl": DefaultPostmarkEndpoint,
			"timeout": DefaultHTTPTimeout,
		}, normCfg),
		APIKey:     apiKey,
		BaseURL:    baseURL,
		HTTPClient: client,
	}
}

// Send delivers message through the Postmark Email HTTP API.
func (t *PostmarkTransport) Send(ctx context.Context, message *Message) (SendResult, error) {
	if err := checkHTTPPreconditions(ctx, t.BaseTransport, message); err != nil {
		return SendResult{}, err
	}

	payload, err := buildPostmarkPayload(message)
	if err != nil {
		return SendResult{}, err
	}

	res, respBody, _, err := executeHTTPJSON(ctx, httpSendSpec{
		provider:       "postmark",
		defaultBaseURL: DefaultPostmarkBaseURL,
		defaultPath:    defaultPostmarkPath,
		authHeader:     "X-Postmark-Server-Token",
		authPrefix:     "",
		apiKey:         t.APIKey,
		baseURL:        t.BaseURL,
		client:         t.HTTPClient,
		base:           t.BaseTransport,
	}, message, payload)
	if err != nil {
		return SendResult{}, err
	}

	var parsed struct {
		MessageID string `json:"MessageID"`
	}
	if len(respBody) > 0 && json.Unmarshal(respBody, &parsed) == nil && parsed.MessageID != "" {
		res.Extra["messageId"] = parsed.MessageID
	}
	return res, nil
}

// SendContext delivers message through the Postmark HTTP API using ctx.
func (t *PostmarkTransport) SendContext(ctx context.Context, message *Message) (SendResult, error) {
	return t.Send(ctx, message)
}

// --- Shared HTTP execution and config resolution ---

type httpSendSpec struct {
	provider       string
	defaultBaseURL string
	defaultPath    string
	authHeader     string
	authPrefix     string
	apiKey         string
	baseURL        string
	client         *http.Client
	base           *BaseTransport
}

func checkHTTPPreconditions(ctx context.Context, base *BaseTransport, message *Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if base != nil {
		return base.CheckRecipient(message)
	}
	return (*BaseTransport)(nil).CheckRecipient(message)
}

func executeHTTPJSON(ctx context.Context, spec httpSendSpec, message *Message, payload any) (SendResult, []byte, http.Header, error) {
	apiKey := spec.apiKey
	if apiKey == "" && spec.base != nil {
		apiKey = firstConfigString(spec.base.Config(), "apiKey", "APIKey", "api_key", "token", "serverToken")
	}

	baseURL := spec.baseURL
	if baseURL == "" && spec.base != nil {
		baseURL = firstConfigString(spec.base.Config(), "endpoint", "baseUrl", "baseURL", "BaseURL", "base_url")
	}

	if apiKey == "" && baseURL == "" {
		return SendResult{}, nil, nil, fmt.Errorf("%w: %s API key is required", ErrTransportConfig, spec.provider)
	}

	endpoint := resolveHTTPEndpoint(baseURL, spec.defaultBaseURL, spec.defaultPath)

	rawJSON, err := json.Marshal(payload)
	if err != nil {
		return SendResult{}, nil, nil, fmt.Errorf("mailer: %s failed to encode JSON payload: %w", spec.provider, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawJSON))
	if err != nil {
		return SendResult{}, nil, nil, fmt.Errorf("%w: %s invalid endpoint %q: %w", ErrTransportConfig, spec.provider, endpoint, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if apiKey != "" {
		req.Header.Set(spec.authHeader, spec.authPrefix+apiKey)
	}

	client := spec.client
	if client == nil && spec.base != nil {
		client = firstConfigHTTPClient(spec.base.Config())
	}
	if client == nil {
		client = defaultSharedHTTPClient
	}

	resp, err := client.Do(req)
	if err != nil {
		return SendResult{}, nil, nil, fmt.Errorf("mailer: %s request failed: %w", spec.provider, err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPResponseBytes))
	if err != nil {
		return SendResult{}, nil, nil, fmt.Errorf("mailer: %s failed reading response: %w", spec.provider, err)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return SendResult{}, nil, nil, &HTTPTransportError{
			Provider:   spec.provider,
			StatusCode: resp.StatusCode,
			Body:       strings.TrimSpace(string(respBody)),
		}
	}

	headers := message.GetHeadersString(
		[]string{"from", "sender", "replyTo", "to", "cc", "bcc", "subject"},
		"\r\n",
		nil,
	)
	extra := map[string]any{
		"provider":   spec.provider,
		"statusCode": resp.StatusCode,
	}
	if trimmed := strings.TrimSpace(string(respBody)); trimmed != "" {
		extra["response"] = trimmed
	}

	return SendResult{
		Headers: headers,
		Message: message.GetBodyString("\r\n"),
		Extra:   extra,
	}, respBody, resp.Header, nil
}

func resolveHTTPEndpoint(baseURL, defaultBaseURL, defaultPath string) string {
	if baseURL == "" {
		return defaultBaseURL + defaultPath
	}
	u, err := url.Parse(baseURL)
	if err == nil && (u.Path == "" || u.Path == "/") {
		u.Path = defaultPath
		return u.String()
	}
	return baseURL
}

func parseHTTPTransportConfig(defaultEndpoint, defaultHost string, config ...map[string]any) (map[string]any, string, string, *http.Client) {
	var cfg map[string]any
	if len(config) > 0 && config[0] != nil {
		cfg = maps.Clone(config[0])
	} else {
		cfg = map[string]any{}
	}

	apiKey := firstConfigString(cfg, "apiKey", "APIKey", "api_key", "token", "serverToken", "password", "username")
	baseURL := firstConfigString(cfg, "endpoint", "baseUrl", "baseURL", "BaseURL", "base_url")

	host, _ := cfg["host"].(string)
	port := intFromAny(cfg["port"])
	path, _ := cfg["path"].(string)
	scheme, _ := cfg["scheme"].(string)

	// Handle shorthand DSNs like "resend://<apiKey>" where ParseDSN maps the token to "host".
	if apiKey == "" && baseURL == "" && scheme != "" && host != "" && port == 0 && path == "" &&
		!strings.EqualFold(host, defaultHost) && !strings.EqualFold(host, "localhost") && net.ParseIP(host) == nil {
		apiKey = host
		host = ""
	}

	if baseURL == "" && host != "" {
		urlScheme := "https"
		if tlsVal, hasTLS := cfg["tls"]; hasTLS {
			if b, ok := tlsVal.(bool); ok && !b {
				urlScheme = "http"
			}
		}
		if strings.EqualFold(host, defaultHost) && port == 0 && path == "" && urlScheme == "https" {
			baseURL = defaultEndpoint
		} else {
			baseURL = urlScheme + "://" + host
			if port > 0 {
				baseURL += ":" + strconv.Itoa(port)
			}
			if path != "" {
				baseURL += path
			}
		}
	}

	if baseURL == "" {
		baseURL = defaultEndpoint
	}

	client := firstConfigHTTPClient(cfg)
	timeout := parseTimeoutDuration(cfg["timeout"], DefaultHTTPTimeout)
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}

	if apiKey != "" {
		cfg["apiKey"] = apiKey
	}
	cfg["baseUrl"] = baseURL
	cfg["timeout"] = timeout

	return cfg, apiKey, baseURL, client
}

func firstConfigString(cfg map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := cfg[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func firstConfigHTTPClient(cfg map[string]any) *http.Client {
	for _, k := range []string{"httpClient", "HTTPClient", "http_client"} {
		if c, ok := cfg[k].(*http.Client); ok && c != nil {
			return c
		}
	}
	return nil
}

func intFromAny(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	default:
		return 0
	}
}

func parseTimeoutDuration(v any, fallback time.Duration) time.Duration {
	switch x := v.(type) {
	case time.Duration:
		if x > 0 {
			return x
		}
	case int:
		if x > 0 {
			return time.Duration(x) * time.Second
		}
	case int64:
		if x > 0 {
			return time.Duration(x) * time.Second
		}
	case float64:
		if x > 0 {
			return time.Duration(x * float64(time.Second))
		}
	case string:
		x = strings.TrimSpace(x)
		if x != "" {
			if d, err := time.ParseDuration(x); err == nil && d > 0 {
				return d
			}
			if sec, err := strconv.ParseFloat(x, 64); err == nil && sec > 0 {
				return time.Duration(sec * float64(time.Second))
			}
		}
	}
	return fallback
}

// --- Message-to-JSON mapping helpers ---

func formatAddressRFC5322(a Address) string {
	email := stripCRLF(a.Email)
	name := stripCRLF(a.Name)
	if name == "" || name == email {
		return email
	}
	if strings.ContainsAny(name, `",<>():;\[]@`) {
		escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name)
		return fmt.Sprintf(`"%s" <%s>`, escaped, email)
	}
	return fmt.Sprintf("%s <%s>", name, email)
}

func formatAddressListRFC5322(addrs []Address) []string {
	if len(addrs) == 0 {
		return nil
	}
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, formatAddressRFC5322(a))
	}
	return out
}

func extractBodiesUTF8(message *Message) (textBody, htmlBody string, err error) {
	textBody = message.GetBodyText()
	htmlBody = message.GetBodyHtml()
	cs := message.GetCharset()
	if !isUTF8Charset(cs) {
		if textBody != "" {
			textBody, err = convertCharset(textBody, cs, "UTF-8")
			if err != nil {
				return "", "", err
			}
		}
		if htmlBody != "" {
			htmlBody, err = convertCharset(htmlBody, cs, "UTF-8")
			if err != nil {
				return "", "", err
			}
		}
	}
	return textBody, htmlBody, nil
}

func extractCustomHeaders(message *Message) []Header {
	var out []Header
	seen := make(map[string]bool, len(message.headerOrder))
	for _, k := range message.headerOrder {
		rawVals := message.headers[k]
		var cleaned []string
		for _, v := range rawVals {
			s := stripCRLF(message.DecodeForHeader(v))
			if s != "" {
				cleaned = append(cleaned, s)
			}
		}
		if len(cleaned) > 0 {
			seen[strings.ToLower(k)] = true
			out = append(out, Header{Key: k, Values: []string{strings.Join(cleaned, ", ")}})
		}
	}
	if message.priority != nil && *message.priority != 0 && !seen["x-priority"] {
		out = append(out, Header{Key: "X-Priority", Values: []string{strconv.Itoa(*message.priority)}})
	}
	return out
}

func customHeadersMap(headers []Header) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for _, h := range headers {
		if len(h.Values) > 0 {
			out[h.Key] = h.Values[0]
		}
	}
	return out
}

func readAttachmentCleanBase64(att Attachment) (string, error) {
	var raw []byte
	switch {
	case att.Uploaded != nil:
		rc, err := att.Uploaded.Open()
		if err != nil {
			return "", fmt.Errorf("mailer: failed to open uploaded attachment %q: %w", att.Name, err)
		}
		defer func() { _ = rc.Close() }()
		raw, err = io.ReadAll(rc)
		if err != nil {
			return "", fmt.Errorf("mailer: failed to read uploaded attachment %q: %w", att.Name, err)
		}
		return base64.StdEncoding.EncodeToString(raw), nil
	case att.File != "":
		var err error
		raw, err = os.ReadFile(att.File)
		if err != nil {
			return "", fmt.Errorf("mailer: failed to read attachment %q: %w", att.File, err)
		}
		return base64.StdEncoding.EncodeToString(raw), nil
	case att.RawData != nil:
		return base64.StdEncoding.EncodeToString(att.RawData), nil
	case att.Data != "":
		return strings.NewReplacer("\r", "", "\n", "").Replace(att.Data), nil
	default:
		return "", fmt.Errorf("%w: attachment %q has no content source", ErrInvalidArgument, att.Name)
	}
}

func attachmentFilename(att Attachment) string {
	if att.Name != "" {
		return stripCRLF(att.Name)
	}
	if att.Uploaded != nil && att.Uploaded.ClientFilename() != "" {
		return stripCRLF(att.Uploaded.ClientFilename())
	}
	if att.File != "" {
		return stripCRLF(filepath.Base(att.File))
	}
	return "attachment"
}

// --- Provider payload builders ---

type resendAttachment struct {
	Filename    string `json:"filename"`
	Content     string `json:"content"`
	ContentType string `json:"content_type,omitempty"`
	ContentID   string `json:"content_id,omitempty"`
}

type resendRequest struct {
	From        string             `json:"from,omitempty"`
	To          []string           `json:"to,omitempty"`
	Cc          []string           `json:"cc,omitempty"`
	Bcc         []string           `json:"bcc,omitempty"`
	ReplyTo     []string           `json:"reply_to,omitempty"`
	Subject     string             `json:"subject,omitempty"`
	Text        string             `json:"text,omitempty"`
	HTML        string             `json:"html,omitempty"`
	Headers     map[string]string  `json:"headers,omitempty"`
	Attachments []resendAttachment `json:"attachments,omitempty"`
}

func buildResendPayload(message *Message) (*resendRequest, error) {
	textBody, htmlBody, err := extractBodiesUTF8(message)
	if err != nil {
		return nil, err
	}

	req := &resendRequest{
		To:      formatAddressListRFC5322(message.OrderedTo()),
		Cc:      formatAddressListRFC5322(message.OrderedCc()),
		Bcc:     formatAddressListRFC5322(message.OrderedBcc()),
		ReplyTo: formatAddressListRFC5322(message.OrderedReplyTo()),
		Subject: stripCRLF(message.GetOriginalSubject()),
		Text:    textBody,
		HTML:    htmlBody,
		Headers: customHeadersMap(extractCustomHeaders(message)),
	}
	if from := message.OrderedFrom(); len(from) > 0 {
		req.From = formatAddressRFC5322(from[0])
	}

	for _, att := range message.OrderedAttachments() {
		b64, err := readAttachmentCleanBase64(att)
		if err != nil {
			return nil, err
		}
		req.Attachments = append(req.Attachments, resendAttachment{
			Filename:    attachmentFilename(att),
			Content:     b64,
			ContentType: stripCRLF(att.Mimetype),
			ContentID:   stripCRLF(att.ContentID),
		})
	}
	return req, nil
}

type sendGridAddress struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

type sendGridPersonalization struct {
	To  []sendGridAddress `json:"to,omitempty"`
	Cc  []sendGridAddress `json:"cc,omitempty"`
	Bcc []sendGridAddress `json:"bcc,omitempty"`
}

type sendGridContent struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type sendGridAttachment struct {
	Content     string `json:"content"`
	Type        string `json:"type,omitempty"`
	Filename    string `json:"filename"`
	Disposition string `json:"disposition,omitempty"`
	ContentID   string `json:"content_id,omitempty"`
}

type sendGridRequest struct {
	Personalizations []sendGridPersonalization `json:"personalizations"`
	From             *sendGridAddress          `json:"from,omitempty"`
	ReplyTo          *sendGridAddress          `json:"reply_to,omitempty"`
	ReplyToList      []sendGridAddress         `json:"reply_to_list,omitempty"`
	Subject          string                    `json:"subject,omitempty"`
	Content          []sendGridContent         `json:"content,omitempty"`
	Headers          map[string]string         `json:"headers,omitempty"`
	Attachments      []sendGridAttachment      `json:"attachments,omitempty"`
}

func toSendGridAddress(a Address) sendGridAddress {
	email := stripCRLF(a.Email)
	name := stripCRLF(a.Name)
	if name == email {
		name = ""
	}
	return sendGridAddress{Email: email, Name: name}
}

func toSendGridAddresses(addrs []Address) []sendGridAddress {
	if len(addrs) == 0 {
		return nil
	}
	out := make([]sendGridAddress, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, toSendGridAddress(a))
	}
	return out
}

func buildSendGridPayload(message *Message) (*sendGridRequest, error) {
	textBody, htmlBody, err := extractBodiesUTF8(message)
	if err != nil {
		return nil, err
	}

	req := &sendGridRequest{
		Personalizations: []sendGridPersonalization{{
			To:  toSendGridAddresses(message.OrderedTo()),
			Cc:  toSendGridAddresses(message.OrderedCc()),
			Bcc: toSendGridAddresses(message.OrderedBcc()),
		}},
		Subject: stripCRLF(message.GetOriginalSubject()),
		Headers: customHeadersMap(extractCustomHeaders(message)),
	}
	if from := message.OrderedFrom(); len(from) > 0 {
		f := toSendGridAddress(from[0])
		req.From = &f
	}
	if replyTo := toSendGridAddresses(message.OrderedReplyTo()); len(replyTo) == 1 {
		req.ReplyTo = &replyTo[0]
	} else if len(replyTo) > 1 {
		req.ReplyToList = replyTo
	}

	// SendGrid v3 requires text/plain before text/html in content.
	if textBody != "" {
		req.Content = append(req.Content, sendGridContent{Type: "text/plain", Value: textBody})
	}
	if htmlBody != "" {
		req.Content = append(req.Content, sendGridContent{Type: "text/html", Value: htmlBody})
	}

	for _, att := range message.OrderedAttachments() {
		b64, err := readAttachmentCleanBase64(att)
		if err != nil {
			return nil, err
		}
		disp := "attachment"
		if att.ContentID != "" {
			disp = "inline"
		} else if att.ContentDisposition != nil && !*att.ContentDisposition {
			disp = ""
		}
		req.Attachments = append(req.Attachments, sendGridAttachment{
			Content:     b64,
			Type:        stripCRLF(att.Mimetype),
			Filename:    attachmentFilename(att),
			Disposition: disp,
			ContentID:   stripCRLF(att.ContentID),
		})
	}
	return req, nil
}

type postmarkHeader struct {
	Name  string `json:"Name"`
	Value string `json:"Value"`
}

type postmarkAttachment struct {
	Name        string `json:"Name"`
	Content     string `json:"Content"`
	ContentType string `json:"ContentType"`
	ContentID   string `json:"ContentID,omitempty"`
}

type postmarkRequest struct {
	From        string               `json:"From,omitempty"`
	To          string               `json:"To,omitempty"`
	Cc          string               `json:"Cc,omitempty"`
	Bcc         string               `json:"Bcc,omitempty"`
	ReplyTo     string               `json:"ReplyTo,omitempty"`
	Subject     string               `json:"Subject,omitempty"`
	TextBody    string               `json:"TextBody,omitempty"`
	HtmlBody    string               `json:"HtmlBody,omitempty"`
	Headers     []postmarkHeader     `json:"Headers,omitempty"`
	Attachments []postmarkAttachment `json:"Attachments,omitempty"`
}

func buildPostmarkPayload(message *Message) (*postmarkRequest, error) {
	textBody, htmlBody, err := extractBodiesUTF8(message)
	if err != nil {
		return nil, err
	}

	req := &postmarkRequest{
		To:       strings.Join(formatAddressListRFC5322(message.OrderedTo()), ", "),
		Cc:       strings.Join(formatAddressListRFC5322(message.OrderedCc()), ", "),
		Bcc:      strings.Join(formatAddressListRFC5322(message.OrderedBcc()), ", "),
		ReplyTo:  strings.Join(formatAddressListRFC5322(message.OrderedReplyTo()), ", "),
		Subject:  stripCRLF(message.GetOriginalSubject()),
		TextBody: textBody,
		HtmlBody: htmlBody,
	}
	if from := message.OrderedFrom(); len(from) > 0 {
		req.From = formatAddressRFC5322(from[0])
	}
	for _, h := range extractCustomHeaders(message) {
		if len(h.Values) > 0 {
			req.Headers = append(req.Headers, postmarkHeader{Name: h.Key, Value: h.Values[0]})
		}
	}
	for _, att := range message.OrderedAttachments() {
		b64, err := readAttachmentCleanBase64(att)
		if err != nil {
			return nil, err
		}
		mt := stripCRLF(att.Mimetype)
		if mt == "" {
			mt = "application/octet-stream"
		}
		req.Attachments = append(req.Attachments, postmarkAttachment{
			Name:        attachmentFilename(att),
			Content:     b64,
			ContentType: mt,
			ContentID:   stripCRLF(att.ContentID),
		})
	}
	return req, nil
}

var (
	_ Transport = (*ResendTransport)(nil)
	_ Transport = (*SendGridTransport)(nil)
	_ Transport = (*PostmarkTransport)(nil)
)

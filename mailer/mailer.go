package mailer

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/view"
)

// ActionFunc defines a reusable mailer action invoked by Mailer.Send.
type ActionFunc func(ctx context.Context, m *Mailer, args ...any) error

// DeliverFunc optionally overrides delivery on a Mailer (useful in custom mailers or tests).
type DeliverFunc func(ctx context.Context, content ...string) (SendResult, error)

// LogConfig configures automatic delivery logging via cakelog.
type LogConfig struct {
	Level slog.Level
	Scope []string
}

var mailerProfiles core.Registry[map[string]any]

// SetConfig registers a named mailer profile configuration (CakePHP's Mailer::setConfig).
// Reconfiguring an existing name returns core.ErrConfigExists.
func SetConfig(name string, config map[string]any) error {
	return mailerProfiles.Set(name, maps.Clone(config))
}

// SetConfigs registers multiple named mailer profile configurations in sorted key order.
func SetConfigs(configs map[string]map[string]any) error {
	cloned := make(map[string]map[string]any, len(configs))
	for k, v := range configs {
		cloned[k] = maps.Clone(v)
	}
	return mailerProfiles.SetAll(cloned)
}

// GetConfig returns a copy of the named mailer profile configuration.
func GetConfig(name string) (map[string]any, bool) {
	cfg, ok := mailerProfiles.Get(name)
	if !ok {
		return nil, false
	}
	return maps.Clone(cfg), true
}

// Drop removes a named mailer profile configuration.
func Drop(name string) bool {
	return mailerProfiles.Drop(name)
}

// Configured returns the sorted list of configured mailer profile names.
func Configured() []string {
	return mailerProfiles.Configured()
}

// ResetConfig removes all configured mailer profiles.
func ResetConfig() {
	for _, name := range Configured() {
		Drop(name)
	}
}

type clonedMailerState struct {
	hasMessage    bool
	message       *Message
	hasRenderer   bool
	renderer      *Renderer
	hasTransport  bool
	transport     Transport
	transportName string
	profile       string
}

// Mailer encapsulates reusable email logic, profile configuration, template
// rendering, delivery logging, and Mailer.beforeSend/afterSend events
// (CakePHP's Cake\Mailer\Mailer).
type Mailer struct {
	event.Dispatcher

	name          string
	message       *Message
	renderer      *Renderer
	transport     Transport
	transportName string
	profile       string
	logConfig     *LogConfig
	actions       map[string]ActionFunc
	deliverFn     DeliverFunc
	cloned        clonedMailerState
}

// New constructs a Mailer. If config is omitted, the "default" profile is
// applied when configured. Otherwise config may be a profile name (string)
// or a configuration map (map[string]any).
func New(config ...any) (*Mailer, error) {
	m := &Mailer{
		name:    "mailer.Mailer",
		message: newDefaultMessage(),
		actions: map[string]ActionFunc{},
	}

	var cfg any
	if len(config) > 0 && config[0] != nil {
		cfg = config[0]
	} else if def, ok := GetConfig("default"); ok {
		cfg = def
	}

	if cfg != nil {
		if _, err := m.SetProfile(cfg); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// SetName sets the mailer name reported in MissingActionError messages.
func (m *Mailer) SetName(name string) *Mailer {
	m.name = name
	return m
}

// RegisterAction registers a named action callable via Send(ctx, action, args, headers).
func (m *Mailer) RegisterAction(name string, fn ActionFunc) *Mailer {
	if m.actions == nil {
		m.actions = map[string]ActionFunc{}
	}
	m.actions[name] = fn
	return m
}

// SetDeliverFunc overrides the delivery step used by Send (nil restores Deliver).
func (m *Mailer) SetDeliverFunc(fn DeliverFunc) *Mailer {
	m.deliverFn = fn
	return m
}

// ImplementedEvents satisfies event.Subscriber with no subscriptions by default.
func (m *Mailer) ImplementedEvents() []event.Binding {
	return nil
}

// ViewBuilder returns the renderer's ViewBuilder.
func (m *Mailer) ViewBuilder() *ViewBuilder {
	return m.GetRenderer().ViewBuilder()
}

// GetRenderer returns the mailer's Renderer, creating one lazily if needed.
func (m *Mailer) GetRenderer() *Renderer {
	if m.renderer == nil {
		m.renderer = NewRenderer()
	}
	return m.renderer
}

// SetRenderer replaces the mailer's Renderer.
func (m *Mailer) SetRenderer(r *Renderer) *Mailer {
	m.renderer = r
	return m
}

// GetMessage returns the underlying Message.
func (m *Mailer) GetMessage() *Message {
	return m.message
}

// SetMessage replaces the underlying Message.
func (m *Mailer) SetMessage(msg *Message) *Mailer {
	m.message = msg
	return m
}

// SetViewVar sets a single view variable on the renderer.
func (m *Mailer) SetViewVar(key string, value any) *Mailer {
	m.GetRenderer().Set(key, value)
	return m
}

// SetViewVars merges view variables into the renderer.
func (m *Mailer) SetViewVars(vars map[string]any) *Mailer {
	m.GetRenderer().SetVars(vars)
	return m
}

// SetTransport sets the transport either by configured transport name (string)
// or directly via a Transport instance.
func (m *Mailer) SetTransport(t any) (*Mailer, error) {
	switch v := t.(type) {
	case string:
		tr, err := GetTransport(v)
		if err != nil {
			return m, err
		}
		m.transport = tr
		m.transportName = v
		return m, nil
	case Transport:
		m.transport = v
		m.transportName = ""
		m.profile = ""
		return m, nil
	default:
		return m, fmt.Errorf("%w: transport must be a name or Transport instance, got %T", ErrInvalidArgument, t)
	}
}

// GetTransport returns the configured Transport, or ErrMissingTransport when unset.
func (m *Mailer) GetTransport() (Transport, error) {
	if m.transport == nil {
		return nil, ErrMissingTransport
	}
	return m.transport, nil
}

// SetProfile applies a named profile (string) or config map (map[string]any)
// to the Mailer, its Renderer/ViewBuilder, logging settings, and Message.
func (m *Mailer) SetProfile(config any) (*Mailer, error) {
	var cfg map[string]any
	var profileName string
	switch c := config.(type) {
	case string:
		loaded, ok := GetConfig(c)
		if !ok {
			return m, fmt.Errorf("%w: unknown email configuration `%s`", ErrInvalidArgument, c)
		}
		cfg = loaded
		profileName = c
	case map[string]any:
		cfg = maps.Clone(c)
	default:
		return m, fmt.Errorf("%w: profile must be a name or map[string]any, got %T", ErrInvalidArgument, config)
	}

	m.profile = ""
	if tr, ok := cfg["transport"]; ok && tr != nil {
		if _, err := m.SetTransport(tr); err != nil {
			return m, err
		}
		delete(cfg, "transport")
	}

	if v, ok := cfg["template"]; ok {
		if s, ok := v.(string); ok {
			m.ViewBuilder().SetTemplate(s)
		}
		delete(cfg, "template")
	}
	if v, ok := cfg["layout"]; ok {
		if s, ok := v.(string); ok {
			m.ViewBuilder().SetLayout(s)
		}
		delete(cfg, "layout")
	}
	if v, ok := cfg["theme"]; ok {
		if s, ok := v.(string); ok {
			m.ViewBuilder().SetTheme(s)
		}
		delete(cfg, "theme")
	}
	if v, ok := cfg["helpers"]; ok {
		m.ViewBuilder().SetHelpers(v)
		delete(cfg, "helpers")
	}
	if v, ok := cfg["viewRenderer"]; ok {
		if cls, ok := v.(view.Class); ok {
			m.ViewBuilder().SetClass(cls)
		}
		delete(cfg, "viewRenderer")
	}
	if v, ok := cfg["viewVars"]; ok {
		if vars, ok := v.(map[string]any); ok {
			m.ViewBuilder().SetVars(vars, true)
		}
		delete(cfg, "viewVars")
	}
	if v, ok := cfg["autoLayout"]; ok {
		if b, ok := v.(bool); ok && !b {
			m.ViewBuilder().DisableAutoLayout()
		}
		delete(cfg, "autoLayout")
	}
	if v, ok := cfg["log"]; ok && v != nil {
		if err := m.setLogConfig(v); err != nil {
			return m, err
		}
		delete(cfg, "log")
	}

	if _, err := m.message.SetConfig(cfg); err != nil {
		return m, err
	}
	m.profile = profileName
	return m, nil
}

func (m *Mailer) setLogConfig(logOpt any) error {
	lc := &LogConfig{
		Level: cakelog.LevelDebug,
		Scope: []string{"cake.mailer", "email"},
	}
	switch v := logOpt.(type) {
	case bool:
		if !v {
			m.logConfig = nil
			return nil
		}
	case string:
		lvl, err := cakelog.ParseLevel(v)
		if err != nil {
			return err
		}
		lc.Level = lvl
	case slog.Level:
		lc.Level = v
	case *LogConfig:
		if v == nil {
			m.logConfig = nil
			return nil
		}
		cp := *v
		cp.Scope = slices.Clone(v.Scope)
		m.logConfig = &cp
		return nil
	case map[string]any:
		if rawLvl, ok := v["level"]; ok && rawLvl != nil {
			switch lv := rawLvl.(type) {
			case string:
				lvl, err := cakelog.ParseLevel(lv)
				if err != nil {
					return err
				}
				lc.Level = lvl
			case slog.Level:
				lc.Level = lv
			}
		}
		if rawScope, ok := v["scope"]; ok && rawScope != nil {
			switch sv := rawScope.(type) {
			case string:
				lc.Scope = []string{sv}
			case []string:
				lc.Scope = slices.Clone(sv)
			}
		}
	default:
		return fmt.Errorf("%w: unsupported log config %T", ErrInvalidArgument, logOpt)
	}
	m.logConfig = lc
	return nil
}

// Render renders content (if any) using the Renderer and sets the Message body.
func (m *Mailer) Render(ctx context.Context, content ...string) (*Mailer, error) {
	body := ""
	if len(content) > 0 {
		body = content[0]
	}
	rendered, err := m.GetRenderer().Render(ctx, body, m.message.GetBodyTypes())
	if err != nil {
		return m, err
	}
	if _, err := m.message.SetBody(rendered); err != nil {
		return m, err
	}
	return m, nil
}

// Deliver renders content, dispatches Mailer.beforeSend, sends through the
// configured transport, logs delivery if configured, and dispatches Mailer.afterSend.
func (m *Mailer) Deliver(ctx context.Context, content ...string) (SendResult, error) {
	if _, err := m.Render(ctx, content...); err != nil {
		return SendResult{}, err
	}

	transport, err := m.GetTransport()
	if err != nil {
		return SendResult{}, err
	}

	beforeEv, err := m.DispatchEvent(ctx, EventBeforeSend, map[string]any{
		"message":   m.message,
		"mailer":    m,
		"transport": transport,
	}, m)
	if err != nil {
		return SendResult{}, err
	}
	if beforeEv.IsStopped() {
		if res, ok := beforeEv.Result().(SendResult); ok {
			return res, nil
		}
		return SendResult{}, nil
	}

	result, err := transport.Send(ctx, m.message)
	if err != nil {
		return SendResult{}, err
	}

	m.logDelivery(ctx, result)

	if _, err := m.DispatchEvent(ctx, EventAfterSend, map[string]any{
		"message":   m.message,
		"mailer":    m,
		"transport": transport,
		"result":    result,
	}, m); err != nil {
		return result, err
	}

	return result, nil
}

// Send delivers the current message when action is empty, or runs the named
// action inside a backup/restore frame and delivers the resulting message.
func (m *Mailer) Send(ctx context.Context, action string, args []any, headers map[string]any) (SendResult, error) {
	if action == "" {
		if m.deliverFn != nil {
			return m.deliverFn(ctx)
		}
		return m.Deliver(ctx)
	}

	fn, ok := m.actions[action]
	if !ok {
		return SendResult{}, &MissingActionError{Mailer: m.name, Action: action}
	}

	m.backup()
	defer m.restore()

	if headers != nil {
		if _, err := m.message.SetHeaders(headers); err != nil {
			return SendResult{}, err
		}
	}
	if m.ViewBuilder().Template() == "" {
		m.ViewBuilder().SetTemplate(action)
	}

	if err := fn(ctx, m, args...); err != nil {
		return SendResult{}, err
	}

	if m.deliverFn != nil {
		return m.deliverFn(ctx)
	}
	return m.Deliver(ctx)
}

func (m *Mailer) backup() {
	m.cloned = clonedMailerState{
		transportName: m.transportName,
		profile:       m.profile,
	}
	if m.message != nil {
		m.cloned.hasMessage = true
		m.cloned.message = m.message.Clone()
	}
	if m.renderer != nil {
		m.cloned.hasRenderer = true
		m.cloned.renderer = m.renderer.Clone()
	}
	if m.transport != nil {
		m.cloned.hasTransport = true
		m.cloned.transport = m.transport
	}
}

func (m *Mailer) restore() {
	if m.cloned.hasMessage {
		m.message = m.cloned.message.Clone()
	} else {
		m.message.Reset()
	}
	if m.cloned.hasRenderer {
		m.renderer = m.cloned.renderer.Clone()
	} else {
		m.renderer = nil
	}
	if m.cloned.hasTransport {
		m.transport = m.cloned.transport
	} else {
		m.transport = nil
	}
	m.transportName = m.cloned.transportName
	m.profile = m.cloned.profile
	m.cloned = clonedMailerState{}
}

// Reset resets the Message, Renderer, transport, and backup state.
func (m *Mailer) Reset() *Mailer {
	m.message.Reset()
	m.GetRenderer().Reset()
	m.transport = nil
	m.transportName = ""
	m.profile = ""
	m.cloned = clonedMailerState{}
	return m
}

func (m *Mailer) logDelivery(ctx context.Context, result SendResult) {
	if m.logConfig == nil {
		return
	}
	msg := "\n" + result.Headers + "\n\n" + result.Message
	_, _ = cakelog.Write(ctx, m.logConfig.Level, msg, cakelog.Scope(m.logConfig.Scope...))
}

// --- Message proxy methods (CakePHP's Mailer::__call forwarding) ---

func (m *Mailer) SetFrom(email string, name ...string) (*Mailer, error) {
	_, err := m.message.SetFrom(email, name...)
	return m, err
}

func (m *Mailer) SetFromAddresses(addrs ...Address) (*Mailer, error) {
	_, err := m.message.SetFromAddresses(addrs...)
	return m, err
}

func (m *Mailer) GetFrom() map[string]string { return m.message.GetFrom() }

func (m *Mailer) SetSender(email string, name ...string) (*Mailer, error) {
	_, err := m.message.SetSender(email, name...)
	return m, err
}

func (m *Mailer) GetSender() map[string]string { return m.message.GetSender() }

func (m *Mailer) SetReplyTo(email string, name ...string) (*Mailer, error) {
	_, err := m.message.SetReplyTo(email, name...)
	return m, err
}

func (m *Mailer) AddReplyTo(email string, name ...string) (*Mailer, error) {
	_, err := m.message.AddReplyTo(email, name...)
	return m, err
}

func (m *Mailer) GetReplyTo() map[string]string { return m.message.GetReplyTo() }

func (m *Mailer) SetReadReceipt(email string, name ...string) (*Mailer, error) {
	_, err := m.message.SetReadReceipt(email, name...)
	return m, err
}

func (m *Mailer) GetReadReceipt() map[string]string { return m.message.GetReadReceipt() }

func (m *Mailer) SetReturnPath(email string, name ...string) (*Mailer, error) {
	_, err := m.message.SetReturnPath(email, name...)
	return m, err
}

func (m *Mailer) GetReturnPath() map[string]string { return m.message.GetReturnPath() }

func (m *Mailer) SetTo(email string, name ...string) (*Mailer, error) {
	_, err := m.message.SetTo(email, name...)
	return m, err
}

func (m *Mailer) SetToAddresses(addrs ...Address) (*Mailer, error) {
	_, err := m.message.SetToAddresses(addrs...)
	return m, err
}

func (m *Mailer) AddTo(email string, name ...string) (*Mailer, error) {
	_, err := m.message.AddTo(email, name...)
	return m, err
}

func (m *Mailer) GetTo() map[string]string { return m.message.GetTo() }

func (m *Mailer) SetCc(email string, name ...string) (*Mailer, error) {
	_, err := m.message.SetCc(email, name...)
	return m, err
}

func (m *Mailer) SetCcAddresses(addrs ...Address) (*Mailer, error) {
	_, err := m.message.SetCcAddresses(addrs...)
	return m, err
}

func (m *Mailer) AddCc(email string, name ...string) (*Mailer, error) {
	_, err := m.message.AddCc(email, name...)
	return m, err
}

func (m *Mailer) GetCc() map[string]string { return m.message.GetCc() }

func (m *Mailer) SetBcc(email string, name ...string) (*Mailer, error) {
	_, err := m.message.SetBcc(email, name...)
	return m, err
}

func (m *Mailer) AddBcc(email string, name ...string) (*Mailer, error) {
	_, err := m.message.AddBcc(email, name...)
	return m, err
}

func (m *Mailer) GetBcc() map[string]string { return m.message.GetBcc() }

func (m *Mailer) SetCharset(charset string) *Mailer {
	m.message.SetCharset(charset)
	return m
}

func (m *Mailer) GetCharset() string { return m.message.GetCharset() }

func (m *Mailer) SetHeaderCharset(charset string) *Mailer {
	m.message.SetHeaderCharset(charset)
	return m
}

func (m *Mailer) GetHeaderCharset() string { return m.message.GetHeaderCharset() }

func (m *Mailer) SetTransferEncoding(encoding *string) (*Mailer, error) {
	_, err := m.message.SetTransferEncoding(encoding)
	return m, err
}

func (m *Mailer) GetTransferEncoding() *string { return m.message.GetTransferEncoding() }

func (m *Mailer) SetSubject(subject string) *Mailer {
	m.message.SetSubject(subject)
	return m
}

func (m *Mailer) GetSubject() string { return m.message.GetSubject() }

func (m *Mailer) GetOriginalSubject() string { return m.message.GetOriginalSubject() }

func (m *Mailer) SetHeaders(headers map[string]any) (*Mailer, error) {
	_, err := m.message.SetHeaders(headers)
	return m, err
}

func (m *Mailer) AddHeaders(headers map[string]any) (*Mailer, error) {
	_, err := m.message.AddHeaders(headers)
	return m, err
}

func (m *Mailer) GetHeaders(include ...string) map[string]any {
	return m.message.GetHeaders(include...)
}

func (m *Mailer) GetHeadersString(include []string, eol string, callback func(string) string) string {
	return m.message.GetHeadersString(include, eol, callback)
}

func (m *Mailer) SetEmailFormat(format string) (*Mailer, error) {
	_, err := m.message.SetEmailFormat(format)
	return m, err
}

func (m *Mailer) GetEmailFormat() string { return m.message.GetEmailFormat() }

func (m *Mailer) SetEmailPattern(regex *string) *Mailer {
	m.message.SetEmailPattern(regex)
	return m
}

func (m *Mailer) GetEmailPattern() *string { return m.message.GetEmailPattern() }

func (m *Mailer) SetMessageID(v any) (*Mailer, error) {
	_, err := m.message.SetMessageID(v)
	return m, err
}

func (m *Mailer) GetMessageID() any { return m.message.GetMessageID() }

func (m *Mailer) SetDomain(domain string) *Mailer {
	m.message.SetDomain(domain)
	return m
}

func (m *Mailer) GetDomain() string { return m.message.GetDomain() }

func (m *Mailer) SetPriority(priority *int) *Mailer {
	m.message.SetPriority(priority)
	return m
}

func (m *Mailer) GetPriority() *int { return m.message.GetPriority() }

func (m *Mailer) SetAttachments(attachments ...Attachment) (*Mailer, error) {
	_, err := m.message.SetAttachments(attachments...)
	return m, err
}

func (m *Mailer) AddAttachments(attachments ...Attachment) (*Mailer, error) {
	_, err := m.message.AddAttachments(attachments...)
	return m, err
}

func (m *Mailer) AddAttachment(source any, name, mimetype, contentID string, contentDisposition *bool) (*Mailer, error) {
	_, err := m.message.AddAttachment(source, name, mimetype, contentID, contentDisposition)
	return m, err
}

func (m *Mailer) GetAttachments() map[string]Attachment { return m.message.GetAttachments() }

func (m *Mailer) SetBody(content map[string]string) (*Mailer, error) {
	_, err := m.message.SetBody(content)
	return m, err
}

func (m *Mailer) SetBodyText(content string) (*Mailer, error) {
	_, err := m.message.SetBodyText(content)
	return m, err
}

func (m *Mailer) SetBodyHtml(content string) (*Mailer, error) {
	_, err := m.message.SetBodyHtml(content)
	return m, err
}

func (m *Mailer) GetBodyText() string { return m.message.GetBodyText() }

func (m *Mailer) GetBodyHtml() string { return m.message.GetBodyHtml() }

func (m *Mailer) GetBody() []string { return m.message.GetBody() }

func (m *Mailer) GetBodyString(eol ...string) string { return m.message.GetBodyString(eol...) }

func (m *Mailer) Boundary() string { return m.message.Boundary() }

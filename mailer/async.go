package mailer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/gocake-dev/gocake/jobs"
)

// SendJobKind is the built-in gocake/jobs job kind used for asynchronous
// email delivery via DeliverLater, DeliverLaterTx, and RegisterJob.
const SendJobKind = "gocake.mail.send"

// SendJobPayload is the JSON-serializable payload enqueued for SendJobKind jobs.
type SendJobPayload struct {
	Message       *Message `json:"message"`
	TransportName string   `json:"transportName,omitempty"`
	Profile       string   `json:"profile,omitempty"`
}

type sendJobConfig struct {
	defaultTransport  Transport
	resolver          func(name string) (Transport, error)
	transportRegistry *TransportRegistry
	transportFactory  *TransportFactoryStore
}

// SendJobOption configures how RegisterJob resolves transports when executing
// SendJobKind jobs.
type SendJobOption func(*sendJobConfig)

// WithTransportResolver configures a lookup callback used to resolve named
// transports specified by SendJobPayload.TransportName or a profile's transport.
func WithTransportResolver(fn func(name string) (Transport, error)) SendJobOption {
	return func(c *sendJobConfig) {
		if fn != nil {
			c.resolver = fn
		}
	}
}

// WithTransportRegistry configures a TransportRegistry used to resolve loaded
// named transports for SendJobKind jobs.
func WithTransportRegistry(reg *TransportRegistry) SendJobOption {
	return func(c *sendJobConfig) {
		if reg != nil {
			c.transportRegistry = reg
		}
	}
}

// WithTransportFactory configures a TransportFactoryStore used to resolve
// named transports for SendJobKind jobs.
func WithTransportFactory(store *TransportFactoryStore) SendJobOption {
	return func(c *sendJobConfig) {
		if store != nil {
			c.transportFactory = store
		}
	}
}

// RegisterJob registers the built-in SendJobKind handler on reg.
//
// Each job unmarshals a SendJobPayload, resolves the target Transport (from
// TransportName, Profile, or the fallback transport parameter), and calls
// Send. Non-retryable HTTPTransportError failures (4xx other than 429) and
// permanent configuration/message errors are wrapped with jobs.Discard so the
// worker moves them straight to dead-letter; transient failures (5xx, 429,
// network/SMTP errors) remain retryable.
func RegisterJob(reg *jobs.Registry, transport Transport, opts ...SendJobOption) {
	cfg := sendJobConfig{defaultTransport: transport}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	jobs.Register(reg, SendJobKind, func(ctx context.Context, payload SendJobPayload) error {
		return executeSendJob(ctx, cfg, payload)
	})
}

func executeSendJob(ctx context.Context, cfg sendJobConfig, payload SendJobPayload) error {
	if payload.Message == nil {
		return jobs.Discard(fmt.Errorf("%w: send job payload missing message", ErrInvalidArgument))
	}

	var profileTransport any
	if payload.Profile != "" {
		profileCfg, ok := GetConfig(payload.Profile)
		if !ok {
			return jobs.Discard(fmt.Errorf("%w: unknown email configuration `%s`", ErrInvalidArgument, payload.Profile))
		}
		if tr, exists := profileCfg["transport"]; exists && tr != nil {
			profileTransport = tr
		}
		if err := applyProfileDefaults(payload.Message, profileCfg); err != nil {
			return jobs.Discard(err)
		}
	}

	tr, err := resolveSendJobTransport(cfg, payload.TransportName, profileTransport)
	if err != nil {
		return classifySendError(err)
	}

	if _, err := tr.Send(ctx, payload.Message); err != nil {
		return classifySendError(err)
	}
	return nil
}

func applyProfileDefaults(msg *Message, profileCfg map[string]any) error {
	if len(profileCfg) == 0 {
		return nil
	}
	checks := []struct {
		unset bool
		key   string
	}{
		{len(msg.from) == 0, "from"},
		{len(msg.sender) == 0, "sender"},
		{len(msg.replyTo) == 0, "replyTo"},
		{len(msg.readReceipt) == 0, "readReceipt"},
		{len(msg.returnPath) == 0, "returnPath"},
		{len(msg.to) == 0, "to"},
		{len(msg.cc) == 0, "cc"},
		{len(msg.bcc) == 0, "bcc"},
		{msg.subject == "", "subject"},
		{len(msg.headers) == 0, "headers"},
	}

	filtered := make(map[string]any)
	for _, c := range checks {
		if c.unset {
			if v, ok := profileCfg[c.key]; ok && v != nil {
				filtered[c.key] = v
			}
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	_, err := msg.SetConfig(filtered)
	return err
}

func resolveSendJobTransport(cfg sendJobConfig, transportName string, profileTransport any) (Transport, error) {
	if transportName != "" {
		return lookupTransportByName(cfg, transportName)
	}
	if profileTransport != nil {
		switch v := profileTransport.(type) {
		case Transport:
			return v, nil
		case string:
			if v != "" {
				return lookupTransportByName(cfg, v)
			}
		default:
			return nil, fmt.Errorf("%w: transport must be a name or Transport instance, got %T", ErrInvalidArgument, profileTransport)
		}
	}
	if cfg.defaultTransport != nil {
		return cfg.defaultTransport, nil
	}
	return nil, ErrMissingTransport
}

func lookupTransportByName(cfg sendJobConfig, name string) (Transport, error) {
	if cfg.resolver != nil {
		tr, err := cfg.resolver(name)
		if err != nil {
			return nil, err
		}
		if tr == nil {
			return nil, fmt.Errorf("%w: transport %q could not be resolved", ErrInvalidArgument, name)
		}
		return tr, nil
	}
	if cfg.transportRegistry != nil {
		tr := cfg.transportRegistry.Get(name)
		if tr == nil {
			return nil, fmt.Errorf("%w: transport %q is not loaded in TransportRegistry", ErrInvalidArgument, name)
		}
		return tr, nil
	}
	if cfg.transportFactory != nil {
		return cfg.transportFactory.Get(name)
	}
	return GetTransport(name)
}

func classifySendError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, jobs.ErrDiscard) {
		return err
	}
	var httpErr *HTTPTransportError
	if errors.As(err, &httpErr) {
		if !httpErr.IsRetryable() {
			return jobs.Discard(err)
		}
		return err
	}
	if errors.Is(err, ErrNoRecipient) ||
		errors.Is(err, ErrInvalidArgument) ||
		errors.Is(err, ErrMissingTransport) ||
		errors.Is(err, ErrTransportConfig) {
		return jobs.Discard(err)
	}
	return err
}

// DeliverLater serializes msg and enqueues a SendJobKind job on queue.
// If ctx carries a transaction started by database.Connection.Transactional,
// the job insert participates in that transaction automatically.
func DeliverLater(ctx context.Context, queue *jobs.Queue, msg *Message, opts ...jobs.EnqueueOption) (int64, error) {
	return enqueueSendJob(ctx, queue, nil, false, msg, "", "", opts...)
}

// DeliverLaterTx serializes msg and enqueues a SendJobKind job inside tx so
// the job commits or rolls back atomically with the caller's SQL transaction.
func DeliverLaterTx(ctx context.Context, queue *jobs.Queue, tx *sql.Tx, msg *Message, opts ...jobs.EnqueueOption) (int64, error) {
	return enqueueSendJob(ctx, queue, tx, true, msg, "", "", opts...)
}

// DeliverLater enqueues msg (or renders the Mailer's configured message when
// msg is nil) as a SendJobKind job on queue, preserving any named transport or
// profile configured on m.
func (m *Mailer) DeliverLater(ctx context.Context, queue *jobs.Queue, msg *Message, opts ...jobs.EnqueueOption) (int64, error) {
	target, transportName, profile, err := m.prepareAsyncMessage(ctx, msg)
	if err != nil {
		return 0, err
	}
	return enqueueSendJob(ctx, queue, nil, false, target, transportName, profile, opts...)
}

// DeliverLaterTx enqueues msg (or renders the Mailer's configured message when
// msg is nil) as a SendJobKind job inside tx, preserving any named transport
// or profile configured on m.
func (m *Mailer) DeliverLaterTx(ctx context.Context, queue *jobs.Queue, tx *sql.Tx, msg *Message, opts ...jobs.EnqueueOption) (int64, error) {
	target, transportName, profile, err := m.prepareAsyncMessage(ctx, msg)
	if err != nil {
		return 0, err
	}
	return enqueueSendJob(ctx, queue, tx, true, target, transportName, profile, opts...)
}

func (m *Mailer) prepareAsyncMessage(ctx context.Context, msg *Message) (*Message, string, string, error) {
	if m == nil {
		if msg == nil {
			return nil, "", "", fmt.Errorf("%w: message is nil", ErrInvalidArgument)
		}
		return msg, "", "", nil
	}
	if msg != nil {
		return msg, m.transportName, m.profile, nil
	}
	if m.message == nil {
		return nil, "", "", fmt.Errorf("%w: message is nil", ErrInvalidArgument)
	}

	target := m.message.Clone()
	hasTemplate := m.GetRenderer().ViewBuilder().Template() != ""
	hasBody := target.GetBodyText() != "" || target.GetBodyHtml() != ""
	if hasTemplate && !hasBody {
		rendered, err := m.GetRenderer().Render(ctx, "", target.GetBodyTypes())
		if err != nil {
			return nil, "", "", err
		}
		if _, err := target.SetBody(rendered); err != nil {
			return nil, "", "", err
		}
	}
	return target, m.transportName, m.profile, nil
}

func enqueueSendJob(
	ctx context.Context,
	queue *jobs.Queue,
	tx *sql.Tx,
	useTx bool,
	msg *Message,
	transportName, profile string,
	opts ...jobs.EnqueueOption,
) (int64, error) {
	if queue == nil {
		return 0, jobs.ErrNilConnection
	}
	if useTx && tx == nil {
		return 0, jobs.ErrNilTransaction
	}
	if msg == nil {
		return 0, fmt.Errorf("%w: message is nil", ErrInvalidArgument)
	}
	payload := SendJobPayload{
		Message:       msg,
		TransportName: transportName,
		Profile:       profile,
	}
	if useTx {
		return queue.EnqueueTx(ctx, tx, SendJobKind, payload, opts...)
	}
	return queue.Enqueue(ctx, SendJobKind, payload, opts...)
}

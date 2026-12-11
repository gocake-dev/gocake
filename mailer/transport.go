package mailer

import (
	"context"

	"github.com/gocake-dev/gocake/core"
)

// SendResult holds the headers and body delivered by a Transport, matching
// CakePHP's array{headers: string, message: string, ...}.
type SendResult struct {
	Headers string
	Message string
	Extra   map[string]any
}

// Transport delivers a composed Message (CakePHP's AbstractTransport).
type Transport interface {
	Send(ctx context.Context, message *Message) (SendResult, error)
}

// BaseTransport provides the shared configuration and recipient check of
// CakePHP's AbstractTransport. Concrete transports embed *BaseTransport.
type BaseTransport struct {
	*core.InstanceConfig
}

// NewBaseTransport initializes a BaseTransport with defaults merged with config.
func NewBaseTransport(defaults, config map[string]any) *BaseTransport {
	ic := core.NewInstanceConfig(defaults)
	if len(config) > 0 {
		_ = ic.MergeConfig(config)
	}
	return &BaseTransport{InstanceConfig: ic}
}

// CheckRecipient ensures the message has at least one To, Cc, or Bcc recipient.
func (b *BaseTransport) CheckRecipient(message *Message) error {
	if message == nil || (len(message.to) == 0 && len(message.cc) == 0 && len(message.bcc) == 0) {
		return ErrNoRecipient
	}
	return nil
}

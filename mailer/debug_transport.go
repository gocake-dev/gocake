package mailer

import (
	"context"
	"strings"
)

// DebugTransport emulates email sending for development and testing by returning
// the formatted headers and body without transmitting over a network
// (CakePHP's Cake\Mailer\Transport\DebugTransport).
type DebugTransport struct {
	*BaseTransport
}

// NewDebugTransport creates a DebugTransport with optional config.
func NewDebugTransport(config ...map[string]any) *DebugTransport {
	var cfg map[string]any
	if len(config) > 0 {
		cfg = config[0]
	}
	return &DebugTransport{BaseTransport: NewBaseTransport(nil, cfg)}
}

// Send formats the message headers and body without sending them.
func (t *DebugTransport) Send(ctx context.Context, message *Message) (SendResult, error) {
	if err := ctx.Err(); err != nil {
		return SendResult{}, err
	}
	headers := message.GetHeadersString(
		[]string{"from", "sender", "replyTo", "readReceipt", "returnPath", "to", "cc", "subject"},
		"\r\n",
		nil,
	)
	body := strings.Join(message.GetBody(), "\r\n")
	return SendResult{Headers: headers, Message: body}, nil
}

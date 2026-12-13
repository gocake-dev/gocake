package mailer

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// TestingT is the minimal subset of testing.TB accepted by MemoryTransport
// assertion helpers so package mailer does not import testing directly.
type TestingT interface {
	Helper()
	Errorf(format string, args ...any)
}

// MemoryTransport captures deep copies of sent Message values in memory for
// concurrency-safe inspection and assertions in tests.
type MemoryTransport struct {
	*BaseTransport
	mu       sync.Mutex
	messages []*Message
}

// NewMemoryTransport constructs a MemoryTransport with optional config.
func NewMemoryTransport(config ...map[string]any) *MemoryTransport {
	var cfg map[string]any
	if len(config) > 0 {
		cfg = config[0]
	}
	return &MemoryTransport{
		BaseTransport: NewBaseTransport(nil, cfg),
	}
}

// Send records a deep copy of message in memory and returns the formatted
// headers and body in SendResult.
func (t *MemoryTransport) Send(ctx context.Context, message *Message) (SendResult, error) {
	if err := ctx.Err(); err != nil {
		return SendResult{}, err
	}
	if message == nil {
		return SendResult{}, fmt.Errorf("%w: message is nil", ErrInvalidArgument)
	}

	snap := message.Clone()
	headers := snap.GetHeadersString(
		[]string{"from", "sender", "replyTo", "readReceipt", "returnPath", "to", "cc", "bcc", "subject"},
		"\r\n",
		nil,
	)
	body := strings.Join(snap.GetBody(), "\r\n")

	t.mu.Lock()
	t.messages = append(t.messages, snap)
	t.mu.Unlock()

	return SendResult{
		Headers: headers,
		Message: body,
		Extra:   map[string]any{"provider": "memory"},
	}, nil
}

// SendContext records a deep copy of message in memory using ctx.
func (t *MemoryTransport) SendContext(ctx context.Context, message *Message) (SendResult, error) {
	return t.Send(ctx, message)
}

// Messages returns deep copies of all captured messages in delivery order.
func (t *MemoryTransport) Messages() []*Message {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]*Message, len(t.messages))
	for i, m := range t.messages {
		out[i] = m.Clone()
	}
	return out
}

// Count returns the number of captured messages.
func (t *MemoryTransport) Count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.messages)
}

// Last returns a deep copy of the most recently captured message, or nil if none
// have been sent.
func (t *MemoryTransport) Last() *Message {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.messages) == 0 {
		return nil
	}
	return t.messages[len(t.messages)-1].Clone()
}

// Reset clears all captured messages.
func (t *MemoryTransport) Reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.messages = nil
}

// AssertSent asserts that at least one message was captured.
func (t *MemoryTransport) AssertSent(tb TestingT, msg ...string) {
	tb.Helper()
	if t.Count() == 0 {
		tb.Errorf("%s", formatAssertionMsg("mailer: expected at least one email to be sent, got 0", msg...))
	}
}

// AssertNotSent asserts that no messages were captured.
func (t *MemoryTransport) AssertNotSent(tb TestingT, msg ...string) {
	tb.Helper()
	if n := t.Count(); n != 0 {
		tb.Errorf("%s", formatAssertionMsg(fmt.Sprintf("mailer: expected no emails to be sent, got %d", n), msg...))
	}
}

// AssertCount asserts that exactly expected messages were captured.
func (t *MemoryTransport) AssertCount(tb TestingT, expected int, msg ...string) {
	tb.Helper()
	if actual := t.Count(); actual != expected {
		tb.Errorf("%s", formatAssertionMsg(fmt.Sprintf("mailer: expected %d sent email(s), got %d", expected, actual), msg...))
	}
}

// AssertSentTo asserts that at least one captured message has email in To.
func (t *MemoryTransport) AssertSentTo(tb TestingT, email string, msg ...string) {
	tb.Helper()
	if t.anyMessageMatches(func(m *Message) bool {
		_, ok := m.GetTo()[email]
		return ok
	}) {
		return
	}
	tb.Errorf("%s", formatAssertionMsg(fmt.Sprintf("mailer: expected an email sent to %q (captured %d)", email, t.Count()), msg...))
}

// AssertSentFrom asserts that at least one captured message has email in From.
func (t *MemoryTransport) AssertSentFrom(tb TestingT, email string, msg ...string) {
	tb.Helper()
	if t.anyMessageMatches(func(m *Message) bool {
		_, ok := m.GetFrom()[email]
		return ok
	}) {
		return
	}
	tb.Errorf("%s", formatAssertionMsg(fmt.Sprintf("mailer: expected an email sent from %q (captured %d)", email, t.Count()), msg...))
}

// AssertSubjectContains asserts that at least one captured message's subject
// contains substr.
func (t *MemoryTransport) AssertSubjectContains(tb TestingT, substr string, msg ...string) {
	tb.Helper()
	if t.anyMessageMatches(func(m *Message) bool {
		return strings.Contains(m.GetOriginalSubject(), substr) || strings.Contains(m.GetSubject(), substr)
	}) {
		return
	}
	tb.Errorf("%s", formatAssertionMsg(fmt.Sprintf("mailer: expected a sent email subject containing %q (captured %d)", substr, t.Count()), msg...))
}

// AssertBodyContains asserts that at least one captured message's text, HTML,
// or rendered MIME body contains substr.
func (t *MemoryTransport) AssertBodyContains(tb TestingT, substr string, msg ...string) {
	tb.Helper()
	if t.anyMessageMatches(func(m *Message) bool {
		return strings.Contains(m.GetBodyText(), substr) ||
			strings.Contains(m.GetBodyHtml(), substr) ||
			strings.Contains(m.GetBodyString("\n"), substr)
	}) {
		return
	}
	tb.Errorf("%s", formatAssertionMsg(fmt.Sprintf("mailer: expected a sent email body containing %q (captured %d)", substr, t.Count()), msg...))
}

// AssertTextBodyContains asserts that at least one captured message's plain-text
// body contains substr.
func (t *MemoryTransport) AssertTextBodyContains(tb TestingT, substr string, msg ...string) {
	tb.Helper()
	if t.anyMessageMatches(func(m *Message) bool {
		return strings.Contains(m.GetBodyText(), substr)
	}) {
		return
	}
	tb.Errorf("%s", formatAssertionMsg(fmt.Sprintf("mailer: expected a sent email text body containing %q (captured %d)", substr, t.Count()), msg...))
}

// AssertHTMLBodyContains asserts that at least one captured message's HTML body
// contains substr.
func (t *MemoryTransport) AssertHTMLBodyContains(tb TestingT, substr string, msg ...string) {
	tb.Helper()
	if t.anyMessageMatches(func(m *Message) bool {
		return strings.Contains(m.GetBodyHtml(), substr)
	}) {
		return
	}
	tb.Errorf("%s", formatAssertionMsg(fmt.Sprintf("mailer: expected a sent email HTML body containing %q (captured %d)", substr, t.Count()), msg...))
}

// AssertHasAttachment asserts that at least one captured message includes an
// attachment named filename.
func (t *MemoryTransport) AssertHasAttachment(tb TestingT, filename string, msg ...string) {
	tb.Helper()
	if t.anyMessageMatches(func(m *Message) bool {
		_, ok := m.GetAttachments()[filename]
		return ok
	}) {
		return
	}
	tb.Errorf("%s", formatAssertionMsg(fmt.Sprintf("mailer: expected a sent email with attachment %q (captured %d)", filename, t.Count()), msg...))
}

func (t *MemoryTransport) anyMessageMatches(pred func(*Message) bool) bool {
	return slices.ContainsFunc(t.Messages(), pred)
}

func formatAssertionMsg(base string, msg ...string) string {
	extra := strings.TrimSpace(strings.Join(msg, " "))
	if extra == "" {
		return base
	}
	return extra + "\n" + base
}

var _ Transport = (*MemoryTransport)(nil)

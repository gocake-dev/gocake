package testsuite

import (
	"testing"

	"github.com/gocake-dev/gocake/mailer"
)

// MailerAssertions provides test assertions against a mailer.MemoryTransport
// and resets captured messages when the test finishes.
type MailerAssertions struct {
	t         testing.TB
	transport *mailer.MemoryTransport
}

// NewMailerAssertions binds assertions to tr (creating a fresh
// mailer.MemoryTransport if omitted or nil) and clears captured messages in
// t.Cleanup.
func NewMailerAssertions(t testing.TB, tr ...*mailer.MemoryTransport) *MailerAssertions {
	t.Helper()
	var mem *mailer.MemoryTransport
	if len(tr) > 0 && tr[0] != nil {
		mem = tr[0]
	} else {
		mem = mailer.NewMemoryTransport()
	}
	t.Cleanup(mem.Reset)
	return &MailerAssertions{t: t, transport: mem}
}

// Transport returns the underlying mailer.MemoryTransport.
func (a *MailerAssertions) Transport() *mailer.MemoryTransport {
	return a.transport
}

// AssertSent asserts that at least one message was sent.
func (a *MailerAssertions) AssertSent(msg ...string) {
	a.t.Helper()
	a.transport.AssertSent(a.t, msg...)
}

// AssertNotSent asserts that no messages were sent.
func (a *MailerAssertions) AssertNotSent(msg ...string) {
	a.t.Helper()
	a.transport.AssertNotSent(a.t, msg...)
}

// AssertCount asserts that exactly expected messages were sent.
func (a *MailerAssertions) AssertCount(expected int, msg ...string) {
	a.t.Helper()
	a.transport.AssertCount(a.t, expected, msg...)
}

// AssertSentTo asserts that at least one sent message includes email in To.
func (a *MailerAssertions) AssertSentTo(email string, msg ...string) {
	a.t.Helper()
	a.transport.AssertSentTo(a.t, email, msg...)
}

// AssertSentFrom asserts that at least one sent message includes email in From.
func (a *MailerAssertions) AssertSentFrom(email string, msg ...string) {
	a.t.Helper()
	a.transport.AssertSentFrom(a.t, email, msg...)
}

// AssertSubjectContains asserts that at least one sent message subject contains substr.
func (a *MailerAssertions) AssertSubjectContains(substr string, msg ...string) {
	a.t.Helper()
	a.transport.AssertSubjectContains(a.t, substr, msg...)
}

// AssertBodyContains asserts that at least one sent message body contains substr.
func (a *MailerAssertions) AssertBodyContains(substr string, msg ...string) {
	a.t.Helper()
	a.transport.AssertBodyContains(a.t, substr, msg...)
}

// AssertTextBodyContains asserts that at least one sent message text body contains substr.
func (a *MailerAssertions) AssertTextBodyContains(substr string, msg ...string) {
	a.t.Helper()
	a.transport.AssertTextBodyContains(a.t, substr, msg...)
}

// AssertHTMLBodyContains asserts that at least one sent message HTML body contains substr.
func (a *MailerAssertions) AssertHTMLBodyContains(substr string, msg ...string) {
	a.t.Helper()
	a.transport.AssertHTMLBodyContains(a.t, substr, msg...)
}

// AssertHasAttachment asserts that at least one sent message includes attachment filename.
func (a *MailerAssertions) AssertHasAttachment(filename string, msg ...string) {
	a.t.Helper()
	a.transport.AssertHasAttachment(a.t, filename, msg...)
}

func requireMemoryTransport(t testing.TB, tr *mailer.MemoryTransport, msg ...string) bool {
	t.Helper()
	if tr == nil {
		t.Errorf("%s", formatMsg("testsuite: MemoryTransport is nil", msg...))
		return false
	}
	return true
}

// AssertMailSent asserts that tr captured at least one email.
func AssertMailSent(t testing.TB, tr *mailer.MemoryTransport, msg ...string) {
	t.Helper()
	if requireMemoryTransport(t, tr, msg...) {
		tr.AssertSent(t, msg...)
	}
}

// AssertMailNotSent asserts that tr captured zero emails.
func AssertMailNotSent(t testing.TB, tr *mailer.MemoryTransport, msg ...string) {
	t.Helper()
	if requireMemoryTransport(t, tr, msg...) {
		tr.AssertNotSent(t, msg...)
	}
}

// AssertMailCount asserts that tr captured exactly count emails.
func AssertMailCount(t testing.TB, tr *mailer.MemoryTransport, count int, msg ...string) {
	t.Helper()
	if requireMemoryTransport(t, tr, msg...) {
		tr.AssertCount(t, count, msg...)
	}
}

// AssertMailSentTo asserts that tr captured an email addressed to email.
func AssertMailSentTo(t testing.TB, tr *mailer.MemoryTransport, email string, msg ...string) {
	t.Helper()
	if requireMemoryTransport(t, tr, msg...) {
		tr.AssertSentTo(t, email, msg...)
	}
}

// AssertMailSentFrom asserts that tr captured an email from email.
func AssertMailSentFrom(t testing.TB, tr *mailer.MemoryTransport, email string, msg ...string) {
	t.Helper()
	if requireMemoryTransport(t, tr, msg...) {
		tr.AssertSentFrom(t, email, msg...)
	}
}

// AssertMailSubjectContains asserts that tr captured an email whose subject contains substr.
func AssertMailSubjectContains(t testing.TB, tr *mailer.MemoryTransport, substr string, msg ...string) {
	t.Helper()
	if requireMemoryTransport(t, tr, msg...) {
		tr.AssertSubjectContains(t, substr, msg...)
	}
}

// AssertMailBodyContains asserts that tr captured an email whose body contains substr.
func AssertMailBodyContains(t testing.TB, tr *mailer.MemoryTransport, substr string, msg ...string) {
	t.Helper()
	if requireMemoryTransport(t, tr, msg...) {
		tr.AssertBodyContains(t, substr, msg...)
	}
}

// AssertMailHasAttachment asserts that tr captured an email with attachment filename.
func AssertMailHasAttachment(t testing.TB, tr *mailer.MemoryTransport, filename string, msg ...string) {
	t.Helper()
	if requireMemoryTransport(t, tr, msg...) {
		tr.AssertHasAttachment(t, filename, msg...)
	}
}

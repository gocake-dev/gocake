package testsuite

import (
	"fmt"
	"maps"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// EmailAttachment holds attachment metadata captured on an EmailMessage.
type EmailAttachment struct {
	File     string
	Data     []byte
	MimeType string
	Content  string
	Extra    map[string]any
}

// EmailMessage represents a captured email message for TestEmailTransport and
// EmailAssertions.
type EmailMessage struct {
	From            map[string]string
	To              map[string]string
	Cc              map[string]string
	Bcc             map[string]string
	ReplyTo         map[string]string
	Sender          map[string]string
	Subject         string
	OriginalSubject string
	BodyText        string
	BodyHTML        string
	BodyString      string
	Attachments     map[string]EmailAttachment
	Headers         map[string]string
}

// Clone returns a deep copy of m so subsequent mutations on a reused mailer do
// not overwrite previously captured messages.
func (m *EmailMessage) Clone() *EmailMessage {
	if m == nil {
		return nil
	}
	cp := *m
	cp.From = maps.Clone(m.From)
	cp.To = maps.Clone(m.To)
	cp.Cc = maps.Clone(m.Cc)
	cp.Bcc = maps.Clone(m.Bcc)
	cp.ReplyTo = maps.Clone(m.ReplyTo)
	cp.Sender = maps.Clone(m.Sender)
	cp.Headers = maps.Clone(m.Headers)
	if m.Attachments != nil {
		cp.Attachments = make(map[string]EmailAttachment, len(m.Attachments))
		for k, v := range m.Attachments {
			att := v
			if v.Data != nil {
				att.Data = append([]byte(nil), v.Data...)
			}
			att.Extra = maps.Clone(v.Extra)
			cp.Attachments[k] = att
		}
	}
	return &cp
}

func (m *EmailMessage) bodyString() string {
	if m.BodyString != "" {
		return m.BodyString
	}
	var parts []string
	if m.BodyText != "" {
		parts = append(parts, m.BodyText)
	}
	if m.BodyHTML != "" {
		parts = append(parts, m.BodyHTML)
	}
	return strings.Join(parts, "\n")
}

func (m *EmailMessage) originalSubject() string {
	if m.OriginalSubject != "" {
		return m.OriginalSubject
	}
	return m.Subject
}

func (m *EmailMessage) subject() string {
	if m.Subject != "" {
		return m.Subject
	}
	return m.OriginalSubject
}

// TestEmailTransport captures sent EmailMessages in memory for assertions,
// porting CakePHP 5's TestSuite\TestEmailTransport.
type TestEmailTransport struct {
	mu       sync.RWMutex
	messages []*EmailMessage
}

// DefaultEmailTransport is the process-wide capture transport used when
// NewEmailAssertions is called without an explicit transport.
var DefaultEmailTransport = NewTestEmailTransport()

// NewTestEmailTransport returns a new empty TestEmailTransport.
func NewTestEmailTransport() *TestEmailTransport {
	return &TestEmailTransport{}
}

// Send records a clone of msg and returns a debug map with headers and message.
func (tr *TestEmailTransport) Send(msg *EmailMessage) map[string]string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.messages = append(tr.messages, msg.Clone())
	return map[string]string{
		"headers": "",
		"message": msg.bodyString(),
	}
}

// Messages returns a snapshot of all captured messages.
func (tr *TestEmailTransport) Messages() []*EmailMessage {
	tr.mu.RLock()
	defer tr.mu.RUnlock()
	out := make([]*EmailMessage, len(tr.messages))
	copy(out, tr.messages)
	return out
}

// Clear removes all captured messages.
func (tr *TestEmailTransport) Clear() {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.messages = nil
}

// EmailAssertions provides CakePHP 5 EmailTrait assertions against captured
// messages in a TestEmailTransport.
type EmailAssertions struct {
	t         testing.TB
	transport *TestEmailTransport
}

// NewEmailAssertions binds assertions to transport (defaulting to
// DefaultEmailTransport) and clears captured messages in t.Cleanup.
func NewEmailAssertions(t testing.TB, transport ...*TestEmailTransport) *EmailAssertions {
	t.Helper()
	tr := DefaultEmailTransport
	if len(transport) > 0 && transport[0] != nil {
		tr = transport[0]
	}
	t.Cleanup(tr.Clear)
	return &EmailAssertions{t: t, transport: tr}
}

// Transport returns the underlying TestEmailTransport.
func (e *EmailAssertions) Transport() *TestEmailTransport {
	return e.transport
}

func (e *EmailAssertions) slice(at *int) []*EmailMessage {
	msgs := e.transport.Messages()
	if at == nil {
		return msgs
	}
	if *at < 0 || *at >= len(msgs) {
		return nil
	}
	return []*EmailMessage{msgs[*at]}
}

func emailOrdinal(at *int, singular, indexed string) string {
	if at != nil && *at > 0 {
		return fmt.Sprintf(indexed, *at)
	}
	return singular
}

// AssertMailCount asserts that exactly count emails were sent.
func (e *EmailAssertions) AssertMailCount(count int, msg ...string) {
	e.t.Helper()
	actual := len(e.transport.Messages())
	if actual != count {
		e.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %d emails were sent.", count), msg...))
	}
}

// AssertNoMailSent asserts that no emails were sent.
func (e *EmailAssertions) AssertNoMailSent(msg ...string) {
	e.t.Helper()
	if len(e.transport.Messages()) != 0 {
		e.t.Errorf("%s", formatMsg("Failed asserting that no emails were sent.", msg...))
	}
}

// AssertMailSentTo asserts that an email was sent to address.
func (e *EmailAssertions) AssertMailSentTo(address string, msg ...string) {
	e.t.Helper()
	e.assertSentWith(nil, address, "to", msg...)
}

// AssertMailSentToAt asserts that the email at 0-based index at was sent to address.
func (e *EmailAssertions) AssertMailSentToAt(at int, address string, msg ...string) {
	e.t.Helper()
	e.assertSentWith(&at, address, "to", msg...)
}

// AssertMailSentFrom asserts that an email was sent from address (string email
// address or map[string]string{email: name}).
func (e *EmailAssertions) AssertMailSentFrom(address any, msg ...string) {
	e.t.Helper()
	e.assertSentWith(nil, address, "from", msg...)
}

// AssertMailSentFromAt asserts that the email at index at was sent from address.
func (e *EmailAssertions) AssertMailSentFromAt(at int, address any, msg ...string) {
	e.t.Helper()
	e.assertSentWith(&at, address, "from", msg...)
}

// AssertMailContains asserts that any sent email body contains contents literally.
func (e *EmailAssertions) AssertMailContains(contents string, msg ...string) {
	e.t.Helper()
	e.assertBodyContains(nil, "", contents, msg...)
}

// AssertMailContainsAt asserts that the body of email at contains contents literally.
func (e *EmailAssertions) AssertMailContainsAt(at int, contents string, msg ...string) {
	e.t.Helper()
	e.assertBodyContains(&at, "", contents, msg...)
}

// AssertMailContainsHTML asserts that any sent email HTML body contains contents.
func (e *EmailAssertions) AssertMailContainsHTML(contents string, msg ...string) {
	e.t.Helper()
	e.assertBodyContains(nil, "html", contents, msg...)
}

// AssertMailContainsHTMLAt asserts that the HTML body of email at contains contents.
func (e *EmailAssertions) AssertMailContainsHTMLAt(at int, contents string, msg ...string) {
	e.t.Helper()
	e.assertBodyContains(&at, "html", contents, msg...)
}

// AssertMailContainsText asserts that any sent email plain-text body contains contents.
func (e *EmailAssertions) AssertMailContainsText(contents string, msg ...string) {
	e.t.Helper()
	e.assertBodyContains(nil, "text", contents, msg...)
}

// AssertMailContainsTextAt asserts that the plain-text body of email at contains contents.
func (e *EmailAssertions) AssertMailContainsTextAt(at int, contents string, msg ...string) {
	e.t.Helper()
	e.assertBodyContains(&at, "text", contents, msg...)
}

// AssertMailContainsAttachment asserts that an email contains an attachment
// named filename, optionally matching non-zero fields of expectedFile.
func (e *EmailAssertions) AssertMailContainsAttachment(filename string, expectedFile ...EmailAttachment) {
	e.t.Helper()
	e.assertAttachment(nil, filename, expectedFile...)
}

// AssertMailContainsAttachmentAt asserts that email at contains an attachment
// named filename, optionally matching non-zero fields of expectedFile.
func (e *EmailAssertions) AssertMailContainsAttachmentAt(at int, filename string, expectedFile ...EmailAttachment) {
	e.t.Helper()
	e.assertAttachment(&at, filename, expectedFile...)
}

// AssertMailSentWith asserts that an email has parameter equal to expected.
// Supported parameters: to, from, cc, bcc, replyTo, sender, subject, originalSubject.
func (e *EmailAssertions) AssertMailSentWith(expected any, parameter string, msg ...string) {
	e.t.Helper()
	e.assertSentWith(nil, expected, parameter, msg...)
}

// AssertMailSentWithAt asserts that email at has parameter equal to expected.
func (e *EmailAssertions) AssertMailSentWithAt(at int, expected any, parameter string, msg ...string) {
	e.t.Helper()
	e.assertSentWith(&at, expected, parameter, msg...)
}

// AssertMailSubjectContains asserts that any sent email subject contains contents.
func (e *EmailAssertions) AssertMailSubjectContains(contents string, msg ...string) {
	e.t.Helper()
	e.assertSubjectContains(nil, contents, msg...)
}

// AssertMailSubjectContainsAt asserts that the subject of email at contains contents.
func (e *EmailAssertions) AssertMailSubjectContainsAt(at int, contents string, msg ...string) {
	e.t.Helper()
	e.assertSubjectContains(&at, contents, msg...)
}

func (e *EmailAssertions) assertBodyContains(at *int, kind, expected string, msg ...string) {
	e.t.Helper()
	msgs := e.slice(at)
	var bodies []string
	for _, m := range msgs {
		var body string
		switch kind {
		case "html":
			body = m.BodyHTML
		case "text":
			body = m.BodyText
		default:
			body = m.bodyString()
		}
		bodies = append(bodies, body)
		if strings.Contains(body, expected) {
			return
		}
	}
	var desc string
	switch kind {
	case "html":
		desc = emailOrdinal(at, "is in the html message of an email", "is in the html message of email #%d")
	case "text":
		desc = emailOrdinal(at, "is in the text message of an email", "is in the text message of email #%d")
	default:
		desc = emailOrdinal(at, "is in an email", "is in email #%d")
	}
	was := strings.Join(bodies, "\n")
	if len(was) > 1000 {
		was = was[:1000]
	}
	e.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that '%s' %s.\nwas: %s", expected, desc, was), msg...))
}

func (e *EmailAssertions) assertSubjectContains(at *int, expected string, msg ...string) {
	e.t.Helper()
	msgs := e.slice(at)
	var subjects []string
	for _, m := range msgs {
		subjects = append(subjects, m.subject())
		if strings.Contains(m.originalSubject(), expected) {
			return
		}
	}
	desc := emailOrdinal(at, "is in an email subject", "is in an email subject #%d")
	was := strings.Join(subjects, "\n")
	if len(was) > 1000 {
		was = was[:1000]
	}
	e.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that '%s' %s.\nwas: %s", expected, desc, was), msg...))
}

func (e *EmailAssertions) assertAttachment(at *int, filename string, expectedFile ...EmailAttachment) {
	e.t.Helper()
	var filter *EmailAttachment
	if len(expectedFile) > 0 {
		f := expectedFile[0]
		if f.File != "" || len(f.Data) > 0 || f.MimeType != "" || f.Content != "" || len(f.Extra) > 0 {
			filter = &f
		}
	}
	for _, m := range e.slice(at) {
		for name, info := range m.Attachments {
			if name != filename {
				continue
			}
			if filter == nil || attachmentMatches(info, *filter) {
				return
			}
		}
	}
	desc := emailOrdinal(at, "is an attachment of an email", "is an attachment of email #%d")
	e.t.Errorf("Failed asserting that '%s' %s.", filename, desc)
}

func attachmentMatches(actual, expected EmailAttachment) bool {
	if expected.File != "" && actual.File != expected.File {
		return false
	}
	if len(expected.Data) > 0 && !reflect.DeepEqual(actual.Data, expected.Data) {
		return false
	}
	if expected.MimeType != "" && actual.MimeType != expected.MimeType {
		return false
	}
	if expected.Content != "" && actual.Content != expected.Content {
		return false
	}
	for k, v := range expected.Extra {
		if !reflect.DeepEqual(actual.Extra[k], v) {
			return false
		}
	}
	return true
}

func (e *EmailAssertions) assertSentWith(at *int, expected any, parameter string, msg ...string) {
	e.t.Helper()
	for _, m := range e.slice(at) {
		if emailParamMatches(m, parameter, expected) {
			return
		}
	}
	var desc string
	switch strings.ToLower(parameter) {
	case "to":
		desc = emailOrdinal(at, "was sent an email", "was sent email #%d")
	case "from":
		desc = emailOrdinal(at, "sent an email", "sent email #%d")
	default:
		desc = fmt.Sprintf("%s `%s`", emailOrdinal(at, "is in an email", "is in email #%d"), parameter)
	}
	e.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that '%v' %s.", expected, desc), msg...))
}

func emailParamMatches(m *EmailMessage, parameter string, expected any) bool {
	var addrMap map[string]string
	switch strings.ToLower(parameter) {
	case "to":
		addrMap = m.To
	case "from":
		addrMap = m.From
	case "cc":
		addrMap = m.Cc
	case "bcc":
		addrMap = m.Bcc
	case "replyto":
		addrMap = m.ReplyTo
	case "sender":
		addrMap = m.Sender
	case "subject":
		s, ok := expected.(string)
		return ok && m.subject() == s
	case "originalsubject":
		s, ok := expected.(string)
		return ok && m.originalSubject() == s
	default:
		if val, ok := m.Headers[parameter]; ok {
			s, isStr := expected.(string)
			return isStr && val == s
		}
		return false
	}
	switch exp := expected.(type) {
	case string:
		_, ok := addrMap[exp]
		return ok
	case map[string]string:
		return reflect.DeepEqual(addrMap, exp)
	default:
		return false
	}
}

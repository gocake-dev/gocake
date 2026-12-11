package mailer

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// MailFunc is the low-level delivery hook used by MailTransport (the Go
// counterpart of PHP's mail() / MailTransport::_mail).
type MailFunc func(ctx context.Context, to, subject, message, headers, params string) error

// MailTransport sends mail using the system sendmail binary (or an injected
// MailFunc), porting CakePHP's Cake\Mailer\Transport\MailTransport.
type MailTransport struct {
	*BaseTransport
	mailFn MailFunc
}

// NewMailTransport creates a MailTransport with optional configuration
// ("eol", "additionalParameters", "sendmailPath").
func NewMailTransport(config ...map[string]any) *MailTransport {
	var cfg map[string]any
	if len(config) > 0 {
		cfg = config[0]
	}
	return &MailTransport{BaseTransport: NewBaseTransport(nil, cfg)}
}

// SetMailFunc overrides the underlying delivery function (useful for testing
// or custom local delivery).
func (t *MailTransport) SetMailFunc(fn MailFunc) *MailTransport {
	t.mailFn = fn
	return t
}

// Send validates recipients, strips header newlines, invokes the mail command
// (or MailFunc), and returns the delivered headers and body.
func (t *MailTransport) Send(ctx context.Context, message *Message) (SendResult, error) {
	if err := ctx.Err(); err != nil {
		return SendResult{}, err
	}
	if err := t.CheckRecipient(message); err != nil {
		return SendResult{}, err
	}

	subject := strings.ReplaceAll(message.GetSubject(), "\r\n", "")

	toVal, _ := message.GetHeaders("to")["To"].(string)
	to := strings.ReplaceAll(toVal, "\r\n", "")

	eol := "\r\n"
	if v, ok := t.GetConfig("eol").(string); ok && v != "" {
		eol = v
	}

	headers := message.GetHeadersString(
		[]string{
			"from",
			"sender",
			"replyTo",
			"readReceipt",
			"returnPath",
			"cc",
			"bcc",
		},
		eol,
		stripCRLF,
	)

	body := message.GetBodyString(eol)

	params, _ := t.GetConfig("additionalParameters").(string)
	if err := t.deliverMail(ctx, to, subject, body, headers, params); err != nil {
		return SendResult{}, err
	}

	headers += eol + "To: " + to
	headers += eol + "Subject: " + subject

	return SendResult{Headers: headers, Message: body}, nil
}

func (t *MailTransport) deliverMail(ctx context.Context, to, subject, body, headers, params string) error {
	if t.mailFn != nil {
		return t.mailFn(ctx, to, subject, body, headers, params)
	}
	sendmailPath := "/usr/sbin/sendmail"
	if p, ok := t.GetConfig("sendmailPath").(string); ok && p != "" {
		sendmailPath = p
	}
	args := []string{"-t", "-i"}
	if params != "" {
		args = append(args, strings.Fields(params)...)
	}
	cmd := exec.CommandContext(ctx, sendmailPath, args...)
	var raw bytes.Buffer
	if headers != "" {
		raw.WriteString(headers)
		raw.WriteString("\r\n")
	}
	raw.WriteString("To: " + to + "\r\n")
	raw.WriteString("Subject: " + subject + "\r\n\r\n")
	raw.WriteString(body)
	cmd.Stdin = &raw
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s (%w)", ErrMailSend, strings.TrimSpace(string(out)), err)
	}
	return nil
}

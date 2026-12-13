package mailer

import (
	"errors"
	"fmt"
	"net/http"
)

// Message line-length and format constants (RFC 2822 Section 2.1.1).
const (
	LineLengthShould = 78
	LineLengthMust   = 998

	MessageHTML = "html"
	MessageText = "text"
	MessageBoth = "both"

	// TemplateFolder is the subdirectory under templates/ holding email templates.
	TemplateFolder = "email"

	// EmailPattern is CakePHP's default email validation regular expression.
	EmailPattern = `/^((?:[\p{L}0-9.!#$%&'*+\/=?^_` + "`" + `{|}~-]+)*@[\p{L}0-9-._]+)$/ui`

	// EventBeforeSend is dispatched by Mailer.Deliver before sending through the transport.
	EventBeforeSend = "Mailer.beforeSend"
	// EventAfterSend is dispatched by Mailer.Deliver after the transport sends the message.
	EventAfterSend = "Mailer.afterSend"

	// DefaultMaxSerializedAttachmentBytes is the default per-attachment raw byte
	// cap (10 MiB) enforced when Message.MarshalJSON embeds attachments.
	DefaultMaxSerializedAttachmentBytes int64 = 10 * 1024 * 1024
)

// Sentinel errors returned by package mailer.
var (
	// ErrInvalidArgument indicates an invalid email address, header name,
	// format, transfer encoding, attachment, message ID, or profile option.
	ErrInvalidArgument = errors.New("mailer: invalid argument")

	// ErrNoRecipient is returned by transports when a message has no To, Cc, or Bcc recipient.
	ErrNoRecipient = errors.New("you must specify at least one recipient: use one of SetTo, SetCc or SetBcc to define a recipient")

	// ErrMissingTransport is returned when Deliver/GetTransport is called with no transport set.
	ErrMissingTransport = errors.New("transport was not defined: set one using SetTransport or set `transport` option in your mailer profile")

	// ErrMissingAction is wrapped by MissingActionError.
	ErrMissingAction = errors.New("mailer: missing action")

	// ErrMissingMailer is wrapped by MissingMailerError.
	ErrMissingMailer = errors.New("mailer: missing mailer")

	// ErrTransportConfig indicates a missing or invalid transport configuration.
	ErrTransportConfig = errors.New("mailer: transport configuration error")

	// ErrSMTP indicates an SMTP protocol or transport error.
	ErrSMTP = errors.New("mailer: smtp error")

	// ErrAuth indicates an SMTP authentication configuration or negotiation error.
	ErrAuth = errors.New("mailer: auth error")

	// ErrMailSend indicates a failure in MailTransport's underlying mail delivery command.
	ErrMailSend = errors.New("mailer: could not send email")

	// ErrHTTPTransport is wrapped by HTTPTransportError.
	ErrHTTPTransport = errors.New("mailer: http transport error")

	// ErrAttachmentTooLarge is returned when an attachment exceeds the
	// configured serialization size limit.
	ErrAttachmentTooLarge = errors.New("mailer: attachment exceeds maximum size")
)

// HTTPTransportError represents a non-2xx HTTP response returned by an HTTP
// email API transport (Resend, SendGrid, Postmark).
type HTTPTransportError struct {
	Provider   string
	StatusCode int
	Body       string
}

func (e *HTTPTransportError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("mailer: %s HTTP %d: %s", e.Provider, e.StatusCode, e.Body)
	}
	return fmt.Sprintf("mailer: %s HTTP %d", e.Provider, e.StatusCode)
}

// Unwrap returns ErrHTTPTransport.
func (e *HTTPTransportError) Unwrap() error { return ErrHTTPTransport }

// IsRetryable reports whether the HTTP error represents a transient failure
// (HTTP 429 Too Many Requests or 5xx server error) that may succeed if retried.
// Other 4xx client errors return false.
func (e *HTTPTransportError) IsRetryable() bool {
	return e.StatusCode == http.StatusTooManyRequests || (e.StatusCode >= 500 && e.StatusCode <= 599)
}

// MissingActionError reports that a mailer action could not be found
// (CakePHP's MissingActionException).
type MissingActionError struct {
	Mailer string
	Action string
}

func (e *MissingActionError) Error() string {
	mailerName := e.Mailer
	if mailerName == "" {
		mailerName = "mailer.Mailer"
	}
	return fmt.Sprintf("Mail %s::%s() could not be found, or is not accessible.", mailerName, e.Action)
}

// Unwrap returns ErrMissingAction.
func (e *MissingActionError) Unwrap() error { return ErrMissingAction }

// MissingMailerError reports that a named mailer class is not registered
// (CakePHP's MissingMailerException).
type MissingMailerError struct {
	Name string
}

func (e *MissingMailerError) Error() string {
	return fmt.Sprintf("Mailer class `%s` could not be found.", e.Name)
}

// Unwrap returns ErrMissingMailer.
func (e *MissingMailerError) Unwrap() error { return ErrMissingMailer }

// Package mailer ports CakePHP 5's Cake\Mailer package for composing,
// rendering, and delivering email messages.
//
// It provides:
//   - [Message]: RFC 2822 / MIME message composition with ordered addresses,
//     headers, text/HTML/both formats, inline and file attachments,
//     RFC 2047 header encoding, charset conversion (including ISO-2022-JP and
//     ISO-2022-JP-MS), transfer encodings (7bit, 8bit, base64, binary,
//     quoted-printable), HTML-aware line wrapping, and JSON serialization.
//   - [Transport], [BaseTransport], [DebugTransport], [MemoryTransport],
//     [MailTransport], [SmtpTransport] (built on
//     [github.com/gocake-dev/gocake/network.Socket] with EHLO/HELO, STARTTLS,
//     PLAIN/LOGIN/XOAUTH2 auth, keepAlive, and RSET), and pure-Go HTTP API
//     transports [ResendTransport], [SendGridTransport], and [PostmarkTransport]
//     with structured [HTTPTransportError] retry classification.
//   - [TransportFactory] and [TransportRegistry] for named and DSN-configured
//     transports.
//   - [Renderer] and [ViewBuilder] for rendering email templates and layouts
//     through [github.com/gocake-dev/gocake/view].
//   - [Mailer] for reusable mailers, profiles, actions with backup/restore,
//     delivery logging via [github.com/gocake-dev/gocake/cakelog], and
//     [EventBeforeSend] / [EventAfterSend] events via
//     [github.com/gocake-dev/gocake/event].
//   - [MailerAwareTrait] for looking up registered mailers by name.
package mailer

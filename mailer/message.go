package mailer

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility"
)

var (
	headerKeyRegexp     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-_]+$`)
	messageIDRegexp     = regexp.MustCompile(`^<.+@.+>$`)
	addressQuoteRegexp  = regexp.MustCompile(`[^a-zA-Z0-9+\-\\=? ]`)
	htmlTagRegexp       = regexp.MustCompile(`(?i)<[a-z]+.*>`)
	domainPortRegexp    = regexp.MustCompile(`:\d+$`)
	availableFormats    = []string{MessageText, MessageHTML, MessageBoth}
	availableEncodings  = []string{"7bit", "8bit", "base64", "binary", "quoted-printable"}
	charsets8Bit        = []string{"UTF-8", "SHIFT_JIS"}
	contentTypeCharsets = map[string]string{
		"ISO-2022-JP-MS": "ISO-2022-JP",
	}
)

// Address represents an email address with an optional display name.
type Address struct {
	Email string
	Name  string
}

// Header represents a single named email header with one or more values.
type Header struct {
	Key    string
	Values []string
}

// UploadedFile abstracts an uploaded file attachment (CakePHP / PSR-7 UploadedFileInterface).
type UploadedFile interface {
	ClientFilename() string
	ClientMediaType() string
	Open() (io.ReadCloser, error)
}

type pathUploadedFile struct {
	path      string
	filename  string
	mediaType string
}

// NewUploadedFile creates an UploadedFile backed by a file on disk.
func NewUploadedFile(path, filename, mediaType string) UploadedFile {
	return &pathUploadedFile{path: path, filename: filename, mediaType: mediaType}
}

func (u *pathUploadedFile) ClientFilename() string  { return u.filename }
func (u *pathUploadedFile) ClientMediaType() string { return u.mediaType }
func (u *pathUploadedFile) Open() (io.ReadCloser, error) {
	return os.Open(u.path)
}

type bytesUploadedFile struct {
	data      []byte
	filename  string
	mediaType string
}

// NewUploadedBytes creates an UploadedFile backed by an in-memory byte slice.
func NewUploadedBytes(data []byte, filename, mediaType string) UploadedFile {
	return &bytesUploadedFile{data: slices.Clone(data), filename: filename, mediaType: mediaType}
}

func (u *bytesUploadedFile) ClientFilename() string  { return u.filename }
func (u *bytesUploadedFile) ClientMediaType() string { return u.mediaType }
func (u *bytesUploadedFile) Open() (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(u.data)), nil
}

// Attachment describes a file or data attachment on a Message.
type Attachment struct {
	// Name is the attachment filename in the email. When omitted on file or
	// UploadedFile attachments, the file's basename or client filename is used.
	Name string `json:"name,omitempty"`
	// File is the resolved path to a file on disk.
	File string `json:"file,omitempty"`
	// Uploaded is an UploadedFile source (mutually exclusive with File/Data).
	Uploaded UploadedFile `json:"-"`
	// RawData is raw bytes provided before base64 encoding.
	RawData []byte `json:"-"`
	// Data holds base64 chunk-split data when attached from raw data or serialized.
	Data string `json:"data,omitempty"`
	// Mimetype is the MIME content type (defaults to detected type or application/octet-stream).
	Mimetype string `json:"mimetype,omitempty"`
	// ContentID sets Content-ID for inline attachments (embedded via cid:...).
	ContentID string `json:"contentId,omitempty"`
	// ContentDisposition controls whether Content-Disposition is emitted (nil defaults to true).
	ContentDisposition *bool `json:"contentDisposition,omitempty"`
}

// BoolPtr returns a pointer to b (convenience for Attachment.ContentDisposition).
func BoolPtr(b bool) *bool { return &b }

// IntPtr returns a pointer to v (convenience for Message.SetPriority).
func IntPtr(v int) *int { return &v }

// StringPtr returns a pointer to s (convenience for Message.SetEmailPattern).
func StringPtr(s string) *string { return &s }

// Message composes an RFC 2822 / MIME email message (CakePHP's Cake\Mailer\Message).
type Message struct {
	to          []Address
	from        []Address
	sender      []Address
	replyTo     []Address
	readReceipt []Address
	returnPath  []Address
	cc          []Address
	bcc         []Address

	messageID any // bool (true/false) or string ("<id@domain>")
	domain    string
	subject   string

	headerOrder []string
	headers     map[string][]string

	textMessage string
	htmlMessage string
	message     []string

	emailFormat      string
	charset          string
	headerCharset    string
	transferEncoding string
	appCharset       string

	attachmentOrder []string
	attachments     map[string]Attachment

	boundary           string
	priority           *int
	emailPattern       *string
	maxAttachmentBytes int64
}

// NewMessage constructs a Message with default settings and applies any
// provided configuration maps.
func NewMessage(config ...map[string]any) (*Message, error) {
	m := newDefaultMessage()
	for _, cfg := range config {
		if len(cfg) > 0 {
			if _, err := m.SetConfig(cfg); err != nil {
				return nil, err
			}
		}
	}
	return m, nil
}

func newDefaultMessage() *Message {
	defaultPattern := EmailPattern
	m := &Message{
		messageID:    true,
		headers:      map[string][]string{},
		emailFormat:  MessageText,
		charset:      "utf-8",
		appCharset:   "utf-8",
		attachments:  map[string]Attachment{},
		emailPattern: &defaultPattern,
	}
	if enc, ok := core.AppConfig().Read("App.encoding").(string); ok && enc != "" {
		m.appCharset = enc
		m.charset = enc
	}
	m.domain = defaultDomain()
	return m
}

func defaultDomain() string {
	host := domainPortRegexp.ReplaceAllString(os.Getenv("HTTP_HOST"), "")
	if host != "" {
		return host
	}
	if name, err := os.Hostname(); err == nil && name != "" {
		return name
	}
	return "localhost"
}

// Reset restores all internal fields to defaults for sending a new email.
func (m *Message) Reset() *Message {
	defaultPattern := EmailPattern
	m.to = nil
	m.from = nil
	m.sender = nil
	m.replyTo = nil
	m.readReceipt = nil
	m.returnPath = nil
	m.cc = nil
	m.bcc = nil
	m.messageID = true
	m.subject = ""
	m.headerOrder = nil
	m.headers = map[string][]string{}
	m.textMessage = ""
	m.htmlMessage = ""
	m.message = nil
	m.emailFormat = MessageText
	m.priority = nil
	m.charset = "utf-8"
	m.headerCharset = ""
	m.transferEncoding = ""
	m.attachmentOrder = nil
	m.attachments = map[string]Attachment{}
	m.boundary = ""
	m.emailPattern = &defaultPattern
	m.maxAttachmentBytes = 0
	return m
}

// Clone returns a deep copy of the Message.
func (m *Message) Clone() *Message {
	cp := *m
	cp.to = slices.Clone(m.to)
	cp.from = slices.Clone(m.from)
	cp.sender = slices.Clone(m.sender)
	cp.replyTo = slices.Clone(m.replyTo)
	cp.readReceipt = slices.Clone(m.readReceipt)
	cp.returnPath = slices.Clone(m.returnPath)
	cp.cc = slices.Clone(m.cc)
	cp.bcc = slices.Clone(m.bcc)
	cp.headerOrder = slices.Clone(m.headerOrder)
	cp.headers = make(map[string][]string, len(m.headers))
	for k, v := range m.headers {
		cp.headers[k] = slices.Clone(v)
	}
	cp.message = slices.Clone(m.message)
	cp.attachmentOrder = slices.Clone(m.attachmentOrder)
	cp.attachments = make(map[string]Attachment, len(m.attachments))
	for k, att := range m.attachments {
		attCopy := att
		if att.RawData != nil {
			attCopy.RawData = slices.Clone(att.RawData)
		}
		if att.ContentDisposition != nil {
			b := *att.ContentDisposition
			attCopy.ContentDisposition = &b
		}
		cp.attachments[k] = attCopy
	}
	if m.priority != nil {
		p := *m.priority
		cp.priority = &p
	}
	if m.emailPattern != nil {
		p := *m.emailPattern
		cp.emailPattern = &p
	}
	return &cp
}

// --- Address helpers ---

func addressesToMap(list []Address) map[string]string {
	out := make(map[string]string, len(list))
	for _, a := range list {
		name := a.Name
		if name == "" {
			name = a.Email
		}
		out[a.Email] = name
	}
	return out
}

func mergeAddressList(list []Address, idx map[string]int, addrs []Address, validate func(string, string) error, ctxName string) ([]Address, error) {
	for _, a := range addrs {
		if err := validate(a.Email, ctxName); err != nil {
			return nil, err
		}
		name := stripCRLF(a.Name)
		if name == "" {
			name = a.Email
		}
		if pos, ok := idx[a.Email]; ok {
			list[pos].Name = name
		} else {
			idx[a.Email] = len(list)
			list = append(list, Address{Email: a.Email, Name: name})
		}
	}
	return list, nil
}

func (m *Message) setAddressList(dst *[]Address, ctxName string, addrs []Address, replace bool) error {
	var list []Address
	var idx map[string]int
	if replace {
		list = make([]Address, 0, len(addrs))
		idx = make(map[string]int, len(addrs))
	} else {
		list = slices.Clone(*dst)
		idx = make(map[string]int, len(list))
		for i, a := range list {
			idx[a.Email] = i
		}
	}
	updated, err := mergeAddressList(list, idx, addrs, m.validateEmail, ctxName)
	if err != nil {
		return err
	}
	*dst = updated
	return nil
}

func (m *Message) setSingleAddress(dst *[]Address, ctxName string, addrs []Address, errMsg string) error {
	if len(addrs) == 0 {
		*dst = nil
		return nil
	}
	var candidate []Address
	if err := m.setAddressList(&candidate, ctxName, addrs, true); err != nil {
		return err
	}
	if len(candidate) != 1 {
		return fmt.Errorf("%w: %s", ErrInvalidArgument, errMsg)
	}
	*dst = candidate
	return nil
}

func singleAddrSlice(email string, name ...string) []Address {
	n := ""
	if len(name) > 0 {
		n = name[0]
	}
	return []Address{{Email: email, Name: n}}
}

func parseAddressInput(v any) ([]Address, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string:
		return []Address{{Email: x, Name: x}}, nil
	case Address:
		return []Address{x}, nil
	case []Address:
		return x, nil
	case []string:
		out := make([]Address, len(x))
		for i, s := range x {
			out[i] = Address{Email: s, Name: s}
		}
		return out, nil
	case map[string]string:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out := make([]Address, 0, len(x))
		for _, k := range keys {
			out = append(out, Address{Email: k, Name: x[k]})
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%w: unsupported address type %T", ErrInvalidArgument, v)
	}
}

// SetFrom sets the single "From" address.
func (m *Message) SetFrom(email string, name ...string) (*Message, error) {
	if err := m.setSingleAddress(&m.from, "from", singleAddrSlice(email, name...), "From requires only 1 email address."); err != nil {
		return m, err
	}
	return m, nil
}

// SetFromAddresses replaces the "From" address (empty clears it; more than 1 returns an error).
func (m *Message) SetFromAddresses(addrs ...Address) (*Message, error) {
	if err := m.setSingleAddress(&m.from, "from", addrs, "From requires only 1 email address."); err != nil {
		return m, err
	}
	return m, nil
}

// GetFrom returns the "From" address map.
func (m *Message) GetFrom() map[string]string { return addressesToMap(m.from) }

// OrderedFrom returns the "From" addresses in insertion order.
func (m *Message) OrderedFrom() []Address { return slices.Clone(m.from) }

// SetSender sets the single "Sender" address.
func (m *Message) SetSender(email string, name ...string) (*Message, error) {
	if err := m.setSingleAddress(&m.sender, "sender", singleAddrSlice(email, name...), "Sender requires only 1 email address."); err != nil {
		return m, err
	}
	return m, nil
}

// SetSenderAddresses replaces the "Sender" address (empty clears it; more than 1 returns an error).
func (m *Message) SetSenderAddresses(addrs ...Address) (*Message, error) {
	if err := m.setSingleAddress(&m.sender, "sender", addrs, "Sender requires only 1 email address."); err != nil {
		return m, err
	}
	return m, nil
}

// GetSender returns the "Sender" address map.
func (m *Message) GetSender() map[string]string { return addressesToMap(m.sender) }

// SetReplyTo sets the "Reply-To" address.
func (m *Message) SetReplyTo(email string, name ...string) (*Message, error) {
	if err := m.setAddressList(&m.replyTo, "replyTo", singleAddrSlice(email, name...), true); err != nil {
		return m, err
	}
	return m, nil
}

// SetReplyToAddresses replaces the "Reply-To" addresses (empty clears them).
func (m *Message) SetReplyToAddresses(addrs ...Address) (*Message, error) {
	if err := m.setAddressList(&m.replyTo, "replyTo", addrs, true); err != nil {
		return m, err
	}
	return m, nil
}

// AddReplyTo adds a "Reply-To" address.
func (m *Message) AddReplyTo(email string, name ...string) (*Message, error) {
	if err := m.setAddressList(&m.replyTo, "replyTo", singleAddrSlice(email, name...), false); err != nil {
		return m, err
	}
	return m, nil
}

// AddReplyToAddresses adds multiple "Reply-To" addresses.
func (m *Message) AddReplyToAddresses(addrs ...Address) (*Message, error) {
	if err := m.setAddressList(&m.replyTo, "replyTo", addrs, false); err != nil {
		return m, err
	}
	return m, nil
}

// GetReplyTo returns the "Reply-To" address map.
func (m *Message) GetReplyTo() map[string]string { return addressesToMap(m.replyTo) }

// OrderedReplyTo returns the "Reply-To" addresses in insertion order.
func (m *Message) OrderedReplyTo() []Address { return slices.Clone(m.replyTo) }

// SetReadReceipt sets the single "Disposition-Notification-To" address.
func (m *Message) SetReadReceipt(email string, name ...string) (*Message, error) {
	if err := m.setSingleAddress(&m.readReceipt, "readReceipt", singleAddrSlice(email, name...), "Disposition-Notification-To requires only 1 email address."); err != nil {
		return m, err
	}
	return m, nil
}

// SetReadReceiptAddresses replaces the "Disposition-Notification-To" address (empty clears it).
func (m *Message) SetReadReceiptAddresses(addrs ...Address) (*Message, error) {
	if err := m.setSingleAddress(&m.readReceipt, "readReceipt", addrs, "Disposition-Notification-To requires only 1 email address."); err != nil {
		return m, err
	}
	return m, nil
}

// GetReadReceipt returns the read receipt address map.
func (m *Message) GetReadReceipt() map[string]string { return addressesToMap(m.readReceipt) }

// SetReturnPath sets the single "Return-Path" address.
func (m *Message) SetReturnPath(email string, name ...string) (*Message, error) {
	if err := m.setSingleAddress(&m.returnPath, "returnPath", singleAddrSlice(email, name...), "Return-Path requires only 1 email address."); err != nil {
		return m, err
	}
	return m, nil
}

// SetReturnPathAddresses replaces the "Return-Path" address (empty clears it).
func (m *Message) SetReturnPathAddresses(addrs ...Address) (*Message, error) {
	if err := m.setSingleAddress(&m.returnPath, "returnPath", addrs, "Return-Path requires only 1 email address."); err != nil {
		return m, err
	}
	return m, nil
}

// GetReturnPath returns the "Return-Path" address map.
func (m *Message) GetReturnPath() map[string]string { return addressesToMap(m.returnPath) }

// OrderedReturnPath returns the "Return-Path" addresses in insertion order.
func (m *Message) OrderedReturnPath() []Address { return slices.Clone(m.returnPath) }

// SetTo sets the "To" address.
func (m *Message) SetTo(email string, name ...string) (*Message, error) {
	if err := m.setAddressList(&m.to, "to", singleAddrSlice(email, name...), true); err != nil {
		return m, err
	}
	return m, nil
}

// SetToAddresses replaces the "To" addresses (empty clears them).
func (m *Message) SetToAddresses(addrs ...Address) (*Message, error) {
	if err := m.setAddressList(&m.to, "to", addrs, true); err != nil {
		return m, err
	}
	return m, nil
}

// AddTo adds a "To" address.
func (m *Message) AddTo(email string, name ...string) (*Message, error) {
	if err := m.setAddressList(&m.to, "to", singleAddrSlice(email, name...), false); err != nil {
		return m, err
	}
	return m, nil
}

// AddToAddresses adds multiple "To" addresses.
func (m *Message) AddToAddresses(addrs ...Address) (*Message, error) {
	if err := m.setAddressList(&m.to, "to", addrs, false); err != nil {
		return m, err
	}
	return m, nil
}

// GetTo returns the "To" address map.
func (m *Message) GetTo() map[string]string { return addressesToMap(m.to) }

// OrderedTo returns the "To" addresses in insertion order.
func (m *Message) OrderedTo() []Address { return slices.Clone(m.to) }

// SetCc sets the "Cc" address.
func (m *Message) SetCc(email string, name ...string) (*Message, error) {
	if err := m.setAddressList(&m.cc, "cc", singleAddrSlice(email, name...), true); err != nil {
		return m, err
	}
	return m, nil
}

// SetCcAddresses replaces the "Cc" addresses (empty clears them).
func (m *Message) SetCcAddresses(addrs ...Address) (*Message, error) {
	if err := m.setAddressList(&m.cc, "cc", addrs, true); err != nil {
		return m, err
	}
	return m, nil
}

// AddCc adds a "Cc" address.
func (m *Message) AddCc(email string, name ...string) (*Message, error) {
	if err := m.setAddressList(&m.cc, "cc", singleAddrSlice(email, name...), false); err != nil {
		return m, err
	}
	return m, nil
}

// AddCcAddresses adds multiple "Cc" addresses.
func (m *Message) AddCcAddresses(addrs ...Address) (*Message, error) {
	if err := m.setAddressList(&m.cc, "cc", addrs, false); err != nil {
		return m, err
	}
	return m, nil
}

// GetCc returns the "Cc" address map.
func (m *Message) GetCc() map[string]string { return addressesToMap(m.cc) }

// OrderedCc returns the "Cc" addresses in insertion order.
func (m *Message) OrderedCc() []Address { return slices.Clone(m.cc) }

// SetBcc sets the "Bcc" address.
func (m *Message) SetBcc(email string, name ...string) (*Message, error) {
	if err := m.setAddressList(&m.bcc, "bcc", singleAddrSlice(email, name...), true); err != nil {
		return m, err
	}
	return m, nil
}

// SetBccAddresses replaces the "Bcc" addresses (empty clears them).
func (m *Message) SetBccAddresses(addrs ...Address) (*Message, error) {
	if err := m.setAddressList(&m.bcc, "bcc", addrs, true); err != nil {
		return m, err
	}
	return m, nil
}

// AddBcc adds a "Bcc" address.
func (m *Message) AddBcc(email string, name ...string) (*Message, error) {
	if err := m.setAddressList(&m.bcc, "bcc", singleAddrSlice(email, name...), false); err != nil {
		return m, err
	}
	return m, nil
}

// AddBccAddresses adds multiple "Bcc" addresses.
func (m *Message) AddBccAddresses(addrs ...Address) (*Message, error) {
	if err := m.setAddressList(&m.bcc, "bcc", addrs, false); err != nil {
		return m, err
	}
	return m, nil
}

// GetBcc returns the "Bcc" address map.
func (m *Message) GetBcc() map[string]string { return addressesToMap(m.bcc) }

// OrderedBcc returns the "Bcc" addresses in insertion order.
func (m *Message) OrderedBcc() []Address { return slices.Clone(m.bcc) }

// --- Email validation ---

// compilePattern translates either a Go regular expression or a PHP
// slash-delimited pattern (e.g. "/pattern/ui") into a compiled *regexp.Regexp.
func compilePattern(pattern string) (*regexp.Regexp, error) {
	expr := pattern
	if len(expr) >= 2 && expr[0] == '/' {
		if last := strings.LastIndexByte(expr[1:], '/'); last >= 0 {
			body := expr[1 : last+1]
			flags := expr[last+2:]
			body = strings.ReplaceAll(body, `\/`, `/`)
			var goFlags strings.Builder
			for i := 0; i < len(flags); i++ {
				switch flags[i] {
				case 'i', 'm', 's':
					goFlags.WriteByte(flags[i])
				}
			}
			if goFlags.Len() > 0 {
				expr = "(?" + goFlags.String() + ")" + body
			} else {
				expr = body
			}
		}
	}
	return regexp.Compile(expr)
}

// validateRFC5322Email validates an email address similarly to PHP's
// filter_var($email, FILTER_VALIDATE_EMAIL).
func validateRFC5322Email(email string) bool {
	if email == "" || len(email) > 320 || strings.ContainsAny(email, "\r\n ") {
		return false
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Name != "" || addr.Address != email {
		return false
	}
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" || domain == "" || len(local) > 64 || len(domain) > 255 {
		return false
	}
	if strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return false
	}
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return false
	}
	for label := range strings.SplitSeq(domain, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

func (m *Message) validateEmail(email, ctxName string) error {
	if email == "" {
		return fmt.Errorf("%w: the email set for `%s` is empty", ErrInvalidArgument, strings.TrimLeft(ctxName, "_"))
	}
	if strings.ContainsAny(email, "\r\n\x00") {
		return fmt.Errorf("%w: invalid email set for `%s`: you passed `%s`", ErrInvalidArgument, strings.TrimLeft(ctxName, "_"), stripCRLF(email))
	}
	if m.emailPattern == nil {
		if validateRFC5322Email(email) {
			return nil
		}
	} else {
		re, err := compilePattern(*m.emailPattern)
		if err != nil {
			return fmt.Errorf("%w: invalid email pattern: %w", ErrInvalidArgument, err)
		}
		if re.MatchString(email) {
			return nil
		}
	}
	return fmt.Errorf("%w: invalid email set for `%s`: you passed `%s`", ErrInvalidArgument, strings.TrimLeft(ctxName, "_"), email)
}

// --- Charset, Encoding, Pattern, Format, Priority, Domain, MessageID ---

// SetCharset sets the message body character set.
func (m *Message) SetCharset(charset string) *Message {
	m.charset = charset
	return m
}

// GetCharset returns the message body character set.
func (m *Message) GetCharset() string { return m.charset }

// SetHeaderCharset sets the character set for MIME-encoded headers. Empty falls back to charset.
func (m *Message) SetHeaderCharset(charset string) *Message {
	m.headerCharset = charset
	return m
}

// GetHeaderCharset returns the header character set, defaulting to GetCharset().
func (m *Message) GetHeaderCharset() string {
	if m.headerCharset != "" {
		return m.headerCharset
	}
	return m.charset
}

// SetTransferEncoding sets Content-Transfer-Encoding (nil or empty resets to auto).
func (m *Message) SetTransferEncoding(encoding *string) (*Message, error) {
	if encoding == nil || *encoding == "" {
		m.transferEncoding = ""
		return m, nil
	}
	lower := strings.ToLower(*encoding)
	if !slices.Contains(availableEncodings, lower) {
		return m, fmt.Errorf("%w: transfer encoding not available, can be: %s", ErrInvalidArgument, strings.Join(availableEncodings, ", "))
	}
	m.transferEncoding = lower
	return m, nil
}

// GetTransferEncoding returns the explicitly configured transfer encoding, or nil if automatic.
func (m *Message) GetTransferEncoding() *string {
	if m.transferEncoding == "" {
		return nil
	}
	v := m.transferEncoding
	return &v
}

// GetContentTransferEncoding returns the effective Content-Transfer-Encoding header value.
func (m *Message) GetContentTransferEncoding() string {
	if m.transferEncoding != "" {
		return m.transferEncoding
	}
	if slices.Contains(charsets8Bit, strings.ToUpper(m.charset)) {
		return "8bit"
	}
	return "7bit"
}

// GetContentTypeCharset returns the uppercased charset name for Content-Type headers,
// applying legacy Japanese compatibility mapping (ISO-2022-JP-MS -> ISO-2022-JP).
func (m *Message) GetContentTypeCharset() string {
	upper := strings.ToUpper(m.charset)
	if mapped, ok := contentTypeCharsets[upper]; ok {
		return strings.ToUpper(mapped)
	}
	return upper
}

// SetEmailPattern sets the regex used to validate email addresses (nil uses strict RFC 5322 validation).
func (m *Message) SetEmailPattern(regex *string) *Message {
	if regex == nil {
		m.emailPattern = nil
		return m
	}
	v := *regex
	m.emailPattern = &v
	return m
}

// GetEmailPattern returns the email validation regex, or nil if strict validation is active.
func (m *Message) GetEmailPattern() *string {
	if m.emailPattern == nil {
		return nil
	}
	v := *m.emailPattern
	return &v
}

// SetEmailFormat sets the message format ("text", "html", or "both").
func (m *Message) SetEmailFormat(format string) (*Message, error) {
	if !slices.Contains(availableFormats, format) {
		return m, fmt.Errorf("%w: format not available", ErrInvalidArgument)
	}
	m.emailFormat = format
	return m, nil
}

// GetEmailFormat returns the message format.
func (m *Message) GetEmailFormat() string { return m.emailFormat }

// GetBodyTypes returns the body types ("text" and/or "html") active for this message.
func (m *Message) GetBodyTypes() []string {
	if m.emailFormat == MessageBoth {
		return []string{MessageHTML, MessageText}
	}
	return []string{m.emailFormat}
}

// SetMessageID configures the Message-ID header: true generates one automatically,
// false omits it, or a string of the form "<id@domain>" sets it explicitly.
func (m *Message) SetMessageID(v any) (*Message, error) {
	switch x := v.(type) {
	case bool:
		m.messageID = x
		return m, nil
	case string:
		if strings.ContainsAny(x, "\r\n\x00") || !messageIDRegexp.MatchString(x) {
			return m, fmt.Errorf("%w: Invalid format to Message-ID. The text should be something like \"<uuid@server.com>\"", ErrInvalidArgument)
		}
		m.messageID = x
		return m, nil
	default:
		return m, fmt.Errorf("%w: Message-ID must be a bool or string", ErrInvalidArgument)
	}
}

// GetMessageID returns the configured Message-ID (bool or string).
func (m *Message) GetMessageID() any { return m.messageID }

// SetDomain sets the domain used when generating automatic Message-IDs.
func (m *Message) SetDomain(domain string) *Message {
	m.domain = stripCRLF(domain)
	return m
}

// GetDomain returns the domain used for Message-ID generation.
func (m *Message) GetDomain() string { return m.domain }

// SetPriority sets the optional X-Priority value (1 highest to 5 lowest).
func (m *Message) SetPriority(priority *int) *Message {
	if priority == nil {
		m.priority = nil
		return m
	}
	p := *priority
	m.priority = &p
	return m
}

// GetPriority returns the configured X-Priority value, or nil if unset.
func (m *Message) GetPriority() *int {
	if m.priority == nil {
		return nil
	}
	p := *m.priority
	return &p
}

// Boundary returns the current MIME boundary (empty if not yet generated).
func (m *Message) Boundary() string { return m.boundary }

// --- Subject & Header Encoding ---

// EncodeForHeader encodes text for an email header using the message's HeaderCharset.
func (m *Message) EncodeForHeader(text string) string {
	text = stripCRLF(text)
	if m.appCharset == "" {
		return text
	}
	return encodeMIMEHeader(text, m.GetHeaderCharset())
}

// DecodeForHeader decodes an RFC 2047 encoded email header back to UTF-8.
func (m *Message) DecodeForHeader(text string) string {
	if m.appCharset == "" {
		return text
	}
	return decodeMIMEHeader(text)
}

// SetSubject encodes and sets the message subject.
func (m *Message) SetSubject(subject string) *Message {
	m.subject = m.EncodeForHeader(stripCRLF(subject))
	return m
}

// GetSubject returns the encoded subject.
func (m *Message) GetSubject() string { return m.subject }

// GetOriginalSubject returns the decoded subject.
func (m *Message) GetOriginalSubject() string { return m.DecodeForHeader(m.subject) }

// --- Headers ---

func validateHeaderKey(key string) error {
	if !headerKeyRegexp.MatchString(key) {
		return fmt.Errorf("%w: the key `%s` is not a valid header key", ErrInvalidArgument, key)
	}
	return nil
}

func normalizeHeaderValues(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{stripCRLF(x)}
	case []string:
		out := make([]string, len(x))
		for i, s := range x {
			out[i] = stripCRLF(s)
		}
		return out
	default:
		return []string{stripCRLF(fmt.Sprint(v))}
	}
}

// SetHeaders replaces the custom headers on the message. Values may be string or []string.
func (m *Message) SetHeaders(headers map[string]any) (*Message, error) {
	keys := make([]string, 0, len(headers))
	for k := range headers {
		if err := validateHeaderKey(k); err != nil {
			return m, err
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	ordered := make([]Header, 0, len(keys))
	for _, k := range keys {
		ordered = append(ordered, Header{Key: k, Values: normalizeHeaderValues(headers[k])})
	}
	return m.SetHeadersOrdered(ordered)
}

func sanitizeAddresses(addrs []Address) []Address {
	if len(addrs) == 0 {
		return nil
	}
	out := make([]Address, len(addrs))
	for i, a := range addrs {
		out[i] = Address{
			Email: stripCRLF(a.Email),
			Name:  stripCRLF(a.Name),
		}
	}
	return out
}

func sanitizeHeaderValues(vals []string) []string {
	if len(vals) == 0 {
		return slices.Clone(vals)
	}
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = stripCRLF(v)
	}
	return out
}

// SetHeadersOrdered replaces the custom headers while preserving the caller's exact key order.
func (m *Message) SetHeadersOrdered(headers []Header) (*Message, error) {
	for _, h := range headers {
		if err := validateHeaderKey(h.Key); err != nil {
			return m, err
		}
	}
	m.headerOrder = make([]string, 0, len(headers))
	m.headers = make(map[string][]string, len(headers))
	for _, h := range headers {
		if _, exists := m.headers[h.Key]; !exists {
			m.headerOrder = append(m.headerOrder, h.Key)
		}
		m.headers[h.Key] = sanitizeHeaderValues(h.Values)
	}
	return m, nil
}

// AddHeaders merges custom headers into existing headers (appending slice values
// for keys that already hold multiple values, matching CakePHP's Hash::merge).
func (m *Message) AddHeaders(headers map[string]any) (*Message, error) {
	keys := make([]string, 0, len(headers))
	for k := range headers {
		if err := validateHeaderKey(k); err != nil {
			return m, err
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		newVals := normalizeHeaderValues(headers[k])
		_, isSlice := headers[k].([]string)
		if existing, ok := m.headers[k]; ok {
			if isSlice {
				m.headers[k] = append(existing, newVals...)
			} else {
				m.headers[k] = newVals
			}
		} else {
			m.headerOrder = append(m.headerOrder, k)
			m.headers[k] = newVals
		}
	}
	return m, nil
}

// FormatAddress formats an ordered list of addresses for header output.
func (m *Message) FormatAddress(addrs []Address) []string {
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		email := stripCRLF(a.Email)
		alias := stripCRLF(a.Name)
		if alias == "" || alias == email {
			out = append(out, email)
			continue
		}
		encoded := m.EncodeForHeader(alias)
		if addressQuoteRegexp.MatchString(encoded) {
			escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(encoded)
			encoded = `"` + escaped + `"`
		}
		out = append(out, fmt.Sprintf("%s <%s>", encoded, email))
	}
	return out
}

// GetHeadersOrdered builds and returns all message headers in CakePHP's canonical order.
func (m *Message) GetHeadersOrdered(include ...string) []Header {
	m.createBoundary()

	inc := make(map[string]bool, len(include))
	for _, k := range include {
		inc[k] = true
	}

	var out []Header
	seen := map[string]bool{}
	add := func(key string, vals ...string) {
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, Header{Key: key, Values: vals})
	}

	type rel struct {
		varName  string
		header   string
		addrs    []Address
		multiple bool
	}
	relations := []rel{
		{"from", "From", m.from, false},
		{"replyTo", "Reply-To", m.replyTo, true},
		{"readReceipt", "Disposition-Notification-To", m.readReceipt, false},
		{"returnPath", "Return-Path", m.returnPath, false},
		{"to", "To", m.to, true},
		{"cc", "Cc", m.cc, true},
		{"bcc", "Bcc", m.bcc, true},
	}
	for _, r := range relations {
		if !inc[r.varName] {
			continue
		}
		formatted := m.FormatAddress(r.addrs)
		if r.multiple {
			add(r.header, strings.Join(formatted, ", "))
		} else if len(formatted) > 0 {
			add(r.header, formatted[0])
		} else {
			add(r.header, "")
		}
	}

	if inc["sender"] {
		sameAsFrom := len(m.sender) > 0 && len(m.from) > 0 && m.sender[0].Email == m.from[0].Email
		if sameAsFrom || len(m.sender) == 0 {
			add("Sender", "")
		} else {
			formatted := m.FormatAddress(m.sender)
			add("Sender", formatted[0])
		}
	}

	for _, k := range m.headerOrder {
		if !seen[k] {
			add(k, slices.Clone(m.headers[k])...)
		}
	}

	if !seen["Date"] {
		add("Date", time.Now().Format(time.RFC1123Z))
	}

	if b, isBool := m.messageID.(bool); !isBool || b {
		if isBool && b {
			id := "<" + strings.ReplaceAll(utility.UUID(), "-", "") + "@" + m.domain + ">"
			m.messageID = id
		}
		if s, ok := m.messageID.(string); ok {
			add("Message-ID", s)
		}
	}

	if m.priority != nil && *m.priority != 0 {
		add("X-Priority", fmt.Sprintf("%d", *m.priority))
	}

	if inc["subject"] {
		add("Subject", m.subject)
	}

	add("MIME-Version", "1.0")
	switch {
	case len(m.attachments) > 0:
		add("Content-Type", `multipart/mixed; boundary="`+m.boundary+`"`)
	case m.emailFormat == MessageBoth:
		add("Content-Type", `multipart/alternative; boundary="`+m.boundary+`"`)
	case m.emailFormat == MessageText:
		add("Content-Type", "text/plain; charset="+m.GetContentTypeCharset())
	case m.emailFormat == MessageHTML:
		add("Content-Type", "text/html; charset="+m.GetContentTypeCharset())
	}
	add("Content-Transfer-Encoding", m.GetContentTransferEncoding())

	return out
}

// GetHeaders returns message headers as a map[string]any (string for single-value
// headers, []string when a header has multiple values).
func (m *Message) GetHeaders(include ...string) map[string]any {
	ordered := m.GetHeadersOrdered(include...)
	out := make(map[string]any, len(ordered))
	for _, h := range ordered {
		if len(h.Values) == 1 {
			out[h.Key] = h.Values[0]
		} else if len(h.Values) == 0 {
			out[h.Key] = ""
		} else {
			out[h.Key] = slices.Clone(h.Values)
		}
	}
	return out
}

// GetHeadersString renders headers into a single string separated by eol (default "\r\n"),
// optionally running each value through callback. Empty values are omitted.
func (m *Message) GetHeadersString(include []string, eol string, callback func(string) string) string {
	if eol == "" {
		eol = "\r\n"
	}
	ordered := m.GetHeadersOrdered(include...)
	var lines []string
	for _, h := range ordered {
		for _, val := range h.Values {
			if callback != nil {
				val = callback(val)
			}
			val = stripCRLF(val)
			if val == "" {
				continue
			}
			lines = append(lines, h.Key+": "+val)
		}
	}
	return strings.Join(lines, eol)
}

// --- Attachments ---

func detectFileMimetype(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".php":
		return "text/x-php"
	case ".txt":
		return "text/plain"
	case ".gif":
		return "image/gif"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	}
	if ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			if base, _, ok := strings.Cut(mt, ";"); ok {
				return strings.TrimSpace(base)
			}
			return mt
		}
	}
	f, err := os.Open(path)
	if err == nil {
		defer func() { _ = f.Close() }()
		var buf [512]byte
		n, _ := f.Read(buf[:])
		if n > 0 {
			ct := http.DetectContentType(buf[:n])
			if base, _, ok := strings.Cut(ct, ";"); ok {
				return strings.TrimSpace(base)
			}
			return ct
		}
	}
	return "application/octet-stream"
}

func normalizeAttachment(name string, att Attachment) (string, Attachment, error) {
	hasFile := att.File != ""
	hasUploaded := att.Uploaded != nil
	hasRawData := att.RawData != nil
	hasEncodedData := att.Data != ""

	switch {
	case hasUploaded:
		if att.Mimetype == "" {
			att.Mimetype = att.Uploaded.ClientMediaType()
		}
		if name == "" {
			name = att.Uploaded.ClientFilename()
		}
	case hasFile:
		orig := att.File
		resolved, err := filepath.EvalSymlinks(orig)
		if err != nil {
			resolved = orig
		}
		abs, err := filepath.Abs(resolved)
		if err != nil {
			return "", Attachment{}, fmt.Errorf("%w: File not found: `%s`", ErrInvalidArgument, orig)
		}
		if _, err := os.Stat(abs); err != nil {
			return "", Attachment{}, fmt.Errorf("%w: File not found: `%s`", ErrInvalidArgument, orig)
		}
		att.File = abs
		if name == "" {
			name = filepath.Base(abs)
		}
		if att.Mimetype == "" {
			att.Mimetype = detectFileMimetype(abs)
		}
	case hasRawData:
		if name == "" {
			return "", Attachment{}, fmt.Errorf("%w: no filename specified", ErrInvalidArgument)
		}
		att.Data = chunkSplitBase64(att.RawData, 76, "\r\n")
		att.RawData = nil
	case hasEncodedData:
		if name == "" {
			return "", Attachment{}, fmt.Errorf("%w: no filename specified", ErrInvalidArgument)
		}
	default:
		return "", Attachment{}, fmt.Errorf("%w: no file or data specified", ErrInvalidArgument)
	}

	if att.Mimetype == "" {
		att.Mimetype = "application/octet-stream"
	}
	att.Name = name
	return name, att, nil
}

// SetAttachments replaces the message's attachments.
func (m *Message) SetAttachments(attachments ...Attachment) (*Message, error) {
	order := make([]string, 0, len(attachments))
	result := make(map[string]Attachment, len(attachments))
	for _, att := range attachments {
		name, norm, err := normalizeAttachment(att.Name, att)
		if err != nil {
			return m, err
		}
		if _, exists := result[name]; !exists {
			order = append(order, name)
		}
		result[name] = norm
	}
	m.attachmentOrder = order
	m.attachments = result
	return m, nil
}

// SetAttachmentsAny accepts CakePHP-style untyped attachment definitions
// (file path strings, UploadedFile, Attachment, or maps with "file"/"data"/"mimetype"/"contentId"/"contentDisposition").
func (m *Message) SetAttachmentsAny(items []any) (*Message, error) {
	parsed, err := parseAttachmentsAny(items)
	if err != nil {
		return m, err
	}
	return m.SetAttachments(parsed...)
}

func parseAttachmentsAny(items []any) ([]Attachment, error) {
	out := make([]Attachment, 0, len(items))
	for _, item := range items {
		switch x := item.(type) {
		case Attachment:
			out = append(out, x)
		case string:
			out = append(out, Attachment{File: x})
		case UploadedFile:
			out = append(out, Attachment{Uploaded: x})
		case map[string]any:
			att, err := attachmentFromMap("", x)
			if err != nil {
				return nil, err
			}
			out = append(out, att)
		default:
			return nil, fmt.Errorf("%w: file must be a filepath or UploadedFileInterface instance, found `%s` instead", ErrInvalidArgument, phpTypeName(x))
		}
	}
	return out, nil
}

func attachmentFromMap(name string, m map[string]any) (Attachment, error) {
	var att Attachment
	att.Name = name
	if n, ok := m["name"].(string); ok && n != "" {
		att.Name = n
	}
	if mt, ok := m["mimetype"].(string); ok {
		att.Mimetype = mt
	}
	if cid, ok := m["contentId"].(string); ok {
		att.ContentID = cid
	}
	if cd, ok := m["contentDisposition"].(bool); ok {
		att.ContentDisposition = &cd
	}
	if f, exists := m["file"]; exists && f != nil {
		switch fv := f.(type) {
		case string:
			att.File = fv
		case UploadedFile:
			att.Uploaded = fv
		default:
			return Attachment{}, fmt.Errorf("%w: file must be a filepath or UploadedFileInterface instance, found `%s` instead", ErrInvalidArgument, phpTypeName(fv))
		}
	} else if d, exists := m["data"]; exists && d != nil {
		switch dv := d.(type) {
		case []byte:
			att.RawData = dv
		case string:
			att.RawData = []byte(dv)
		default:
			return Attachment{}, fmt.Errorf("%w: attachment data must be string or []byte", ErrInvalidArgument)
		}
	}
	return att, nil
}

func phpTypeName(v any) string {
	switch v.(type) {
	case bool:
		return "boolean"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return "integer"
	case float32, float64:
		return "double"
	case string:
		return "string"
	case nil:
		return "NULL"
	default:
		return fmt.Sprintf("%T", v)
	}
}

// AddAttachments adds attachments to the existing attachments map (matching CakePHP's addAttachments).
func (m *Message) AddAttachments(attachments ...Attachment) (*Message, error) {
	for _, att := range attachments {
		name, norm, err := normalizeAttachment(att.Name, att)
		if err != nil {
			return m, err
		}
		if _, exists := m.attachments[name]; !exists {
			m.attachmentOrder = append(m.attachmentOrder, name)
		}
		m.attachments[name] = norm
	}
	return m, nil
}

// AddAttachment adds a single file or UploadedFile attachment with optional metadata.
func (m *Message) AddAttachment(source any, name, mimetype, contentID string, contentDisposition *bool) (*Message, error) {
	att := Attachment{
		Name:               name,
		Mimetype:           mimetype,
		ContentID:          contentID,
		ContentDisposition: contentDisposition,
	}
	switch s := source.(type) {
	case string:
		att.File = s
	case UploadedFile:
		att.Uploaded = s
	default:
		return m, fmt.Errorf("%w: file must be a filepath or UploadedFileInterface instance, found `%s` instead", ErrInvalidArgument, phpTypeName(s))
	}
	return m.AddAttachments(att)
}

// SetMaxAttachmentBytes overrides the per-attachment raw byte size limit
// enforced when Message.MarshalJSON embeds attachments. Non-positive values
// revert to DefaultMaxSerializedAttachmentBytes.
func (m *Message) SetMaxAttachmentBytes(limit int64) *Message {
	m.maxAttachmentBytes = limit
	return m
}

// MaxAttachmentBytes returns the effective per-attachment raw byte limit
// enforced by Message.MarshalJSON.
func (m *Message) MaxAttachmentBytes() int64 {
	if m.maxAttachmentBytes > 0 {
		return m.maxAttachmentBytes
	}
	return DefaultMaxSerializedAttachmentBytes
}

// GetAttachments returns a copy of all attachments keyed by filename.
func (m *Message) GetAttachments() map[string]Attachment {
	out := make(map[string]Attachment, len(m.attachments))
	for k, v := range m.attachments {
		out[k] = v
	}
	return out
}

// OrderedAttachments returns attachments in insertion order.
func (m *Message) OrderedAttachments() []Attachment {
	out := make([]Attachment, 0, len(m.attachmentOrder))
	for _, k := range m.attachmentOrder {
		out = append(out, m.attachments[k])
	}
	return out
}

// --- Body & MIME Generation ---

// SetBody sets text and/or html body content, normalizing line endings, converting
// to the configured charset, and wrapping lines to RFC 2822 LineLengthMust.
func (m *Message) SetBody(content map[string]string) (*Message, error) {
	for typ, text := range content {
		if !slices.Contains(availableFormats, typ) {
			return m, fmt.Errorf("%w: invalid message type `%s`, valid types are `text`, `html`", ErrInvalidArgument, typ)
		}
		text = strings.ReplaceAll(text, "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
		encoded, err := m.encodeString(text, m.GetCharset())
		if err != nil {
			return m, err
		}
		wrapped := m.Wrap(encoded, LineLengthMust)
		joined := strings.TrimRight(strings.Join(wrapped, "\n"), "\n")
		switch typ {
		case MessageText:
			m.textMessage = joined
		case MessageHTML:
			m.htmlMessage = joined
		}
	}
	m.boundary = ""
	m.message = nil
	return m, nil
}

// SetBodyText sets the plain-text body.
func (m *Message) SetBodyText(content string) (*Message, error) {
	return m.SetBody(map[string]string{MessageText: content})
}

// SetBodyHtml sets the HTML body.
func (m *Message) SetBodyHtml(content string) (*Message, error) {
	return m.SetBody(map[string]string{MessageHTML: content})
}

// GetBodyText returns the prepared plain-text body.
func (m *Message) GetBodyText() string { return m.textMessage }

// GetBodyHtml returns the prepared HTML body.
func (m *Message) GetBodyHtml() string { return m.htmlMessage }

// GetBody generates (once, cached until SetBody/Reset) and returns the message body lines.
func (m *Message) GetBody() []string {
	if len(m.message) == 0 {
		m.message = m.generateMessage()
	}
	return slices.Clone(m.message)
}

// GetBodyString returns the generated body joined with eol (default "\r\n").
func (m *Message) GetBodyString(eol ...string) string {
	sep := "\r\n"
	if len(eol) > 0 && eol[0] != "" {
		sep = eol[0]
	}
	return strings.Join(m.GetBody(), sep)
}

func (m *Message) encodeString(text, charset string) (string, error) {
	if strings.EqualFold(m.appCharset, charset) {
		return text, nil
	}
	from := m.appCharset
	if from == "" {
		from = "UTF-8"
	}
	return convertCharset(text, from, charset)
}

func (m *Message) createBoundary() {
	if m.boundary == "" && (len(m.attachments) > 0 || m.emailFormat == MessageBoth) {
		var b [16]byte
		_, _ = rand.Read(b[:])
		m.boundary = hex.EncodeToString(b[:])
	}
}

func (m *Message) encodeBodyContent(content string) string {
	wire := strings.ReplaceAll(content, "\n", "\r\n")
	switch m.GetContentTransferEncoding() {
	case "base64":
		return strings.TrimRight(chunkSplitBase64([]byte(wire), 76, "\n"), "\n")
	case "quoted-printable":
		return strings.ReplaceAll(encodeQuotedPrintable(wire), "\r\n", "\n")
	default:
		return content
	}
}

func (m *Message) generateMessage() []string {
	m.createBoundary()
	var msg []string

	hasInlineAttachments := false
	for _, k := range m.attachmentOrder {
		if m.attachments[k].ContentID != "" {
			hasInlineAttachments = true
			break
		}
	}
	hasAttachments := len(m.attachments) > 0
	hasMultipleTypes := m.emailFormat == MessageBoth
	multiPart := hasAttachments || hasMultipleTypes

	boundary := m.boundary
	relBoundary := boundary
	textBoundary := boundary

	if hasInlineAttachments {
		msg = append(msg, "--"+boundary)
		msg = append(msg, `Content-Type: multipart/related; boundary="rel-`+boundary+`"`)
		msg = append(msg, "")
		relBoundary = "rel-" + boundary
		textBoundary = "rel-" + boundary
	}

	if hasMultipleTypes && hasAttachments {
		msg = append(msg, "--"+relBoundary)
		msg = append(msg, `Content-Type: multipart/alternative; boundary="alt-`+boundary+`"`)
		msg = append(msg, "")
		textBoundary = "alt-" + boundary
	}

	if m.emailFormat == MessageText || m.emailFormat == MessageBoth {
		if multiPart {
			msg = append(msg, "--"+textBoundary)
			msg = append(msg, "Content-Type: text/plain; charset="+m.GetContentTypeCharset())
			msg = append(msg, "Content-Transfer-Encoding: "+m.GetContentTransferEncoding())
			msg = append(msg, "")
		}
		msg = append(msg, strings.Split(m.encodeBodyContent(m.textMessage), "\n")...)
		msg = append(msg, "", "")
	}

	if m.emailFormat == MessageHTML || m.emailFormat == MessageBoth {
		if multiPart {
			msg = append(msg, "--"+textBoundary)
			msg = append(msg, "Content-Type: text/html; charset="+m.GetContentTypeCharset())
			msg = append(msg, "Content-Transfer-Encoding: "+m.GetContentTransferEncoding())
			msg = append(msg, "")
		}
		msg = append(msg, strings.Split(m.encodeBodyContent(m.htmlMessage), "\n")...)
		msg = append(msg, "", "")
	}

	if textBoundary != relBoundary {
		msg = append(msg, "--"+textBoundary+"--", "")
	}

	if hasInlineAttachments {
		msg = append(msg, m.attachInlineFiles(relBoundary)...)
		msg = append(msg, "", "--"+relBoundary+"--", "")
	}

	if hasAttachments {
		msg = append(msg, m.attachFiles(boundary)...)
	}

	if hasAttachments || hasMultipleTypes {
		msg = append(msg, "", "--"+boundary+"--", "")
	}

	return msg
}

func readAttachmentBase64(att Attachment, maxBytes int64) (string, error) {
	if att.Data != "" {
		if maxBytes > 0 {
			if maxBytes <= (math.MaxInt64-16)/2 && int64(len(att.Data)) > maxBytes*2+16 {
				return "", fmt.Errorf("%w: %q exceeds %d bytes", ErrAttachmentTooLarge, att.Name, maxBytes)
			}
			if base64DecodedSize(att.Data) > maxBytes {
				return "", fmt.Errorf("%w: %q exceeds %d bytes", ErrAttachmentTooLarge, att.Name, maxBytes)
			}
		}
		return att.Data, nil
	}
	if len(att.RawData) > 0 {
		if maxBytes > 0 && int64(len(att.RawData)) > maxBytes {
			return "", fmt.Errorf("%w: %q exceeds %d bytes", ErrAttachmentTooLarge, att.Name, maxBytes)
		}
		return chunkSplitBase64(att.RawData, 76, "\r\n"), nil
	}
	var raw []byte
	if att.Uploaded != nil {
		rc, err := att.Uploaded.Open()
		if err != nil {
			return "", fmt.Errorf("mailer: open attachment %q: %w", att.Name, err)
		}
		defer func() { _ = rc.Close() }()
		raw, err = readAllWithLimit(rc, maxBytes, att.Name)
		if err != nil {
			return "", err
		}
	} else if att.File != "" {
		f, err := os.Open(att.File)
		if err != nil {
			return "", fmt.Errorf("mailer: open attachment %q: %w", att.Name, err)
		}
		defer func() { _ = f.Close() }()
		if maxBytes > 0 {
			if info, statErr := f.Stat(); statErr == nil && info.Size() > maxBytes {
				return "", fmt.Errorf("%w: %q is %d bytes (limit %d)", ErrAttachmentTooLarge, att.Name, info.Size(), maxBytes)
			}
		}
		raw, err = readAllWithLimit(f, maxBytes, att.Name)
		if err != nil {
			return "", err
		}
	}
	return chunkSplitBase64(raw, 76, "\r\n"), nil
}

func readAllWithLimit(r io.Reader, maxBytes int64, name string) ([]byte, error) {
	if maxBytes <= 0 {
		raw, err := io.ReadAll(r)
		if err != nil {
			return nil, fmt.Errorf("mailer: read attachment %q: %w", name, err)
		}
		return raw, nil
	}
	limit := maxBytes
	if limit < math.MaxInt64 {
		limit++
	}
	raw, err := io.ReadAll(io.LimitReader(r, limit))
	if err != nil {
		return nil, fmt.Errorf("mailer: read attachment %q: %w", name, err)
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%w: %q exceeds %d bytes", ErrAttachmentTooLarge, name, maxBytes)
	}
	return raw, nil
}

func base64DecodedSize(encoded string) int64 {
	var nonWS int64
	var trailingEq int64
	for i := range len(encoded) {
		c := encoded[i]
		if c == '\r' || c == '\n' || c == ' ' || c == '\t' {
			continue
		}
		nonWS++
		if c == '=' {
			trailingEq++
		} else {
			trailingEq = 0
		}
	}
	if nonWS == 0 {
		return 0
	}
	if nonWS%4 != 0 {
		return (nonWS * 3) / 4
	}
	if trailingEq > 2 {
		trailingEq = 2
	}
	decoded := (nonWS / 4) * 3
	if decoded > trailingEq {
		return decoded - trailingEq
	}
	return 0
}

func stripCRLF(s string) string {
	return strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(s)
}

func formatDispositionFilename(filename, headerCharset string) string {
	cleaned := strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(filename)
	transliterated := utility.Transliterate(cleaned)
	// Ensure fallback filename parameter is strictly ASCII.
	asciiFallback := strings.Map(func(r rune) rune {
		if r >= utf8.RuneSelf {
			return -1
		}
		return r
	}, transliterated)
	res := fmt.Sprintf(`filename="%s"`, asciiFallback)
	if headerCharset != "" && filename != asciiFallback {
		res += fmt.Sprintf("; filename*=%s''%s", strings.ToLower(headerCharset), rawURLEncode(filename))
	}
	return res
}

// rawURLEncode encodes bytes according to RFC 3986 (PHP's rawurlencode).
func rawURLEncode(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			sb.WriteByte(c)
		} else {
			fmt.Fprintf(&sb, "%%%02X", c)
		}
	}
	return sb.String()
}

func formatAttachmentPart(disposition, filename, mimetype, contentID, data, headerCharset string) string {
	var sb strings.Builder
	if disposition != "" {
		sb.WriteString("Content-Disposition: ")
		sb.WriteString(stripCRLF(disposition))
		if filename != "" {
			sb.WriteString("; ")
			sb.WriteString(formatDispositionFilename(filename, headerCharset))
		}
		sb.WriteString("\r\n")
	}
	if mimetype != "" {
		sb.WriteString("Content-Type: ")
		sb.WriteString(stripCRLF(mimetype))
		sb.WriteString("\r\n")
	}
	sb.WriteString("Content-Transfer-Encoding: base64\r\n")
	if contentID != "" {
		sb.WriteString("Content-ID: <")
		sb.WriteString(stripCRLF(contentID))
		sb.WriteString(">\r\n")
	}
	sb.WriteString("\r\n")
	sb.WriteString(data)
	return sb.String()
}

func (m *Message) attachFiles(boundary string) []string {
	var msg []string
	for _, name := range m.attachmentOrder {
		att := m.attachments[name]
		if att.ContentID != "" {
			continue
		}
		data, _ := readAttachmentBase64(att, m.maxAttachmentBytes)
		hasDisp := att.ContentDisposition == nil || *att.ContentDisposition
		disp := ""
		fn := ""
		if hasDisp {
			disp = "attachment"
			fn = name
		}
		msg = append(msg, "--"+boundary)
		msg = append(msg, formatAttachmentPart(disp, fn, att.Mimetype, "", data, m.GetHeaderCharset()))
		msg = append(msg, "")
	}
	return msg
}

func (m *Message) attachInlineFiles(boundary string) []string {
	var msg []string
	for _, name := range m.attachmentOrder {
		att := m.attachments[name]
		if att.ContentID == "" {
			continue
		}
		data, _ := readAttachmentBase64(att, m.maxAttachmentBytes)
		msg = append(msg, "--"+boundary)
		msg = append(msg, formatAttachmentPart("inline", name, att.Mimetype, att.ContentID, data, m.GetHeaderCharset()))
		msg = append(msg, "")
	}
	return msg
}

// Wrap wraps message lines to wrapLength following RFC 2822 Section 2.1.1
// while avoiding breaking inside HTML tags (port of CakePHP's Message::wrap).
func (m *Message) Wrap(message string, wrapLength int) []string {
	if wrapLength <= 0 {
		wrapLength = LineLengthMust
	}
	if message == "" {
		return []string{""}
	}
	message = strings.ReplaceAll(message, "\r\n", "\n")
	message = strings.ReplaceAll(message, "\r", "\n")
	lines := strings.Split(message, "\n")
	var formatted []string
	cut := wrapLength == LineLengthMust

	for _, line := range lines {
		if line == "" {
			formatted = append(formatted, "")
			continue
		}
		if len(line) < wrapLength {
			formatted = append(formatted, line)
			continue
		}
		if !htmlTagRegexp.MatchString(line) {
			formatted = append(formatted, strings.Split(utility.WordWrap(line, wrapLength, "\n", cut), "\n")...)
			continue
		}

		tagOpen := false
		tmpLine := ""
		tag := ""
		tmpLineLength := 0
		for i := 0; i < len(line); i++ {
			ch := line[i]
			if tagOpen {
				tag += string(ch)
				if ch == '>' {
					tagLength := len(tag)
					if tagLength+tmpLineLength < wrapLength {
						tmpLine += tag
						tmpLineLength += tagLength
					} else {
						if tmpLineLength > 0 {
							formatted = append(formatted, strings.Split(utility.WordWrap(strings.TrimSpace(tmpLine), wrapLength, "\n", cut), "\n")...)
							tmpLine = ""
							tmpLineLength = 0
						}
						if tagLength > wrapLength {
							formatted = append(formatted, tag)
						} else {
							tmpLine = tag
							tmpLineLength = tagLength
						}
					}
					tag = ""
					tagOpen = false
				}
				continue
			}
			if ch == '<' {
				tagOpen = true
				tag = "<"
				continue
			}
			if ch == ' ' && tmpLineLength >= wrapLength {
				formatted = append(formatted, tmpLine)
				tmpLineLength = 0
				continue
			}
			tmpLine += string(ch)
			tmpLineLength++
			if tmpLineLength == wrapLength {
				var nextChar byte
				if i+1 < len(line) {
					nextChar = line[i+1]
				}
				if nextChar == ' ' || nextChar == '<' {
					formatted = append(formatted, strings.TrimSpace(tmpLine))
					tmpLine = ""
					tmpLineLength = 0
					if nextChar == ' ' {
						i++
					}
				} else {
					lastSpace := strings.LastIndexByte(tmpLine, ' ')
					if lastSpace < 0 {
						continue
					}
					formatted = append(formatted, strings.TrimSpace(tmpLine[:lastSpace]))
					tmpLine = tmpLine[lastSpace+1:]
					tmpLineLength = len(tmpLine)
				}
			}
		}
		if tmpLine != "" {
			formatted = append(formatted, tmpLine)
		}
	}
	formatted = append(formatted, "")
	return formatted
}

// --- Configuration & Serialization ---

// SetConfig applies CakePHP-style configuration keys to the Message.
func (m *Message) SetConfig(config map[string]any) (*Message, error) {
	// Apply pattern and charsets first so subsequent address/subject/body calls use them.
	if v, ok := config["emailPattern"]; ok {
		switch p := v.(type) {
		case nil:
			m.SetEmailPattern(nil)
		case string:
			m.SetEmailPattern(&p)
		case *string:
			m.SetEmailPattern(p)
		default:
			return m, fmt.Errorf("%w: emailPattern must be string or nil", ErrInvalidArgument)
		}
	}
	if v, ok := config["charset"].(string); ok {
		m.SetCharset(v)
	}
	if v, ok := config["headerCharset"].(string); ok {
		m.SetHeaderCharset(v)
	}
	if v, ok := config["transferEncoding"]; ok {
		switch te := v.(type) {
		case nil:
			if _, err := m.SetTransferEncoding(nil); err != nil {
				return m, err
			}
		case string:
			if _, err := m.SetTransferEncoding(&te); err != nil {
				return m, err
			}
		case *string:
			if _, err := m.SetTransferEncoding(te); err != nil {
				return m, err
			}
		default:
			return m, fmt.Errorf("%w: transferEncoding must be string or nil", ErrInvalidArgument)
		}
	}
	if v, ok := config["domain"].(string); ok {
		m.SetDomain(v)
	}
	if v, ok := config["messageId"]; ok && v != nil {
		if _, err := m.SetMessageID(v); err != nil {
			return m, err
		}
	}
	if v, ok := config["emailFormat"].(string); ok {
		if _, err := m.SetEmailFormat(v); err != nil {
			return m, err
		}
	}
	if v, ok := config["priority"]; ok && v != nil {
		switch p := v.(type) {
		case int:
			m.SetPriority(&p)
		case *int:
			m.SetPriority(p)
		}
	}
	if v, ok := config["from"]; ok && v != nil {
		addrs, err := parseAddressInput(v)
		if err != nil {
			return m, err
		}
		if _, err := m.SetFromAddresses(addrs...); err != nil {
			return m, err
		}
	}
	if v, ok := config["sender"]; ok && v != nil {
		addrs, err := parseAddressInput(v)
		if err != nil {
			return m, err
		}
		if _, err := m.SetSenderAddresses(addrs...); err != nil {
			return m, err
		}
	}
	if v, ok := config["to"]; ok && v != nil {
		addrs, err := parseAddressInput(v)
		if err != nil {
			return m, err
		}
		if _, err := m.SetToAddresses(addrs...); err != nil {
			return m, err
		}
	}
	if v, ok := config["replyTo"]; ok && v != nil {
		addrs, err := parseAddressInput(v)
		if err != nil {
			return m, err
		}
		if _, err := m.SetReplyToAddresses(addrs...); err != nil {
			return m, err
		}
	}
	if v, ok := config["readReceipt"]; ok && v != nil {
		addrs, err := parseAddressInput(v)
		if err != nil {
			return m, err
		}
		if _, err := m.SetReadReceiptAddresses(addrs...); err != nil {
			return m, err
		}
	}
	if v, ok := config["returnPath"]; ok && v != nil {
		addrs, err := parseAddressInput(v)
		if err != nil {
			return m, err
		}
		if _, err := m.SetReturnPathAddresses(addrs...); err != nil {
			return m, err
		}
	}
	if v, ok := config["cc"]; ok && v != nil {
		addrs, err := parseAddressInput(v)
		if err != nil {
			return m, err
		}
		if _, err := m.SetCcAddresses(addrs...); err != nil {
			return m, err
		}
	}
	if v, ok := config["bcc"]; ok && v != nil {
		addrs, err := parseAddressInput(v)
		if err != nil {
			return m, err
		}
		if _, err := m.SetBccAddresses(addrs...); err != nil {
			return m, err
		}
	}
	if v, ok := config["subject"].(string); ok {
		m.SetSubject(v)
	}
	if v, ok := config["attachments"]; ok && v != nil {
		switch atts := v.(type) {
		case []Attachment:
			if _, err := m.SetAttachments(atts...); err != nil {
				return m, err
			}
		case []any:
			if _, err := m.SetAttachmentsAny(atts); err != nil {
				return m, err
			}
		case []string:
			list := make([]Attachment, len(atts))
			for i, p := range atts {
				list[i] = Attachment{File: p}
			}
			if _, err := m.SetAttachments(list...); err != nil {
				return m, err
			}
		case map[string]any:
			keys := make([]string, 0, len(atts))
			for k := range atts {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			list := make([]Attachment, 0, len(keys))
			for _, k := range keys {
				switch val := atts[k].(type) {
				case string:
					list = append(list, Attachment{Name: k, File: val})
				case map[string]any:
					a, err := attachmentFromMap(k, val)
					if err != nil {
						return m, err
					}
					list = append(list, a)
				default:
					return m, fmt.Errorf("%w: invalid attachment entry for %q", ErrInvalidArgument, k)
				}
			}
			if _, err := m.SetAttachments(list...); err != nil {
				return m, err
			}
		}
	}
	if v, ok := config["headers"]; ok && v != nil {
		switch h := v.(type) {
		case map[string]any:
			if _, err := m.SetHeaders(h); err != nil {
				return m, err
			}
		case map[string]string:
			conv := make(map[string]any, len(h))
			for k, val := range h {
				conv[k] = val
			}
			if _, err := m.SetHeaders(conv); err != nil {
				return m, err
			}
		case []Header:
			if _, err := m.SetHeadersOrdered(h); err != nil {
				return m, err
			}
		}
	}
	return m, nil
}

// SerializableProperties lists the property names persisted by Message JSON serialization
// (matching CakePHP's Message::$serializableProperties).
var SerializableProperties = []string{
	"to", "from", "sender", "replyTo", "cc", "bcc", "subject",
	"returnPath", "readReceipt", "emailFormat", "emailPattern", "domain",
	"attachments", "messageId", "headers", "appCharset", "charset", "headerCharset",
	"textMessage", "htmlMessage",
}

type serializedMessage struct {
	To            []Address    `json:"to,omitempty"`
	From          []Address    `json:"from,omitempty"`
	Sender        []Address    `json:"sender,omitempty"`
	ReplyTo       []Address    `json:"replyTo,omitempty"`
	Cc            []Address    `json:"cc,omitempty"`
	Bcc           []Address    `json:"bcc,omitempty"`
	Subject       string       `json:"subject,omitempty"`
	ReturnPath    []Address    `json:"returnPath,omitempty"`
	ReadReceipt   []Address    `json:"readReceipt,omitempty"`
	EmailFormat   string       `json:"emailFormat,omitempty"`
	EmailPattern  *string      `json:"emailPattern,omitempty"`
	Domain        string       `json:"domain,omitempty"`
	Attachments   []Attachment `json:"attachments,omitempty"`
	MessageID     any          `json:"messageId,omitempty"`
	Headers       []Header     `json:"headers,omitempty"`
	AppCharset    string       `json:"appCharset,omitempty"`
	Charset       string       `json:"charset,omitempty"`
	HeaderCharset string       `json:"headerCharset,omitempty"`
	TextMessage   string       `json:"textMessage,omitempty"`
	HTMLMessage   string       `json:"htmlMessage,omitempty"`
}

// MarshalJSON serializes the message's persistent properties to JSON, embedding
// file attachment contents as base64 data (CakePHP's Message::jsonSerialize).
func (m *Message) MarshalJSON() ([]byte, error) {
	maxBytes := m.MaxAttachmentBytes()
	atts := make([]Attachment, 0, len(m.attachmentOrder))
	for _, name := range m.attachmentOrder {
		att := m.attachments[name]
		data, err := readAttachmentBase64(att, maxBytes)
		if err != nil {
			return nil, err
		}
		cp := Attachment{
			Name:               name,
			Data:               data,
			Mimetype:           att.Mimetype,
			ContentID:          att.ContentID,
			ContentDisposition: att.ContentDisposition,
		}
		atts = append(atts, cp)
	}
	hdrs := make([]Header, 0, len(m.headerOrder))
	for _, k := range m.headerOrder {
		hdrs = append(hdrs, Header{Key: k, Values: slices.Clone(m.headers[k])})
	}
	s := serializedMessage{
		To:            m.to,
		From:          m.from,
		Sender:        m.sender,
		ReplyTo:       m.replyTo,
		Cc:            m.cc,
		Bcc:           m.bcc,
		Subject:       m.subject,
		ReturnPath:    m.returnPath,
		ReadReceipt:   m.readReceipt,
		EmailFormat:   m.emailFormat,
		EmailPattern:  m.emailPattern,
		Domain:        m.domain,
		Attachments:   atts,
		MessageID:     m.messageID,
		Headers:       hdrs,
		AppCharset:    m.appCharset,
		Charset:       m.charset,
		HeaderCharset: m.headerCharset,
		TextMessage:   m.textMessage,
		HTMLMessage:   m.htmlMessage,
	}
	return json.Marshal(s)
}

// UnmarshalJSON restores a Message from JSON produced by MarshalJSON.
func (m *Message) UnmarshalJSON(data []byte) error {
	var s serializedMessage
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	m.Reset()
	m.to = sanitizeAddresses(s.To)
	m.from = sanitizeAddresses(s.From)
	m.sender = sanitizeAddresses(s.Sender)
	m.replyTo = sanitizeAddresses(s.ReplyTo)
	m.cc = sanitizeAddresses(s.Cc)
	m.bcc = sanitizeAddresses(s.Bcc)
	m.subject = stripCRLF(s.Subject)
	m.returnPath = sanitizeAddresses(s.ReturnPath)
	m.readReceipt = sanitizeAddresses(s.ReadReceipt)
	if s.EmailFormat != "" {
		m.emailFormat = s.EmailFormat
	}
	m.emailPattern = s.EmailPattern
	if s.Domain != "" {
		m.domain = stripCRLF(s.Domain)
	}
	if s.MessageID != nil {
		if idStr, ok := s.MessageID.(string); ok {
			m.messageID = stripCRLF(idStr)
		} else {
			m.messageID = s.MessageID
		}
	}
	if len(s.Headers) > 0 {
		m.headerOrder = make([]string, 0, len(s.Headers))
		m.headers = make(map[string][]string, len(s.Headers))
		for _, h := range s.Headers {
			if err := validateHeaderKey(h.Key); err != nil {
				return err
			}
			m.headerOrder = append(m.headerOrder, h.Key)
			m.headers[h.Key] = sanitizeHeaderValues(h.Values)
		}
	}
	if s.AppCharset != "" {
		m.appCharset = s.AppCharset
	}
	if s.Charset != "" {
		m.charset = s.Charset
	}
	m.headerCharset = s.HeaderCharset
	m.textMessage = s.TextMessage
	m.htmlMessage = s.HTMLMessage
	if len(s.Attachments) > 0 {
		m.attachmentOrder = make([]string, 0, len(s.Attachments))
		m.attachments = make(map[string]Attachment, len(s.Attachments))
		for _, att := range s.Attachments {
			m.attachmentOrder = append(m.attachmentOrder, att.Name)
			m.attachments[att.Name] = att
		}
	}
	m.boundary = ""
	m.message = nil
	return nil
}

// CreateFromArray restores message fields from a serialized map (CakePHP's Message::createFromArray).
func (m *Message) CreateFromArray(data map[string]any) (*Message, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return m, err
	}
	if err := m.UnmarshalJSON(raw); err != nil {
		return m, err
	}
	return m, nil
}

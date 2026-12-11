package client

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/utility/cakehash"
)

var newlineStripper = strings.NewReplacer("\r", "", "\n", "")

// Field is an ordered key/value pair for FormData and query-string encoding
// when deterministic field order is desired over Go map iteration order.
type Field struct {
	Name  string
	Value any
}

// FormDataPart represents a single part of a multipart/form-data body,
// porting Cake\Http\Client\FormDataPart.
type FormDataPart struct {
	name             string
	value            string
	disposition      string
	charset          string
	contentType      string
	filename         string
	transferEncoding string
	contentID        string
}

// NewFormDataPart creates a FormDataPart with default disposition "form-data".
func NewFormDataPart(name, value string) *FormDataPart {
	return &FormDataPart{
		name:        name,
		value:       value,
		disposition: "form-data",
	}
}

// NewFormDataPartWithOptions creates a FormDataPart with explicit disposition and charset.
func NewFormDataPartWithOptions(name, value, disposition, charset string) *FormDataPart {
	return &FormDataPart{
		name:        name,
		value:       value,
		disposition: disposition,
		charset:     charset,
	}
}

// Name returns the part's field name.
func (p *FormDataPart) Name() string { return p.name }

// Value returns the part's body value.
func (p *FormDataPart) Value() string { return p.value }

// Disposition returns the Content-Disposition type.
func (p *FormDataPart) Disposition() string { return p.disposition }

// SetDisposition updates the Content-Disposition type and returns p.
func (p *FormDataPart) SetDisposition(disposition string) *FormDataPart {
	p.disposition = disposition
	return p
}

// ContentID returns the Content-ID value.
func (p *FormDataPart) ContentID() string { return p.contentID }

// SetContentID updates the Content-ID value and returns p.
func (p *FormDataPart) SetContentID(id string) *FormDataPart {
	p.contentID = id
	return p
}

// Filename returns the part's filename parameter.
func (p *FormDataPart) Filename() string { return p.filename }

// SetFilename updates the part's filename parameter and returns p.
func (p *FormDataPart) SetFilename(filename string) *FormDataPart {
	p.filename = filename
	return p
}

// Type returns the Content-Type header value for the part.
func (p *FormDataPart) Type() string { return p.contentType }

// SetType updates the Content-Type header value for the part and returns p.
func (p *FormDataPart) SetType(contentType string) *FormDataPart {
	p.contentType = contentType
	return p
}

// TransferEncoding returns the Content-Transfer-Encoding header value.
func (p *FormDataPart) TransferEncoding() string { return p.transferEncoding }

// SetTransferEncoding updates the Content-Transfer-Encoding header value and returns p.
func (p *FormDataPart) SetTransferEncoding(enc string) *FormDataPart {
	p.transferEncoding = enc
	return p
}

// String formats the part for inclusion in a multipart HTTP request body.
func (p *FormDataPart) String() string {
	var b strings.Builder
	if p.disposition != "" {
		b.WriteString("Content-Disposition: ")
		b.WriteString(newlineStripper.Replace(p.disposition))
		if p.name != "" {
			b.WriteString("; ")
			b.WriteString(p.headerParameterToString("name", p.name))
		}
		if p.filename != "" {
			b.WriteString("; ")
			b.WriteString(p.headerParameterToString("filename", p.filename))
		}
		b.WriteString("\r\n")
	}
	if p.contentType != "" {
		b.WriteString("Content-Type: ")
		b.WriteString(newlineStripper.Replace(p.contentType))
		b.WriteString("\r\n")
	}
	if p.transferEncoding != "" {
		b.WriteString("Content-Transfer-Encoding: ")
		b.WriteString(newlineStripper.Replace(p.transferEncoding))
		b.WriteString("\r\n")
	}
	if p.contentID != "" {
		b.WriteString("Content-ID: <")
		b.WriteString(newlineStripper.Replace(p.contentID))
		b.WriteString(">\r\n")
	}
	b.WriteString("\r\n")
	b.WriteString(p.value)
	return b.String()
}

func (p *FormDataPart) headerParameterToString(name, value string) string {
	cleaned := strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(value)
	transliterated := utility.Transliterate(cleaned)
	out := fmt.Sprintf(`%s="%s"`, name, transliterated)
	if p.charset != "" && value != transliterated {
		out += fmt.Sprintf("; %s*=%s''%s", name, strings.ToLower(p.charset), utility.RawURLEncode(value))
	}
	return out
}

// FormData builds application/x-www-form-urlencoded or multipart/form-data
// request bodies, porting Cake\Http\Client\FormData.
type FormData struct {
	boundary   string
	parts      []*FormDataPart
	hasFile    bool
	hasComplex bool
}

// NewFormData creates an empty FormData builder.
func NewFormData() *FormData {
	return &FormData{}
}

// Boundary returns the 32-character hex multipart boundary, generating it
// lazily on first call.
func (f *FormData) Boundary() string {
	if f.boundary != "" {
		return f.boundary
	}
	var buf [16]byte
	_, _ = rand.Read(buf[:])
	f.boundary = hex.EncodeToString(buf[:])
	return f.boundary
}

// NewPart creates a FormDataPart without adding it to f.
func (f *FormData) NewPart(name, value string) *FormDataPart {
	return NewFormDataPart(name, value)
}

// AddPart appends an explicit FormDataPart, switching the output to multipart
// encoding, and returns f.
func (f *FormData) AddPart(part *FormDataPart) *FormData {
	if part == nil {
		return f
	}
	f.hasComplex = true
	f.parts = append(f.parts, part)
	return f
}

// Add appends a field (scalar, nested map/slice/fields, *FormDataPart,
// *cakehttp.UploadedFile, *os.File, or io.Reader) and returns f.
func (f *FormData) Add(name string, value any) *FormData {
	switch v := value.(type) {
	case *FormDataPart:
		return f.AddPart(v)
	case *cakehttp.UploadedFile:
		_, _ = f.AddFile(name, v)
		return f
	case *os.File:
		_, _ = f.AddFile(name, v)
		return f
	case io.Reader:
		_, _ = f.AddFile(name, v)
		return f
	case []Field:
		f.AddRecursive(name, v)
		return f
	case map[string]any, []any, []string, cakehash.Container:
		f.AddRecursive(name, v)
		return f
	default:
		f.parts = append(f.parts, f.NewPart(name, formatScalar(v)))
		return f
	}
}

// AddMany adds multiple fields from a map[string]any (in sorted key order for
// determinism), []Field (in slice order), or cakehash.Container, returning f.
func (f *FormData) AddMany(data any) *FormData {
	switch d := data.(type) {
	case []Field:
		for _, field := range d {
			f.Add(field.Name, field.Value)
		}
	case map[string]any:
		keys := make([]string, 0, len(d))
		for k := range d {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			f.Add(k, d[k])
		}
	case cakehash.Container:
		for k, v := range cakehash.Each(d) {
			f.Add(k, v)
		}
	default:
		if cakehash.IsContainer(d) {
			for k, v := range cakehash.Each(d) {
				f.Add(k, v)
			}
		}
	}
	return f
}

// AddRecursive recursively adds nested maps, slices, or []Field values using
// bracket notation (name[child][0]).
func (f *FormData) AddRecursive(name string, value any) *FormData {
	switch v := value.(type) {
	case []Field:
		for _, field := range v {
			key := field.Name
			if name != "" {
				key = name + "[" + key + "]"
			}
			f.Add(key, field.Value)
		}
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			key := k
			if name != "" {
				key = name + "[" + k + "]"
			}
			f.Add(key, v[k])
		}
	case []any:
		for i, item := range v {
			key := strconv.Itoa(i)
			if name != "" {
				key = name + "[" + key + "]"
			}
			f.Add(key, item)
		}
	case []string:
		for i, item := range v {
			key := strconv.Itoa(i)
			if name != "" {
				key = name + "[" + key + "]"
			}
			f.Add(key, item)
		}
	case cakehash.Container:
		for k, item := range cakehash.Each(v) {
			key := k
			if name != "" {
				key = name + "[" + k + "]"
			}
			f.Add(key, item)
		}
	default:
		f.Add(name, value)
	}
	return f
}

// AddFile adds a file upload part from a file path (string, optional "@" prefix),
// *os.File, *cakehttp.UploadedFile, or io.Reader.
func (f *FormData) AddFile(name string, value any) (*FormDataPart, error) {
	f.hasFile = true
	f.hasComplex = true

	var (
		filename    string
		contentType string
		content     []byte
		err         error
	)

	switch v := value.(type) {
	case *cakehttp.UploadedFile:
		filename = v.ClientFilename()
		contentType = v.ClientMediaType()
		rc, openErr := v.Stream()
		if openErr != nil {
			return nil, openErr
		}
		content, err = io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
	case *os.File:
		if statName := v.Name(); statName != "" {
			filename = filepath.Base(statName)
		}
		_, _ = v.Seek(0, io.SeekStart)
		content, err = io.ReadAll(v)
		if err != nil {
			return nil, err
		}
		_, _ = v.Seek(0, io.SeekStart)
		contentType = detectFileContentType(filename, content)
	case string:
		path := strings.TrimPrefix(v, "@")
		filename = filepath.Base(path)
		content, err = os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		contentType = detectFileContentType(filename, content)
	case io.Reader:
		content, err = io.ReadAll(v)
		if err != nil {
			return nil, err
		}
		contentType = detectFileContentType("", content)
	default:
		return nil, fmt.Errorf("%w: unsupported file value type %T", ErrClient, value)
	}

	if contentType == "" {
		contentType = "application/octet-stream"
	}

	part := f.NewPart(name, string(content))
	part.SetType(contentType)
	if filename != "" {
		part.SetFilename(filename)
	}
	f.parts = append(f.parts, part)
	return part, nil
}

func detectFileContentType(filename string, content []byte) string {
	if len(content) > 0 {
		detected := http.DetectContentType(content)
		if strings.HasPrefix(detected, "text/plain") && isASCII(content) {
			return "text/plain; charset=us-ascii"
		}
		return detected
	}
	if ext := filepath.Ext(filename); ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			return mt
		}
	}
	return "application/octet-stream"
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// Count returns the number of parts currently in f.
func (f *FormData) Count() int { return len(f.parts) }

// HasFile reports whether any file upload part was added.
func (f *FormData) HasFile() bool { return f.hasFile }

// IsMultipart reports whether the body will be encoded as multipart/form-data.
func (f *FormData) IsMultipart() bool { return f.hasFile || f.hasComplex }

// ContentType returns either "application/x-www-form-urlencoded" or
// "multipart/form-data; boundary=<boundary>".
func (f *FormData) ContentType() string {
	if !f.IsMultipart() {
		return "application/x-www-form-urlencoded"
	}
	return "multipart/form-data; boundary=" + f.Boundary()
}

// String renders the form body as URL-encoded or multipart/form-data.
func (f *FormData) String() string {
	if f.IsMultipart() {
		boundary := f.Boundary()
		var b strings.Builder
		for _, part := range f.parts {
			b.WriteString("--")
			b.WriteString(boundary)
			b.WriteString("\r\n")
			b.WriteString(part.String())
			b.WriteString("\r\n")
		}
		b.WriteString("--")
		b.WriteString(boundary)
		b.WriteString("--\r\n")
		return b.String()
	}

	pairs := make([]string, 0, len(f.parts))
	for _, part := range f.parts {
		pairs = append(pairs, url.QueryEscape(part.name)+"="+url.QueryEscape(part.value))
	}
	return strings.Join(pairs, "&")
}

func formatScalar(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case bool:
		if x {
			return "1"
		}
		return ""
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case fmt.Stringer:
		return x.String()
	default:
		return fmt.Sprint(v)
	}
}

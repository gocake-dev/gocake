package cakexml

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/ianaindex"
)

// BuildOptions are Xml::build's options for string input. Array input
// goes to FromArray, and the 'return' option has no counterpart: there
// is one Document type.
type BuildOptions struct {
	// ReadFile reads input as a file path when such a file exists.
	// Leave it off for untrusted input: it gives access to local files.
	ReadFile bool
	// LoadEntities expands the internal entities the DOCTYPE declares.
	// External entities (SYSTEM, PUBLIC) are never loaded.
	LoadEntities bool
	// ParseHuge lifts the limits on nesting depth and text length, like
	// LIBXML_PARSEHUGE.
	ParseHuge bool
}

// libxml's limits, without and with XML_PARSE_HUGE.
const (
	maxDepth      = 256
	maxDepthHuge  = 2048
	maxTextLength = 10_000_000
	maxTextHuge   = 1_000_000_000
)

// ErrReadFile is returned by Build with ReadFile when a path exists on disk
// (such as a directory or unreadable file) but its contents cannot be read
// (CakePHP's CakeException "Cannot read file content of", distinct from ErrXML).
var ErrReadFile = errors.New("cakexml: cannot read file")

// Build parses an XML string, or with ReadFile the file input names,
// into a Document. Input without a '<' that is not a file to read is an
// error, as is input that is not well-formed XML.
func Build(input string, opts BuildOptions) (*Document, error) {
	if opts.ReadFile {
		if _, err := os.Stat(input); err == nil {
			content, err := os.ReadFile(input)
			if err != nil {
				return nil, fmt.Errorf("%w: Cannot read file content of `%s`: %w", ErrReadFile, input, err)
			}
			return load(content, opts)
		}
	}
	if strings.Contains(input, "<") {
		return load([]byte(input), opts)
	}
	return nil, fmt.Errorf("%w: XML cannot be read", ErrXML)
}

// load parses input, wrapping a parse error as Xml::load does.
func load(input []byte, opts BuildOptions) (*Document, error) {
	doc, err := parse(input, opts)
	if err != nil {
		return nil, fmt.Errorf("%w: Xml cannot be read. %w", ErrXML, err)
	}
	return doc, nil
}

// parser builds a Document from encoding/xml's raw tokens. RawToken keeps
// prefixes as written; the parser checks what Token would (end tags
// matching start tags) and what libxml adds (one root, no text outside
// it, no duplicate attributes, the depth and text limits).
type parser struct {
	dec      *xml.Decoder
	doc      *Document
	stack    []*Element
	opts     BuildOptions
	depth    int
	maxText  int
	sawRoot  bool
	sawToken bool
	pending  pendingText
	entities *entityCounter
	// input and rec hold the bytes the decoder reads, so that a start
	// tag can be read again (attrValue): input up to a switch of
	// encoding, rec after it.
	input    []byte
	rec      *recorder
	tagStart int64
}

func parse(input []byte, opts BuildOptions) (*Document, error) {
	input = bytes.TrimPrefix(input, []byte("\xef\xbb\xbf"))
	p := &parser{
		doc:     &Document{Version: "1.0"},
		opts:    opts,
		depth:   maxDepth,
		maxText: maxTextLength,
	}
	if opts.ParseHuge {
		p.depth, p.maxText = maxDepthHuge, maxTextHuge
	}
	p.input = input
	entities := map[string]string{}
	var raw io.Reader = bytes.NewReader(input)
	var counting *countingReader
	if opts.LoadEntities {
		p.entities = newEntityCounter(entities, len(input))
		counting = &countingReader{r: raw, c: p.entities}
		raw = counting
	}
	p.dec = xml.NewDecoder(raw)
	p.dec.CharsetReader = func(label string, r io.Reader) (io.Reader, error) {
		decoded, err := charsetReader(label, r)
		if err != nil {
			return nil, err
		}
		if counting != nil {
			counting.off = true
			p.entities.reset()
			decoded = &countingReader{r: decoded, c: p.entities}
		}
		p.rec = &recorder{r: bufio.NewReader(decoded), base: p.dec.InputOffset()}
		return p.rec, nil
	}
	p.dec.Strict = true
	p.dec.Entity = entities
	for {
		p.tagStart = p.dec.InputOffset()
		if p.rec != nil {
			p.rec.discard(p.tagStart)
		}
		tok, err := p.dec.RawToken()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if err := p.token(tok); err != nil {
			return nil, err
		}
		p.sawToken = true
	}
	if len(p.stack) > 0 {
		return nil, p.syntaxError("premature end of data in tag %s", p.stack[len(p.stack)-1].Name)
	}
	p.pending.flush()
	if !p.sawRoot {
		return nil, p.syntaxError("start tag expected, '<' not found")
	}
	bindNamespaces(p.doc.Root(), nil)
	return p.doc, nil
}

func (p *parser) token(tok xml.Token) error {
	switch t := tok.(type) {
	case xml.StartElement:
		return p.start(t)
	case xml.EndElement:
		name := qname(t.Name)
		if len(p.stack) == 0 || p.stack[len(p.stack)-1].Name != name {
			return p.syntaxError("unexpected end tag </%s>", name)
		}
		p.stack = p.stack[:len(p.stack)-1]
	case xml.CharData:
		return p.text(string(t))
	case xml.Comment:
		p.add(Comment(string(t)))
	case xml.ProcInst:
		if t.Target == "xml" {
			return p.declaration(string(t.Inst))
		}
		p.add(ProcInst{Target: t.Target, Inst: string(t.Inst)})
	case xml.Directive:
		if err := p.directive(string(t)); err != nil {
			return err
		}
		p.add(Directive(string(t)))
	}
	return nil
}

func (p *parser) start(t xml.StartElement) error {
	if len(p.stack) == 0 && p.sawRoot {
		return p.syntaxError("extra content at the end of the document")
	}
	if len(p.stack) >= p.depth {
		return p.syntaxError("excessive depth in document: %d", p.depth)
	}
	e := &Element{Name: qname(t.Name)}
	seen := make(map[string]bool, len(t.Attr))
	var raw [][]byte
	for i, a := range t.Attr {
		name := qname(a.Name)
		if seen[name] {
			return p.syntaxError("attribute %s redefined", name)
		}
		seen[name] = true
		value := a.Value
		// A tab or line end may have been written as one (normalised to a
		// space) or as a character reference (kept): only the tag as
		// written tells.
		if strings.ContainsAny(value, "\t\n\r") {
			if raw == nil {
				raw = rawAttrValues(p.tag())
			}
			if i < len(raw) {
				value = p.attrValue(raw[i])
			}
		}
		e.Attrs = append(e.Attrs, Attr{Name: name, Value: value})
	}
	p.add(e)
	p.stack = append(p.stack, e)
	p.sawRoot = true
	return nil
}

func (p *parser) text(s string) error {
	if len(p.stack) == 0 {
		if strings.Trim(s, " \t\r\n") != "" {
			if p.sawRoot {
				return p.syntaxError("extra content at the end of the document")
			}
			return p.syntaxError("start tag expected, '<' not found")
		}
		return nil
	}
	if p.pending.add(p.stack[len(p.stack)-1], s, false) > p.maxText {
		return p.syntaxError("text node too long, use the ParseHuge option")
	}
	return nil
}

func (p *parser) add(n Node) {
	p.pending.flush()
	if len(p.stack) == 0 {
		p.doc.Children = append(p.doc.Children, n)
		return
	}
	parent := p.stack[len(p.stack)-1]
	parent.Children = append(parent.Children, n)
}

var declAttr = regexp.MustCompile(`(version|encoding)\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// declaration reads the version and encoding of the XML declaration,
// which must come first.
func (p *parser) declaration(inst string) error {
	if p.sawToken {
		return p.syntaxError("XML declaration allowed only at the start of the document")
	}
	for _, m := range declAttr.FindAllStringSubmatch(inst, -1) {
		v := m[2] + m[3]
		if m[1] == "version" {
			p.doc.Version = v
		} else {
			p.doc.Encoding = v
		}
	}
	return nil
}

var entityDecl = regexp.MustCompile(`<!ENTITY\s+(%\s+)?([^\s%"'>]+)\s+(?:"([^"]*)"|'([^']*)'|(?:SYSTEM|PUBLIC)\b)`)

// directive records the general entities a DOCTYPE declares. Without
// LoadEntities a reference to one reads as nothing, as SimpleXML shows an
// unexpanded entity; with it an internal entity expands character references
// and general entity references as libxml does, and what the references
// expand to is capped (entityCounter). External entities are never fetched.
func (p *parser) directive(d string) error {
	if !strings.HasPrefix(d, "DOCTYPE") {
		return nil
	}
	var order []string
	raw := map[string]string{}
	for _, m := range entityDecl.FindAllStringSubmatch(internalSubset(d), -1) {
		if m[1] != "" {
			continue
		}
		name := m[2]
		if _, exists := raw[name]; exists {
			continue // XML 1.0 §4.2: first declaration wins
		}
		order = append(order, name)
		if p.opts.LoadEntities {
			raw[name] = expandCharRefs(m[3] + m[4])
		} else {
			raw[name] = ""
		}
	}
	if !p.opts.LoadEntities {
		for _, name := range order {
			p.dec.Entity[name] = ""
		}
		return nil
	}
	resolved := map[string]string{}
	visiting := map[string]bool{}
	limit := p.entities.limit
	var resolve func(name string) (string, error)
	resolve = func(name string) (string, error) {
		if v, ok := resolved[name]; ok {
			return v, nil
		}
		if visiting[name] {
			return "", p.syntaxError("entity %s references itself", name)
		}
		visiting[name] = true
		defer delete(visiting, name)
		src := raw[name]
		var b strings.Builder
		for i := 0; i < len(src); {
			if src[i] != '&' {
				b.WriteByte(src[i])
				i++
				if b.Len() > limit {
					return "", errAmplification
				}
				continue
			}
			end := strings.IndexByte(src[i:], ';')
			if end < 0 {
				b.WriteString(src[i:])
				break
			}
			ref := src[i+1 : i+end]
			i += end + 1
			var rep string
			if s, ok := predefinedEntities[ref]; ok {
				rep = s
			} else if _, ok := raw[ref]; ok {
				var err error
				rep, err = resolve(ref)
				if err != nil {
					return "", err
				}
			} else if existing, ok := p.dec.Entity[ref]; ok {
				rep = existing
			} else {
				rep = "&" + ref + ";"
			}
			if b.Len()+len(rep) > limit {
				return "", errAmplification
			}
			b.WriteString(rep)
		}
		val := b.String()
		resolved[name] = val
		return val, nil
	}
	for _, name := range order {
		val, err := resolve(name)
		if err != nil {
			return err
		}
		p.dec.Entity[name] = val
		if p.entities != nil {
			if err := p.entities.declare(name); err != nil {
				return err
			}
		}
	}
	return nil
}

// expandCharRefs decodes &#N; and &#xH; character references in an entity
// value literal (XML 1.0 §4.4.5).
func expandCharRefs(s string) string {
	if !strings.Contains(s, "&#") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '&' && i+1 < len(s) && s[i+1] == '#' {
			if end := strings.IndexByte(s[i:], ';'); end > 2 {
				num := s[i+2 : i+end]
				base := 10
				if hex, ok := strings.CutPrefix(num, "x"); ok {
					num, base = hex, 16
				}
				if n, err := strconv.ParseInt(num, base, 32); err == nil && n >= 0 && n <= utf8.MaxRune {
					b.WriteRune(rune(n))
					i += end + 1
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// tag is the start tag the decoder has just read, as written (after the
// switch to a declared encoding, as decoded).
func (p *parser) tag() []byte {
	end := p.dec.InputOffset()
	if p.rec != nil && p.tagStart >= p.rec.base {
		return p.rec.buf[p.tagStart-p.rec.base : end-p.rec.base]
	}
	return p.input[p.tagStart:end]
}

// rawAttrValues are the attribute values of a start tag as written,
// between their quotes, in order. The decoder has checked the tag.
func rawAttrValues(tag []byte) [][]byte {
	isSpace := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
	i := 1
	for i < len(tag) && !isSpace(tag[i]) && tag[i] != '/' && tag[i] != '>' {
		i++
	}
	var values [][]byte
	for {
		for i < len(tag) && isSpace(tag[i]) {
			i++
		}
		if i >= len(tag) || tag[i] == '/' || tag[i] == '>' {
			return values
		}
		eq := bytes.IndexByte(tag[i:], '=')
		if eq < 0 {
			return values
		}
		i += eq + 1
		for i < len(tag) && isSpace(tag[i]) {
			i++
		}
		if i >= len(tag) {
			return values
		}
		end := bytes.IndexByte(tag[i+1:], tag[i])
		if end < 0 {
			return values
		}
		values = append(values, tag[i+1:i+1+end])
		i += end + 2
	}
}

// attrValue is an attribute value as libxml normalises it: a tab, line
// end (CR LF as one) or newline written as such is a space, one written
// as a character reference is kept, and the whitespace of an entity's
// replacement text is spaces.
func (p *parser) attrValue(raw []byte) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; c {
		case '\r':
			b.WriteByte(' ')
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i++
			}
		case '\n', '\t':
			b.WriteByte(' ')
		case '&':
			end := bytes.IndexByte(raw[i:], ';')
			if end < 0 {
				b.Write(raw[i:])
				return b.String()
			}
			b.WriteString(p.reference(string(raw[i+1 : i+end])))
			i += end
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

var predefinedEntities = map[string]string{"lt": "<", "gt": ">", "amp": "&", "apos": "'", "quot": `"`}

// reference is the text of a reference the decoder has accepted.
func (p *parser) reference(name string) string {
	if num, ok := strings.CutPrefix(name, "#"); ok {
		base := 10
		if hex, ok := strings.CutPrefix(num, "x"); ok {
			num, base = hex, 16
		}
		n, err := strconv.ParseInt(num, base, 32)
		if err != nil || n < 0 || n > utf8.MaxRune {
			return ""
		}
		return string(rune(n))
	}
	if s, ok := predefinedEntities[name]; ok {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, p.dec.Entity[name])
}

// recorder keeps the bytes the decoder reads after a switch of encoding,
// from base on; discard drops those before a token that has begun.
type recorder struct {
	r    *bufio.Reader
	buf  []byte
	base int64
}

func (r *recorder) ReadByte() (byte, error) {
	c, err := r.r.ReadByte()
	if err == nil {
		r.buf = append(r.buf, c)
	}
	return c, err
}

func (r *recorder) Read(b []byte) (int, error) {
	n, err := r.r.Read(b)
	r.buf = append(r.buf, b[:n]...)
	return n, err
}

func (r *recorder) discard(offset int64) {
	if n := offset - r.base; n > 0 && n <= int64(len(r.buf)) {
		r.buf = append(r.buf[:0], r.buf[n:]...)
		r.base = offset
	}
}

// internalSubset is the part of a DOCTYPE from its '[' on, where
// declarations are: the quoted ids before it may hold any text.
func internalSubset(d string) string {
	for i := 0; i < len(d); i++ {
		switch d[i] {
		case '[':
			return d[i:]
		case '"', '\'':
			end := strings.IndexByte(d[i+1:], d[i])
			if end < 0 {
				return ""
			}
			i += end + 1
		}
	}
	return ""
}

// syntaxError reports a well-formedness error the parser finds itself
// as encoding/xml reports its own, with the line.
func (p *parser) syntaxError(format string, args ...any) error {
	line, _ := p.dec.InputPos()
	return &xml.SyntaxError{Msg: fmt.Sprintf(format, args...), Line: line}
}

func qname(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	return n.Space + ":" + n.Local
}

// charsetReader decodes a document declared in another encoding than
// UTF-8.
func charsetReader(label string, input io.Reader) (io.Reader, error) {
	enc, err := ianaindex.IANA.Encoding(label)
	if err != nil || enc == nil {
		return nil, fmt.Errorf("unsupported encoding %s", label)
	}
	return enc.NewDecoder().Reader(input), nil
}

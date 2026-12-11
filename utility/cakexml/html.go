package cakexml

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// HTMLOptions are Xml::loadHtml's options. CakePHP's loadEntities has no
// counterpart: HTML has no entity declarations, and its character
// references are always decoded.
type HTMLOptions struct {
	// ParseHuge lifts the limits on nesting depth and text length, like
	// LIBXML_PARSEHUGE.
	ParseHuge bool
}

// LoadHTML parses an HTML string into a Document, as DOMDocument's
// loadHTML does: the markup is tokenized by golang.org/x/net/html and the
// tree is built by libxml's HTML rules, so omitted html, head, body and p
// elements are implied, start tags close the elements they end, and
// unexpected end tags are ignored. Malformed markup is not an error; input
// with no element, and input past the depth and text limits, is.
func LoadHTML(input string, opts HTMLOptions) (*Document, error) {
	if input == "" {
		return nil, fmt.Errorf("%w: Xml cannot be read. the HTML is empty", ErrXML)
	}
	doc, err := parseHTML(input, opts)
	if err != nil {
		return nil, fmt.Errorf("%w: Xml cannot be read. %w", ErrXML, err)
	}
	return doc, nil
}

// errHTML is a reason libxml gives up on an HTML document.
var errHTML = errors.New("html")

// htmlParser is a port of libxml's HTML tree construction (HTMLparser.c:
// htmlAutoClose, htmlCheckImplied, htmlCheckParagraph, htmlParseEndTag,
// areBlanks) over x/net/html's tokens.
type htmlParser struct {
	doc   *Document
	stack []*Element
	// state is libxml's ctxt->html: 3 once a head was opened, 10 once a
	// body was, so neither is implied twice.
	state int
	// discarded counts misplaced html, head and body start tags, whose
	// end tags are dropped too.
	discarded int
	doctype   *Doctype
	pending   pendingText
	maxDepth  int
	maxText   int
}

func parseHTML(input string, opts HTMLOptions) (*Document, error) {
	p := &htmlParser{
		doc:      &Document{Version: "1.0", Standalone: true},
		maxDepth: maxDepth,
		maxText:  maxTextLength,
	}
	if opts.ParseHuge {
		p.maxDepth, p.maxText = maxDepthHuge, maxTextHuge
	}
	z := html.NewTokenizer(strings.NewReader(input))
	offset := 0
	for {
		// libxml reads the content of script and style raw up to the first
		// "</" and a letter, and the end tag there is an ordinary one: the
		// tokenizer restarts after the raw text.
		if name := p.current(); name == "script" || name == "style" {
			end := rawTextEnd(input[offset:])
			if end > 0 {
				if err := p.cdata(input[offset : offset+end]); err != nil {
					return nil, err
				}
			}
			offset += end
			z = html.NewTokenizer(strings.NewReader(input[offset:]))
		}
		tt := z.Next()
		raw := z.Raw()
		offset += len(raw)
		var err error
		switch tt {
		case html.ErrorToken:
			if !errors.Is(z.Err(), io.EOF) {
				return nil, z.Err()
			}
			return p.finish()
		case html.TextToken:
			// libxml hands a character reference to the tree on its own,
			// never as whitespace to drop.
			// The tokenizer's Text would turn CR LF into LF; libxml keeps it.
			ref := bytes.IndexByte(raw, '&') >= 0
			err = p.text(html.UnescapeString(string(raw)), ref, offset == len(input))
		case html.StartTagToken, html.SelfClosingTagToken:
			name, attrs := tagOf(z)
			// Title, textarea and the like hold markup for libxml; script
			// and style are read above.
			z.NextIsNotRawText()
			err = p.start(name, attrs, tt == html.SelfClosingTagToken)
		case html.EndTagToken:
			name, _ := z.TagName()
			p.end(htmlName(string(name)))
		case html.CommentToken:
			p.markup(raw)
		case html.DoctypeToken:
			p.doctype = parseDoctype(string(raw))
		}
		if err != nil {
			return nil, err
		}
	}
}

// rawTextEnd is where the raw text of a script or style element ends.
func rawTextEnd(s string) int {
	for i := 0; i+2 < len(s); i++ {
		if s[i] == '<' && s[i+1] == '/' && (s[i+2]|0x20 >= 'a' && s[i+2]|0x20 <= 'z') {
			return i
		}
	}
	return len(s)
}

// tagOf reads the current tag's name and attributes; a repeated attribute
// is dropped, as libxml does. The tokenizer reads <a x> and <a x=""> alike,
// so a boolean attribute written empty reads as its name too.
//
// Names are libxml's: the tokenizer reads a name up to a space, libxml
// only the letters, digits and ":-_." it allows, and skips the rest. An
// attribute whose name was cut so has no value; one without such a name
// is dropped, as is one whose name is not an XML Name (".x", which libxml
// keeps and writes as XML that is not well-formed).
func tagOf(z *html.Tokenizer) (string, []Attr) {
	name, more := z.TagName()
	var attrs []Attr
	seen := map[string]bool{}
	for more {
		var rawKey, value []byte
		rawKey, value, more = z.TagAttr()
		key := htmlName(string(rawKey))
		if key != string(rawKey) {
			value = nil
		}
		if !validName(key) {
			continue
		}
		// libxml gives a boolean attribute without a value its name.
		if len(value) == 0 && htmlBoolean[key] {
			value = []byte(key)
		}
		if !seen[key] {
			seen[key] = true
			attrs = append(attrs, Attr{Name: key, Value: string(value)})
		}
	}
	return htmlName(string(name)), attrs
}

// htmlName is the part of a name the tokenizer read that libxml's
// htmlParseHTMLName reads: an ASCII letter, '_', ':' or '.', then letters,
// digits and ":-_.".
func htmlName(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == ':' || c == '.' ||
			i > 0 && (c >= '0' && c <= '9' || c == '-')
		if !ok {
			return s[:i]
		}
	}
	return s
}

func (p *htmlParser) finish() (*Document, error) {
	p.pending.flush()
	p.stack = nil
	if p.doc.Root() == nil {
		return nil, fmt.Errorf("%w: Document is empty", errHTML)
	}
	doctype := Doctype{Name: "html", PublicID: "-//W3C//DTD HTML 4.0 Transitional//EN",
		SystemID: "http://www.w3.org/TR/REC-html40/loose.dtd"}
	if p.doctype != nil {
		doctype = *p.doctype
	}
	p.doc.Children = slices.Insert(p.doc.Children, 0, Node(doctype))
	return p.doc, nil
}

func (p *htmlParser) current() string {
	if len(p.stack) == 0 {
		return ""
	}
	return p.stack[len(p.stack)-1].Name
}

func (p *htmlParser) open(name string) bool {
	return slices.ContainsFunc(p.stack, func(e *Element) bool { return e.Name == name })
}

func (p *htmlParser) add(n Node) {
	p.pending.flush()
	if len(p.stack) == 0 {
		p.doc.Children = append(p.doc.Children, n)
		return
	}
	parent := p.stack[len(p.stack)-1]
	parent.Children = append(parent.Children, n)
}

func (p *htmlParser) push(name string, attrs []Attr) error {
	if len(p.stack) >= p.maxDepth {
		return fmt.Errorf("%w: Excessive depth in document: %d use the ParseHuge option", errHTML, p.maxDepth)
	}
	switch {
	case name == "head" && p.state < 3:
		p.state = 3
	case name == "body" && p.state < 10:
		p.state = 10
	}
	e := &Element{Name: name, Attrs: attrs}
	p.add(e)
	p.stack = append(p.stack, e)
	return nil
}

func (p *htmlParser) pop() { p.stack = p.stack[:len(p.stack)-1] }

func (p *htmlParser) start(name string, attrs []Attr, selfClosing bool) error {
	p.autoClose(name)
	if err := p.checkImplied(name); err != nil {
		return err
	}
	// No html below the top, no head but directly in html, no second body.
	if (name == "html" && len(p.stack) > 0) ||
		(name == "head" && len(p.stack) != 1) ||
		(name == "body" && p.open("body")) {
		p.discarded++
		return nil
	}
	if err := p.push(name, attrs); err != nil {
		return err
	}
	if selfClosing || htmlVoid[name] {
		p.pop()
	}
	return nil
}

// autoClose ends the open elements the new tag closes (htmlAutoClose).
func (p *htmlParser) autoClose(name string) {
	for len(p.stack) > 0 && htmlStartCloses(name, p.current()) {
		p.pop()
	}
}

// checkImplied opens the html, head or body element the new tag needs
// (htmlCheckImplied).
func (p *htmlParser) checkImplied(name string) error {
	if name == "html" {
		return nil
	}
	if len(p.stack) == 0 {
		if err := p.push("html", nil); err != nil {
			return err
		}
	}
	if name == "body" || name == "head" {
		return nil
	}
	if len(p.stack) <= 1 && htmlHeadContent[name] {
		if p.state >= 3 {
			return nil
		}
		return p.push("head", nil)
	}
	if name == "noframes" || name == "frame" || name == "frameset" || p.state >= 10 {
		return nil
	}
	if p.open("body") || p.open("head") {
		return nil
	}
	return p.push("body", nil)
}

// checkParagraph opens a p for text with no element to hold it, or in
// html or head (htmlCheckParagraph).
func (p *htmlParser) checkParagraph() error {
	if tag := p.current(); tag != "" && tag != "html" && tag != "head" {
		return nil
	}
	p.autoClose("p")
	if err := p.checkImplied("p"); err != nil {
		return err
	}
	return p.push("p", nil)
}

// end handles an end tag (htmlParseEndTag): one that matches no open
// element is ignored, and it closes the elements above its own unless
// one of them ends with a higher priority.
func (p *htmlParser) end(name string) {
	if p.discarded > 0 && (name == "html" || name == "body" || name == "head") {
		p.discarded--
		return
	}
	if !p.open(name) {
		return
	}
	priority := htmlEndPriority(name)
	i := len(p.stack) - 1
	for ; i >= 0 && p.stack[i].Name != name; i-- {
		if htmlEndPriority(p.stack[i].Name) > priority {
			return
		}
	}
	p.stack = p.stack[:i]
}

// text adds character data. Whitespace libxml calls blank is kept where an
// element is open but implies no p; ref marks text that holds a character
// reference.
func (p *htmlParser) text(s string, ref, atEOF bool) error {
	if name := p.current(); name == "script" || name == "style" {
		return p.cdata(s)
	}
	if ref || !p.blank(s, atEOF) {
		if err := p.checkParagraph(); err != nil {
			return err
		}
	}
	if len(p.stack) == 0 {
		return nil
	}
	return p.addText(s, false)
}

// addText adds text or CDATA to the open element, joined with the text
// just before it.
func (p *htmlParser) addText(s string, cdata bool) error {
	if p.pending.add(p.stack[len(p.stack)-1], s, cdata) > p.maxText {
		return fmt.Errorf("%w: text node too long, use the ParseHuge option", errHTML)
	}
	return nil
}

// cdata adds the raw content of a script or style element.
func (p *htmlParser) cdata(s string) error { return p.addText(s, true) }

// blank is libxml's areBlanks: whitespace that needs no p around it.
func (p *htmlParser) blank(s string, atEOF bool) bool {
	if strings.Trim(s, " \t\r\n") != "" {
		return false
	}
	if atEOF {
		return true
	}
	name := p.current()
	if name == "" || name == "html" || name == "head" {
		return true
	}
	if name == "body" && p.doctype != nil && (strings.EqualFold(p.doctype.PublicID, "-//W3C//DTD HTML 4.01//EN") ||
		strings.EqualFold(p.doctype.PublicID, "-//W3C//DTD HTML 4//EN")) {
		return true
	}
	if p.pending.holds(p.stack[len(p.stack)-1]) {
		return false
	}
	children := p.stack[len(p.stack)-1].Children
	var last Node
	for i := len(children) - 1; i >= 0; i-- {
		if _, ok := children[i].(Comment); !ok {
			last = children[i]
			break
		}
	}
	switch x := last.(type) {
	case nil:
		return !htmlAllowPCData[name]
	case Text, CData:
		return false
	case *Element:
		return !htmlAllowPCData[x.Name]
	}
	return true
}

// markup handles what the tokenizer reports as a comment: a comment
// (kept as written, references and all), a processing instruction (which
// ends at the first '>' in HTML), or a bogus declaration libxml skips.
func (p *htmlParser) markup(raw []byte) {
	s := string(raw)
	switch {
	case strings.HasPrefix(s, "<!--"):
		s = s[len("<!--"):]
		switch {
		case s == ">" || s == "->":
			s = ""
		case strings.HasSuffix(s, "-->"):
			s = strings.TrimSuffix(s, "-->")
		case strings.HasSuffix(s, "--!>"):
			s = strings.TrimSuffix(s, "--!>")
		}
		p.add(Comment(s))
	case strings.HasPrefix(s, "<?"):
		content := strings.TrimSuffix(s[len("<?"):], ">")
		target, inst, _ := strings.Cut(content, " ")
		if validPITarget(target) {
			p.add(ProcInst{Target: target, Inst: strings.TrimLeft(inst, " \t\r\n")})
		}
	}
}

func validPITarget(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' || r == ':' || r >= 0x80
		nameChar := r >= '0' && r <= '9' || r == '.' || r == '-'
		if !letter && (i == 0 || !nameChar) {
			return false
		}
	}
	return true
}

// parseDoctype reads <!DOCTYPE name PUBLIC "id" "uri"> or
// <!DOCTYPE name SYSTEM "uri">; a later DOCTYPE replaces an earlier one,
// as in libxml.
func parseDoctype(raw string) *Doctype {
	s := strings.TrimSuffix(raw[min(len(raw), len("<!DOCTYPE")):], ">")
	s = strings.TrimLeft(s, " \t\r\n")
	end := strings.IndexAny(s, " \t\r\n")
	if end < 0 {
		end = len(s)
	}
	// libxml reads the name as an XML Name and skips the rest of a
	// DOCTYPE whose name ends in another character.
	name := xmlNamePrefix(s[:end])
	d := &Doctype{Name: name}
	if name != s[:end] {
		return d
	}
	rest := strings.TrimLeft(s[end:], " \t\r\n")
	switch {
	case len(rest) >= 6 && strings.EqualFold(rest[:6], "PUBLIC"):
		var ok bool
		if d.PublicID, rest, ok = quoted(strings.TrimLeft(rest[6:], " \t\r\n")); ok {
			d.SystemID, _, _ = quoted(strings.TrimLeft(rest, " \t\r\n"))
		}
		// libxml drops a public id holding a character a PubidLiteral
		// cannot hold, and keeps the system id.
		if strings.ContainsFunc(d.PublicID, func(r rune) bool { return !pubidChar(r) }) {
			d.PublicID = ""
		}
	case len(rest) >= 6 && strings.EqualFold(rest[:6], "SYSTEM"):
		d.SystemID, _, _ = quoted(strings.TrimLeft(rest[6:], " \t\r\n"))
	}
	return d
}

// pubidChar is XML's PubidChar.
func pubidChar(r rune) bool {
	return r == ' ' || r == '\r' || r == '\n' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
		r >= '0' && r <= '9' || strings.ContainsRune("-'()+,./:=?;!*#@$_%", r)
}

// xmlNamePrefix is the longest prefix of s that is an XML Name, or "".
func xmlNamePrefix(s string) string {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 || !nameStart(r) && (i == 0 || !nameChar(r)) {
			return s[:i]
		}
		i += size
	}
	return s
}

// quoted reads a literal in double or single quotes.
func quoted(s string) (value, rest string, ok bool) {
	if s == "" || (s[0] != '"' && s[0] != '\'') {
		return "", s, false
	}
	end := strings.IndexByte(s[1:], s[0])
	if end < 0 {
		return "", s, false
	}
	return s[1 : end+1], s[end+2:], true
}

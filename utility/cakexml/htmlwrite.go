package cakexml

import (
	"strings"
)

// HTML writes the document as libxml's HTML serializer does (PHP's
// DOMDocument::saveHTML): the DOCTYPE on its own line, then the nodes as
// they are, void elements without an end tag, boolean attributes without
// a value, and the text of script and style written raw without HTML
// escaping (libxml's behaviour). Output is UTF-8.
//
// Because script and style text is not escaped, escape untrusted text (for
// example "</script>") before placing it in a document built by FromArray
// that will be serialized with HTML().
func (d *Document) HTML() string {
	var b strings.Builder
	for _, n := range d.Children {
		if x, ok := n.(Doctype); ok {
			writeHTMLDoctype(&b, x)
			break
		}
	}
	for _, n := range d.Children {
		writeHTMLNode(&b, n, "")
	}
	b.WriteString("\n")
	return b.String()
}

// writeHTMLDoctype writes the DOCTYPE as libxml's HTML output does,
// leaving out an empty system id and the HTML5 legacy one.
func writeHTMLDoctype(b *strings.Builder, d Doctype) {
	b.WriteString("<!DOCTYPE ")
	b.WriteString(d.Name)
	switch {
	case d.PublicID != "":
		b.WriteString(" PUBLIC ")
		writeQuoted(b, d.PublicID)
		if d.SystemID != "" {
			b.WriteString(" ")
			writeQuoted(b, d.SystemID)
		}
	case d.SystemID != "" && d.SystemID != "about:legacy-compat":
		b.WriteString(" SYSTEM ")
		writeQuoted(b, d.SystemID)
	}
	b.WriteString(">\n")
}

// HTML writes the element alone as HTML, as saveHTML of one node does.
// Like Document.HTML, script and style text is written raw (libxml's
// behaviour); escape untrusted text in documents built by FromArray.
func (e *Element) HTML() string {
	var b strings.Builder
	writeHTMLNode(&b, e, "")
	return b.String()
}

func writeHTMLNode(b *strings.Builder, n Node, parent string) {
	switch x := n.(type) {
	case *Element:
		writeHTMLElement(b, x)
	case Text:
		if parent == "script" || parent == "style" {
			b.WriteString(string(x))
		} else {
			b.WriteString(htmlEscaper.Replace(string(x)))
		}
	case CData:
		b.WriteString(string(x))
	case Comment:
		b.WriteString("<!--")
		b.WriteString(string(x))
		b.WriteString("-->")
	case ProcInst:
		b.WriteString("<?")
		b.WriteString(x.Target)
		if x.Inst != "" {
			b.WriteString(" ")
			b.WriteString(x.Inst)
		}
		b.WriteString(">")
	}
}

func writeHTMLElement(b *strings.Builder, e *Element) {
	name := strings.ToLower(e.Name)
	b.WriteString("<")
	b.WriteString(e.Name)
	for _, a := range e.Attrs {
		b.WriteString(" ")
		b.WriteString(a.Name)
		if htmlBoolean[strings.ToLower(a.Name)] {
			continue
		}
		value := htmlEscaper.Replace(a.Value)
		if htmlURIAttr(name, strings.ToLower(a.Name)) && !strings.Contains(a.Name, ":") {
			value = escapeURI(strings.TrimLeft(value, " \t\r\n"))
		}
		b.WriteString("=")
		writeQuoted(b, value)
	}
	if htmlVoid[name] {
		b.WriteString(">")
		return
	}
	if len(e.Children) == 0 {
		// libxml drops the optional end tag of an empty li.
		if name == "li" {
			b.WriteString(">")
			return
		}
		b.WriteString("></")
		b.WriteString(e.Name)
		b.WriteString(">")
		return
	}
	b.WriteString(">")
	for _, c := range e.Children {
		writeHTMLNode(b, c, name)
	}
	b.WriteString("</")
	b.WriteString(e.Name)
	b.WriteString(">")
}

// htmlEscaper escapes text and attribute values in HTML output.
var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// writeQuoted quotes an attribute value or a DOCTYPE id as
// xmlBufWriteQuotedString does: in single quotes when it holds only
// double ones, so that it never ends early.
func writeQuoted(b *strings.Builder, v string) {
	switch {
	case !strings.Contains(v, `"`):
		b.WriteString(`"` + v + `"`)
	case !strings.Contains(v, "'"):
		b.WriteString("'" + v + "'")
	default:
		b.WriteString(`"` + strings.ReplaceAll(v, `"`, "&quot;") + `"`)
	}
}

// escapeURI percent-encodes what a URI attribute may not hold, as
// xmlURIEscapeStr with libxml's HTML exceptions does.
func escapeURI(s string) string {
	const keep = "-_.!~*'()@/:=?;#%&,+<>"
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(keep, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}

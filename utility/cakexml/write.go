package cakexml

import (
	"fmt"
	"slices"
	"strings"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/ianaindex"
)

// XML writes the document as libxml's saveXML does: the XML declaration,
// each top-level node on its own line, indented when Pretty is set. A
// document whose Encoding is not UTF-8 is written in that encoding, with
// characters it cannot hold as character references; one with no Encoding
// (as LoadHTML gives) has its text in ASCII, other characters as
// hexadecimal references, as libxml writes a document without encoding.
// If Encoding is unsupported or encoding fails, XML falls back to UTF-8 and
// labels the declaration encoding="UTF-8" rather than mislabelling the output;
// use FormatXML to receive the encoding error instead.
func (d *Document) XML() string {
	out, err := d.FormatXML()
	if err == nil {
		return out
	}
	return d.formatUTF8("UTF-8")
}

// FormatXML writes the document like XML, returning an error wrapping ErrXML
// if d.Encoding is unknown or encoding to it fails instead of silently
// falling back to UTF-8.
func (d *Document) FormatXML() (string, error) {
	s := d.formatUTF8(d.Encoding)
	return encode(s, d.Encoding)
}

func (d *Document) formatUTF8(encodingLabel string) string {
	var b strings.Builder
	version := d.Version
	if version == "" {
		version = "1.0"
	}
	b.WriteString(`<?xml version="`)
	b.WriteString(escapeAttr(version))
	b.WriteString(`"`)
	if encodingLabel != "" {
		b.WriteString(` encoding="`)
		b.WriteString(escapeAttr(encodingLabel))
		b.WriteString(`"`)
	}
	if d.Standalone {
		b.WriteString(` standalone="yes"`)
	}
	b.WriteString("?>\n")
	for _, n := range d.Children {
		writeNode(&b, n, d.Pretty, encodingLabel == "", 0)
		b.WriteString("\n")
	}
	return b.String()
}

// XML writes the element alone, without an XML declaration, as saveXML
// of one node does.
func (e *Element) XML() string {
	var b strings.Builder
	writeNode(&b, e, false, false, 0)
	return b.String()
}

// maxIndent is libxml's limit: indentation stops growing at 60 spaces.
const maxIndent = 30

func writeNode(b *strings.Builder, n Node, format, refs bool, level int) {
	switch x := n.(type) {
	case *Element:
		writeElement(b, x, format, refs, level)
	case Text:
		if refs {
			b.WriteString(hexRefs(textRefEscaper.Replace(string(x))))
		} else {
			b.WriteString(escapeText(string(x)))
		}
	case CData:
		b.WriteString("<![CDATA[")
		b.WriteString(strings.ReplaceAll(string(x), "]]>", "]]]]><![CDATA[>"))
		b.WriteString("]]>")
	case Comment:
		b.WriteString("<!--")
		writeComment(b, string(x))
		b.WriteString("-->")
	case ProcInst:
		b.WriteString("<?")
		b.WriteString(x.Target)
		if x.Inst != "" {
			b.WriteString(" ")
			b.WriteString(x.Inst)
		}
		b.WriteString("?>")
	case Directive:
		b.WriteString("<!")
		b.WriteString(string(x))
		b.WriteString(">")
	case Doctype:
		b.WriteString("<!DOCTYPE ")
		b.WriteString(x.Name)
		switch {
		case x.PublicID != "":
			b.WriteString(" PUBLIC ")
			writeQuoted(b, x.PublicID)
			b.WriteString(" ")
			writeQuoted(b, x.SystemID)
		case x.SystemID != "":
			b.WriteString(" SYSTEM ")
			writeQuoted(b, x.SystemID)
		}
		b.WriteString(">")
	}
}

func writeElement(b *strings.Builder, e *Element, format, refs bool, level int) {
	b.WriteString("<")
	b.WriteString(e.Name)
	for _, a := range e.Attrs {
		b.WriteString(" ")
		b.WriteString(a.Name)
		b.WriteString(`="`)
		if refs {
			b.WriteString(hexRefs(escapeAttr(a.Value)))
		} else {
			b.WriteString(escapeAttr(a.Value))
		}
		b.WriteString(`"`)
	}
	if len(e.Children) == 0 {
		b.WriteString("/>")
		return
	}
	b.WriteString(">")
	// libxml stops indenting inside an element that holds text.
	if format {
		for _, c := range e.Children {
			switch c.(type) {
			case Text, CData:
				format = false
			}
		}
	}
	if format {
		b.WriteString("\n")
	}
	for _, c := range e.Children {
		if format {
			indent(b, level+1)
		}
		writeNode(b, c, format, refs, level+1)
		if format {
			b.WriteString("\n")
		}
	}
	if format {
		indent(b, level)
	}
	b.WriteString("</")
	b.WriteString(e.Name)
	b.WriteString(">")
}

// writeComment writes a comment's text so that the comment is well-formed:
// a space goes between two hyphens and after a final one. libxml writes
// them as they are, which a document read by LoadHTML can hold.
func writeComment(b *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		if s[i] == '-' && i > 0 && s[i-1] == '-' {
			b.WriteByte(' ')
		}
		b.WriteByte(s[i])
	}
	if strings.HasSuffix(s, "-") {
		b.WriteByte(' ')
	}
}

func indent(b *strings.Builder, level int) {
	b.WriteString(strings.Repeat("  ", min(level, maxIndent)))
}

var (
	textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", "&#13;")
	attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;",
		"\n", "&#10;", "\r", "&#13;", "\t", "&#9;")
)

// textRefEscaper is libxml's xmlEscapeEntities, for output without an
// encoding.
var textRefEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", "&#xD;")

func escapeText(s string) string { return textEscaper.Replace(s) }

// hexRefs writes the characters outside ASCII as hexadecimal character
// references.
func hexRefs(s string) string {
	if !slices.ContainsFunc([]byte(s), func(c byte) bool { return c >= 0x80 }) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x80 {
			b.WriteRune(r)
		} else {
			fmt.Fprintf(&b, "&#x%X;", r)
		}
	}
	return b.String()
}
func escapeAttr(s string) string { return attrEscaper.Replace(s) }

// encode converts the UTF-8 output to the document's encoding.
func encode(s, label string) (string, error) {
	if label == "" || strings.EqualFold(label, "UTF-8") {
		return s, nil
	}
	enc, err := ianaindex.IANA.Encoding(label)
	if err != nil || enc == nil {
		return "", fmt.Errorf("%w: unsupported encoding %s", ErrXML, label)
	}
	out, err := encoding.HTMLEscapeUnsupported(enc.NewEncoder()).String(s)
	if err != nil {
		return "", fmt.Errorf("%w: encoding %s: %w", ErrXML, label, err)
	}
	return out, nil
}

// validEncoding reports whether output in the encoding can be written.
func validEncoding(label string) bool {
	if label == "" || strings.EqualFold(label, "UTF-8") {
		return true
	}
	enc, err := ianaindex.IANA.Encoding(label)
	return err == nil && enc != nil
}

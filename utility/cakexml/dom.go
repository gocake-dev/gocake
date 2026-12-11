// Package cakexml is CakePHP's Xml utility: Build parses an XML string
// into a Document, FromArray builds one from nested arrays, and ToArray
// turns an element back into nested maps and lists.
//
// PHP's SimpleXMLElement and DOMDocument are one small tree here:
// a Document holding Element, Text, Comment, ProcInst and Directive
// nodes.
package cakexml

import (
	"errors"
	"strings"
)

// ErrXML is CakePHP's XmlException: every error of the package wraps it.
// A parse error also wraps the parser's own error (an *xml.SyntaxError
// for most), like XmlException's previous exception.
var ErrXML = errors.New("cakexml")

// Node is one node of a document: *Element, Text, CData, Comment,
// ProcInst, Directive or Doctype.
type Node interface{ isNode() }

// Text is character data, with entities and character references
// decoded. A CDATA section is read as text, as SimpleXML's LIBXML_NOCDATA
// does.
type Text string

// CData is a CDATA section. Build reads CDATA as Text; LoadHTML keeps
// the content of script and style elements as CData, as libxml does.
type CData string

// Comment is a comment, without its <!-- and -->.
type Comment string

// ProcInst is a processing instruction other than the XML declaration.
type ProcInst struct {
	Target string
	Inst   string
}

// Directive is a <!...> declaration outside the root element, such as a
// DOCTYPE, without its <! and >.
type Directive string

func (Text) isNode()      {}
func (CData) isNode()     {}
func (Comment) isNode()   {}
func (ProcInst) isNode()  {}
func (Directive) isNode() {}
func (Doctype) isNode()   {}
func (*Element) isNode()  {}

// Doctype is the document type declaration of a document LoadHTML
// parsed; an XML document keeps its DOCTYPE as a Directive. An empty
// PublicID or SystemID is absent.
type Doctype struct {
	Name     string
	PublicID string
	SystemID string
}

// Attr is an attribute as written: Name may carry a prefix ("soap:x"),
// and namespace declarations ("xmlns", "xmlns:p") are attributes too.
type Attr struct {
	Name  string
	Value string
}

// Element is an element. Name is the qualified name as written
// ("soap:Body"). Attributes and children keep document order.
type Element struct {
	Name     string
	Attrs    []Attr
	Children []Node

	// prefix is the namespace prefix the element is bound to: "" for no
	// namespace or the default one. An undeclared prefix leaves the
	// element in no namespace with its whole name as the local name,
	// as libxml does.
	prefix   string
	bound    bool
	scope    *nsScope
	resolved bool
}

// Document is a parsed or built XML document.
type Document struct {
	// Version and Encoding are written in the XML declaration; an empty
	// Encoding leaves it out.
	Version  string
	Encoding string
	// Pretty indents the output as libxml's formatOutput does.
	Pretty bool
	// Standalone writes standalone="yes" in the XML declaration, as
	// libxml does for the documents LoadHTML parses.
	Standalone bool
	// Children holds the root element and the comments, processing
	// instructions and directives around it.
	Children []Node
}

// Root returns the document's root element.
func (d *Document) Root() *Element {
	for _, n := range d.Children {
		if e, ok := n.(*Element); ok {
			return e
		}
	}
	return nil
}

// LocalName is the name without its namespace prefix, SimpleXML's
// getName.
func (e *Element) LocalName() string {
	if e.bound && e.prefix != "" {
		return e.Name[len(e.prefix)+1:]
	}
	return e.Name
}

// Prefix is the namespace prefix the element is bound to, "" when it is
// in no namespace or in the default one.
func (e *Element) Prefix() string {
	if e.bound {
		return e.prefix
	}
	return ""
}

// Text returns the text directly inside the element, its text and CDATA
// children joined: SimpleXML's (string) cast.
func (e *Element) Text() string {
	var b strings.Builder
	for _, c := range e.Children {
		switch x := c.(type) {
		case Text:
			b.WriteString(string(x))
		case CData:
			b.WriteString(string(x))
		}
	}
	return b.String()
}

// Elements returns the child elements.
func (e *Element) Elements() []*Element {
	var out []*Element
	for _, c := range e.Children {
		if x, ok := c.(*Element); ok {
			out = append(out, x)
		}
	}
	return out
}

// Child returns the first child element with the qualified name, or nil.
// On a nil element it returns nil, so lookups chain like SimpleXML's
// ($xml->head->title): doc.Root().Child("head").Child("title").
func (e *Element) Child(name string) *Element {
	if e == nil {
		return nil
	}
	for _, c := range e.Children {
		if x, ok := c.(*Element); ok && x.Name == name {
			return x
		}
	}
	return nil
}

// Attr returns the value of the attribute with the qualified name.
func (e *Element) Attr(name string) (string, bool) {
	for _, a := range e.Attrs {
		if a.Name == name {
			return a.Value, true
		}
	}
	return "", false
}

// setAttr sets an attribute in place when it exists, else appends it
// (DOM setAttribute).
func (e *Element) setAttr(name, value string) {
	for i := range e.Attrs {
		if e.Attrs[i].Name == name {
			e.Attrs[i].Value = value
			return
		}
	}
	e.Attrs = append(e.Attrs, Attr{Name: name, Value: value})
}

// appendAttr removes an attribute of that name and appends the new one
// at the end (DOM appendChild of an attribute node).
func (e *Element) appendAttr(name, value string) {
	for i := range e.Attrs {
		if e.Attrs[i].Name == name {
			e.Attrs = append(e.Attrs[:i], e.Attrs[i+1:]...)
			break
		}
	}
	e.Attrs = append(e.Attrs, Attr{Name: name, Value: value})
}

// nsScope is one layer of namespace declarations: the prefixes one
// element declares (prefix → bound, false for an undeclaration), over
// the layer of its nearest declaring ancestor. Layers are shared, never
// copied, so binding is linear in the declarations however many
// elements declare a prefix; a lookup walks at most one layer per
// declaring ancestor, which the depth limit bounds.
type nsScope struct {
	decl   map[string]bool
	parent *nsScope
}

func (s *nsScope) lookup(prefix string) bool {
	for ; s != nil; s = s.parent {
		if v, ok := s.decl[prefix]; ok {
			return v
		}
	}
	return false
}

// bindNamespaces resolves the prefix of e and of its descendants against
// the namespace declarations in scope. An element that declares a prefix
// adds a layer over the scope it inherits.
func bindNamespaces(e *Element, scope *nsScope) {
	var layer *nsScope
	for _, a := range e.Attrs {
		p, ok := strings.CutPrefix(a.Name, "xmlns:")
		if !ok {
			continue
		}
		if layer == nil {
			layer = &nsScope{decl: map[string]bool{}, parent: scope}
		}
		layer.decl[p] = a.Value != ""
	}
	if layer != nil {
		scope = layer
	}
	e.scope, e.resolved = scope, true
	e.prefix, e.bound = "", true
	if p, _, ok := strings.Cut(e.Name, ":"); ok {
		e.prefix, e.bound = p, e.declared(p)
	}
	for _, c := range e.Children {
		if x, ok := c.(*Element); ok {
			bindNamespaces(x, scope)
		}
	}
}

// declared reports whether prefix p is bound where e stands.
func (e *Element) declared(p string) bool { return p == "xml" || e.scope.lookup(p) }

// attrPrefix returns the namespace prefix of an attribute of e: "" for an
// unprefixed attribute, a namespace declaration or an undeclared prefix
// (libxml keeps such an attribute in no namespace under its whole name).
func (e *Element) attrPrefix(name string) string {
	p, _, ok := strings.Cut(name, ":")
	if !ok || p == "xmlns" {
		return ""
	}
	if e.declared(p) {
		return p
	}
	return ""
}

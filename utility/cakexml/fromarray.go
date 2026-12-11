package cakexml

import (
	"fmt"
	"iter"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/utility/cakehash"
)

// Format says where FromArray writes the scalar values of a struct.
type Format int

const (
	// Tags writes each scalar as a child element; keys starting with @
	// are still attributes. This is the default.
	Tags Format = iota
	// Attributes writes each scalar as an attribute.
	Attributes
)

// ArrayOptions are Xml::fromArray's options.
type ArrayOptions struct {
	Format Format
	// Pretty indents the document's output.
	Pretty bool
	// Version of the XML declaration; "" is "1.0".
	Version string
	// Encoding of the XML declaration and the output; "" is "UTF-8".
	// OmitEncoding leaves it out of the declaration.
	Encoding     string
	OmitEncoding bool
}

// FromArray builds a document from data with exactly one element, whose
// key names the root. Data is read as cakehash reads arrays: []any and
// map[string]any, other slices and maps, and cakehash.Container (the
// counterpart of objects with toArray, and the way to give keys an
// order: a Go map's keys are visited in cakehash's order).
//
// A key is an element name. A key starting with @ is an attribute, "@"
// alone the element's text, "xmlns:p" a namespace declaration and
// "xmlns:" the element's default namespace. A list makes one element per
// item. Values are written as PHP casts them to strings (true "1", false
// "0", nil ""); a fmt.Stringer writes its String.
//
// Pointers are followed, a nil pointer is nil. A value that is neither a
// container nor a scalar (a struct without a String method, a func, a
// channel) is an error, as PHP's string cast of such an object is. Text,
// attribute values and names holding characters XML 1.0 cannot hold
// (control characters other than tab, newline and carriage return, or
// invalid UTF-8) are errors, as CakePHP's reparse of the document fails.
func FromArray(data any, opts ArrayOptions) (*Document, error) {
	data, err := plain(data)
	if err != nil {
		return nil, err
	}
	if !cakehash.IsContainer(data) {
		return nil, fmt.Errorf("%w: invalid input of type `%T`", ErrXML, data)
	}
	n := 0
	var key string
	for k := range cakehash.Each(data) {
		if n == 0 {
			key = k
		}
		n++
	}
	if n != 1 {
		return nil, fmt.Errorf("%w: invalid input of type `array` (Count of %d)", ErrXML, n)
	}
	if cakehash.IsIntKey(key) {
		return nil, fmt.Errorf("%w: the key of input must be alphanumeric", ErrXML)
	}
	doc := &Document{Version: opts.Version, Encoding: opts.Encoding, Pretty: opts.Pretty}
	if doc.Version == "" {
		doc.Version = "1.0"
	}
	if doc.Encoding == "" {
		doc.Encoding = "UTF-8"
	}
	if opts.OmitEncoding {
		doc.Encoding = ""
	}
	if !validEncoding(doc.Encoding) {
		return nil, fmt.Errorf("%w: unsupported encoding %s", ErrXML, doc.Encoding)
	}
	b := builder{doc: doc, format: opts.Format}
	if err := b.fill(nil, data, 0); err != nil {
		return nil, err
	}
	if err := checkChars(doc.Root()); err != nil {
		return nil, err
	}
	bindNamespaces(doc.Root(), nil)
	return doc, nil
}

type builder struct {
	doc    *Document
	format Format
}

// fill is _fromArray: it adds the elements and attributes data describes
// to node, or to the document when node is nil.
func (b *builder) fill(node *Element, data any, depth int) error {
	if depth >= maxDepth {
		return fmt.Errorf("%w: excessive depth in input: %d", ErrXML, maxDepth)
	}
	if !cakehash.IsContainer(data) {
		return nil
	}
	for key, value := range cakehash.Each(data) {
		if cakehash.IsIntKey(key) {
			return fmt.Errorf("%w: invalid array", ErrXML)
		}
		value, err := plain(value)
		if err != nil {
			return err
		}
		if !cakehash.IsContainer(value) {
			if err := b.scalar(node, key, value); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(key, "@") {
			return fmt.Errorf("%w: invalid array", ErrXML)
		}
		if isList(value) {
			for _, item := range cakehash.Each(value) {
				if err := b.child(node, key, item, depth+1); err != nil {
					return err
				}
			}
			continue
		}
		if err := b.child(node, key, value, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// scalar writes one key with a scalar value: a namespace declaration, an
// attribute or, in the Tags format, a child element.
func (b *builder) scalar(node *Element, key string, value any) error {
	text := scalarString(value)
	if strings.Contains(key, "xmlns:") {
		if node == nil {
			return fmt.Errorf("%w: a namespace declaration needs an element", ErrXML)
		}
		prefix, ok := strings.CutPrefix(key, "xmlns:")
		if !ok || !validNCName(prefix) {
			return fmt.Errorf("%w: invalid namespace attribute %q", ErrXML, key)
		}
		node.setAttr(key, text)
		return nil
	}
	if !strings.HasPrefix(key, "@") && b.format == Tags {
		child, err := b.element(key)
		if err != nil {
			return err
		}
		if text != "" {
			child.Children = append(child.Children, Text(text))
		}
		return b.append(node, child)
	}
	name := strings.TrimPrefix(key, "@")
	if node == nil {
		return fmt.Errorf("%w: attribute %s needs an element", ErrXML, name)
	}
	if !validName(name) {
		return fmt.Errorf("%w: invalid attribute name %q", ErrXML, name)
	}
	node.appendAttr(name, text)
	return nil
}

// child is _createChild: one element for key holding value.
func (b *builder) child(node *Element, key string, value any, depth int) error {
	if depth >= maxDepth {
		return fmt.Errorf("%w: excessive depth in input: %d", ErrXML, maxDepth)
	}
	value, err := plain(value)
	if err != nil {
		return err
	}
	var text, ns string
	hasText := false
	if cakehash.IsContainer(value) {
		rest := map[string]bool{}
		for k, v := range cakehash.Each(value) {
			if k == "@" || k == "xmlns:" {
				if v, err = plain(v); err != nil {
					return err
				}
			}
			switch {
			case k == "@" && v != nil:
				text, hasText = xmlString(v), true
				rest[k] = true
			case k == "xmlns:" && v != nil:
				ns = xmlString(v)
				rest[k] = true
			}
		}
		if len(rest) > 0 {
			value = without(value, rest)
		}
	} else if truthy(value) {
		text, hasText = xmlString(value), true
	}
	child, err := b.element(key)
	if err != nil {
		return err
	}
	if hasText && text != "" {
		child.Children = append(child.Children, Text(text))
	}
	if ns != "" && ns != "0" {
		child.setAttr("xmlns", ns)
	}
	if err := b.fill(child, value, depth); err != nil {
		return err
	}
	return b.append(node, child)
}

func (b *builder) element(name string) (*Element, error) {
	if !validName(name) {
		return nil, fmt.Errorf("%w: invalid element name %q", ErrXML, name)
	}
	return &Element{Name: name}, nil
}

// append adds child to node, or makes it the document's root. A second
// root is DOM's hierarchy request error.
func (b *builder) append(node, child *Element) error {
	if node != nil {
		node.Children = append(node.Children, child)
		return nil
	}
	if b.doc.Root() != nil {
		return fmt.Errorf("%w: a document has one root element, not a second %s", ErrXML, child.Name)
	}
	b.doc.Children = append(b.doc.Children, child)
	return nil
}

// without returns the elements of data whose keys are not in drop, in
// order.
func without(data any, drop map[string]bool) any {
	o := &ordered{}
	for k, v := range cakehash.Each(data) {
		if !drop[k] {
			o.keys = append(o.keys, k)
			o.values = append(o.values, v)
		}
	}
	return o
}

// ordered is a read-only cakehash.Container keeping its keys in order.
type ordered struct {
	keys   []string
	values []any
}

func (o *ordered) Lookup(key string) (any, bool) {
	for i, k := range o.keys {
		if k == key {
			return o.values[i], true
		}
	}
	return nil, false
}

func (o *ordered) All() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		for i, k := range o.keys {
			if !yield(k, o.values[i]) {
				return
			}
		}
	}
}

var numericString = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?[ \t\n\r\v\f]*$`)

// isList reports whether the keys of value, joined without a separator,
// are numeric: CakePHP's test for a list.
func isList(value any) bool {
	var b strings.Builder
	for k := range cakehash.Each(value) {
		b.WriteString(k)
	}
	return numericString.MatchString(b.String())
}

// scalarString casts a scalar value as _fromArray does: booleans as
// integers, nil as "", float32 with bit size 32.
func scalarString(v any) string {
	if v != nil {
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Bool {
			if rv.Bool() {
				return "1"
			}
			return "0"
		}
	}
	return xmlString(v)
}

// xmlString formats v as XML text, formatting float32 with 32-bit precision
// so float32(0.1) writes "0.1" rather than "0.100000001490116".
func xmlString(v any) string {
	if v != nil {
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Float32 {
			f := rv.Float()
			switch {
			case math.IsNaN(f):
				return "NAN"
			case math.IsInf(f, 1):
				return "INF"
			case math.IsInf(f, -1):
				return "-INF"
			case f == 0:
				if math.Signbit(f) {
					return "-0"
				}
				return "0"
			}
			return strconv.FormatFloat(f, 'g', -1, 32)
		}
	}
	return cakehash.String(v)
}

// truthy is _createChild's `$value || $value === 0 || $value === '0'`.
func truthy(v any) bool {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Invalid:
		return false
	case reflect.Bool:
		return rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	case reflect.Float32, reflect.Float64:
		return rv.Float() != 0
	case reflect.String:
		return rv.String() != ""
	}
	return true
}

// plain follows the pointers of a value that is not a container to the
// value they point at: a nil pointer is nil, and a Stringer stays as it
// is. A value PHP could not cast to a string (a struct that is not a
// Stringer, a func, a channel) is an error.
func plain(v any) (any, error) {
	for range maxDepth {
		if v == nil || cakehash.IsContainer(v) {
			return v, nil
		}
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Pointer && rv.IsNil() {
			return nil, nil
		}
		if _, ok := v.(fmt.Stringer); ok {
			return v, nil
		}
		switch rv.Kind() {
		case reflect.Pointer, reflect.Interface:
			v = rv.Elem().Interface()
			continue
		case reflect.Struct, reflect.Func, reflect.Chan, reflect.UnsafePointer:
			return nil, fmt.Errorf("%w: a value of type %T cannot be written as text", ErrXML, v)
		}
		return v, nil
	}
	return nil, fmt.Errorf("%w: excessive pointer indirection in input", ErrXML)
}

// checkChars reports the first text, attribute name or attribute value
// below e holding a character XML 1.0 cannot hold: CakePHP writes such a
// document and fails reading it back.
func checkChars(e *Element) error {
	if e == nil {
		return nil
	}
	for _, a := range e.Attrs {
		if !validChars(a.Name) || !validChars(a.Value) {
			return fmt.Errorf("%w: invalid XML string: attribute %q of <%s> holds a character XML cannot hold", ErrXML, a.Name, e.Name)
		}
	}
	for _, c := range e.Children {
		switch x := c.(type) {
		case Text:
			if !validChars(string(x)) {
				return fmt.Errorf("%w: invalid XML string: the text of <%s> holds a character XML cannot hold", ErrXML, e.Name)
			}
		case *Element:
			if err := checkChars(x); err != nil {
				return err
			}
		}
	}
	return nil
}

// validChars reports whether s is valid UTF-8 holding only XML 1.0's Char
// production: tab, newline, carriage return and the characters from U+0020
// on, without U+FFFE and U+FFFF.
func validChars(s string) bool {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			return false
		}
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return false
		}
		i += size
	}
	return true
}

// validNCName reports whether s is a non-empty XML Name without colons
// (required for namespace prefixes in xmlns:prefix attributes).
func validNCName(s string) bool {
	if s == "" || strings.ContainsRune(s, ':') {
		return false
	}
	return validName(s)
}

// validName reports whether s is an XML Name, what DOM's createElement
// and createAttribute accept.
func validName(s string) bool {
	if s == "" || !utf8.ValidString(s) {
		return false
	}
	for i, r := range s {
		if !nameStart(r) && (i == 0 || !nameChar(r)) {
			return false
		}
	}
	return true
}

func nameStart(r rune) bool {
	switch {
	case r == ':' || r == '_' || ('A' <= r && r <= 'Z') || ('a' <= r && r <= 'z'):
		return true
	case 0xC0 <= r && r <= 0xD6, 0xD8 <= r && r <= 0xF6, 0xF8 <= r && r <= 0x2FF,
		0x370 <= r && r <= 0x37D, 0x37F <= r && r <= 0x1FFF, 0x200C <= r && r <= 0x200D,
		0x2070 <= r && r <= 0x218F, 0x2C00 <= r && r <= 0x2FEF, 0x3001 <= r && r <= 0xD7FF,
		0xF900 <= r && r <= 0xFDCF, 0xFDF0 <= r && r <= 0xFFFD, 0x10000 <= r && r <= 0xEFFFF:
		return true
	}
	return false
}

func nameChar(r rune) bool {
	return r == '-' || r == '.' || ('0' <= r && r <= '9') || r == 0xB7 ||
		(0x300 <= r && r <= 0x36F) || (0x203F <= r && r <= 0x2040)
}

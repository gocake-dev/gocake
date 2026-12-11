package cakexml

import (
	"fmt"
	"slices"
	"strings"
)

// ToArray returns the element as nested maps: the element's name maps to
// its content. Content is the element's trimmed text when it has no
// attributes or child elements, else a map[string]any with "@name" for
// each attribute, each child element's name for its content, and "@" for
// the text. Children sharing a name become a []any in document order.
//
// Names in a namespace with a prefix keep it ("cake:bug"), except the
// element's own. A Go map has no order, so the order of different names
// is lost; the order within a name is kept.
func ToArray(e *Element) (map[string]any, error) {
	if e == nil {
		return nil, fmt.Errorf("%w: no element to convert", ErrXML)
	}
	ensureBound(e, nil)
	order := map[string]int{"": 0}
	collectNamespaces(e, order)
	result := map[string]any{}
	toArray(e, result, "", order)
	return result, nil
}

// collectNamespaces numbers the prefixes the elements and attributes of e
// use, in document order: SimpleXML's getNamespaces(true).
func collectNamespaces(e *Element, order map[string]int) {
	add := func(p string) {
		if _, ok := order[p]; !ok {
			order[p] = len(order)
		}
	}
	add(e.Prefix())
	for _, a := range e.Attrs {
		add(e.attrPrefix(a.Name))
	}
	for _, c := range e.Children {
		if x, ok := c.(*Element); ok {
			collectNamespaces(x, order)
		}
	}
}

// toArray converts e into parent. CakePHP walks every namespace of the
// document for every element, attributes then children of that
// namespace; here each element groups its own attributes and children by
// prefix once and visits only the prefixes it uses, in the document's
// namespace order, which gives the same result in linear time.
func toArray(e *Element, parent map[string]any, ns string, order map[string]int) {
	type group struct {
		attrs    []Attr
		children []*Element
	}
	groups := map[string]*group{}
	var prefixes []string
	groupOf := func(p string) *group {
		g, ok := groups[p]
		if !ok {
			g = &group{}
			groups[p] = g
			prefixes = append(prefixes, p)
		}
		return g
	}
	for _, a := range e.Attrs {
		if a.Name == "xmlns" || strings.HasPrefix(a.Name, "xmlns:") {
			continue
		}
		g := groupOf(e.attrPrefix(a.Name))
		g.attrs = append(g.attrs, a)
	}
	for _, c := range e.Children {
		if x, ok := c.(*Element); ok {
			g := groupOf(x.Prefix())
			g.children = append(g.children, x)
		}
	}
	slices.SortFunc(prefixes, func(a, b string) int { return order[a] - order[b] })
	data := map[string]any{}
	for _, namespace := range prefixes {
		g := groups[namespace]
		for _, a := range g.attrs {
			data["@"+a.Name] = a.Value
		}
		for _, c := range g.children {
			toArray(c, data, namespace, order)
		}
	}
	text := strings.Trim(e.Text(), " \t\n\r\x00\x0b")
	var content any = data
	if len(data) == 0 {
		content = text
	} else if text != "" {
		data["@"] = text
	}
	name := e.LocalName()
	if ns != "" {
		name = ns + ":" + name
	}
	existing, ok := parent[name]
	if !ok {
		parent[name] = content
		return
	}
	list, isList := existing.([]any)
	if !isList {
		list = []any{existing}
	}
	parent[name] = append(list, content)
}

// ensureBound resolves the namespaces of elements added to a tree after
// it was built or parsed.
func ensureBound(e *Element, scope *nsScope) {
	if !e.resolved {
		bindNamespaces(e, scope)
		return
	}
	for _, c := range e.Children {
		if x, ok := c.(*Element); ok {
			ensureBound(x, e.scope)
		}
	}
}

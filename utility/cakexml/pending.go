package cakexml

import "strings"

// pendingText collects the adjacent pieces of character data an element
// receives and joins them once, when another node follows: joining at
// every piece would copy the text again each time, quadratic in hostile
// input made of many small pieces.
type pendingText struct {
	parent *Element
	cdata  bool
	b      strings.Builder
}

// add appends s to the parent's pending text and returns its length.
func (t *pendingText) add(parent *Element, s string, cdata bool) int {
	if t.parent != parent || t.cdata != cdata {
		t.flush()
		t.parent, t.cdata = parent, cdata
	}
	t.b.WriteString(s)
	return t.b.Len()
}

// holds reports whether the element's last child is the pending text.
func (t *pendingText) holds(e *Element) bool { return t.parent != nil && t.parent == e }

// flush appends the pending text to its element.
func (t *pendingText) flush() {
	if t.parent == nil {
		return
	}
	var n Node = Text(t.b.String())
	if t.cdata {
		n = CData(t.b.String())
	}
	t.parent.Children = append(t.parent.Children, n)
	t.parent = nil
	t.b.Reset()
}

package cakeerror

// DebugInfoer is implemented by types that want to customize how Debugger
// exports them, mirroring PHP's __debugInfo() magic method.
type DebugInfoer interface {
	DebugInfo() map[string]any
}

// SafeDebugInfoer is like DebugInfoer but allows returning an error when
// building debug information fails.
type SafeDebugInfoer interface {
	DebugInfo() (map[string]any, error)
}

// Node is one element of the value tree produced by Debugger.ExportVarAsNodes
// and rendered by a Formatter (CakePHP's Cake\Error\Debug\NodeInterface).
type Node interface {
	// Value returns the primary value of the node.
	Value() any
	// Children returns the child nodes, or nil for leaf nodes.
	Children() []Node
}

// ScalarNode represents a scalar value (string, int, float, bool, null, or resource).
type ScalarNode struct {
	Type string
	Val  any
}

// Value returns the scalar value.
func (n *ScalarNode) Value() any { return n.Val }

// Children returns nil because scalars are leaf nodes.
func (n *ScalarNode) Children() []Node { return nil }

// SpecialNode represents a placeholder message such as "[maximum depth reached]"
// or "(unable to export object: ...)".
type SpecialNode struct {
	Val string
}

// Value returns the placeholder text.
func (n *SpecialNode) Value() any { return n.Val }

// Children returns nil because special nodes are leaf nodes.
func (n *SpecialNode) Children() []Node { return nil }

// ArrayItemNode represents a single key-value pair inside an ArrayNode.
type ArrayItemNode struct {
	Key Node
	Val Node
}

// Value returns the item's value node.
func (n *ArrayItemNode) Value() any { return n.Val }

// Children returns the value node as a single-element slice.
func (n *ArrayItemNode) Children() []Node { return []Node{n.Val} }

// ArrayNode represents a slice, array, or map exported by Debugger.
type ArrayNode struct {
	Items []*ArrayItemNode
}

// Add appends an item to the array node.
func (n *ArrayNode) Add(item *ArrayItemNode) {
	n.Items = append(n.Items, item)
}

// Value returns the items slice.
func (n *ArrayNode) Value() any { return n.Items }

// Children returns the items as a slice of Node.
func (n *ArrayNode) Children() []Node {
	out := make([]Node, len(n.Items))
	for i, item := range n.Items {
		out[i] = item
	}
	return out
}

// PropertyNode represents one field or debugInfo entry of an exported object.
type PropertyNode struct {
	Name       string
	Visibility string // "public", "protected", "private", or ""
	Val        Node
}

// Value returns the property's value node.
func (n *PropertyNode) Value() any { return n.Val }

// Children returns the property value node as a single-element slice.
func (n *PropertyNode) Children() []Node { return []Node{n.Val} }

// ClassNode represents an exported struct or object with an identity ID and properties.
type ClassNode struct {
	Class      string
	ID         int
	Properties []*PropertyNode
}

// AddProperty appends a property to the class node.
func (n *ClassNode) AddProperty(prop *PropertyNode) {
	n.Properties = append(n.Properties, prop)
}

// Value returns the type/class name.
func (n *ClassNode) Value() any { return n.Class }

// Children returns the properties as a slice of Node.
func (n *ClassNode) Children() []Node {
	out := make([]Node, len(n.Properties))
	for i, p := range n.Properties {
		out[i] = p
	}
	return out
}

// ReferenceNode represents a back-reference to an object already exported in
// the same DebugContext.
type ReferenceNode struct {
	Class string
	ID    int
}

// Value returns the referenced class name.
func (n *ReferenceNode) Value() any { return n.Class }

// Children returns nil because references are leaf nodes.
func (n *ReferenceNode) Children() []Node { return nil }

// DebugContext tracks recursion depth and visited pointer references during
// Debugger value export (CakePHP's DebugContext).
type DebugContext struct {
	maxDepth int
	depth    int
	refs     *refTracker
}

type refTracker struct {
	ids  map[uintptr]int
	next int
}

// NewDebugContext returns a DebugContext allowing up to maxDepth nesting levels.
func NewDebugContext(maxDepth int) *DebugContext {
	return &DebugContext{
		maxDepth: maxDepth,
		depth:    0,
		refs:     &refTracker{ids: map[uintptr]int{}},
	}
}

// WithAddedDepth returns a child DebugContext sharing the reference tracker
// with depth incremented by one.
func (c *DebugContext) WithAddedDepth() *DebugContext {
	return &DebugContext{
		maxDepth: c.maxDepth,
		depth:    c.depth + 1,
		refs:     c.refs,
	}
}

// RemainingDepth returns maxDepth minus the current depth.
func (c *DebugContext) RemainingDepth() int {
	return c.maxDepth - c.depth
}

// HasReference reports whether ptr has already been assigned a reference ID.
func (c *DebugContext) HasReference(ptr uintptr) bool {
	if ptr == 0 {
		return false
	}
	_, ok := c.refs.ids[ptr]
	return ok
}

// ReferenceID returns the existing reference ID for ptr, or assigns and
// returns a new sequential ID.
func (c *DebugContext) ReferenceID(ptr uintptr) int {
	if ptr != 0 {
		if id, ok := c.refs.ids[ptr]; ok {
			return id
		}
		id := c.refs.next
		c.refs.next++
		c.refs.ids[ptr] = id
		return id
	}
	return c.NextID()
}

// NextID allocates a fresh sequential object ID for value types without a
// stable pointer identity.
func (c *DebugContext) NextID() int {
	id := c.refs.next
	c.refs.next++
	return id
}

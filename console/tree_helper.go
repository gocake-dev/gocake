package console

import (
	"fmt"
	"strings"
)

// TreeNode is one entry in a tree rendered by TreeHelper:
//   - a leaf value: Key == "" and Children == nil;
//   - a keyed leaf: Key != "" and Children == nil;
//   - a branch: Children != nil (even if empty), with label Key.
type TreeNode struct {
	Key      string
	Value    any
	Children []TreeNode
}

// TreeLeaf creates an unkeyed leaf node for TreeHelper.
func TreeLeaf(value any) TreeNode {
	return TreeNode{Value: value}
}

// TreePair creates a keyed leaf node for TreeHelper.
func TreePair(key string, value any) TreeNode {
	return TreeNode{Key: key, Value: value}
}

// TreeBranch creates a branch node with child nodes for TreeHelper.
func TreeBranch(key string, children ...TreeNode) TreeNode {
	if children == nil {
		children = []TreeNode{}
	}
	return TreeNode{Key: key, Children: children}
}

// TreeHelper formats nested lists and key-value structures as an ASCII/Unicode
// tree with pipes and corners, porting CakePHP's TreeHelper.
type TreeHelper struct {
	io *ConsoleIo
	// BaseIndent is the number of leading spaces prepended to every line.
	BaseIndent int
	// ElementIndent is the number of extra spaces added before nested levels.
	ElementIndent int
}

// NewTreeHelper returns a TreeHelper writing to io with zero indentation.
func NewTreeHelper(io *ConsoleIo) *TreeHelper {
	return &TreeHelper{io: io}
}

// Output prints nodes as a tree. An empty slice writes nothing.
func (h *TreeHelper) Output(nodes []TreeNode) {
	prefix := strings.Repeat(" ", max(h.BaseIndent, 0))
	h.outputNodes(nodes, prefix, true)
}

func (h *TreeHelper) outputNodes(nodes []TreeNode, prefix string, topLevel bool) {
	elementPrefix := ""
	if !topLevel {
		elementPrefix = strings.Repeat(" ", max(h.ElementIndent, 0))
	}
	total := len(nodes)
	for i, node := range nodes {
		isLast := i == total-1
		marker := "├── "
		indent := "│   "
		if isLast {
			marker = "└── "
			indent = "    "
		}
		h.outputElement(node, prefix+elementPrefix, marker, indent)
	}
}

func (h *TreeHelper) outputElement(node TreeNode, prefix, marker, indent string) {
	switch {
	case node.Children != nil:
		h.io.Out(prefix + marker + node.Key)
		h.outputNodes(node.Children, prefix+indent, false)
	case node.Key != "":
		h.io.Out(prefix + marker + node.Key)
		h.outputValue(node.Value, prefix+indent+"└── ")
	default:
		h.outputValue(node.Value, prefix+marker)
	}
}

// enumLabeler matches database.EnumLabeler without importing database.
type enumLabeler interface {
	Label() string
}

func (h *TreeHelper) outputValue(value any, prefix string) {
	switch v := value.(type) {
	case func() string:
		h.io.Out(prefix + v())
	case func() any:
		h.io.Out(prefix + fmt.Sprint(v()))
	case enumLabeler:
		h.io.Out(prefix + v.Label())
	case fmt.Stringer:
		h.io.Out(prefix + v.String())
	case bool:
		if v {
			h.io.Out(prefix + "true")
		} else {
			h.io.Out(prefix + "false")
		}
	default:
		h.io.Out(prefix + fmt.Sprint(v))
	}
}

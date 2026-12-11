package view

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io"
	"slices"
	"strings"
)

// BlockMode controls how a ViewBlock capture or concat updates a block.
type BlockMode string

const (
	// BlockOverride replaces the block's existing content.
	BlockOverride BlockMode = "override"
	// BlockAppend appends new content to the block.
	BlockAppend BlockMode = "append"
	// BlockPrepend prepends new content to the block.
	BlockPrepend BlockMode = "prepend"
)

// ErrBlockAlreadyOpen is returned by ViewBlock.Start when starting a block
// that is already open.
var ErrBlockAlreadyOpen = errors.New("view block is already open")

// ErrUnclosedBlock is returned when a template finishes while one or more
// blocks are still open.
var ErrUnclosedBlock = errors.New("view block left open")

type activeBlock struct {
	name string
	mode BlockMode
	buf  bytes.Buffer
}

// ViewBlock implements CakePHP's ViewBlock (slots/blocks for layouts and
// extended templates). It supports direct assignment (Set/Concat),
// nested capture buffering (Start/Write/End), and inspection (Get/Exists/
// Keys/Active/Unclosed).
type ViewBlock struct {
	blocks map[string]string
	order  []string
	active []*activeBlock
}

// NewViewBlock returns an empty ViewBlock.
func NewViewBlock() *ViewBlock {
	return &ViewBlock{blocks: map[string]string{}}
}

func (b *ViewBlock) ensureInit() {
	if b.blocks == nil {
		b.blocks = map[string]string{}
	}
}

func (b *ViewBlock) recordKey(name string) {
	if _, exists := b.blocks[name]; !exists {
		b.order = append(b.order, name)
	}
}

// Start begins capturing output into the named block with mode
// (BlockOverride by default). Starting a block that is already open returns
// an error wrapping ErrBlockAlreadyOpen.
func (b *ViewBlock) Start(name string, mode ...BlockMode) error {
	m := BlockOverride
	if len(mode) > 0 && mode[0] != "" {
		m = mode[0]
	}
	for _, a := range b.active {
		if a.name == name {
			return fmt.Errorf("%w: a view block with the name `%s` is already/still open", ErrBlockAlreadyOpen, name)
		}
	}
	b.active = append(b.active, &activeBlock{name: name, mode: m})
	return nil
}

// Write appends p to the innermost active capture buffer. It returns an error
// if no block is currently being captured.
func (b *ViewBlock) Write(p []byte) (int, error) {
	if len(b.active) == 0 {
		return 0, io.ErrShortWrite
	}
	return b.active[len(b.active)-1].buf.Write(p)
}

// WriteString appends s to the innermost active capture buffer.
func (b *ViewBlock) WriteString(s string) {
	if len(b.active) > 0 {
		b.active[len(b.active)-1].buf.WriteString(s)
	}
}

// End closes the most recently started capturing block and applies its
// captured content according to its BlockMode. If no block is open, End is
// a no-op.
func (b *ViewBlock) End() {
	if len(b.active) == 0 {
		return
	}
	top := b.active[len(b.active)-1]
	b.active = b.active[:len(b.active)-1]
	content := top.buf.String()
	b.ensureInit()
	if top.mode == BlockOverride {
		b.recordKey(top.name)
		b.blocks[top.name] = content
		return
	}
	_ = b.Concat(top.name, content, top.mode)
}

// DiscardTo closes and discards any active capture buffers opened above
// depth (used to clean up on template execution errors, mirroring PHP's
// ob_end_clean cleanup).
func (b *ViewBlock) DiscardTo(depth int) {
	if depth < 0 {
		depth = 0
	}
	if len(b.active) > depth {
		b.active = b.active[:depth]
	}
}

// blockString converts a value to a string for Set/Concat. Plain strings,
// template.HTML, numbers, booleans, nil (""), and fmt.Stringer are accepted;
// arbitrary structs or slices without fmt.Stringer return an error (mirroring
// PHP's TypeError when stringifying an object without __toString).
func blockString(value any) (string, error) {
	switch v := value.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	case template.HTML:
		return string(v), nil
	case []byte:
		return string(v), nil
	case bool:
		if v {
			return "1", nil
		}
		return "", nil
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return fmt.Sprint(v), nil
	case fmt.Stringer:
		return v.String(), nil
	default:
		return "", fmt.Errorf("view block value of type %T cannot be converted to string", value)
	}
}

// Concat appends or prepends value to name (creating the block if absent).
// If value is nil and mode is BlockAppend/BlockPrepend, Start is called to
// begin capturing into name in that mode, matching ViewBlock::concat.
func (b *ViewBlock) Concat(name string, value any, mode ...BlockMode) error {
	m := BlockAppend
	if len(mode) > 0 && mode[0] != "" {
		m = mode[0]
	}
	if value == nil {
		return b.Start(name, m)
	}
	s, err := blockString(value)
	if err != nil {
		return err
	}
	b.ensureInit()
	b.recordKey(name)
	if m == BlockPrepend {
		b.blocks[name] = s + b.blocks[name]
	} else {
		b.blocks[name] += s
	}
	return nil
}

// Set overwrites the block name with value converted to a string.
func (b *ViewBlock) Set(name string, value any) error {
	s, err := blockString(value)
	if err != nil {
		return err
	}
	b.ensureInit()
	b.recordKey(name)
	b.blocks[name] = s
	return nil
}

// SetRaw stores raw content s into block name without conversion checks.
func (b *ViewBlock) SetRaw(name, s string) {
	b.ensureInit()
	b.recordKey(name)
	b.blocks[name] = s
}

// SetEscaped stores content in block name, keeping template.HTML as-is and
// HTML-escaping all other values (used by the template `assign` function).
func (b *ViewBlock) SetEscaped(name string, content any) {
	b.ensureInit()
	b.recordKey(name)
	switch c := content.(type) {
	case template.HTML:
		b.blocks[name] = string(c)
	default:
		b.blocks[name] = html.EscapeString(fmt.Sprint(c))
	}
}

// Get returns the content of block name, or the optional default if the block
// does not exist.
func (b *ViewBlock) Get(name string, fallback ...string) string {
	if b.blocks != nil {
		if v, ok := b.blocks[name]; ok {
			return v
		}
	}
	if len(fallback) > 0 {
		return strings.Join(fallback, "")
	}
	return ""
}

// Exists reports whether block name has been set (even if empty).
func (b *ViewBlock) Exists(name string) bool {
	if b.blocks == nil {
		return false
	}
	_, ok := b.blocks[name]
	return ok
}

// Keys returns the names of all defined blocks in insertion order.
func (b *ViewBlock) Keys() []string {
	return slices.Clone(b.order)
}

// Active returns the name of the innermost open capturing block, or "" if none.
func (b *ViewBlock) Active() string {
	if len(b.active) == 0 {
		return ""
	}
	return b.active[len(b.active)-1].name
}

// Unclosed returns a map of currently open capturing blocks to their modes.
func (b *ViewBlock) Unclosed() map[string]BlockMode {
	out := make(map[string]BlockMode, len(b.active))
	for _, a := range b.active {
		out[a.name] = a.mode
	}
	return out
}

// ActiveCount returns the number of currently open capture buffers.
func (b *ViewBlock) ActiveCount() int {
	return len(b.active)
}

// blockWriter routes writes from html/template execution to the active
// ViewBlock capture buffer when one is open above baseDepth, and otherwise
// writes to out.
type blockWriter struct {
	blocks    *ViewBlock
	baseDepth int
	out       bytes.Buffer
}

func (w *blockWriter) Write(p []byte) (int, error) {
	if w.blocks != nil && len(w.blocks.active) > w.baseDepth {
		return w.blocks.Write(p)
	}
	return w.out.Write(p)
}

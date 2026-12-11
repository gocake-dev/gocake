package database

import (
	"fmt"
	"strconv"
	"strings"
)

// The frame types and offset directions of a window frame, CakePHP's
// WindowInterface constants.
const (
	FrameRows   = "ROWS"
	FrameRange  = "RANGE"
	FrameGroups = "GROUPS"
	Preceding   = "PRECEDING"
	Following   = "FOLLOWING"
)

// WindowFunc builds part of a window (a partition or an order) from a new
// QueryExpression with no conjunction, as CakePHP's closures do; the
// result is added as if it had been passed directly.
type WindowFunc = func(expr *QueryExpression) any

// WindowExpression is the window of an aggregate or window function, what
// goes after OVER: CakePHP's WindowExpression. It has an optional name (a
// named window, or the base it refines), partitions, an order and a frame
// with an optional exclusion.
//
// Partitions, order fields and frame offsets given as strings are written
// into the SQL unquoted, so they must be simple names (ensureSimpleString);
// the window name must be a plain word. Errors are kept and returned by SQL
// and Err, so calls chain.
type WindowExpression struct {
	name       *IdentifierExpression
	partitions []Expression
	order      *OrderByExpression
	frame      *windowFrame
	exclusion  string
	err        error
}

// windowFrame is a frame: ROWS/RANGE/GROUPS BETWEEN start AND end.
type windowFrame struct {
	typ                          string
	start, end                   any // nil (UNBOUNDED), int, string or Expression
	startDirection, endDirection string
}

// NewWindowExpression returns a window named name ("" for an anonymous
// one).
func NewWindowExpression(name string) *WindowExpression {
	w := &WindowExpression{}
	return w.Name(name)
}

// Err returns the first error found while building w.
func (w *WindowExpression) Err() error { return w.err }

func (w *WindowExpression) fail(err error) {
	if err != nil && w.err == nil {
		w.err = err
	}
}

// IsNamedOnly reports whether w only names a window: it has a name and no
// partitions, order or frame of its own (written OVER name, without
// parentheses).
func (w *WindowExpression) IsNamedOnly() bool {
	return w.name.Identifier() != "" && len(w.partitions) == 0 && w.frame == nil && w.order == nil
}

// Name sets the window name and returns w.
func (w *WindowExpression) Name(name string) *WindowExpression {
	if name != "" {
		w.fail(ensurePlainWord("name", name))
	}
	w.name = NewIdentifierExpression(name)
	return w
}

// Partition adds partitions and returns w. partitions is a field name
// (string), an Expression, a list of them ([]string or []any), or a
// WindowFunc returning one of those; "" and an empty list add nothing.
func (w *WindowExpression) Partition(partitions any) *WindowExpression {
	if fn, ok := partitions.(WindowFunc); ok {
		partitions = fn(NewQueryExpression(nil, nil, ""))
	}
	var items []any
	switch p := partitions.(type) {
	case nil:
		return w
	case string:
		if p == "" {
			return w
		}
		items = []any{p}
	case Expression:
		items = []any{p}
	case []string:
		for _, s := range p {
			items = append(items, s)
		}
	case []any:
		items = p
	default:
		w.fail(fmt.Errorf("%w: a window partition must be a string, an Expression or a list, got %T", ErrInvalidExpression, partitions))
		return w
	}
	added := make([]Expression, 0, len(items))
	for _, item := range items {
		switch item := item.(type) {
		case string:
			if err := ensureSimpleString("partitions", item); err != nil {
				w.fail(err)
				return w
			}
			added = append(added, NewIdentifierExpression(item))
		case Expression:
			added = append(added, item)
		default:
			w.fail(fmt.Errorf("%w: a window partition must be a string or an Expression, got %T", ErrInvalidExpression, item))
			return w
		}
	}
	w.partitions = append(w.partitions, added...)
	return w
}

// OrderBy adds order fields, in the forms NewOrderByExpression takes or a
// WindowFunc returning one, and returns w. Strings, and a map's fields and
// directions, must be simple names; "" and an empty list add nothing.
func (w *WindowExpression) OrderBy(fields any) *WindowExpression {
	if fn, ok := fields.(WindowFunc); ok {
		fields = fn(NewQueryExpression(nil, nil, ""))
	}
	if isEmptyOrder(fields) {
		return w
	}
	if err := checkOrderFields(fields); err != nil {
		w.fail(err)
		return w
	}
	if w.order == nil {
		w.order = NewOrderByExpression(nil)
	}
	w.order.Add(fields)
	w.fail(w.order.Err())
	return w
}

// isEmptyOrder is PHP's !$fields for an order.
func isEmptyOrder(fields any) bool {
	switch f := fields.(type) {
	case nil:
		return true
	case string:
		return f == ""
	case []string:
		return len(f) == 0
	case []any:
		return len(f) == 0
	case map[string]any:
		return len(f) == 0
	case map[string]string:
		return len(f) == 0
	}
	return false
}

// Range sets the frame RANGE BETWEEN start PRECEDING AND end FOLLOWING and
// returns w. An offset is nil or Unbounded, an int (0 is CURRENT ROW), a
// simple string or an Expression (such as an interval).
func (w *WindowExpression) Range(start, end any) *WindowExpression {
	return w.Frame(FrameRange, start, Preceding, end, Following)
}

// Unbounded is the offset of an unbounded frame edge (UNBOUNDED PRECEDING
// or UNBOUNDED FOLLOWING), CakePHP's null offset; nil means the same where
// an offset is an any.
const Unbounded = -1

// Rows sets the frame ROWS BETWEEN start PRECEDING AND end FOLLOWING and
// returns w. An offset is a row count, 0 being CURRENT ROW, or Unbounded.
func (w *WindowExpression) Rows(start, end int) *WindowExpression {
	return w.Frame(FrameRows, start, Preceding, end, Following)
}

// Groups sets the frame GROUPS BETWEEN start PRECEDING AND end FOLLOWING
// and returns w, offsets as Rows takes them.
func (w *WindowExpression) Groups(start, end int) *WindowExpression {
	return w.Frame(FrameGroups, start, Preceding, end, Following)
}

// Frame sets the frame typ BETWEEN startOffset startDirection AND
// endOffset endDirection and returns w. typ is FrameRows, FrameRange or
// FrameGroups; the directions are Preceding or Following; offsets are as
// Range takes them. A negative offset other than Unbounded is refused.
func (w *WindowExpression) Frame(typ string, startOffset any, startDirection string, endOffset any, endDirection string) *WindowExpression {
	if typ != FrameRows && typ != FrameRange && typ != FrameGroups {
		w.fail(fmt.Errorf("%w: invalid frame type %q, must be one of ROWS, RANGE, GROUPS", ErrInvalidExpression, typ))
		return w
	}
	for _, o := range []struct {
		name   string
		offset any
	}{{"startOffset", startOffset}, {"endOffset", endOffset}} {
		if err := checkFrameOffset(o.name, o.offset); err != nil {
			w.fail(err)
			return w
		}
	}
	for _, d := range []struct{ name, value string }{{"startDirection", startDirection}, {"endDirection", endDirection}} {
		if u := strings.ToUpper(d.value); u != Preceding && u != Following {
			w.fail(fmt.Errorf("%w: argument `%s` must be PRECEDING or FOLLOWING, got %q", ErrInvalidExpression, d.name, d.value))
			return w
		}
	}
	if startOffset == Unbounded {
		startOffset = nil
	}
	if endOffset == Unbounded {
		endOffset = nil
	}
	w.frame = &windowFrame{
		typ:   typ,
		start: startOffset, startDirection: strings.ToUpper(startDirection),
		end: endOffset, endDirection: strings.ToUpper(endDirection),
	}
	return w
}

func checkFrameOffset(name string, offset any) error {
	switch o := offset.(type) {
	case nil, Expression:
		return nil
	case int:
		if o < Unbounded {
			return fmt.Errorf("%w: argument `%s` must not be negative, got %d", ErrInvalidExpression, name, o)
		}
		return nil
	case string:
		return ensureSimpleString(name, o)
	}
	return fmt.Errorf("%w: argument `%s` must be nil, an int, a string or an Expression, got %T", ErrInvalidExpression, name, offset)
}

// ExcludeCurrent excludes the current row from the frame and returns w.
func (w *WindowExpression) ExcludeCurrent() *WindowExpression {
	w.exclusion = "CURRENT ROW"
	return w
}

// ExcludeGroup excludes the current row and its peers from the frame and
// returns w.
func (w *WindowExpression) ExcludeGroup() *WindowExpression {
	w.exclusion = "GROUP"
	return w
}

// ExcludeTies excludes the peers of the current row from the frame and
// returns w.
func (w *WindowExpression) ExcludeTies() *WindowExpression {
	w.exclusion = "TIES"
	return w
}

// SQL writes the window without OVER and parentheses: name, PARTITION BY,
// ORDER BY and the frame, each when set; "" for an empty window. An
// exclusion is written only with a frame.
func (w *WindowExpression) SQL(b *ValueBinder) (string, error) {
	if w.err != nil {
		return "", w.err
	}
	var clauses []string
	if w.name.Identifier() != "" {
		name, err := w.name.SQL(b)
		if err != nil {
			return "", err
		}
		clauses = append(clauses, name)
	}
	if len(w.partitions) > 0 {
		parts := make([]string, len(w.partitions))
		for i, p := range w.partitions {
			sql, err := p.SQL(b)
			if err != nil {
				return "", err
			}
			parts[i] = sql
		}
		clauses = append(clauses, "PARTITION BY "+strings.Join(parts, ", "))
	}
	if w.order != nil {
		sql, err := w.order.SQL(b)
		if err != nil {
			return "", err
		}
		clauses = append(clauses, sql)
	}
	if w.frame != nil {
		start, err := frameOffsetSQL(b, w.frame.start, w.frame.startDirection)
		if err != nil {
			return "", err
		}
		end, err := frameOffsetSQL(b, w.frame.end, w.frame.endDirection)
		if err != nil {
			return "", err
		}
		frame := w.frame.typ + " BETWEEN " + start + " AND " + end
		if w.exclusion != "" {
			frame += " EXCLUDE " + w.exclusion
		}
		clauses = append(clauses, frame)
	}
	return strings.Join(clauses, " "), nil
}

// frameOffsetSQL is CakePHP's buildOffsetSql.
func frameOffsetSQL(b *ValueBinder, offset any, direction string) (string, error) {
	switch o := offset.(type) {
	case nil:
		return "UNBOUNDED " + direction, nil
	case int:
		if o == 0 {
			return "CURRENT ROW", nil
		}
		return strconv.Itoa(o) + " " + direction, nil
	case string:
		return o + " " + direction, nil
	case Expression:
		sql, err := o.SQL(b)
		if err != nil {
			return "", err
		}
		return sql + " " + direction, nil
	}
	return "", fmt.Errorf("%w: invalid frame offset %T", ErrInvalidExpression, offset)
}

// Traverse visits the name, each partition, the order and the frame
// offsets that are Expressions, each followed by its parts.
func (w *WindowExpression) Traverse(visit func(Expression)) {
	visit(w.name)
	for _, p := range w.partitions {
		visit(p)
		p.Traverse(visit)
	}
	if w.order != nil {
		visit(w.order)
		w.order.Traverse(visit)
	}
	if w.frame != nil {
		for _, o := range []any{w.frame.start, w.frame.end} {
			if e, ok := o.(Expression); ok {
				visit(e)
				e.Traverse(visit)
			}
		}
	}
}

// Clone returns a copy of w whose name, partitions, order and frame
// offsets are copies.
func (w *WindowExpression) Clone() Expression {
	return w.cloneWindow()
}

func (w *WindowExpression) cloneWindow() *WindowExpression {
	c := &WindowExpression{
		name:      w.name.Clone().(*IdentifierExpression),
		exclusion: w.exclusion,
		err:       w.err,
	}
	if w.partitions != nil {
		c.partitions = make([]Expression, len(w.partitions))
		for i, p := range w.partitions {
			c.partitions[i] = p.Clone()
		}
	}
	if w.order != nil {
		c.order = w.order.Clone().(*OrderByExpression)
	}
	if w.frame != nil {
		f := *w.frame
		f.start, f.end = cloneOperand(f.start), cloneOperand(f.end)
		c.frame = &f
	}
	return c
}

// OrderClauseExpression is one field of an ORDER BY with its direction,
// CakePHP's OrderClauseExpression: "ASC" when the direction is "asc" in any
// case, "DESC" otherwise. The field is SQL text (from code) or an
// Expression.
type OrderClauseExpression struct {
	field     any
	direction string
}

// NewOrderClauseExpression returns field ASC or field DESC.
func NewOrderClauseExpression(field any, direction string) *OrderClauseExpression {
	d := "DESC"
	if strings.EqualFold(direction, "asc") {
		d = "ASC"
	}
	return &OrderClauseExpression{field: field, direction: d}
}

// Field returns the ordered field.
func (o *OrderClauseExpression) Field() any { return o.field }

// Direction returns the sort direction ("ASC" or "DESC").
func (o *OrderClauseExpression) Direction() string { return o.direction }

// SQL writes the field and the direction.
func (o *OrderClauseExpression) SQL(b *ValueBinder) (string, error) {
	field, err := compileOperand("an ORDER BY field", o.field, b)
	if err != nil {
		return "", err
	}
	return parenthesizeQuery(o.field, field) + " " + o.direction, nil
}

// Traverse visits the field when it is an Expression, then its parts.
func (o *OrderClauseExpression) Traverse(visit func(Expression)) {
	if e, ok := o.field.(Expression); ok {
		visit(e)
		e.Traverse(visit)
	}
}

// Clone returns a copy of o whose field is a copy.
func (o *OrderClauseExpression) Clone() Expression {
	return &OrderClauseExpression{field: cloneOperand(o.field), direction: o.direction}
}

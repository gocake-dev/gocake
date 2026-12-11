package console

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/internal/phpfmt"
	"github.com/gocake-dev/gocake/utility"
)

// ErrTextRight is wrapped by the error of a cell that has text before or
// after its <text-right> tag.
var ErrTextRight = errors.New("you cannot include text before or after the text-right tag")

// textRightPattern is TableHelper's `#(.*)<text-right>.+</text-right>(.*)#`.
var textRightPattern = regexp.MustCompile(`(.*)<text-right>.+</text-right>(.*)`)

// TableHelper prints rows as a table with borders, the first row as a
// styled header. A cell wrapped in <text-right>...</text-right> is aligned
// right. It ports CakePHP's TableHelper; its configuration keys are fields.
type TableHelper struct {
	io *ConsoleIo
	// Headers makes the first row a header, set apart by a separator line
	// (default true).
	Headers bool
	// RowSeparator draws a separator line after every row (default false).
	RowSeparator bool
	// HeaderStyle is the style the header cells are wrapped in (default
	// "info"); "" means none.
	HeaderStyle string
}

// NewTableHelper returns a TableHelper writing to io, with CakePHP's
// defaults.
func NewTableHelper(io *ConsoleIo) *TableHelper {
	return &TableHelper{io: io, Headers: true, HeaderStyle: "info"}
}

// TableCell is a named cell for OutputAny, representing a keyed element of a
// PHP associative row; TableHelper ignores Key and renders Value in row order.
type TableCell struct {
	Key   string
	Value any
}

// OutputAny prints rows of arbitrary values, converting each cell with PHP's
// string cast (nil and false as "", true as "1", numbers as decimal strings,
// fmt.Stringer via String(), and TableCell ignoring its Key).
func (h *TableHelper) OutputAny(rows [][]any) error {
	if len(rows) == 0 {
		return nil
	}
	strRows := make([][]string, len(rows))
	for i, row := range rows {
		strRow := make([]string, len(row))
		for j, cell := range row {
			strRow[j] = phpTableString(cell)
		}
		strRows[i] = strRow
	}
	return h.Output(strRows)
}

func phpTableString(v any) string {
	if c, ok := v.(TableCell); ok {
		v = c.Value
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() || rv.Kind() == reflect.Pointer && rv.IsNil() {
		return ""
	}
	switch rv.Kind() {
	case reflect.String:
		return rv.String()
	case reflect.Bool:
		if rv.Bool() {
			return "1"
		}
		return ""
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(rv.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return phpfmt.FloatString(rv.Float())
	case reflect.Array, reflect.Slice, reflect.Map:
		return "Array"
	}
	if value, ok := v.(fmt.Stringer); ok {
		return value.String()
	}
	return fmt.Sprint(v)
}

// Output prints rows. Columns are as wide as their widest cell, measured
// without style tags and with East Asian wide characters counting two.
// Nothing is printed for no rows. A cell with text around a <text-right>
// tag is an error wrapping ErrTextRight; the rows before it have been
// printed.
func (h *TableHelper) Output(rows [][]string) error {
	if len(rows) == 0 {
		return nil
	}
	widths := h.calculateWidths(rows)
	h.rowSeparator(widths)
	if h.Headers {
		if err := h.render(rows[0], widths, h.HeaderStyle); err != nil {
			return err
		}
		h.rowSeparator(widths)
		rows = rows[1:]
	}
	if len(rows) == 0 {
		return nil
	}
	for _, row := range rows {
		if err := h.render(row, widths, ""); err != nil {
			return err
		}
		if h.RowSeparator {
			h.rowSeparator(widths)
		}
	}
	if !h.RowSeparator {
		h.rowSeparator(widths)
	}
	return nil
}

func (h *TableHelper) calculateWidths(rows [][]string) []int {
	var widths []int
	for _, row := range rows {
		for k, v := range row {
			w := h.cellWidth(v)
			if k >= len(widths) {
				widths = append(widths, w)
			} else if w > widths[k] {
				widths[k] = w
			}
		}
	}
	return widths
}

// cellWidth is the visible width of text: the tags of the output's styles
// (and <text-right>, which Output defines as a style in CakePHP) are not
// counted.
func (h *TableHelper) cellWidth(text string) int {
	if text == "" {
		return 0
	}
	if strings.ContainsAny(text, "<>") {
		for name := range h.io.Styles() {
			text = strings.ReplaceAll(text, "<"+name+">", "")
			text = strings.ReplaceAll(text, "</"+name+">", "")
		}
		text = strings.ReplaceAll(text, "<text-right>", "")
		text = strings.ReplaceAll(text, "</text-right>", "")
	}
	return utility.StringWidth(text)
}

func (h *TableHelper) rowSeparator(widths []int) {
	var b strings.Builder
	for _, w := range widths {
		b.WriteString("+" + strings.Repeat("-", w+2))
	}
	b.WriteString("+")
	h.io.Out(b.String())
}

func (h *TableHelper) render(row []string, widths []int, style string) error {
	if len(row) == 0 {
		return nil
	}
	var b strings.Builder
	for i, column := range row {
		pad := max(widths[i]-h.cellWidth(column), 0)
		if style != "" {
			column = "<" + style + ">" + column + "</" + style + ">"
		}
		if m := textRightPattern.FindStringSubmatch(column); column != "" && m != nil {
			if m[1] != "" || m[2] != "" {
				return fmt.Errorf("%w: %q", ErrTextRight, column)
			}
			column = strings.ReplaceAll(strings.ReplaceAll(column, "<text-right>", ""), "</text-right>", "")
			b.WriteString("| " + strings.Repeat(" ", pad) + column + " ")
		} else {
			b.WriteString("| " + column + strings.Repeat(" ", pad) + " ")
		}
	}
	b.WriteString("|")
	h.io.Out(b.String())
	return nil
}

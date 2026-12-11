package migrations

import (
	"fmt"
	"strings"
)

// Index types.
const (
	IndexUnique   = "unique"
	IndexPlain    = "index"
	IndexFulltext = "fulltext"
	// IndexGin is PostgreSQL's GIN index, which the plugin's PostgresAdapter
	// accepts as an index type.
	IndexGin = "gin"
)

// Index describes an index of a table. It ports the plugin's
// Db\Table\Index.
type Index struct {
	columns      []string
	typ          string
	name         string
	limit        int
	columnLimits map[string]int
	order        map[string]string
	include      []string
	concurrently bool
	where        string
}

// NewIndex returns a plain index with no columns.
func NewIndex() *Index {
	return &Index{typ: IndexPlain}
}

// SetColumns sets the indexed columns, in order.
func (i *Index) SetColumns(columns ...string) *Index { i.columns = columns; return i }

// Columns returns the indexed columns, nil when none are set.
func (i *Index) Columns() []string { return i.columns }

// SetType sets the index type, one of the Index constants.
func (i *Index) SetType(typ string) *Index { i.typ = typ; return i }

// Type returns the index type.
func (i *Index) Type() string { return i.typ }

// SetName sets the index name. Without one, the adapter derives it from the
// table and the columns.
func (i *Index) SetName(name string) *Index { i.name = name; return i }

// Name returns the index name, "" when the adapter derives it.
func (i *Index) Name() string { return i.name }

// SetLimit sets one prefix length for every column of the index (MySQL);
// 0 means none.
func (i *Index) SetLimit(limit int) *Index { i.limit, i.columnLimits = limit, nil; return i }

// SetColumnLimits sets the prefix length of each named column (MySQL).
func (i *Index) SetColumnLimits(limits map[string]int) *Index {
	i.limit, i.columnLimits = 0, limits
	return i
}

// Limit returns the prefix length of every column, 0 when none.
func (i *Index) Limit() int { return i.limit }

// ColumnLimits returns the prefix length per column, nil when none.
func (i *Index) ColumnLimits() map[string]int { return i.columnLimits }

// SetOrder sets the sort direction ("ASC" or "DESC") per column.
func (i *Index) SetOrder(order map[string]string) *Index { i.order = order; return i }

// Order returns the sort direction per column, nil when none.
func (i *Index) Order() map[string]string { return i.order }

// SetInclude sets the non-key columns of a covering index (PostgreSQL).
func (i *Index) SetInclude(columns []string) *Index { i.include = columns; return i }

// Include returns the non-key columns of a covering index.
func (i *Index) Include() []string { return i.include }

// SetConcurrently builds the index without locking writes (PostgreSQL).
func (i *Index) SetConcurrently(concurrently bool) *Index { i.concurrently = concurrently; return i }

// Concurrently reports whether the index is built concurrently.
func (i *Index) Concurrently() bool { return i.concurrently }

// SetWhere makes the index partial, over the rows the SQL condition selects.
func (i *Index) SetWhere(where string) *Index { i.where = where; return i }

// Where returns the condition of a partial index, "" when none.
func (i *Index) Where() string { return i.where }

// SetOptions applies an option array: `concurrently`, `type`, `unique`
// (true makes the index unique; false changes nothing), `name`, `limit` (an
// int, or a map from column to int), `order`, `include`, `where`. An unknown
// name or a value of the wrong type is an error wrapping ErrInvalidOption.
func (i *Index) SetOptions(options Options) (*Index, error) {
	for _, name := range options.sortedKeys() {
		if err := i.setOption(name, options[name]); err != nil {
			return i, err
		}
	}
	return i, nil
}

func (i *Index) setOption(name string, value any) error {
	var err error
	switch {
	case strings.EqualFold(name, IndexUnique):
		var unique bool
		if unique, err = optBool(name, value); err == nil && unique {
			i.typ = IndexUnique
		}
	case name == "concurrently":
		i.concurrently, err = optBool(name, value)
	case name == "type":
		i.typ, err = optString(name, value)
	case name == "name":
		i.name, err = optString(name, value)
	case name == "where":
		i.where, err = optOptionalString(name, value)
	case name == "include":
		i.include, err = optStrings(name, value)
	case name == "limit":
		err = i.setLimitOption(value)
	case name == "order":
		err = i.setOrderOption(value)
	default:
		return invalidOption("index", name)
	}
	if err != nil {
		return fmt.Errorf("index %q: %w", i.name, err)
	}
	return nil
}

func (i *Index) setLimitOption(value any) error {
	switch v := value.(type) {
	case map[string]int:
		i.SetColumnLimits(v)
		return nil
	case map[string]any:
		limits := make(map[string]int, len(v))
		for col, l := range v {
			n, err := optInt("limit", l)
			if err != nil {
				return err
			}
			limits[col] = n
		}
		i.SetColumnLimits(limits)
		return nil
	}
	n, err := optInt("limit", value)
	if err != nil {
		return err
	}
	i.SetLimit(n)
	return nil
}

func (i *Index) setOrderOption(value any) error {
	switch v := value.(type) {
	case map[string]string:
		i.order = v
		return nil
	case map[string]any:
		order := make(map[string]string, len(v))
		for col, dir := range v {
			s, ok := dir.(string)
			if !ok {
				return wrongType("order", "a map of column to direction", value)
			}
			order[col] = s
		}
		i.order = order
		return nil
	}
	return wrongType("order", "a map of column to direction", value)
}

package orm

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// An association's ForeignKey and BindingKey are lists of columns, as
// CakePHP's string|array foreignKey and bindingKey: one column usually,
// several for a target or source with a composite primary key. The i-th
// foreign key column refers to the i-th binding key column.

// associationKeys fills in the defaults of a belongsTo, hasOne or hasMany
// named name and checks the two keys pair up: foreignKey nil (and not
// NoForeignKey) is defaultFK; bindingKey nil is the primary key of the
// table it refers to (bindingTable, whose primary key is bindingPK). A
// foreign key whose column count differs from the binding key's is a
// set-up mistake and panics with Association::_joinCondition's message.
func associationKeys(name string, foreignKey, bindingKey []string, noForeignKey bool, defaultFK string, bindingPK []string) ([]string, []string) {
	if len(foreignKey) == 0 && !noForeignKey {
		foreignKey = []string{defaultFK}
	}
	if len(bindingKey) == 0 {
		bindingKey = bindingPK
	}
	if !noForeignKey && len(foreignKey) != len(bindingKey) {
		panic(fmt.Sprintf("orm: Cannot match provided foreignKey for `%s`, got `(%s)` but expected foreign key for `(%s)`",
			name, strings.Join(foreignKey, ", "), strings.Join(bindingKey, ", ")))
	}
	return foreignKey, bindingKey
}

// keyTuple reads the columns of src (a row or a pointer to an entity)
// for matching it with the other side of an association: the values and
// a map key for them, ok false when any is null (a null key links to
// nothing).
func keyTuple(src any, columns []string) (values []any, key string, ok bool) {
	values = make([]any, len(columns))
	for i, c := range columns {
		v := sourceValue(src, c)
		if v == nil {
			return nil, "", false
		}
		values[i] = v
	}
	return values, tupleKey(values), true
}

// tupleKey is keyOf for a key of several values. Each value's text is
// prefixed with its length, so that no value's bytes can be read as a
// separator: ("a\x00b", "c") and ("a", "b\x00c") stay different keys.
func tupleKey(values []any) string {
	var b strings.Builder
	for _, v := range values {
		k := keyOf(v)
		b.WriteString(strconv.Itoa(len(k)))
		b.WriteByte(':')
		b.WriteString(k)
	}
	return b.String()
}

// filterValue is the value a select-strategy filter compares the columns
// with: a key's one value, or its tuple.
func filterValue(values []any) any {
	if len(values) == 1 {
		return values[0]
	}
	return values
}

// keyPairs is the join condition matching each column of left (qualified
// by leftAlias) with the column of right at the same position (qualified
// by rightAlias), Association::_joinCondition; none when one of them has
// no columns (NoForeignKey).
func keyPairs(leftAlias string, left []string, rightAlias string, right []string) map[string]any {
	n := min(len(left), len(right))
	on := make(map[string]any, n)
	for i := range n {
		on[leftAlias+"."+left[i]] = database.NewIdentifierExpression(rightAlias + "." + right[i])
	}
	return on
}

// keyEquals is the conditions columns = values, each column qualified by
// qualify.
func keyEquals(columns []string, values []any, qualify func(string) string) map[string]any {
	c := make(map[string]any, len(columns))
	for i, column := range columns {
		c[qualify(column)] = values[i]
	}
	return c
}

// setKey copies values into the columns of entity.
func setKey(entity any, columns []string, values []any) error {
	for i, c := range columns {
		if err := SetColumnValue(entity, c, values[i]); err != nil {
			return err
		}
	}
	return nil
}

// columnValues reads the columns of entity, nil for a column it lacks.
func columnValues(entity any, columns []string) []any {
	values := make([]any, len(columns))
	for i, c := range columns {
		values[i], _ = ColumnValue(entity, c)
	}
	return values
}

// checkFields panics unless t's entity has a field for each column; what
// names the mistake: "the belongsTo association X of Y needs the column".
func checkFields[E any](t *Table[E], columns []string, what func(column string) string) {
	for _, c := range columns {
		if !t.HasField(c) {
			panic(what(c))
		}
	}
}

// qualify returns columns each passed through f (a table's AliasField).
func qualify(columns []string, f func(string) string) []string {
	out := make([]string, len(columns))
	for i, c := range columns {
		out[i] = f(c)
	}
	return out
}

// maxBindParams is the maximum number of bound parameters put into one
// IN / tuple-IN key query before chunking across multiple queries.
// SQLite's historical SQLITE_MAX_VARIABLE_NUMBER is 999 (PostgreSQL and
// MySQL allow 65535); 500 leaves ample room for other query bindings.
// Tests may lower this via SetMaxBindParamsForTest in package orm.
var maxBindParams = 500

// chunkKeySize returns how many keys fit in one IN query for width
// columns (at least 1).
func chunkKeySize(width int) int {
	if width < 1 {
		width = 1
	}
	limit := maxBindParams
	if limit < 1 {
		limit = 500
	}
	n := limit / width
	if n < 1 {
		return 1
	}
	return n
}

// chunkKeys splits keys into slices that each bind at most maxBindParams
// placeholders when filtered on width columns.
func chunkKeys(keys []any, width int) [][]any {
	size := chunkKeySize(width)
	if len(keys) <= size {
		return [][]any{keys}
	}
	chunks := make([][]any, 0, (len(keys)+size-1)/size)
	for start := 0; start < len(keys); start += size {
		end := min(start+size, len(keys))
		chunks = append(chunks, keys[start:end])
	}
	return chunks
}

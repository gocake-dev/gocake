package orm

import (
	"fmt"
	"strings"
)

// TableFinder is a finder an application gives its own table, CakePHP's
// Table::find<Name> method: it changes or replaces the query it is given,
// reading what it needs from args (the arguments after the finder's name
// in Query.Find, or ContainOptions.FinderArgs), and returns it.
type TableFinder[E any] func(q *Query[E], args ...any) (*Query[E], error)

// AddFinder makes finder callable by name on the table's queries
// (Query.Find, and ContainOptions.Finder on an association targeting the
// table), as a find<Name> method on a CakePHP table is. Go cannot find the
// methods of the struct that embeds the table, so an application adds its
// finders in its table's constructor:
//
//	articles.AddFinder("published", func(q *orm.Query[Article], args ...any) (*orm.Query[Article], error) {
//		return q.Where(map[string]any{articles.AliasField("published"): "Y"}), nil
//	})
//
// Names compare without regard to case. A table's finder wins over a
// behavior's of the same name, and "all" may be replaced, as a table's
// findAll may be overridden. A nil finder, an empty name or a name added
// twice is a set-up mistake and panics.
func (t *Table[E]) AddFinder(name string, finder TableFinder[E]) {
	if name == "" || finder == nil {
		panic(fmt.Sprintf("orm: AddFinder on %s needs a name and a finder", t.alias))
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	key := strings.ToLower(name)
	if _, ok := t.finders[key]; ok {
		panic(fmt.Sprintf("orm: %s already has a finder named %q", t.alias, name))
	}
	if t.finders == nil {
		t.finders = map[string]TableFinder[E]{}
	}
	t.finders[key] = finder
}

// HasFinder reports whether the table's queries can use the finder named
// name, Table::hasFinder: "all", the table's own finders (AddFinder) and
// its behaviors' finders, without regard to case.
func (t *Table[E]) HasFinder(name string) bool {
	if _, ok := t.finder(name); ok || strings.EqualFold(name, "all") {
		return true
	}
	return t.behaviors.HasFinder(name)
}

// finder returns the table's own finder named name.
func (t *Table[E]) finder(name string) (TableFinder[E], bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	f, ok := t.finders[strings.ToLower(name)]
	return f, ok
}

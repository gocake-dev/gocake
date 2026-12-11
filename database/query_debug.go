package database

import (
	"reflect"
	"slices"
)

// QueryDebugHelp is the line a query's DebugInfo starts with.
const QueryDebugHelp = "This is a Query object, to get the results execute or iterate it."

// QueryIncompleteSQL stands for the SQL in DebugInfo when the query cannot
// be compiled yet (a SELECT without fields, a query with a building error).
const QueryIncompleteSQL = "SQL could not be generated for this query as it is incomplete."

// QueryDebugInfo is a summary of a query for debugging and logging
// (CakePHP's Query::__debugInfo): the statement with its named
// placeholders and the values bound to them, the connection role, the
// default types, the number of row decorators (a SelectQuery's; 0 for the
// others), and whether the query has run as it now stands. When the query
// cannot be compiled, SQL is QueryIncompleteSQL, Params is empty and Err
// says why.
type QueryDebugInfo struct {
	Help         string
	SQL          string
	Params       []Binding
	Role         Role
	DefaultTypes map[string]string
	Decorators   int
	Executed     bool
	Err          error
}

// ranStatement is the statement a query last ran, with its values.
type ranStatement struct {
	query string
	args  []any
}

// markRan records that the query ran query with args (CakePHP keeps the
// statement on the query after execute).
func (q *queryCommon) markRan(query string, args []any) {
	q.ran = &ranStatement{query: query, args: slices.Clone(args)}
}

// debugInfo builds QueryDebugInfo from compile, the query type's SQL.
// Executed is true when the query ran and its statement is still the
// same: CakePHP forgets the statement when the query changes (_dirty).
func (q *queryCommon) debugInfo(compile func(*ValueBinder) (string, error), decorators int) QueryDebugInfo {
	info := QueryDebugInfo{Help: QueryDebugHelp, Role: q.ConnectionRole(), DefaultTypes: q.defaultTypes(), Decorators: decorators, Params: []Binding{}}
	b := q.ownBinder()
	query, err := compile(b)
	if err == nil {
		var positional string
		var args []any
		if positional, args, err = b.positional(query, q.roleDriver(), q.typeBuilderOrDefault()); err == nil {
			info.SQL = query
			info.Params = b.Bindings()
			info.Executed = q.ran != nil && q.ran.query == positional && reflect.DeepEqual(q.ran.args, args)
			return info
		}
	}
	info.SQL = QueryIncompleteSQL
	info.Err = err
	return info
}

// DebugInfo returns the query's debugging summary.
func (q *SelectQuery) DebugInfo() QueryDebugInfo {
	return q.debugInfo(q.SQL, len(q.decorators))
}

// DebugInfo returns the query's debugging summary.
func (q *InsertQuery) DebugInfo() QueryDebugInfo { return q.debugInfo(q.SQL, 0) }

// DebugInfo returns the query's debugging summary.
func (q *UpdateQuery) DebugInfo() QueryDebugInfo { return q.debugInfo(q.SQL, 0) }

// DebugInfo returns the query's debugging summary.
func (q *DeleteQuery) DebugInfo() QueryDebugInfo { return q.debugInfo(q.SQL, 0) }

// ValueBinderDebugInfo is a summary of a ValueBinder for debugging
// (CakePHP's ValueBinder::__debugInfo).
type ValueBinderDebugInfo struct {
	Bindings []Binding
}

// DebugInfo returns the binder's debugging summary.
func (b *ValueBinder) DebugInfo() ValueBinderDebugInfo {
	return ValueBinderDebugInfo{Bindings: b.Bindings()}
}

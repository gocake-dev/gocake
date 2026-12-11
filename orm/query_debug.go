package orm

import (
	"context"
	"maps"

	"github.com/gocake-dev/gocake/database"
)

// QueryDebugInfo is a summary of an ORM query for debugging and logging,
// SelectQuery::__debugInfo: the database query's summary (its SQL with
// named placeholders, the bound values, role, default types and whether
// it ran) and what the ORM adds: the number of formatters, the contained
// associations, the association joins, the custom options and the table.
// CakePHP's hydrate flag and map-reducer count have no counterpart: Go
// chooses rows or entities by calling AllRows or All, and map-reduce wraps
// the query (MapReduce) instead of being kept on it.
type QueryDebugInfo struct {
	database.QueryDebugInfo
	// Formatters is the number of FormatResults formatters.
	Formatters int
	// Contain names the contained associations, Query.Contained.
	Contain []string
	// Matching are the association joins (Matching, InnerJoinWith,
	// LeftJoinWith, NotMatching), in call order.
	Matching []JoinDebugInfo
	// ExtraOptions are the custom options, Query.Options.
	ExtraOptions map[string]any
	// Repository is the table the query reads.
	Repository AnyTable
}

// JoinDebugInfo is one association join of a query: its dotted path,
// the kind of join, whether it reads the joined table's columns
// (Matching; false for the other three), whether it keeps the rows that
// do not match (NotMatching) and whether it has a query builder.
type JoinDebugInfo struct {
	Path       string
	JoinType   database.JoinType
	Fields     bool
	Negate     bool
	HasBuilder bool
}

// DebugInfo returns the query's debugging summary. Building the SQL
// dispatches Model.beforeFind, as SQL does; when the query cannot be
// built (a failed finder, an unknown association) the summary's SQL is
// database.QueryIncompleteSQL and Err says why. Executed says All (or
// First) read the result the query keeps.
func (q *Query[E]) DebugInfo(ctx context.Context) QueryDebugInfo {
	info := QueryDebugInfo{
		Formatters:   len(q.format),
		Contain:      q.Contained(),
		Matching:     make([]JoinDebugInfo, len(q.joins)),
		ExtraOptions: maps.Clone(q.options),
		Repository:   q.table,
	}
	if info.ExtraOptions == nil {
		info.ExtraOptions = map[string]any{}
	}
	for i, j := range q.joins {
		info.Matching[i] = JoinDebugInfo{Path: j.path, JoinType: j.kind, Fields: !j.noFields, Negate: j.negate, HasBuilder: j.builder != nil}
	}
	sq, err := q.builtQuery(ctx)
	if err != nil {
		role := q.role
		if role == "" {
			role = database.RoleWrite
		}
		info.QueryDebugInfo = database.QueryDebugInfo{Help: database.QueryDebugHelp, SQL: database.QueryIncompleteSQL, Params: []database.Binding{}, Role: role, Err: err}
		return info
	}
	info.QueryDebugInfo = sq.DebugInfo()
	// The database query is built afresh; the ORM query ran when it keeps
	// the entities it read.
	info.Executed = q.buffered
	return info
}

// builtQuery builds the database query q runs, after Model.beforeFind.
func (q *Query[E]) builtQuery(ctx context.Context) (*database.SelectQuery, error) {
	if q.err != nil {
		return nil, q.err
	}
	if err := q.triggerBeforeFind(ctx); err != nil {
		return nil, err
	}
	sq, _, _, err := q.selectQuery(ctx)
	return sq, err
}

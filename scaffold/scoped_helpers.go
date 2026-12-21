package scaffold

import (
	"context"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// ScopedFind returns a new query on the scaffold's table with ScopeQuery
// applied (when configured). Custom collection actions (such as pipeline
// boards or reports) can reuse the scaffold's RBAC/tenant scoping in one call
// without duplicating policy lookups or WHERE clauses. A ScopeQuery that
// returns a nil query without an error is ErrNilScope.
func (s *Scaffold[E]) ScopedFind(ctx context.Context, ctrl controller.Controller) (*orm.Query[E], error) {
	if s == nil || s.table == nil {
		return nil, ErrNilScaffold
	}
	return s.collectionQuery(ctx, ctrl, s.table.Find())
}

// LoadAuthorized fetches the entity with primary key id through the
// scaffold's member scope for action (ScopeMember, else ScopeQuery) and
// enforces Authorize(ctx, ctrl, action, entity) when configured. A record
// outside the scope is a *datasource.RecordNotFoundError (404), exactly as
// a missing one; a visible record Authorize denies keeps Authorize's error.
// Custom member actions (such as history, comments, or reset) can load and
// authorize a record in one call without repeating identity/policy boilerplate.
func (s *Scaffold[E]) LoadAuthorized(ctx context.Context, ctrl controller.Controller, action string, id any) (*E, error) {
	if s == nil || s.table == nil {
		return nil, ErrNilScaffold
	}
	if key, ok := id.([]any); ok && len(key) == 1 {
		id = key[0]
	}
	if id == nil {
		return nil, &datasource.InvalidPrimaryKeyError{Table: s.table.TableName()}
	}
	entity, err := s.lookup(ctx, ctrl, action, id, nil)
	if err != nil {
		return nil, err
	}
	if s.Authorize != nil {
		if err := s.Authorize(ctx, ctrl, action, entity); err != nil {
			return nil, err
		}
	}
	return entity, nil
}

package scaffold

import (
	"context"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
)

// ScopedFind returns a new query on the scaffold's table with ScopeQuery
// applied (when configured). Custom collection actions (such as pipeline
// boards or reports) can reuse the scaffold's RBAC/tenant scoping in one call
// without duplicating policy lookups or WHERE clauses.
func (s *Scaffold[E]) ScopedFind(ctx context.Context, ctrl controller.Controller) (*orm.Query[E], error) {
	if s == nil || s.table == nil {
		return nil, ErrNilScaffold
	}
	q := s.table.Find()
	if s.ScopeQuery != nil {
		var err error
		q, err = s.ScopeQuery(ctx, ctrl, q)
		if err != nil {
			return nil, err
		}
	}
	return q, nil
}

// LoadAuthorized fetches the entity with primary key id from the scaffold's
// table and enforces Authorize(ctx, ctrl, action, entity) when configured.
// Custom member actions (such as history, comments, or reset) can load and
// authorize a record in one call without repeating identity/policy boilerplate.
func (s *Scaffold[E]) LoadAuthorized(ctx context.Context, ctrl controller.Controller, action string, id any) (*E, error) {
	if s == nil || s.table == nil {
		return nil, ErrNilScaffold
	}
	entity, err := s.table.Get(ctx, id)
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

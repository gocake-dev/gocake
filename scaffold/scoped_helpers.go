package scaffold

import (
	"context"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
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
// enforces Authorize(ctx, ctrl, action, entity) when configured. When action
// is a canonical write action ("add", "edit", "delete"), checkWritePolicy
// runs before any database lookup; any action other than "index" or "view"
// requires Authorize or AllowPublicWrites to be configured, failing closed
// with a 403 error before lookup when neither is set. A record outside the
// scope is a *datasource.RecordNotFoundError (404), exactly as a missing one;
// a visible record Authorize denies keeps Authorize's error.
// Custom member actions (such as history, comments, or reset) can load and
// authorize a record in one call without repeating identity/policy boilerplate.
func (s *Scaffold[E]) LoadAuthorized(ctx context.Context, ctrl controller.Controller, action string, id any) (*E, error) {
	if s == nil || s.table == nil {
		return nil, ErrNilScaffold
	}
	trimmed := strings.TrimSpace(action)
	canon := strings.ToLower(trimmed)
	if _, isWrite := writeAction(canon); isWrite {
		action = canon
		if err := s.checkWritePolicy(canon); err != nil {
			return nil, err
		}
	} else if canon == "index" || canon == "view" {
		action = canon
	} else if s.Authorize == nil && !s.AllowPublicWrites {
		return nil, cakehttp.NewForbiddenError("The " + trimmed + " action is not available: the scaffold has no authorization.")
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

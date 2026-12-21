package scaffold

import (
	"context"
	"slices"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// writeAction returns the policy bit of a canonical action, and false for
// an action that does not write.
func writeAction(action string) (WriteActions, bool) {
	switch action {
	case "add":
		return AllowAdd, true
	case "edit":
		return AllowEdit, true
	case "delete":
		return AllowDelete, true
	}
	return 0, false
}

// checkWritePolicy denies a write action (403) unless the scaffold's static
// configuration enables it: Writes names it and holds no unknown bits,
// Authorize is installed or AllowPublicWrites opts in, and, for add and
// edit, an explicit field allowlist leaves at least one writable field.
// Read actions always pass. It depends on configuration only, never on the
// request, so its answer is the same for every caller.
func (s *Scaffold[E]) checkWritePolicy(action string) error {
	bit, isWrite := writeAction(action)
	if !isWrite {
		return nil
	}
	denied := func(reason string) error {
		return cakehttp.NewForbiddenError("The " + action + " action is not available: " + reason + ".")
	}
	if s.Writes&^AllowAllWrites != 0 {
		return denied("the scaffold's write policy is invalid")
	}
	if s.Writes&bit == 0 {
		return denied("the scaffold does not allow it")
	}
	if s.Authorize == nil && !s.AllowPublicWrites {
		return denied("the scaffold has no authorization")
	}
	if action != "delete" && len(s.effectiveWriteAllowlist(action)) == 0 {
		return denied("the scaffold declares no writable fields")
	}
	return nil
}

// effectiveWriteAllowlist filters writeAllowlist(action) down to the fields
// that can actually be written on E (excluding the primary key, timestamp
// columns, non-existent fields, and fields closed by E's static Accessible
// rules), keeping runtime policy enforcement aligned with static inspection
// and contract exports.
func (s *Scaffold[E]) effectiveWriteAllowlist(action string) []string {
	allowlist := s.writeAllowlist(action)
	if len(allowlist) == 0 {
		return nil
	}
	fields, err := orm.DescribeFields[E]()
	if err != nil {
		return allowlist
	}
	var assocs []orm.Association
	if s.table != nil {
		for _, a := range s.table.Associations().All() {
			assocs = append(assocs, a)
		}
	}
	return s.filterEffectiveWriteFields(allowlist, fields, assocs)
}

func (s *Scaffold[E]) filterEffectiveWriteFields(allowlist []string, fields []orm.FieldDescription, assocs []orm.Association) []string {
	customColumn := s.staticCustomFieldsColumn()
	var out []string
	for _, name := range allowlist {
		if name == s.primaryKey || slices.Contains(formExcluded, name) {
			continue
		}
		isColumn := slices.ContainsFunc(fields, func(f orm.FieldDescription) bool {
			return f.Kind == orm.FieldColumn && f.Column == name
		})
		isProperty := slices.ContainsFunc(assocs, func(a orm.Association) bool {
			return a.Type() == orm.ManyToMany && a.Property() == name
		})
		if isProperty || isColumn && (name == customColumn || s.entityAccessible(name)) {
			out = append(out, name)
		}
	}
	return out
}

// writeAllowlist is the configured allowlist of writable fields of add or
// edit: AddFields or EditFields, falling back to FormFields, without hidden
// and excluded fields. It is nil when the action has no explicit list.
func (s *Scaffold[E]) writeAllowlist(action string) []string {
	var chosen []string
	switch action {
	case "add":
		chosen = s.AddFields
	case "edit":
		chosen = s.EditFields
	default:
		return nil
	}
	if len(chosen) == 0 {
		chosen = s.FormFields
	}
	if len(chosen) == 0 {
		return nil
	}
	hidden := s.table.HiddenFields()
	var out []string
	for _, name := range chosen {
		if !slices.Contains(hidden, name) && !slices.Contains(s.ExcludeFields, name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// canWrite reports whether the scaffold's configuration serves action, for
// the pages to leave out the controls of disabled actions.
func (s *Scaffold[E]) canWrite(action string) bool {
	return s.checkWritePolicy(action) == nil
}

// readable reports whether alias is listed in ReadAssociations.
func (s *Scaffold[E]) readable(alias string) bool {
	return slices.Contains(s.ReadAssociations, alias)
}

// memberQuery starts the query of a member lookup for action: ScopeMember
// when configured, otherwise ScopeQuery, otherwise the table's ordinary
// query. A scope that returns a nil query without an error is ErrNilScope;
// the lookup never falls back to an unscoped query.
func (s *Scaffold[E]) memberQuery(ctx context.Context, ctrl controller.Controller, action string) (*orm.Query[E], error) {
	q := s.table.Find()
	var err error
	switch {
	case s.ScopeMember != nil:
		q, err = s.ScopeMember(ctx, ctrl, action, q)
	case s.ScopeQuery != nil:
		q, err = s.ScopeQuery(ctx, ctrl, q)
	}
	if err != nil {
		return nil, err
	}
	if q == nil {
		return nil, ErrNilScope
	}
	return s.keepEmptyScope(q), nil
}

// keepEmptyScope makes the empty scope a ScopeQuery or ScopeMember states
// with Limit(0) hold however the query is run afterwards (including combined
// UNION / UNION ALL queries and downstream paginator/First/CSV overrides) by
// replacing it with a fresh empty query on the scaffold table.
func (s *Scaffold[E]) keepEmptyScope(q *orm.Query[E]) *orm.Query[E] {
	if n, limited := q.LimitValue(); limited && n == 0 {
		return s.table.Find().Where("1 = 0")
	}
	return q
}

// collectionQuery applies ScopeQuery to q, the query of a collection.
func (s *Scaffold[E]) collectionQuery(ctx context.Context, ctrl controller.Controller, q *orm.Query[E]) (*orm.Query[E], error) {
	if s.ScopeQuery == nil {
		return q, nil
	}
	q, err := s.ScopeQuery(ctx, ctrl, q)
	if err != nil {
		return nil, err
	}
	if q == nil {
		return nil, ErrNilScope
	}
	return s.keepEmptyScope(q), nil
}

// lookup loads the member with primary key key for action through
// memberQuery, with the contained associations applied by contain (nil for
// none). A key the database cannot cast to the key column's type
// (PostgreSQL's 22P02, for example a malformed UUID) is reported as the
// missing record it is.
func (s *Scaffold[E]) lookup(ctx context.Context, ctrl controller.Controller, action string, key any, contain func(*orm.Query[E]) *orm.Query[E]) (*E, error) {
	q, err := s.memberQuery(ctx, ctrl, action)
	if err != nil {
		return nil, err
	}
	q = q.Where(map[string]any{s.table.AliasField(s.primaryKey): key})
	if contain != nil {
		q = contain(q)
	}
	entity, err := q.FirstOrFail(ctx)
	if err != nil && isInvalidKeyError(err) {
		return nil, &datasource.RecordNotFoundError{Table: s.table.TableName()}
	}
	return entity, err
}

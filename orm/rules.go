package orm

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/validation"
)

// Modes of RulesChecker.Check, RulesChecker::CREATE, UPDATE and DELETE.
const (
	RulesCreate = "create"
	RulesUpdate = "update"
	RulesDelete = "delete"
)

// ErrRulesMode is returned by RulesChecker.Check for an unknown mode.
var ErrRulesMode = errors.New("wrong checking mode")

// RuleFunc is an application rule: it reports whether entity may be
// saved (or deleted). An error is a failure to check (a query that
// failed), not a broken rule, except a *RuleFailure, which is how a
// rule breaks with a message of its own (a PHP rule returning a string).
type RuleFunc[E any] func(ctx context.Context, entity *E) (bool, error)

// RuleFailure is returned by a rule that is broken and says why: the
// invoker records Message on the entity in place of its own message.
// Check does not return it as an error.
type RuleFailure struct {
	Message string
}

// Error returns the message.
func (f *RuleFailure) Error() string { return f.Message }

// RuleFailed returns the *RuleFailure a rule returns to break with
// message:
//
//	return false, orm.RuleFailed("worst thing ever")
func RuleFailed(message string) error { return &RuleFailure{Message: message} }

// RuleInvoker is a rule with what to do when it fails, CakePHP's
// RuleInvoker. The message set on the entity is the rule's own (a
// *RuleFailure), else MessageFunc's, else Message, else "invalid"; it is
// set under
// ErrorField (the rule's Name when empty, "_rule" when that is empty
// too), keyed by Name. A rule with a Name is added under that name, as
// RulesChecker::add($rule, $name) is: a second one panics and Remove
// finds it. The checker's own rules (IsUnique, ExistsIn) carry their
// name only as the error key, as CakePHP adds them without one, so a
// table may have several.
type RuleInvoker[E any] struct {
	Rule       RuleFunc[E]
	Name       string
	ErrorField string
	Message    string
	// MessageFunc builds the message from the entity that broke the
	// rule (PHP's Closure message option).
	MessageFunc func(entity *E) string
	// Options are the rule's own options: the rule finds them, over the
	// options of the check, in RuleOptions (the extra keys of the
	// $options of CakePHP's RulesChecker::add).
	Options Options
	// unkeyed rules were made by the checker and added without a name.
	unkeyed bool
	// uniqueFields holds the columns of a rule built by IsUnique so
	// concurrent database unique-index violations can map back to the rule.
	uniqueFields []string
}

func (r RuleInvoker[E]) isUnique() bool {
	return r.Name == "_isUnique" || len(r.uniqueFields) > 0
}

// key is the name the rule is added under, "" for none.
func (r RuleInvoker[E]) key() string {
	if r.unkeyed {
		return ""
	}
	return r.Name
}

// invoke runs the rule with its options over scope, the check's, and
// records its error on the entity.
func (r RuleInvoker[E]) invoke(ctx context.Context, entity *E, scope Options) (bool, error) {
	options := maps.Clone(r.Options)
	if options == nil {
		options = Options{}
	}
	for k, v := range scope {
		if _, set := options[k]; !set {
			options[k] = v
		}
	}
	ok, err := r.Rule(context.WithValue(ctx, ruleOptionsKey{}, options), entity)
	var failure *RuleFailure
	if errors.As(err, &failure) {
		ok, err = false, nil
	}
	if err != nil || ok {
		return ok, err
	}
	r.recordFailure(entity, failure)
	return false, nil
}

func (r RuleInvoker[E]) recordFailure(entity *E, failure *RuleFailure) {
	message := r.Message
	switch {
	case failure != nil:
		message = failure.Message
	case r.MessageFunc != nil:
		message = r.MessageFunc(entity)
	case message == "":
		message = "invalid"
	}
	field := r.ErrorField
	if field == "" {
		field = r.Name
	}
	if field == "" {
		field = "_rule"
	}
	if h, isHolder := any(entity).(ErrorHolder); isHolder {
		h.SetFieldErrors(field, validation.FieldErrors{{Rule: r.Name, Message: message}}, false)
	}
	// RuleInvoker keeps the value of the error field, when the entity
	// has one that is set, as invalid.
	if h, isHolder := any(entity).(InvalidHolder); isHolder {
		if v, has := fieldValue(entity, field); has && !isNilValue(v) {
			h.SetInvalidField(field, v)
		}
	}
}

// ruleOptionsKey is the context key of the options a rule runs with.
type ruleOptionsKey struct{}

// RuleOptions returns the options of the rule ctx was given to, the
// $options a CakePHP rule receives: the rule's own Options, then the
// options of the check. A check run by Save or Delete has their options
// (OptionsOf's: "atomic", "checkRules", "_primary" and the WithOption
// values), "repository" (the table, an AnyTable) and, for the entities a
// hasMany saves, "_sourceTable" (the hasMany's source table). Outside a
// rule it returns nil.
func RuleOptions(ctx context.Context) Options {
	o, _ := ctx.Value(ruleOptionsKey{}).(Options)
	return o
}

// RulesChecker holds a table's application rules, the checks that need
// more than the submitted data (CakePHP's ORM RulesChecker): rules for
// every save, for creates only, for updates only and for deletes. Rules
// are normally added when the table is set up, but adding, removing and
// checking are all safe for concurrent use: a check runs the rules there
// were when it started.
type RulesChecker[E any] struct {
	table  *Table[E]
	mu     sync.RWMutex
	rules  []RuleInvoker[E]
	create []RuleInvoker[E]
	update []RuleInvoker[E]
	delete []RuleInvoker[E]
}

// addTo appends rule to list. A second rule with the same name is a
// programming error and panics, as CakePHP's "A rule with the name `x`
// already exists" does.
func addTo[E any](list *[]RuleInvoker[E], rule RuleInvoker[E]) {
	if rule.Rule == nil {
		panic(fmt.Sprintf("orm: rule %q has no function", rule.Name))
	}
	if rule.key() != "" {
		for _, r := range *list {
			if r.key() == rule.key() {
				panic(fmt.Sprintf("orm: a rule with the name `%s` already exists", rule.Name))
			}
		}
	}
	*list = append(*list, rule)
}

// snapshot returns a function that puts the checker's rules back as they
// are now, for a Model.buildRules dispatch that failed (see buildOnce).
func (c *RulesChecker[E]) snapshot() (restore func()) {
	c.mu.RLock()
	rules, create, update, del := slices.Clone(c.rules), slices.Clone(c.create), slices.Clone(c.update), slices.Clone(c.delete)
	c.mu.RUnlock()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.rules, c.create, c.update, c.delete = rules, create, update, del
	}
}

// Add adds a rule checked on every save, RulesChecker::add.
func (c *RulesChecker[E]) Add(rule RuleInvoker[E]) *RulesChecker[E] {
	c.mu.Lock()
	defer c.mu.Unlock()
	addTo(&c.rules, rule)
	return c
}

// AddCreate adds a rule checked when an entity is created.
func (c *RulesChecker[E]) AddCreate(rule RuleInvoker[E]) *RulesChecker[E] {
	c.mu.Lock()
	defer c.mu.Unlock()
	addTo(&c.create, rule)
	return c
}

// AddUpdate adds a rule checked when an entity is updated.
func (c *RulesChecker[E]) AddUpdate(rule RuleInvoker[E]) *RulesChecker[E] {
	c.mu.Lock()
	defer c.mu.Unlock()
	addTo(&c.update, rule)
	return c
}

// AddDelete adds a rule checked when an entity is deleted.
func (c *RulesChecker[E]) AddDelete(rule RuleInvoker[E]) *RulesChecker[E] {
	c.mu.Lock()
	defer c.mu.Unlock()
	addTo(&c.delete, rule)
	return c
}

// removeFrom removes the rule called name from list.
func removeFrom[E any](list *[]RuleInvoker[E], name string) {
	out := (*list)[:0]
	for _, r := range *list {
		if name == "" || r.key() != name {
			out = append(out, r)
		}
	}
	*list = out
}

// Remove removes the rule called name from the rules of every save.
func (c *RulesChecker[E]) Remove(name string) *RulesChecker[E] {
	c.mu.Lock()
	defer c.mu.Unlock()
	removeFrom(&c.rules, name)
	return c
}

// RemoveCreate removes the create rule called name.
func (c *RulesChecker[E]) RemoveCreate(name string) *RulesChecker[E] {
	c.mu.Lock()
	defer c.mu.Unlock()
	removeFrom(&c.create, name)
	return c
}

// RemoveUpdate removes the update rule called name.
func (c *RulesChecker[E]) RemoveUpdate(name string) *RulesChecker[E] {
	c.mu.Lock()
	defer c.mu.Unlock()
	removeFrom(&c.update, name)
	return c
}

// RemoveDelete removes the delete rule called name.
func (c *RulesChecker[E]) RemoveDelete(name string) *RulesChecker[E] {
	c.mu.Lock()
	defer c.mu.Unlock()
	removeFrom(&c.delete, name)
	return c
}

// Check runs the rules of mode (RulesCreate, RulesUpdate or
// RulesDelete) on entity, RulesChecker::check. Every rule runs, so the
// entity collects all their errors; the result is true when none failed.
// Create and update also run the rules of every save, first. Each rule
// finds options, with "repository" (the checker's table) added unless
// they have one, in RuleOptions; options may be nil.
func (c *RulesChecker[E]) Check(ctx context.Context, entity *E, mode string, options Options) (bool, error) {
	rules, err := c.rulesOf(mode)
	if err != nil {
		return false, err
	}
	scope := maps.Clone(options)
	if scope == nil {
		scope = Options{}
	}
	if _, set := scope["repository"]; !set {
		scope["repository"] = AnyTable(c.table)
	}
	success := true
	for _, r := range rules {
		ok, err := r.invoke(ctx, entity, scope)
		if err != nil {
			return false, err
		}
		success = ok && success
	}
	return success, nil
}

// rulesOf returns a copy of the rules mode runs, so that rules added or
// removed while they run do not change the check.
func (c *RulesChecker[E]) rulesOf(mode string) ([]RuleInvoker[E], error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	switch mode {
	case RulesCreate:
		return slices.Concat(c.rules, c.create), nil
	case RulesUpdate:
		return slices.Concat(c.rules, c.update), nil
	case RulesDelete:
		return slices.Clone(c.delete), nil
	}
	return nil, fmt.Errorf("%w: %s", ErrRulesMode, mode)
}

// IsUnique returns the rule "_isUnique": no other row has the entity's
// values in fields, RulesChecker::isUnique. Its error goes on the first
// field with message (default "This value is already in use"). An
// entity with a nil value in one of the fields passes, as CakePHP's
// allowMultipleNulls default has it; IsUniqueRule makes the rule that
// compares nulls too. See IsUniqueRule for the rest.
func (c *RulesChecker[E]) IsUnique(fields []string, message string) RuleInvoker[E] {
	rule := c.IsUniqueRule(fields, IsUniqueConfig{})
	if message == "" {
		message = "This value is already in use"
	}
	return RuleInvoker[E]{
		Name:         "_isUnique",
		ErrorField:   fields[0],
		Message:      message,
		unkeyed:      true,
		uniqueFields: slices.Clone(fields),
		Rule:         rule,
	}
}

// IsUniqueConfig is the options of CakePHP's IsUnique rule object.
type IsUniqueConfig struct {
	// CompareNulls makes a nil value a value like another: a row whose
	// column is null is a duplicate of it ('allowMultipleNulls' =>
	// false). By default an entity with a nil value in one of the fields
	// passes.
	CompareNulls bool
}

// IsUniqueRule returns the rule function of a uniqueness check, CakePHP's
// IsUnique rule object, for a RuleInvoker of one's own (to compare nulls,
// or to put the error elsewhere):
//
//	rules.Add(orm.RuleInvoker[Pair]{
//		Name: "_isUnique", ErrorField: "first_author_id",
//		Message: "This value is already in use",
//		Rule: rules.IsUniqueRule(fields, orm.IsUniqueConfig{CompareNulls: true}),
//	})
//
// No other row of the table may have the entity's values in fields,
// compared with IS; when the entity has a primary key, its own row does
// not count. The rule passes without a query when none of the fields is
// dirty (see Table.Save for what counts as dirty).
func (c *RulesChecker[E]) IsUniqueRule(fields []string, config IsUniqueConfig) RuleFunc[E] {
	if len(fields) == 0 {
		panic("orm: IsUnique needs at least one field")
	}
	t := c.table
	return func(ctx context.Context, entity *E) (bool, error) {
		if !t.fieldsDirty(entity, fields) {
			return true, nil
		}
		conditions := map[string]any{}
		for _, f := range fields {
			v, ok := ColumnValue(entity, f)
			if !ok {
				return false, fmt.Errorf("orm: IsUnique: entity of %s has no field %q", t.alias, f)
			}
			if v == nil && !config.CompareNulls {
				return true, nil
			}
			conditions[t.AliasField(f)+" IS"] = v
		}
		// A stored entity's own row is not a duplicate. Whether the
		// entity is stored is IsNew's question, so a zero in one column
		// of a composite key (order 7, line 0) is a value; as PHP's
		// Hash::filter, the row is excluded when some key column has a
		// value, and a column that was not loaded compares as NULL.
		if key, ok := t.keyValues(entity); ok && !t.IsNew(entity) {
			not := make(map[string]any, len(key))
			for i, column := range t.primaryKey {
				if !columnLoaded(entity, column) {
					key[i] = nil
				}
				not[t.AliasField(column)+" IS"] = key[i]
			}
			if slices.ContainsFunc(key, func(v any) bool { return v != nil && v != "" }) {
				conditions["NOT"] = not
			}
		}
		exists, err := t.Exists(ctx, conditions)
		return !exists, err
	}
}

// fieldsDirty reports whether any of the columns of e is dirty,
// Entity::extract($fields, true) being non-empty. A column the entity
// lacks counts as dirty, so that the caller reports it.
func (t *Table[E]) fieldsDirty(e *E, columns []string) bool {
	fields, err := entityFields[E]()
	if err != nil {
		return true
	}
	v := reflect.ValueOf(e).Elem()
	isNew := t.IsNew(e)
	for _, c := range columns {
		i := slices.IndexFunc(fields, func(f field) bool { return f.column == c })
		if i < 0 || columnDirty(e, v.FieldByIndex(fields[i].index), c, isNew) {
			return true
		}
	}
	return false
}

// ErrInvalidExistsIn is returned when an ExistsIn rule names an
// association the table does not have, CakePHP's DatabaseException.
var ErrInvalidExistsIn = errors.New("orm: invalid rule")

// ExistsInConfig says where an ExistsIn rule looks for the values of its
// fields, the repository and options of CakePHP's ExistsIn rule object.
type ExistsInConfig struct {
	// Association names the table's association whose binding key holds
	// the values (usually a belongsTo: its target's primary key); the
	// association's conditions and finder apply.
	Association string
	// Table is the table whose primary key holds the values, when
	// Association is empty.
	Table AnyTable
	// AllowNullableNulls lets the rule pass on a composite key some of
	// whose fields are nil: those fields, and the key columns they stand
	// for, are left out of the check (CakePHP's allowNullableNulls).
	AllowNullableNulls bool
}

// ExistsIn returns the rule "_existsIn": the values of fields exist in
// the binding key of the table's association named association,
// RulesChecker::existsIn. Its error goes on the first field with message
// (default "This value does not exist"). See ExistsInRule for when the
// rule passes without a query.
func (c *RulesChecker[E]) ExistsIn(fields []string, association, message string) RuleInvoker[E] {
	return c.existsIn(fields, ExistsInConfig{Association: association}, message)
}

// ExistsInNullable is ExistsIn with AllowNullableNulls: a composite
// foreign key with nil fields is checked on its other fields only,
// RulesChecker::existsInNullable.
func (c *RulesChecker[E]) ExistsInNullable(fields []string, association, message string) RuleInvoker[E] {
	return c.existsIn(fields, ExistsInConfig{Association: association, AllowNullableNulls: true}, message)
}

// existsIn is the RuleInvoker of ExistsIn and ExistsInNullable.
func (c *RulesChecker[E]) existsIn(fields []string, config ExistsInConfig, message string) RuleInvoker[E] {
	rule := c.ExistsInRule(fields, config)
	if message == "" {
		message = "This value does not exist"
	}
	return RuleInvoker[E]{Name: "_existsIn", ErrorField: fields[0], Message: message, unkeyed: true, Rule: rule}
}

// ExistsInRule returns the rule function of an existence check, CakePHP's
// ExistsIn rule object, for a RuleInvoker of one's own (to check against
// a table rather than an association, or to name the rule). The values
// of fields must exist in the binding key of config's association, or
// the primary key of its table, compared with IS. The rule passes
// without a query when none of the fields is dirty, when every one of
// them is nil (a nil pointer field is gocake's nullable column holding
// null), and when the table it looks in is the one whose hasMany is
// saving the entity (its RuleOptions "_sourceTable": the association set the
// foreign key to the row it has just saved). An unknown
// association makes the check fail with ErrInvalidExistsIn.
func (c *RulesChecker[E]) ExistsInRule(fields []string, config ExistsInConfig) RuleFunc[E] {
	if len(fields) == 0 {
		panic("orm: ExistsIn needs at least one field")
	}
	if (config.Association == "") == (config.Table == nil) {
		panic("orm: ExistsIn needs an association or a table, and not both")
	}
	t := c.table
	return func(ctx context.Context, entity *E) (bool, error) {
		target, bindingKey := config.Table, []string(nil)
		var a association
		if config.Association != "" {
			var err error
			if a, err = t.association(config.Association); err != nil {
				return false, fmt.Errorf("%w: ExistsIn rule for `%s` is invalid. `%s` is not associated with `%s`",
					ErrInvalidExistsIn, strings.Join(fields, ", "), config.Association, t.alias)
			}
			target, bindingKey = a.TargetTable(), a.BindingKey()
		} else {
			bindingKey = target.PrimaryKey()
		}
		if source, ok := RuleOptions(ctx)["_sourceTable"].(AnyTable); ok && source == target {
			return true, nil
		}
		if len(bindingKey) != len(fields) {
			return false, fmt.Errorf("orm: ExistsIn: %d fields for the %d key columns of %s", len(fields), len(bindingKey), target.Alias())
		}
		if !t.fieldsDirty(entity, fields) {
			return true, nil
		}
		var columns []string
		var values []any
		for i, f := range fields {
			v, ok := ColumnValue(entity, f)
			if !ok {
				return false, fmt.Errorf("orm: ExistsIn: entity of %s has no field %q", t.alias, f)
			}
			if v == nil && config.AllowNullableNulls {
				continue
			}
			columns, values = append(columns, bindingKey[i]), append(values, v)
		}
		if !slices.ContainsFunc(values, func(v any) bool { return v != nil }) {
			return true, nil
		}
		if a != nil {
			return a.targetExists(ctx, columns, values)
		}
		conditions := make(map[string]any, len(columns))
		for i, column := range columns {
			conditions[target.AliasField(column)+" IS"] = values[i]
		}
		return target.Exists(ctx, conditions)
	}
}

package orm

import (
	"context"
	"reflect"
	"regexp"
	"slices"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/event"
)

// AssociationType is the kind of an association, CakePHP's
// Association::type() constants.
type AssociationType string

// The association types: hasOne is one to one, hasMany one to many,
// belongsTo many to one and belongsToMany many to many.
const (
	OneToOne   AssociationType = "oneToOne"
	OneToMany  AssociationType = "oneToMany"
	ManyToOne  AssociationType = "manyToOne"
	ManyToMany AssociationType = "manyToMany"
)

// Association is one of a table's associations seen without its entity
// types, for code that works with any table (the scaffold): what CakePHP's
// Table::associations() gives. The typed associations (*BelongsTo[S, T],
// ...) implement it.
type Association interface {
	// Name is the association's name ("Suppliers").
	Name() string
	// Property is the entity field that holds the associated entities.
	Property() string
	// Type is the association's kind.
	Type() AssociationType
	// ForeignKey are the columns that refer to the other side: the
	// source's for belongsTo (["supplier_id"]), the target's for hasOne
	// and hasMany, the junction's column holding the source's key for
	// belongsToMany; several when the key they refer to is composite.
	ForeignKey() []string
	// BindingKey are the columns the foreign key refers to, as many as
	// it has: the target's for belongsTo, the source's otherwise.
	BindingKey() []string
	// TargetTable is the associated table.
	TargetTable() AnyTable
	// Associated returns the associated entities held in the property of
	// source (an entity or a pointer to one), as pointers into it: none
	// when the property is empty or was not loaded, at most one for
	// belongsTo and hasOne.
	Associated(source any) []any
}

// AnyTable is a Table seen without its entity type: what code that works
// with any table needs: an association's target, a behavior's table.
type AnyTable interface {
	Alias() string
	TableName() string
	PrimaryKey() []string
	DisplayField(ctx context.Context) ([]string, error)
	Columns(ctx context.Context) ([]schema.Column, error)
	FindList(ctx context.Context) ([]ListEntry, error)
	HiddenFields() []string
	Connection() (*database.Connection, error)
	EventManager() *event.Manager
	Behaviors() *BehaviorRegistry
	GetAssociation(name string) (Association, error)
	// FindAny starts a query on the table through the named finder ("" is
	// "all"), Table::find($type, ...$args), as an AnyQuery.
	FindAny(finder string, args ...any) AnyQuery
	UpdateAll(ctx context.Context, fields, conditions map[string]any) (int64, error)
	UpdateQuery(ctx context.Context) (*database.UpdateQuery, error)
	DeleteQuery(ctx context.Context) (*database.DeleteQuery, error)
	// GetAny loads the row with primary key key as a *E.
	GetAny(ctx context.Context, key any, opts ...GetOptions) (any, error)
	// SaveAny saves entity (must be a *E) through Table.Save.
	SaveAny(ctx context.Context, entity any, opts ...SaveOption) (bool, error)
	// DeleteAny deletes entity (must be a *E) through Table.Delete.
	DeleteAny(ctx context.Context, entity any, opts ...DeleteOption) (bool, error)
	// AliasField qualifies a column with the table's alias.
	AliasField(field string) string
	// Exists reports whether a row meets conditions, Table::exists.
	Exists(ctx context.Context, conditions any) (bool, error)
}

var _ AnyTable = (*Table[struct{}])(nil)

// ListEntry is one row of FindList: the primary key and the display
// field's value (Query.List: its KeyField and ValueField).
type ListEntry struct {
	Key, Value any
}

// Associations returns the table's associations, Table::associations():
// iterate them with All, look one up with Get, remove one with Remove.
func (t *Table[E]) Associations() *AssociationCollection {
	return &t.associations
}

// HiddenFields returns the columns and virtual fields of the table's
// entity that are left out of JSON, Entity::getHidden: the fields tagged
// json:"-", in the struct's order. Generic pages (the scaffold) neither
// show nor write them.
func (t *Table[E]) HiddenFields() []string {
	return hiddenFields(reflect.TypeFor[E]())
}

// hiddenDisplayColumn matches the columns DisplayField never guesses.
var hiddenDisplayColumn = regexp.MustCompile(`(?i)pass|token|secret`)

// DisplayField returns the columns that name a row in lists and links,
// Table::getDisplayField: TableConfig.DisplayField when set; else the
// first of title, name and label that the table has; else its first
// string column that is not nullable and whose name has none of pass,
// token and secret; else the primary key (all its columns, for a
// composite key). CakePHP returns a string or an array; gocake always
// returns a list, of one column unless configured otherwise or guessed
// from a composite key. The guess skips the entity's hidden (json:"-")
// fields, a gocake addition. A guess reads the schema once and is kept.
func (t *Table[E]) DisplayField(ctx context.Context) ([]string, error) {
	t.mu.RLock()
	field := t.displayField
	t.mu.RUnlock()
	if len(field) > 0 {
		return slices.Clone(field), nil
	}
	columns, err := t.Columns(ctx)
	if err != nil {
		return nil, err
	}
	field = GuessDisplayField(columns, t.primaryKey, t.HiddenFields())
	t.mu.Lock()
	t.displayField = field
	t.mu.Unlock()
	return slices.Clone(field), nil
}

// GuessDisplayField is Table::getDisplayField's guess from a table's
// columns: title, name or label, else the first string column that is
// not nullable and whose name has none of pass, token and secret, else
// the primary key's columns. Columns named in hidden (the entity's
// json:"-" fields) are never guessed, since the display field is shown
// wherever a row is listed or linked. bake writes the guess into the
// tables it generates.
func GuessDisplayField(columns []schema.Column, primaryKey []string, hidden []string) []string {
	for _, name := range []string{"title", "name", "label"} {
		if !slices.Contains(hidden, name) && slices.ContainsFunc(columns, func(c schema.Column) bool { return c.Name == name }) {
			return []string{name}
		}
	}
	for _, c := range columns {
		if !slices.Contains(hidden, c.Name) && (c.Null == nil || !*c.Null) && c.Type == schema.TypeString && !hiddenDisplayColumn.MatchString(c.Name) {
			return []string{c.Name}
		}
	}
	return slices.Clone(primaryKey)
}

// FindList returns every row as its primary key and the value of its
// display field, Table::find('list') with the default key and value
// fields, in the order the database returns them: Query.List on a query
// of the whole table with the default ListOptions.
func (t *Table[E]) FindList(ctx context.Context) ([]ListEntry, error) {
	return t.query().List(ctx, ListOptions{})
}

// propertyValue returns the field at index of source (an entity or a
// pointer to one); ok is false for anything else.
func propertyValue(source any, index []int) (reflect.Value, bool) {
	v := reflect.ValueOf(source)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return reflect.Value{}, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return reflect.Value{}, false
	}
	return v.FieldByIndex(index), true
}

// associatedOne is Associated for a *T property.
func associatedOne(source any, index []int) []any {
	v, ok := propertyValue(source, index)
	if !ok || v.IsNil() {
		return nil
	}
	return []any{v.Interface()}
}

// associatedMany is Associated for a []T property.
func associatedMany(source any, index []int) []any {
	v, ok := propertyValue(source, index)
	if !ok || v.Len() == 0 {
		return nil
	}
	out := make([]any, v.Len())
	for i := range out {
		e := v.Index(i)
		if e.CanAddr() {
			out[i] = e.Addr().Interface()
		} else {
			p := reflect.New(e.Type())
			p.Elem().Set(e)
			out[i] = p.Interface()
		}
	}
	return out
}

// Type is ManyToOne.
func (a *BelongsTo[S, T]) Type() AssociationType { return ManyToOne }

// TargetTable returns the associated table without its entity type.
func (a *BelongsTo[S, T]) TargetTable() AnyTable { return a.target }

// Associated returns the entity in source's property, if any.
func (a *BelongsTo[S, T]) Associated(source any) []any {
	return associatedOne(source, a.property.index)
}

// Type is OneToOne.
func (a *HasOne[S, T]) Type() AssociationType { return OneToOne }

// TargetTable returns the associated table without its entity type.
func (a *HasOne[S, T]) TargetTable() AnyTable { return a.target }

// Associated returns the entity in source's property, if any.
func (a *HasOne[S, T]) Associated(source any) []any {
	return associatedOne(source, a.property.index)
}

// Type is OneToMany.
func (a *HasMany[S, T]) Type() AssociationType { return OneToMany }

// TargetTable returns the associated table without its entity type.
func (a *HasMany[S, T]) TargetTable() AnyTable { return a.target }

// Associated returns the entities in source's property.
func (a *HasMany[S, T]) Associated(source any) []any {
	return associatedMany(source, a.property.index)
}

// Type is ManyToMany.
func (a *BelongsToMany[S, T]) Type() AssociationType { return ManyToMany }

// ForeignKey returns the junction's columns that hold the source's key
// (["product_id"], or several for a composite key).
func (a *BelongsToMany[S, T]) ForeignKey() []string { return slices.Clone(a.foreignKeys) }

// TargetForeignKey returns the junction's first column that holds the
// target's key ("category_id").
func (a *BelongsToMany[S, T]) TargetForeignKey() string { return a.targetForeignKeys[0] }

// TargetForeignKeys returns the junction's columns that hold the target's
// key (["category_id"], or several for a composite key).
func (a *BelongsToMany[S, T]) TargetForeignKeys() []string { return slices.Clone(a.targetForeignKeys) }

// BindingKey returns the source's columns the junction's foreign key
// refers to: BelongsToManyConfig.BindingKeys/BindingKey, by default the
// primary key.
func (a *BelongsToMany[S, T]) BindingKey() []string { return slices.Clone(a.bindingKeys) }

// TargetTable returns the associated table without its entity type.
func (a *BelongsToMany[S, T]) TargetTable() AnyTable { return a.target }

// Associated returns the entities in source's property.
func (a *BelongsToMany[S, T]) Associated(source any) []any {
	return associatedMany(source, a.property.index)
}

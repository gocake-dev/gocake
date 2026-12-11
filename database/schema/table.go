package schema

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// Constraint is a table constraint held by a TableSchema: an *Index whose
// Type is ConstraintPrimary or ConstraintUnique, a *ForeignKey or a
// *CheckConstraint. It ports the classes CakePHP's TableSchema stores
// constraints as (Constraint, UniqueKey, ForeignKey, CheckConstraint);
// read one with a type switch.
type Constraint interface {
	constraintName() string
}

func (i *Index) constraintName() string           { return i.Name }
func (fk *ForeignKey) constraintName() string     { return fk.Name }
func (c *CheckConstraint) constraintName() string { return c.Name }

// columnExtras lists, for each column type, the Column fields beyond the
// common ones (name, type, base type, length, precision, null, default,
// comment) that a TableSchema keeps: CakePHP's TableSchema::$_columnExtras.
// AddColumn clears the others, and Column hides them again after
// SetColumnType (CakePHP filters in both addColumn and getColumn).
var columnExtras = func() map[string]columnExtra {
	text := columnExtra{collate: true}
	small := columnExtra{unsigned: true, autoIncrement: true}
	integer := columnExtra{unsigned: true, autoIncrement: true, generated: true}
	numeric := columnExtra{unsigned: true}
	spatial := columnExtra{srid: true, geometryType: true}
	moment := columnExtra{onUpdate: true}
	return map[string]columnExtra{
		TypeString: text, TypeChar: text, TypeText: text, TypeUUID: text,
		TypeTinyInteger: small, TypeSmallInteger: small,
		TypeInteger: integer, TypeBigInteger: integer,
		TypeDecimal: numeric, TypeFloat: numeric,
		TypeGeometry: spatial, "geography": spatial, TypePoint: spatial,
		TypeLinestring: spatial, TypePolygon: spatial,
		TypeDatetime: moment, TypeDatetimeFractional: moment, TypeTimestamp: moment,
		TypeTimestampFractional: moment, TypeTimestampTimezone: moment,
		TypeBinary: {fixed: true},
	}
}()

type columnExtra struct {
	collate, unsigned, autoIncrement, generated, srid, geometryType, onUpdate, fixed bool
}

// filterColumn clears the fields a column of c.Type does not carry.
func filterColumn(c *Column) {
	extra := columnExtras[c.Type]
	if !extra.collate {
		c.Collate = ""
	}
	if !extra.unsigned {
		c.Unsigned = false
	}
	if !extra.autoIncrement {
		c.AutoIncrement = false
	}
	if !extra.generated {
		c.Generated = ""
	}
	if !extra.srid {
		c.Srid = nil
	}
	if !extra.geometryType {
		c.GeometryType = ""
	}
	if !extra.onUpdate {
		c.OnUpdate = ""
	}
	if !extra.fixed {
		c.Fixed = false
	}
}

// foreignKeyActions are the referential actions a foreign key accepts, in
// CakePHP's order (TableSchema::$_validForeignKeyActions).
var foreignKeyActions = []string{ActionCascade, ActionSetNull, ActionSetDefault, ActionNoAction, ActionRestrict}

// TableSchema is the structure of one table: its columns, indexes,
// constraints and options, in the order they were added. It ports
// CakePHP's TableSchema. A TableSchema is not safe for concurrent
// modification.
type TableSchema struct {
	name        string
	columnNames []string
	columns     map[string]*Column
	indexNames  []string
	indexes     map[string]*Index
	constNames  []string
	constraints map[string]Constraint
	options     map[string]any
	temporary   bool
}

// NewTableSchema returns the schema of table name with the given columns.
func NewTableSchema(name string, columns ...Column) *TableSchema {
	t := &TableSchema{
		name:        name,
		columns:     map[string]*Column{},
		indexes:     map[string]*Index{},
		constraints: map[string]Constraint{},
		options:     map[string]any{},
	}
	for _, c := range columns {
		t.AddColumn(c)
	}
	return t
}

// Name is the table's name.
func (t *TableSchema) Name() string { return t.name }

// AddColumn adds c, or replaces the column of the same name in its place.
// Fields that a column of c.Type does not carry (a collation on an
// integer, auto-increment on a string) are cleared, as CakePHP's
// addColumn drops attributes outside the type's list.
func (t *TableSchema) AddColumn(c Column) {
	filterColumn(&c)
	if _, ok := t.columns[c.Name]; !ok {
		t.columnNames = append(t.columnNames, c.Name)
	}
	t.columns[c.Name] = &c
}

// RemoveColumn removes the named column; an unknown name is ignored.
func (t *TableSchema) RemoveColumn(name string) {
	if _, ok := t.columns[name]; !ok {
		return
	}
	delete(t.columns, name)
	t.columnNames = slices.DeleteFunc(t.columnNames, func(n string) bool { return n == name })
}

// Columns returns the column names in order.
func (t *TableSchema) Columns() []string { return slices.Clone(t.columnNames) }

// HasColumn reports whether the table has the named column.
func (t *TableSchema) HasColumn(name string) bool {
	_, ok := t.columns[name]
	return ok
}

// Column returns a copy of the named column with only the fields its
// current type carries (CakePHP's getColumn): a column retyped by
// SetColumnType from integer to string has no AutoIncrement. Change a
// column by passing the changed copy to AddColumn. A missing column is an
// error wrapping ErrSchema.
func (t *TableSchema) Column(name string) (Column, error) {
	c, ok := t.columns[name]
	if !ok {
		return Column{}, fmt.Errorf("%w: table `%s` does not contain a column named `%s`", ErrSchema, t.name, name)
	}
	return copyColumn(c), nil
}

// copyColumn returns a filtered copy of c that shares no memory with it.
func copyColumn(c *Column) Column {
	out := *c
	out.Length = clonePtr(c.Length)
	out.Precision = clonePtr(c.Precision)
	out.Null = clonePtr(c.Null)
	out.Srid = clonePtr(c.Srid)
	filterColumn(&out)
	return out
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// ColumnType returns the named column's type, "" when there is no such
// column.
func (t *TableSchema) ColumnType(name string) string {
	if c, ok := t.columns[name]; ok {
		return c.Type
	}
	return ""
}

// SetColumnType changes the named column's type and forgets its base type.
// The column must exist.
func (t *TableSchema) SetColumnType(name, typ string) error {
	c, ok := t.columns[name]
	if !ok {
		return fmt.Errorf("%w: column `%s` of table `%s`: the column type `%s` can only be set if the column already exists; can be checked using HasColumn()",
			ErrSchema, name, t.name, typ)
	}
	c.Type = typ
	c.BaseType = ""
	return nil
}

// BaseColumnType returns the type the named column's type is a variant
// of: its BaseType when set, otherwise the BaseType of the database type
// mapped to its type name (database.MapType), otherwise its type. It is ""
// when there is no such column.
func (t *TableSchema) BaseColumnType(name string) string {
	c, ok := t.columns[name]
	if !ok {
		return ""
	}
	if c.BaseType != "" {
		return c.BaseType
	}
	if _, mapped := database.MappedType(c.Type); mapped {
		return database.BuildType(c.Type).BaseType()
	}
	return c.Type
}

// TypeMap maps each column name to its type.
func (t *TableSchema) TypeMap() map[string]string {
	m := make(map[string]string, len(t.columnNames))
	for _, n := range t.columnNames {
		m[n] = t.columns[n].Type
	}
	return m
}

// IsNullable reports whether the named column accepts NULL. A column that
// does not say, or does not exist, does.
func (t *TableSchema) IsNullable(name string) bool {
	c, ok := t.columns[name]
	if !ok {
		return true
	}
	return c.Null != nil && *c.Null
}

// DefaultValues maps column names to their defaults. A column with no
// default is left out unless it is nullable, when its default is nil.
func (t *TableSchema) DefaultValues() map[string]any {
	defaults := map[string]any{}
	for _, n := range t.columnNames {
		c := t.columns[n]
		if c.Default == nil && (c.Null == nil || !*c.Null) {
			continue
		}
		defaults[n] = c.Default
	}
	return defaults
}

// HasAutoIncrement reports whether any column auto-increments, as its
// stored column reports, even after SetColumnType.
func (t *TableSchema) HasAutoIncrement() bool {
	for _, c := range t.columns {
		if c.AutoIncrement {
			return true
		}
	}
	return false
}

// AddIndex adds idx, or replaces the index of the same name. Its Type must
// be IndexIndex or IndexFulltext, and its columns must have been added.
func (t *TableSchema) AddIndex(idx Index) error {
	if idx.Type != IndexIndex && idx.Type != IndexFulltext {
		return fmt.Errorf("%w: invalid index type `%s` in index `%s` in table `%s`", ErrSchema, idx.Type, idx.Name, t.name)
	}
	for _, col := range idx.Columns {
		if !t.HasColumn(col) {
			return fmt.Errorf("%w: columns used in index `%s` in table `%s` must be added to the table schema first; the column `%s` was not found",
				ErrSchema, idx.Name, t.name, col)
		}
	}
	idx = copyIndex(&idx)
	idx.Constraint = ""
	if _, ok := t.indexes[idx.Name]; !ok {
		t.indexNames = append(t.indexNames, idx.Name)
	}
	t.indexes[idx.Name] = &idx
	return nil
}

// Indexes returns the index names in order.
func (t *TableSchema) Indexes() []string { return slices.Clone(t.indexNames) }

// Index returns a copy of the named index; change an index by passing the
// changed copy to AddIndex. A missing index is an error wrapping ErrSchema.
func (t *TableSchema) Index(name string) (Index, error) {
	idx, ok := t.indexes[name]
	if !ok {
		return Index{}, fmt.Errorf("%w: table `%s` does not contain an index named `%s`", ErrSchema, t.name, name)
	}
	return copyIndex(idx), nil
}

// copyIndex returns a copy of idx that shares no memory with it.
func copyIndex(idx *Index) Index {
	out := *idx
	out.Columns = slices.Clone(idx.Columns)
	out.Include = slices.Clone(idx.Include)
	out.Length = maps.Clone(idx.Length)
	out.Expressions = maps.Clone(idx.Expressions)
	return out
}

// AddConstraint adds c under its Name, or replaces the constraint of that
// name. c is a primary or unique key (an *Index of that Type), a
// *ForeignKey or a *CheckConstraint; the TableSchema keeps a copy. A key
// needs at least one column, and its columns must have been added. A
// foreign key needs a referenced table and columns; an Update or Delete
// action left "" becomes ActionRestrict, and the deferrable mode may be
// given as DEFERRED, IMMEDIATE or NOT_DEFERRED in any case.
func (t *TableSchema) AddConstraint(c Constraint) error {
	var columns []string
	switch v := c.(type) {
	case *Index:
		if v == nil || (v.Type != ConstraintPrimary && v.Type != ConstraintUnique) {
			typ := ""
			if v != nil {
				typ = v.Type
			}
			return fmt.Errorf("%w: invalid constraint type `%s` in table `%s`", ErrSchema, typ, t.name)
		}
		cp := copyIndex(v)
		c, columns = &cp, cp.Columns
	case *ForeignKey:
		if v == nil {
			return fmt.Errorf("%w: invalid constraint type `%s` in table `%s`", ErrSchema, ConstraintForeign, t.name)
		}
		cp := *v
		cp.Columns = slices.Clone(v.Columns)
		cp.ReferencedColumns = slices.Clone(v.ReferencedColumns)
		c, columns = &cp, cp.Columns
	case *CheckConstraint:
		if v == nil {
			return fmt.Errorf("%w: invalid constraint type `%s` in table `%s`", ErrSchema, ConstraintCheck, t.name)
		}
		cp := *v
		c = &cp
	default:
		return fmt.Errorf("%w: invalid constraint type in table `%s`", ErrSchema, t.name)
	}
	if _, check := c.(*CheckConstraint); !check {
		index, isIndex := c.(*Index)
		if len(columns) == 0 && (!isIndex || len(index.Expressions) == 0 && index.Definition == "") {
			return fmt.Errorf("%w: constraints in table `%s` must have at least one column", ErrSchema, t.name)
		}
		for _, col := range columns {
			if !t.HasColumn(col) {
				return fmt.Errorf("%w: columns used in constraints must be added to the table schema first; the column `%s` was not found in table `%s`",
					ErrSchema, col, t.name)
			}
		}
	}
	if fk, ok := c.(*ForeignKey); ok {
		if err := checkForeignKey(fk); err != nil {
			return err
		}
	}
	name := c.constraintName()
	if _, ok := t.constraints[name]; !ok {
		t.constNames = append(t.constNames, name)
	}
	t.constraints[name] = c
	return nil
}

// checkForeignKey validates fk and fills in its defaults
// (TableSchema::_checkForeignKey and ForeignKey's normalisation).
func checkForeignKey(fk *ForeignKey) error {
	if fk.ReferencedTable == "" || len(fk.ReferencedColumns) == 0 {
		return fmt.Errorf("%w: references must contain a table and column", ErrSchema)
	}
	if fk.Update == "" {
		fk.Update = ActionRestrict
	}
	if fk.Delete == "" {
		fk.Delete = ActionRestrict
	}
	if !slices.Contains(foreignKeyActions, fk.Update) {
		return fmt.Errorf("%w: update action is invalid; must be one of %s", ErrSchema, strings.Join(foreignKeyActions, ","))
	}
	if !slices.Contains(foreignKeyActions, fk.Delete) {
		return fmt.Errorf("%w: delete action is invalid; must be one of %s", ErrSchema, strings.Join(foreignKeyActions, ","))
	}
	if fk.Deferrable != "" {
		d, err := normalizeDeferrable(fk.Deferrable)
		if err != nil {
			return err
		}
		fk.Deferrable = d
	}
	return nil
}

// normalizeDeferrable reads a deferrable mode written as one of the
// constants or as DEFERRED, IMMEDIATE or NOT DEFERRED, in any case and
// with underscores for spaces (ForeignKey::normalizeDeferrable).
func normalizeDeferrable(mode string) (string, error) {
	switch strings.ToUpper(strings.ReplaceAll(mode, "_", " ")) {
	case "DEFERRED", Deferred:
		return Deferred, nil
	case "IMMEDIATE", Immediate:
		return Immediate, nil
	case "NOT DEFERRED", NotDeferred:
		return NotDeferred, nil
	}
	return "", fmt.Errorf("%w: unknown deferrable passed: %s", ErrSchema, mode)
}

// DropConstraint removes the named constraint; an unknown name is ignored.
func (t *TableSchema) DropConstraint(name string) {
	if _, ok := t.constraints[name]; !ok {
		return
	}
	delete(t.constraints, name)
	t.constNames = slices.DeleteFunc(t.constNames, func(n string) bool { return n == name })
}

// Constraints returns the constraint names in order.
func (t *TableSchema) Constraints() []string { return slices.Clone(t.constNames) }

// Constraint returns a copy of the named constraint (a new *Index,
// *ForeignKey or *CheckConstraint); change a constraint by passing the
// changed copy to AddConstraint, which validates it again. A missing
// constraint is an error wrapping ErrSchema.
func (t *TableSchema) Constraint(name string) (Constraint, error) {
	c, ok := t.constraints[name]
	if !ok {
		return nil, fmt.Errorf("%w: table `%s` does not contain a constraint named `%s`", ErrSchema, t.name, name)
	}
	return copyConstraint(c), nil
}

// copyConstraint returns a copy of c that shares no memory with it.
func copyConstraint(c Constraint) Constraint {
	switch v := c.(type) {
	case *Index:
		cp := copyIndex(v)
		return &cp
	case *ForeignKey:
		cp := *v
		cp.Columns = slices.Clone(v.Columns)
		cp.ReferencedColumns = slices.Clone(v.ReferencedColumns)
		return &cp
	case *CheckConstraint:
		cp := *v
		return &cp
	}
	return c
}

// PrimaryKey returns the primary key's columns, nil when there is none.
func (t *TableSchema) PrimaryKey() []string {
	for _, n := range t.constNames {
		if idx, ok := t.constraints[n].(*Index); ok && idx.Type == ConstraintPrimary {
			return slices.Clone(idx.Columns)
		}
	}
	return nil
}

// SetOptions merges options (such as MySQL's engine and collation) into
// the table's; a key given again replaces its value.
func (t *TableSchema) SetOptions(options map[string]any) {
	maps.Copy(t.options, options)
}

// Options returns a copy of the table's options.
func (t *TableSchema) Options() map[string]any { return maps.Clone(t.options) }

// SetTemporary marks the table as temporary or not.
func (t *TableSchema) SetTemporary(temporary bool) { t.temporary = temporary }

// Temporary reports whether the table is temporary.
func (t *TableSchema) Temporary() bool { return t.temporary }

// Clone returns a deep copy of the table schema that shares no memory
// with it, hidden column fields included (SetColumnType keeps them).
func (t *TableSchema) Clone() *TableSchema {
	out := &TableSchema{
		name:        t.name,
		columnNames: slices.Clone(t.columnNames),
		columns:     make(map[string]*Column, len(t.columns)),
		indexNames:  slices.Clone(t.indexNames),
		indexes:     make(map[string]*Index, len(t.indexes)),
		constNames:  slices.Clone(t.constNames),
		constraints: make(map[string]Constraint, len(t.constraints)),
		options:     maps.Clone(t.options),
		temporary:   t.temporary,
	}
	for n, c := range t.columns {
		cp := *c
		cp.Length = clonePtr(c.Length)
		cp.Precision = clonePtr(c.Precision)
		cp.Null = clonePtr(c.Null)
		cp.Srid = clonePtr(c.Srid)
		out.columns[n] = &cp
	}
	for n, idx := range t.indexes {
		cp := copyIndex(idx)
		out.indexes[n] = &cp
	}
	for n, c := range t.constraints {
		out.constraints[n] = copyConstraint(c)
	}
	return out
}

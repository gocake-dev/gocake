package migrations

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/gocake-dev/gocake/core"
)

// ErrNoAdapter is returned when a Table has no adapter to run on.
var ErrNoAdapter = errors.New("there is no database adapter set yet, cannot proceed")

// Table builds changes to one table and runs them through an adapter when
// it is saved. It ports the plugin's Db\Table:
//
//	err := m.Table("articles", nil).
//		AddColumn("title", migrations.TypeString, migrations.Options{"limit": 255, "null": false}).
//		AddTimestamps("created", "modified").
//		Create(ctx)
//
// The methods that add something chain; the first error they meet (an
// invalid column type or option) is kept and returned by Create, Save or
// Err, as bufio.Scanner keeps its error, and nothing is run.
type Table struct {
	def        *TableDef
	adapter    Adapter
	actions    []Action
	data       []Row
	primaryKey []string
	err        error
}

// NewTable returns a builder for the table name with table options (`id`,
// `primary_key`, ...) on adapter. A nil adapter makes every change an
// error wrapping ErrNoAdapter.
func NewTable(name string, options Options, adapter Adapter) *Table {
	def, err := NewTableDef(name, options)
	return &Table{def: def, adapter: adapter, err: err}
}

// Name returns the table name.
func (t *Table) Name() string {
	if t.def == nil {
		return ""
	}
	return t.def.Name()
}

// Def returns the table definition.
func (t *Table) Def() *TableDef { return t.def }

// Err returns the first error a change met.
func (t *Table) Err() error { return t.err }

// Actions returns the changes waiting to be saved, in the order they were
// made.
func (t *Table) Actions() []Action { return slices.Clone(t.actions) }

// Columns returns the columns added since the last save.
func (t *Table) Columns() []*Column {
	var columns []*Column
	for _, a := range t.actions {
		if a.Kind == ActionAddColumn {
			columns = append(columns, a.Column)
		}
	}
	return columns
}

// Indexes returns the indexes added since the last save.
func (t *Table) Indexes() []*Index {
	var indexes []*Index
	for _, a := range t.actions {
		if a.Kind == ActionAddIndex {
			indexes = append(indexes, a.Index)
		}
	}
	return indexes
}

// HasPendingActions reports whether changes or rows wait to be saved.
func (t *Table) HasPendingActions() bool { return len(t.actions) > 0 || len(t.data) > 0 }

// Insert queues rows to insert when the table is saved (after its changes)
// or when SaveData is called. An empty row is ignored, as the plugin
// ignores an empty array.
func (t *Table) Insert(rows ...Row) *Table {
	for _, row := range rows {
		if len(row) > 0 {
			t.data = append(t.data, row)
		}
	}
	return t
}

// Data returns the rows waiting to be inserted.
func (t *Table) Data() []Row { return slices.Clone(t.data) }

// SaveData inserts the queued rows: in one statement when they all have
// the same columns, otherwise one statement per row. When an insert fails
// the rows not yet written stay queued (those already inserted are
// removed), so calling SaveData again does not insert a row twice.
func (t *Table) SaveData(ctx context.Context) error {
	if t.err != nil {
		return t.err
	}
	if len(t.data) == 0 {
		return nil
	}
	if t.adapter == nil {
		return ErrNoAdapter
	}
	if sameColumns(t.data) {
		if err := t.adapter.BulkInsert(ctx, t.def, t.data); err != nil {
			return fmt.Errorf("insert into %q: %w", t.def.Name(), err)
		}
	} else {
		for len(t.data) > 0 {
			if err := t.adapter.Insert(ctx, t.def, t.data[0]); err != nil {
				return fmt.Errorf("insert into %q: %w", t.def.Name(), err)
			}
			t.data = t.data[1:]
		}
	}
	t.data = nil
	return nil
}

func (t *Table) add(a Action) *Table {
	a.Table = t.def
	t.actions = append(t.actions, a)
	return t
}

func (t *Table) fail(err error) *Table {
	if t.err == nil {
		t.err = err
	}
	return t
}

// AddColumn adds a column of type typ with column options (`limit`,
// `null`, `default`, ...; see Column.SetOptions). A type the adapter does
// not support is an error wrapping ErrInvalidArgument.
func (t *Table) AddColumn(name, typ string, options Options) *Table {
	if t.adapter == nil {
		return t.fail(fmt.Errorf("column %q: %w", name, ErrNoAdapter))
	}
	c := NewColumn().SetName(name).SetType(typ)
	if _, err := c.SetOptions(options); err != nil {
		return t.fail(err)
	}
	return t.AddColumnObject(c)
}

// AddColumnObject adds a column built with NewColumn.
func (t *Table) AddColumnObject(c *Column) *Table {
	if t.adapter == nil {
		return t.fail(fmt.Errorf("column %q: %w", c.Name(), ErrNoAdapter))
	}
	if !t.adapter.IsValidColumnType(c) {
		return t.fail(fmt.Errorf("%w: an invalid column type %q was specified for column %q", ErrInvalidArgument, c.Type(), c.Name()))
	}
	if err := c.validate(); err != nil {
		return t.fail(err)
	}
	return t.add(Action{Kind: ActionAddColumn, Column: c})
}

// RemoveColumn removes the column name when the table is saved.
func (t *Table) RemoveColumn(name string) *Table {
	return t.add(Action{Kind: ActionRemoveColumn, Column: NewColumn().SetName(name)})
}

// RenameColumn renames the column oldName to newName when the table is
// saved.
func (t *Table) RenameColumn(oldName, newName string) *Table {
	return t.add(Action{Kind: ActionRenameColumn, Column: NewColumn().SetName(oldName), NewName: newName})
}

// ChangeColumn gives the column name the type typ and column options when
// the table is saved. The column keeps its name.
func (t *Table) ChangeColumn(name, typ string, options Options) *Table {
	if t.adapter == nil {
		return t.fail(fmt.Errorf("column %q: %w", name, ErrNoAdapter))
	}
	c := NewColumn().SetName(name).SetType(typ)
	if _, err := c.SetOptions(options); err != nil {
		return t.fail(err)
	}
	return t.ChangeColumnObject(name, c)
}

// ChangeColumnObject replaces the definition of the column name by c, which
// may carry another name.
func (t *Table) ChangeColumnObject(name string, c *Column) *Table {
	if t.adapter == nil {
		return t.fail(fmt.Errorf("column %q: %w", name, ErrNoAdapter))
	}
	if c.Name() == "" {
		c.SetName(name)
	}
	if !t.adapter.IsValidColumnType(c) {
		return t.fail(fmt.Errorf("%w: an invalid column type %q was specified for column %q", ErrInvalidArgument, c.Type(), name))
	}
	if err := c.validate(); err != nil {
		return t.fail(err)
	}
	return t.add(Action{Kind: ActionChangeColumn, ColumnName: name, Column: c})
}

// AddPrimaryKey sets the primary key columns for a table being created.
func (t *Table) AddPrimaryKey(columns ...string) *Table {
	t.primaryKey = slices.Clone(columns)
	return t
}

// Rename queues renaming the table to newName when saved.
func (t *Table) Rename(newName string) *Table {
	return t.add(Action{Kind: ActionRenameTable, NewName: newName})
}

// ChangeComment queues setting or removing (when nil) the table comment.
func (t *Table) ChangeComment(comment *string) *Table {
	return t.add(Action{Kind: ActionChangeComment, Comment: comment})
}

// FetchColumns returns the existing columns of the table from the database.
func (t *Table) FetchColumns(ctx context.Context) ([]*Column, error) {
	if t.adapter == nil {
		return nil, ErrNoAdapter
	}
	return t.adapter.Columns(ctx, t.Name())
}

// GetColumn returns the existing column named name from the database, or
// nil when the table has no such column.
func (t *Table) GetColumn(ctx context.Context, name string) (*Column, error) {
	cols, err := t.FetchColumns(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range cols {
		if c.Name() == name {
			return c, nil
		}
	}
	return nil, nil
}

// Truncate deletes all rows from the table.
func (t *Table) Truncate(ctx context.Context) error {
	if t.err != nil {
		return t.err
	}
	if t.adapter == nil {
		return ErrNoAdapter
	}
	return t.adapter.TruncateTable(ctx, t.Name())
}

// HasColumn reports whether the table has the column.
func (t *Table) HasColumn(ctx context.Context, name string) (bool, error) {
	if t.adapter == nil {
		return false, ErrNoAdapter
	}
	return t.adapter.HasColumn(ctx, t.Name(), name)
}

// AddTimestamps adds the columns that record when a row was created and
// updated. "" names them `created` and `updated`; NoTimestamp leaves one
// out. The created column is NOT NULL with the default CURRENT_TIMESTAMP;
// the updated column is nullable and set to CURRENT_TIMESTAMP on update
// (MySQL).
func (t *Table) AddTimestamps(createdAt, updatedAt string) *Table {
	return t.addTimestamps(createdAt, updatedAt, false)
}

// AddTimestampsWithTimezone is AddTimestamps with time zone aware columns.
func (t *Table) AddTimestampsWithTimezone(createdAt, updatedAt string) *Table {
	return t.addTimestamps(createdAt, updatedAt, true)
}

// NoTimestamp, given to AddTimestamps for a column name, leaves the column
// out (PHP's false).
const NoTimestamp = "\x00"

func (t *Table) addTimestamps(createdAt, updatedAt string, withTimezone bool) *Table {
	if createdAt == NoTimestamp && updatedAt == NoTimestamp {
		return t.fail(fmt.Errorf("%w: cannot set both created_at and updated_at columns to false", ErrInvalidArgument))
	}
	if createdAt == "" {
		createdAt = "created"
	}
	if updatedAt == "" {
		updatedAt = "updated"
	}
	timestampType := TypeTimestamp
	if useDT, ok := core.AppConfig().Read("Migrations.add_timestamps_use_datetime").(bool); ok && useDT {
		timestampType = TypeDatetime
	}
	if createdAt != NoTimestamp {
		t.AddColumn(createdAt, timestampType, Options{
			"null": false, "default": "CURRENT_TIMESTAMP", "update": "", "timezone": withTimezone,
		})
	}
	if updatedAt != NoTimestamp {
		t.AddColumn(updatedAt, timestampType, Options{
			"null": true, "default": nil, "update": "CURRENT_TIMESTAMP", "timezone": withTimezone,
		})
	}
	return t
}

// AddIndex adds an index on columns with index options (`unique`, `name`,
// ...; see Index.SetOptions).
func (t *Table) AddIndex(columns []string, options Options) *Table {
	index := NewIndex().SetColumns(columns...)
	if _, err := index.SetOptions(options); err != nil {
		return t.fail(err)
	}
	return t.AddIndexObject(index)
}

// AddIndexObject adds an index built with NewIndex.
func (t *Table) AddIndexObject(index *Index) *Table {
	if err := index.validate(); err != nil {
		return t.fail(err)
	}
	return t.add(Action{Kind: ActionAddIndex, Index: index})
}

// RemoveIndex drops the index on exactly columns when the table is saved.
func (t *Table) RemoveIndex(columns ...string) *Table {
	return t.add(Action{Kind: ActionDropIndex, Index: NewIndex().SetColumns(columns...)})
}

// RemoveIndexByName drops the index name when the table is saved.
func (t *Table) RemoveIndexByName(name string) *Table {
	return t.add(Action{Kind: ActionDropIndex, Index: NewIndex().SetName(name)})
}

// HasIndex reports whether an index covers exactly columns.
func (t *Table) HasIndex(ctx context.Context, columns ...string) (bool, error) {
	if t.adapter == nil {
		return false, ErrNoAdapter
	}
	return t.adapter.HasIndex(ctx, t.Name(), columns...)
}

// HasIndexByName reports whether the table has the index name.
func (t *Table) HasIndexByName(ctx context.Context, name string) (bool, error) {
	if t.adapter == nil {
		return false, ErrNoAdapter
	}
	return t.adapter.HasIndexByName(ctx, t.Name(), name)
}

// AddForeignKey adds a foreign key from columns to referencedColumns of
// referencedTable (nil means `id`) with foreign key options (`delete`,
// `update`, `name`, `deferrable`; see ForeignKey.SetOptions). An empty
// referenced table is an error wrapping ErrInvalidArgument.
func (t *Table) AddForeignKey(columns []string, referencedTable string, referencedColumns []string, options Options) *Table {
	if referencedTable == "" {
		return t.fail(fmt.Errorf("%w: referenced table is required", ErrInvalidArgument))
	}
	ref, err := NewTableDef(referencedTable, nil)
	if err != nil {
		return t.fail(err)
	}
	if referencedColumns == nil {
		referencedColumns = []string{"id"}
	}
	fk := NewForeignKey().SetColumns(columns...).SetReferencedTable(ref).SetReferencedColumns(referencedColumns...)
	if _, err := fk.SetOptions(options); err != nil {
		return t.fail(err)
	}
	return t.AddForeignKeyObject(fk)
}

// AddForeignKeyObject adds a foreign key built with NewForeignKey.
func (t *Table) AddForeignKeyObject(fk *ForeignKey) *Table {
	return t.add(Action{Kind: ActionAddForeignKey, ForeignKey: fk})
}

// DropForeignKey drops every foreign key on exactly columns, in order,
// when the table is saved. None matching is an error wrapping
// ErrInvalidArgument then.
func (t *Table) DropForeignKey(columns ...string) *Table {
	return t.add(Action{Kind: ActionDropForeignKey, ForeignKey: NewForeignKey().SetColumns(columns...)})
}

// DropForeignKeyByName drops the foreign key constraint name when the table
// is saved.
func (t *Table) DropForeignKeyByName(name string) *Table {
	return t.add(Action{Kind: ActionDropForeignKey, ForeignKey: NewForeignKey().SetName(name)})
}

// HasForeignKey reports whether a foreign key covers exactly columns, in
// order.
func (t *Table) HasForeignKey(ctx context.Context, columns ...string) (bool, error) {
	if t.adapter == nil {
		return false, ErrNoAdapter
	}
	return t.adapter.HasForeignKey(ctx, t.Name(), columns, "")
}

// HasForeignKeyByName reports whether the table has the foreign key
// constraint name.
func (t *Table) HasForeignKeyByName(ctx context.Context, name string) (bool, error) {
	if t.adapter == nil {
		return false, ErrNoAdapter
	}
	return t.adapter.HasForeignKey(ctx, t.Name(), nil, name)
}

// ChangePrimaryKey replaces the table's primary key with one on columns
// when the table is saved; no columns drops the key. SQLite takes a single
// column only (a key on several columns is an error wrapping
// ErrInvalidArgument when saving).
func (t *Table) ChangePrimaryKey(columns ...string) *Table {
	return t.add(Action{Kind: ActionChangePrimaryKey, PrimaryKey: slices.Clone(columns)})
}

// HasPrimaryKey reports whether the table's primary key matches columns, as
// the adapter compares them (see Adapter.HasPrimaryKey).
func (t *Table) HasPrimaryKey(ctx context.Context, columns ...string) (bool, error) {
	if t.adapter == nil {
		return false, ErrNoAdapter
	}
	return t.adapter.HasPrimaryKey(ctx, t.Name(), columns, "")
}

// HasPrimaryKeyByName reports whether the table's primary key constraint
// is named name. SQLite has no named constraints: asking is an error
// wrapping ErrNamedConstraint.
func (t *Table) HasPrimaryKeyByName(ctx context.Context, name string) (bool, error) {
	if t.adapter == nil {
		return false, ErrNoAdapter
	}
	return t.adapter.HasPrimaryKey(ctx, t.Name(), nil, name)
}

// Exists reports whether the table exists.
func (t *Table) Exists(ctx context.Context) (bool, error) {
	if t.err != nil {
		return false, t.err
	}
	if t.adapter == nil {
		return false, ErrNoAdapter
	}
	return t.adapter.HasTable(ctx, t.def.Name())
}

// Create creates the table with the columns and indexes added so far, then
// adds its foreign keys and inserts the queued rows. As in the plugin, other
// changes to the table pending in the same call are dropped.
func (t *Table) Create(ctx context.Context) error {
	return t.executeActions(ctx, false)
}

// Update runs the pending changes on the existing table: column additions,
// changes and renames, then foreign key changes, then index changes, then
// column removals, as the plugin's Plan orders them; then it inserts the
// queued rows.
func (t *Table) Update(ctx context.Context) error {
	return t.executeActions(ctx, true)
}

// Save creates the table when it does not exist and updates it otherwise.
func (t *Table) Save(ctx context.Context) error {
	exists, err := t.Exists(ctx)
	if err != nil {
		return err
	}
	return t.executeActions(ctx, exists)
}

func (t *Table) executeActions(ctx context.Context, exists bool) error {
	if t.err != nil {
		return t.err
	}
	if t.adapter == nil {
		return ErrNoAdapter
	}
	actions := t.actions
	if !exists {
		def := t.def
		if len(t.primaryKey) > 0 {
			opts := def.Options()
			if id, hasID := opts["id"]; !hasID || id == false {
				opts["id"] = false
				opts["primary_key"] = slices.Clone(t.primaryKey)
				var err error
				if def, err = NewTableDef(def.Name(), opts); err != nil {
					return err
				}
			}
		}
		actions = append(slices.Clone(actions), Action{Kind: ActionCreateTable, Table: def})
	}
	if err := newPlan(actions).execute(ctx, t.adapter); err != nil {
		return err
	}
	t.actions = nil
	if err := t.SaveData(ctx); err != nil {
		return err
	}
	t.reset()
	return nil
}

// Drop drops the table.
func (t *Table) Drop(ctx context.Context) error {
	if t.err != nil {
		return t.err
	}
	if t.adapter == nil {
		return ErrNoAdapter
	}
	if err := t.adapter.DropTable(ctx, t.def.Name()); err != nil {
		return fmt.Errorf("drop table %q: %w", t.def.Name(), err)
	}
	t.reset()
	return nil
}

func (t *Table) reset() {
	t.actions = nil
	t.data = nil
}

package migrations

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// Action kinds. They are the plugin's Db\Action classes.
const (
	ActionCreateTable  = "CreateTable"
	ActionDropTable    = "DropTable"
	ActionAddColumn    = "AddColumn"
	ActionChangeColumn = "ChangeColumn"
	ActionRenameColumn = "RenameColumn"
	ActionRemoveColumn = "RemoveColumn"
	ActionAddIndex     = "AddIndex"
	ActionDropIndex    = "DropIndex"
	// ActionAddForeignKey and ActionDropForeignKey add and drop a foreign
	// key constraint.
	ActionAddForeignKey  = "AddForeignKey"
	ActionDropForeignKey = "DropForeignKey"
	// ActionChangePrimaryKey replaces the table's primary key.
	ActionChangePrimaryKey = "ChangePrimaryKey"
	// ActionRenameTable renames an existing table.
	ActionRenameTable = "RenameTable"
	// ActionChangeComment changes or removes a table's comment.
	ActionChangeComment = "ChangeComment"
)

// Action is one schema change to a table, made by Table and run by an
// adapter's ExecuteActions. It ports the plugin's Db\Action classes as one
// struct; which fields are set depends on Kind:
//
//   - AddColumn: Column, the column to add.
//   - ChangeColumn: ColumnName, the column to change, and Column, its new
//     definition (which may carry a new name).
//   - RenameColumn: Column, carrying the current name, and NewName.
//   - RemoveColumn: Column, carrying the name.
//   - AddIndex: Index. DropIndex: Index, dropped by its name when it has
//     one and by its columns otherwise.
//   - AddForeignKey: ForeignKey, the key to add. DropForeignKey:
//     ForeignKey, dropped by its name when it has one and otherwise every
//     key on exactly its columns.
//   - ChangePrimaryKey: PrimaryKey, the columns of the new primary key;
//     none drops the key.
//   - CreateTable and DropTable: only Table.
type Action struct {
	Kind       string
	Table      *TableDef
	Column     *Column
	ColumnName string
	NewName    string
	Index      *Index
	ForeignKey *ForeignKey
	PrimaryKey []string
	Comment    *string
}

// alterTable is the plugin's Plan\AlterTable: actions on one table that run
// together.
type alterTable struct {
	table   *TableDef
	actions []Action
}

// newTable is the plugin's Plan\NewTable.
type newTable struct {
	table   *TableDef
	columns []*Column
	indexes []*Index
}

// plan is the plugin's Plan: it groups actions per table into table
// creations and, for existing tables, column updates, constraint changes,
// index changes, column removals and table moves (drops and primary key
// changes), which run in that order.
// Foreign keys of a table being created are added after it is created, by
// the constraint changes, as in the plugin.
type plan struct {
	creates     []*newTable
	updates     []*alterTable
	constraints []*alterTable
	indexes     []*alterTable
	removes     []*alterTable
	moves       []*alterTable
}

func newPlan(actions []Action) *plan {
	p := &plan{}
	created := map[string]*newTable{}
	for _, a := range actions {
		if a.Kind == ActionCreateTable {
			nt := &newTable{table: a.Table}
			created[a.Table.Name()] = nt
			p.creates = append(p.creates, nt)
		}
	}
	for _, a := range actions {
		nt := created[a.Table.Name()]
		switch a.Kind {
		case ActionAddColumn, ActionChangeColumn, ActionRenameColumn, ActionRemoveColumn:
			switch {
			case nt != nil && a.Kind == ActionAddColumn:
				nt.columns = append(nt.columns, a.Column)
			case nt != nil:
				// The plugin drops changes to a table it is creating.
			case a.Kind == ActionRemoveColumn:
				p.removes = addToGroup(p.removes, a)
			default:
				p.updates = addToGroup(p.updates, a)
			}
		case ActionAddIndex, ActionDropIndex:
			switch {
			case nt != nil && a.Kind == ActionAddIndex:
				nt.indexes = append(nt.indexes, a.Index)
			case nt != nil:
			default:
				p.indexes = addToGroup(p.indexes, a)
			}
		case ActionAddForeignKey, ActionDropForeignKey:
			p.constraints = addToGroup(p.constraints, a)
		case ActionDropTable, ActionChangePrimaryKey, ActionRenameTable, ActionChangeComment:
			p.moves = addToGroup(p.moves, a)
		}
	}
	p.resolveConflicts()
	return p
}

// addToGroup adds an action to the group of its table, keeping the groups
// in the order their tables first appeared.
func addToGroup(groups []*alterTable, a Action) []*alterTable {
	for _, g := range groups {
		if g.table.Name() == a.Table.Name() {
			g.actions = append(g.actions, a)
			return groups
		}
	}
	return append(groups, &alterTable{table: a.Table, actions: []Action{a}})
}

// resolveConflicts forgets the changes to a table that is dropped, runs a
// change of a column renamed in the same group after the rename (the
// plugin's ActionSplitter), drops an index on a dropped foreign key's
// columns after the key, and adds a foreign key on the columns (or under
// the name) of a dropped one after dropping it.
func (p *plan) resolveConflicts() {
	for _, move := range p.moves {
		for _, a := range move.actions {
			if a.Kind != ActionDropTable {
				continue
			}
			p.updates = forgetTable(p.updates, a.Table.Name())
			p.constraints = forgetTable(p.constraints, a.Table.Name())
			p.indexes = forgetTable(p.indexes, a.Table.Name())
			p.removes = forgetTable(p.removes, a.Table.Name())
		}
	}
	var updates []*alterTable
	for _, g := range p.updates {
		updates = append(updates, splitConflicts(g, ActionRenameColumn, ActionChangeColumn, func(rename, change Action) bool {
			return rename.NewName == change.ColumnName
		})...)
	}
	p.updates = updates
	var constraints []*alterTable
	for _, g := range p.constraints {
		constraints = append(constraints, splitConflicts(p.remapConstraintAndIndexConflicts(g), ActionDropForeignKey, ActionAddForeignKey, func(drop, add Action) bool {
			if name := drop.ForeignKey.Name(); name != "" && name == add.ForeignKey.Name() {
				return true
			}
			return slices.Equal(drop.ForeignKey.Columns(), add.ForeignKey.Columns())
		})...)
	}
	p.constraints = constraints
}

// splitConflicts is the plugin's ActionSplitter: the actions of kind dual
// that conflict with an action of kind first in the group move to a second
// group, which runs after the first.
func splitConflicts(g *alterTable, first, dual string, conflicts func(a, b Action) bool) []*alterTable {
	original, second := &alterTable{table: g.table}, &alterTable{table: g.table}
	for _, b := range g.actions {
		found := false
		if b.Kind == dual {
			for _, a := range g.actions {
				if a.Kind == first && conflicts(a, b) {
					found = true
					break
				}
			}
		}
		if found {
			second.actions = append(second.actions, b)
		} else {
			original.actions = append(original.actions, b)
		}
	}
	return []*alterTable{original, second}
}

// remapConstraintAndIndexConflicts moves the index drops on exactly the
// columns of a dropped foreign key from the index changes into the
// constraint group, right after the key's drop: a database refuses to drop
// an index a foreign key still uses.
func (p *plan) remapConstraintAndIndexConflicts(g *alterTable) *alterTable {
	out := &alterTable{table: g.table}
	for _, a := range g.actions {
		out.actions = append(out.actions, a)
		if a.Kind != ActionDropForeignKey || len(a.ForeignKey.Columns()) == 0 {
			continue
		}
		for _, ig := range p.indexes {
			if ig.table.Name() != g.table.Name() {
				continue
			}
			kept := ig.actions[:0:0]
			for _, ia := range ig.actions {
				if ia.Kind == ActionDropIndex && slices.Equal(ia.Index.Columns(), a.ForeignKey.Columns()) {
					out.actions = append(out.actions, ia)
				} else {
					kept = append(kept, ia)
				}
			}
			ig.actions = kept
		}
	}
	return out
}

func forgetTable(groups []*alterTable, name string) []*alterTable {
	out := groups[:0:0]
	for _, g := range groups {
		if g.table.Name() != name {
			out = append(out, g)
		}
	}
	return out
}

// execute runs the plan: creations first, then the changes to existing
// tables.
func (p *plan) execute(ctx context.Context, a Adapter) error {
	for _, nt := range p.creates {
		if err := a.CreateTable(ctx, nt.table, nt.columns, nt.indexes); err != nil {
			return fmt.Errorf("create table %q: %w", nt.table.Name(), err)
		}
	}
	return p.run(ctx, a, p.updates, p.constraints, p.indexes, p.removes, p.moves)
}

// executeInverse runs a plan of inverted actions: constraints first, then
// moves, indexes, column removals before column updates, and creations
// last.
func (p *plan) executeInverse(ctx context.Context, a Adapter) error {
	if err := p.run(ctx, a, p.constraints, p.moves, p.indexes, p.removes, p.updates); err != nil {
		return err
	}
	for _, nt := range p.creates {
		if err := a.CreateTable(ctx, nt.table, nt.columns, nt.indexes); err != nil {
			return fmt.Errorf("create table %q: %w", nt.table.Name(), err)
		}
	}
	return nil
}

func (p *plan) run(ctx context.Context, a Adapter, sequence ...[]*alterTable) error {
	for _, groups := range sequence {
		for _, g := range groups {
			if err := runGroup(ctx, a, g); err != nil {
				return err
			}
		}
	}
	return nil
}

// runGroup hands a group to the adapter. A dropped table goes through
// Adapter.DropTable, which every adapter has.
func runGroup(ctx context.Context, a Adapter, g *alterTable) error {
	var actions []Action
	for _, action := range g.actions {
		if action.Kind != ActionDropTable {
			actions = append(actions, action)
			continue
		}
		if err := a.DropTable(ctx, action.Table.Name()); err != nil {
			return fmt.Errorf("drop table %q: %w", action.Table.Name(), err)
		}
	}
	if len(actions) == 0 {
		return nil
	}
	if err := a.ExecuteActions(ctx, g.table, actions); err != nil {
		return fmt.Errorf("alter table %q: %w", g.table.Name(), err)
	}
	return nil
}

// alterInstructions is the plugin's AlterInstructions: clauses of one ALTER
// TABLE statement and the steps that run after it, in order.
type alterInstructions struct {
	alter []string
	post  []postStep
}

// postStep is one of the plugin's post steps: a statement, or (when run is
// set) a function of the state the steps of one ExecuteActions share.
type postStep struct {
	sql string
	run func(ctx context.Context, st *alterState) error
}

// sqlSteps makes post steps of statements.
func sqlSteps(statements ...string) []postStep {
	steps := make([]postStep, len(statements))
	for i, s := range statements {
		steps[i] = postStep{sql: s}
	}
	return steps
}

// alterState is the state the plugin's post step closures hand on to each
// other (SQLite's copy-table alter keeps its work in it).
type alterState struct {
	createSQL     string
	tmpTableName  string
	writeColumns  []string
	selectColumns []string
	indices       []bufferedIndex
	triggers      []string
}

func (i *alterInstructions) merge(other alterInstructions) {
	i.alter = append(i.alter, other.alter...)
	i.post = append(i.post, other.post...)
}

// instructor is an adapter that turns an action into SQL.
type instructor interface {
	Adapter
	instructions(ctx context.Context, table *TableDef, a Action) (alterInstructions, error)
}

// executeActions is the plugin's AbstractAdapter::executeActions: it merges
// the instructions of every action into one ALTER TABLE statement followed
// by the steps that must run on their own.
func executeActions(ctx context.Context, a instructor, table *TableDef, actions []Action) error {
	var all alterInstructions
	for _, action := range actions {
		ins, err := a.instructions(ctx, table, action)
		if err != nil {
			return err
		}
		all.merge(ins)
	}
	return executeAlterSteps(ctx, a, table.Name(), all)
}

func executeAlterSteps(ctx context.Context, a Adapter, table string, ins alterInstructions) error {
	if len(ins.alter) > 0 {
		sql := "ALTER TABLE " + a.QuoteTableName(table) + " " + strings.Join(ins.alter, ", ")
		if _, err := a.Execute(ctx, sql); err != nil {
			return err
		}
	}
	st := &alterState{}
	for _, step := range ins.post {
		if step.run != nil {
			if err := step.run(ctx, st); err != nil {
				return err
			}
			continue
		}
		if _, err := a.Execute(ctx, step.sql); err != nil {
			return err
		}
	}
	return nil
}

// unknownAction is the error for an action an adapter cannot run.
func unknownAction(a Action) error {
	return fmt.Errorf("%w: don't know how to execute action %q", ErrInvalidArgument, a.Kind)
}

// defaultValueDefinition is the plugin's getDefaultValueDefinition: "
// DEFAULT <value>", or "" for nil. A Literal is written as it is, a
// CURRENT_TIMESTAMP default of a date or time column unquoted, other
// strings quoted, and booleans (and any default of a boolean column)
// through castBool.
func defaultValueDefinition(def any, columnType string, quote func(string) string, castBool func(bool) string) string {
	var out string
	switch v := def.(type) {
	case nil:
		return ""
	case Literal:
		out = string(v)
	case string:
		out = quote(v)
		if strings.HasPrefix(strings.ToUpper(v), "CURRENT_TIMESTAMP") && slices.Contains(datetimeTypes, columnType) {
			out = v
		}
	case bool:
		out = castBool(v)
	default:
		out = fmt.Sprint(v)
		if columnType == TypeBoolean {
			out = castBool(out != "0" && out != "0.0" && out != "")
		}
	}
	return " DEFAULT " + out
}

// fetchAll runs a query and returns its rows by column name.
func fetchAll(ctx context.Context, conn *database.Connection, query string, args ...any) ([]map[string]sql.NullString, error) {
	rows, err := conn.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	names := rows.Columns()
	var out []map[string]sql.NullString
	for rows.Next() {
		values := make([]sql.NullString, len(names))
		dest := make([]any, len(names))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		row := make(map[string]sql.NullString, len(names))
		for i, name := range names {
			row[name] = values[i]
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

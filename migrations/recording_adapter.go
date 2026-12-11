package migrations

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// ErrIrreversibleMigration is returned when a migration written as Change
// did something that cannot be undone automatically, such as dropping a
// table. Such a migration needs Up and Down methods instead.
var ErrIrreversibleMigration = errors.New("irreversible migration")

// RecordingAdapter wraps an adapter and records the schema changes made
// through it instead of running them, so that a migration's Change can be
// replayed backwards to revert it. Reads (HasTable, ...) reach the wrapped
// adapter. It ports the plugin's RecordingAdapter.
type RecordingAdapter struct {
	Adapter
	commands []Action
}

// NewRecordingAdapter returns a recorder in front of adapter.
func NewRecordingAdapter(adapter Adapter) *RecordingAdapter {
	return &RecordingAdapter{Adapter: adapter}
}

// WrappedAdapter implements Wrapper.
func (r *RecordingAdapter) WrappedAdapter() Adapter { return r.Adapter }

// SetAdapter implements Wrapper.
func (r *RecordingAdapter) SetAdapter(adapter Adapter) { r.Adapter = adapter }

// CreateTable records the creation of a table.
func (r *RecordingAdapter) CreateTable(_ context.Context, table *TableDef, _ []*Column, _ []*Index) error {
	r.commands = append(r.commands, Action{Kind: ActionCreateTable, Table: table})
	return nil
}

// DropTable records the removal of a table.
func (r *RecordingAdapter) DropTable(_ context.Context, name string) error {
	def, err := NewTableDef(name, nil)
	if err != nil {
		return err
	}
	r.commands = append(r.commands, Action{Kind: ActionDropTable, Table: def})
	return nil
}

// ExecuteActions records changes to an existing table.
func (r *RecordingAdapter) ExecuteActions(_ context.Context, _ *TableDef, actions []Action) error {
	r.commands = append(r.commands, actions...)
	return nil
}

// Commands returns the recorded actions, in the order they were made.
func (r *RecordingAdapter) Commands() []Action { return slices.Clone(r.commands) }

// InvertedCommands returns the actions that undo the recorded ones, newest
// first: a created table is dropped, an added column removed, an added
// index or foreign key dropped and a renamed column renamed back. Any other action cannot
// be undone and is an error wrapping ErrIrreversibleMigration.
func (r *RecordingAdapter) InvertedCommands() ([]Action, error) {
	inverted := make([]Action, 0, len(r.commands))
	for _, c := range slices.Backward(r.commands) {
		switch c.Kind {
		case ActionCreateTable:
			inverted = append(inverted, Action{Kind: ActionDropTable, Table: c.Table})
		case ActionAddColumn:
			inverted = append(inverted, Action{Kind: ActionRemoveColumn, Table: c.Table, Column: c.Column})
		case ActionRenameColumn:
			column := *c.Column
			column.SetName(c.NewName)
			inverted = append(inverted, Action{Kind: ActionRenameColumn, Table: c.Table, Column: &column, NewName: c.Column.Name()})
		case ActionAddIndex:
			inverted = append(inverted, Action{Kind: ActionDropIndex, Table: c.Table, Index: c.Index})
		case ActionAddForeignKey:
			inverted = append(inverted, Action{Kind: ActionDropForeignKey, Table: c.Table, ForeignKey: c.ForeignKey})
		case ActionRenameTable:
			newDef, err := NewTableDef(c.NewName, c.Table.Options())
			if err != nil {
				return nil, err
			}
			inverted = append(inverted, Action{Kind: ActionRenameTable, Table: newDef, NewName: c.Table.Name()})
		default:
			return nil, fmt.Errorf("%w: cannot reverse a %q command", ErrIrreversibleMigration, c.Kind)
		}
	}
	return inverted, nil
}

// ExecuteInvertedCommands undoes the recorded actions on the wrapped
// adapter, through the plugin's Plan run in reverse. Nothing runs when one
// of them cannot be undone.
func (r *RecordingAdapter) ExecuteInvertedCommands(ctx context.Context) error {
	inverted, err := r.InvertedCommands()
	if err != nil {
		return err
	}
	return newPlan(inverted).executeInverse(ctx, r.Adapter)
}

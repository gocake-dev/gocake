package migrations

import (
	"fmt"
	"strings"
)

// Referential actions for ForeignKey.SetOnDelete and SetOnUpdate.
const (
	Cascade  = "CASCADE"
	Restrict = "RESTRICT"
	SetNull  = "SET NULL"
	NoAction = "NO ACTION"
)

// Deferrable modes for ForeignKey.SetDeferrableMode (PostgreSQL).
const (
	Deferred    = "DEFERRABLE INITIALLY DEFERRED"
	Immediate   = "DEFERRABLE INITIALLY IMMEDIATE"
	NotDeferred = "NOT DEFERRABLE"
)

// ForeignKey describes a foreign key constraint. It ports the plugin's
// Db\Table\ForeignKey.
type ForeignKey struct {
	columns           []string
	referencedTable   *TableDef
	referencedColumns []string
	onDelete          string
	onUpdate          string
	name              string
	deferrable        string
}

// NewForeignKey returns a foreign key with nothing set.
func NewForeignKey() *ForeignKey { return &ForeignKey{} }

// SetColumns sets the referencing columns, in order.
func (f *ForeignKey) SetColumns(columns ...string) *ForeignKey { f.columns = columns; return f }

// Columns returns the referencing columns.
func (f *ForeignKey) Columns() []string { return f.columns }

// SetReferencedTable sets the table the key points to.
func (f *ForeignKey) SetReferencedTable(table *TableDef) *ForeignKey {
	f.referencedTable = table
	return f
}

// ReferencedTable returns the table the key points to, nil when unset.
func (f *ForeignKey) ReferencedTable() *TableDef { return f.referencedTable }

// SetReferencedColumns sets the columns the key points to.
func (f *ForeignKey) SetReferencedColumns(columns ...string) *ForeignKey {
	f.referencedColumns = columns
	return f
}

// ReferencedColumns returns the columns the key points to.
func (f *ForeignKey) ReferencedColumns() []string { return f.referencedColumns }

// SetOnDelete sets the ON DELETE action. The action is matched without
// regard to case, surrounding spaces, or underscores for spaces ("set_null"
// is SetNull); anything else is an error wrapping ErrInvalidArgument.
func (f *ForeignKey) SetOnDelete(action string) error {
	a, err := normalizeAction(action)
	if err == nil {
		f.onDelete = a
	}
	return err
}

// OnDelete returns the ON DELETE action, "" when unset.
func (f *ForeignKey) OnDelete() string { return f.onDelete }

// SetOnUpdate sets the ON UPDATE action, matched as SetOnDelete matches.
func (f *ForeignKey) SetOnUpdate(action string) error {
	a, err := normalizeAction(action)
	if err == nil {
		f.onUpdate = a
	}
	return err
}

// OnUpdate returns the ON UPDATE action, "" when unset.
func (f *ForeignKey) OnUpdate() string { return f.onUpdate }

// SetName sets the constraint name. Without one, the adapter derives it.
func (f *ForeignKey) SetName(name string) *ForeignKey { f.name = name; return f }

// Name returns the constraint name, "" when the adapter derives it.
func (f *ForeignKey) Name() string { return f.name }

// SetDeferrableMode sets when PostgreSQL checks the constraint: "DEFERRED",
// "IMMEDIATE" or "NOT DEFERRED" (any case, underscores for spaces), or one of
// the Deferred, Immediate, NotDeferred constants. Anything else is an error
// wrapping ErrInvalidArgument.
func (f *ForeignKey) SetDeferrableMode(mode string) error {
	normalized := strings.ToUpper(strings.ReplaceAll(mode, "_", " "))
	switch normalized {
	case "DEFERRED", Deferred:
		f.deferrable = Deferred
	case "IMMEDIATE", Immediate:
		f.deferrable = Immediate
	case "NOT DEFERRED", NotDeferred:
		f.deferrable = NotDeferred
	default:
		return fmt.Errorf("%w: unknown deferrable passed: %s", ErrInvalidArgument, mode)
	}
	return nil
}

// DeferrableMode returns the deferrable mode, "" when unset.
func (f *ForeignKey) DeferrableMode() string { return f.deferrable }

// SetOptions applies an option array: `delete`, `update`, `name` (alias
// `constraint`, deprecated in the plugin) and `deferrable`, all strings. An
// unknown name or a value of the wrong type wraps ErrInvalidOption; an
// unknown action or mode wraps ErrInvalidArgument.
func (f *ForeignKey) SetOptions(options Options) (*ForeignKey, error) {
	for _, name := range options.sortedKeys() {
		switch name {
		case "delete", "update", "constraint", "name", "deferrable":
		default:
			return f, invalidOption("foreign key", name)
		}
		value, err := optString(name, options[name])
		if err != nil {
			return f, err
		}
		switch name {
		case "delete":
			err = f.SetOnDelete(value)
		case "update":
			err = f.SetOnUpdate(value)
		case "deferrable":
			err = f.SetDeferrableMode(value)
		default:
			f.name = value
		}
		if err != nil {
			return f, err
		}
	}
	return f, nil
}

// normalizeAction ports ForeignKey::normalizeAction, which looks the action
// up as a class constant name. Only the four referential actions are
// accepted: PHP would also accept the names of the deferrable constants.
func normalizeAction(action string) (string, error) {
	switch strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(action)), " ", "_") {
	case "CASCADE":
		return Cascade, nil
	case "RESTRICT":
		return Restrict, nil
	case "SET_NULL":
		return SetNull, nil
	case "NO_ACTION":
		return NoAction, nil
	}
	return "", fmt.Errorf("%w: unknown action passed: %s", ErrInvalidArgument, action)
}

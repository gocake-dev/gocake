package migrations

import "fmt"

// TableDef names a table and carries its table options (`id`,
// `primary_key`, `engine`, `collation`, `comment`, ...). It ports the
// plugin's Db\Table\Table value object; the builder that migrations use is
// a different type.
type TableDef struct {
	name    string
	options Options
}

// NewTableDef returns the definition of the table name. An empty name is an
// error wrapping ErrInvalidArgument.
func NewTableDef(name string, options Options) (*TableDef, error) {
	if name == "" {
		return nil, fmt.Errorf("%w: cannot use an empty table name", ErrInvalidArgument)
	}
	if options == nil {
		options = Options{}
	}
	return &TableDef{name: name, options: options}, nil
}

// Name returns the table name.
func (t *TableDef) Name() string { return t.name }

// SetName renames the definition (RenameTable updates it after the rename).
func (t *TableDef) SetName(name string) *TableDef {
	t.name = name
	return t
}

// Options returns the table options. The map is the definition's own.
func (t *TableDef) Options() Options { return t.options }

// SetOptions replaces the table options.
func (t *TableDef) SetOptions(options Options) *TableDef {
	if options == nil {
		options = Options{}
	}
	t.options = options
	return t
}

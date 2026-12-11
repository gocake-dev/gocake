package migrations

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"github.com/gocake-dev/gocake/console"
)

// Migration is one versioned change to the database schema. A migration is
// a struct that embeds BaseMigration and has either a Change method
// (Changer) or Up and Down methods (UpDowner):
//
//	type CreateArticles struct{ migrations.BaseMigration }
//
//	func (m *CreateArticles) Change(ctx context.Context) error {
//		return m.Table("articles", nil).
//			AddColumn("title", migrations.TypeString, migrations.Options{"limit": 255}).
//			Create(ctx)
//	}
//
// Its name is the name of its Go type, as a PHP migration's is its class.
type Migration interface {
	base() *BaseMigration
}

// Changer is a migration written as one Change method.
type Changer interface {
	Change(ctx context.Context) error
}

// UpDowner is a migration written as Up and Down methods.
type UpDowner interface {
	Up(ctx context.Context) error
	Down(ctx context.Context) error
}

// ShouldExecuter is a migration that decides whether it runs. A migration
// that does not implement it always runs.
type ShouldExecuter interface {
	ShouldExecute() bool
}

// TransactionUser is a migration that chooses whether it runs inside a
// transaction. Without it, a migration runs in one when the adapter has
// transactions.
type TransactionUser interface {
	UseTransactions() bool
}

// MigrationInitializer is implemented by migrations that run an Init hook
// before Change, Up or Down (the plugin's MigrationInterface::init).
type MigrationInitializer interface {
	Init(ctx context.Context) error
}

// BaseMigration is embedded by every migration. It ports the plugin's
// BaseMigration.
type BaseMigration struct {
	// NoAutoID turns off the `id` column that Table otherwise adds to new
	// tables (the plugin's `$autoId = false`).
	NoAutoID bool

	version       int64
	name          string
	adapter       Adapter
	io            *console.ConsoleIo
	config        *Config
	isMigratingUp bool
	tables        []*Table
}

func (b *BaseMigration) base() *BaseMigration { return b }

// Version returns the migration's version, such as 20240101120000.
func (b *BaseMigration) Version() int64 { return b.version }

// Name returns the migration's name.
func (b *BaseMigration) Name() string { return b.name }

// Adapter returns the adapter the migration runs on.
func (b *BaseMigration) Adapter() Adapter { return b.adapter }

// IO returns the ConsoleIo of the running migration.
func (b *BaseMigration) IO() *console.ConsoleIo { return b.io }

// Config returns the Config of the running migration.
func (b *BaseMigration) Config() *Config { return b.config }

// IsMigratingUp reports whether the migration is currently running upward
// (as opposed to reverting).
func (b *BaseMigration) IsMigratingUp() bool { return b.isMigratingUp }

// Table returns a builder for the table name. Unless NoAutoID is set, a
// new table gets an `id` primary key column (see Adapter.CreateTable).
func (b *BaseMigration) Table(name string, options Options) *Table {
	if options == nil {
		options = Options{}
	}
	if b.NoAutoID {
		options["id"] = false
	}
	t := NewTable(name, options, b.adapter)
	b.tables = append(b.tables, t)
	return t
}

// HasTable reports whether the table exists.
func (b *BaseMigration) HasTable(ctx context.Context, name string) (bool, error) {
	return b.adapter.HasTable(ctx, name)
}

// Execute runs a SQL statement, with "?" placeholders.
func (b *BaseMigration) Execute(ctx context.Context, sql string, args ...any) (int64, error) {
	return b.adapter.Execute(ctx, sql, args...)
}

// postFlightCheck fails when a table still has changes that were never
// saved.
func (b *BaseMigration) postFlightCheck() error {
	for _, t := range b.tables {
		if t.HasPendingActions() {
			return fmt.Errorf("%w: migration %d_%s has pending actions after execution", ErrInvalidArgument, b.version, b.name)
		}
	}
	return nil
}

// Source is the ordered set of an application's migrations, the Go form of
// the plugin's config/Migrations directory. It may also hold named plugin
// and custom-folder sub-sources.
type Source struct {
	migrations []Migration
	plugins    map[string]*Source
	folders    map[string]*Source
}

// NewSource returns an empty source.
func NewSource() *Source { return &Source{} }

// AddPlugin registers a Source for a named plugin.
func (s *Source) AddPlugin(plugin string, sub *Source) *Source {
	if s.plugins == nil {
		s.plugins = map[string]*Source{}
	}
	s.plugins[plugin] = sub
	return s
}

// Plugin returns the Source registered for plugin.
func (s *Source) Plugin(plugin string) (*Source, bool) {
	if s == nil || s.plugins == nil {
		return nil, false
	}
	sub, ok := s.plugins[plugin]
	return sub, ok
}

// Plugins returns the names of all plugins registered on s, sorted.
func (s *Source) Plugins() []string {
	if s == nil || len(s.plugins) == 0 {
		return nil
	}
	names := make([]string, 0, len(s.plugins))
	for name := range s.plugins {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// AddFolder registers a Source for a custom --source folder name.
func (s *Source) AddFolder(folder string, sub *Source) *Source {
	if s.folders == nil {
		s.folders = map[string]*Source{}
	}
	s.folders[folder] = sub
	return s
}

// Folder returns the Source registered for folder.
func (s *Source) Folder(folder string) (*Source, bool) {
	if s == nil || s.folders == nil {
		return nil, false
	}
	sub, ok := s.folders[folder]
	return sub, ok
}

// resolveSource picks the Source for plugin and folder (defaulting to s).
func resolveSource(s *Source, plugin, folder string) (*Source, error) {
	if s == nil {
		s = NewSource()
	}
	if plugin != "" {
		sub, ok := s.Plugin(plugin)
		if !ok {
			return nil, fmt.Errorf("%w: plugin %q could not be found", ErrInvalidArgument, plugin)
		}
		s = sub
	}
	if folder != "" && folder != DefaultMigrationFolder && folder != "migrations" {
		sub, ok := s.Folder(folder)
		if !ok {
			return nil, fmt.Errorf("%w: migration source %q could not be found", ErrInvalidArgument, folder)
		}
		s = sub
	}
	return s, nil
}

// resolveSeedSource picks the SeedSource for plugin and folder.
func resolveSeedSource(s *SeedSource, plugin, folder string) (*SeedSource, error) {
	if s == nil {
		if plugin != "" {
			return nil, fmt.Errorf("%w: plugin %q could not be found", ErrInvalidArgument, plugin)
		}
		if folder != "" && folder != DefaultSeedFolder && folder != "seeds" {
			return nil, fmt.Errorf("%w: seed source %q could not be found", ErrInvalidArgument, folder)
		}
		return NewSeedSource(), nil
	}
	if plugin != "" {
		sub, ok := s.Plugin(plugin)
		if !ok {
			return nil, fmt.Errorf("%w: plugin %q could not be found", ErrInvalidArgument, plugin)
		}
		s = sub
	}
	if folder != "" && folder != DefaultSeedFolder && folder != "seeds" {
		sub, ok := s.Folder(folder)
		if !ok {
			return nil, fmt.Errorf("%w: seed source %q could not be found", ErrInvalidArgument, folder)
		}
		s = sub
	}
	return s, nil
}

// Add registers a migration under version, a 14-digit timestamp
// (YYYYMMDDHHMMSS). Like the definitions of commands and routes it panics
// on a programming error: an invalid version, a migration that has neither
// Change nor Up and Down, or a version or name that is already registered.
func (s *Source) Add(version int64, m Migration) *Source {
	if len(strconv.FormatInt(version, 10)) != 14 {
		panic(fmt.Sprintf("migrations: invalid version `%d`, should be in format `YYYYMMDDHHMMSS` (length of 14)", version))
	}
	name := migrationName(m)
	_, changer := m.(Changer)
	_, upDowner := m.(UpDowner)
	if !changer && !upDowner {
		panic(fmt.Sprintf("migrations: migration %q has neither Change nor Up and Down methods", name))
	}
	for _, other := range s.migrations {
		if other.base().version == version {
			panic(fmt.Sprintf("migrations: duplicate migration - %q has the same version as %q", name, other.base().name))
		}
		if other.base().name == name {
			panic(fmt.Sprintf("migrations: migration %q has the same name as %q", name, other.base().name))
		}
	}
	b := m.base()
	b.version, b.name = version, name
	s.migrations = append(s.migrations, m)
	slices.SortFunc(s.migrations, func(a, b Migration) int { return cmp.Compare(a.base().version, b.base().version) })
	return s
}

// Migrations returns the migrations in version order.
func (s *Source) Migrations() []Migration { return slices.Clone(s.migrations) }

// migrationName is the name of the migration's type.
func migrationName(m Migration) string {
	t := reflect.TypeOf(m)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Name()
}

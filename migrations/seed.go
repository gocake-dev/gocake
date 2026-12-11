package migrations

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
)

// ErrSeedNotFound is returned when a requested seed does not exist in the
// SeedSource.
var ErrSeedNotFound = errors.New("seed does not exist")

// Seed populates a database with initial or fixture data. A seed is a struct
// that embeds BaseSeed and implements Run(ctx context.Context) error.
type Seed interface {
	seedBase() *BaseSeed
	Name() string
	Run(ctx context.Context) error
}

// SeedDepender is implemented by seeds that declare other seeds that must
// run before them (the plugin's SeedInterface::getDependencies).
type SeedDepender interface {
	Dependencies() []string
}

// SeedInitializer is implemented by seeds that run an Init hook before Run.
type SeedInitializer interface {
	Init(ctx context.Context) error
}

// SeedCallOptions configures a nested BaseSeed.Call invocation.
type SeedCallOptions struct {
	Plugin     string
	Source     string
	Connection string
}

// BaseSeed is embedded by every seed. It ports the plugin's BaseSeed.
type BaseSeed struct {
	name    string
	adapter Adapter
	io      *console.ConsoleIo
	config  *Config
	manager *Manager
}

func (b *BaseSeed) seedBase() *BaseSeed { return b }

// Run is the default no-op seed body overridden by concrete seeds.
func (b *BaseSeed) Run(context.Context) error { return nil }

var _ Seed = (*BaseSeed)(nil)

// Name returns the seed's name.
func (b *BaseSeed) Name() string { return b.name }

// SetAdapter sets the database adapter.
func (b *BaseSeed) SetAdapter(adapter Adapter) *BaseSeed { b.adapter = adapter; return b }

// Adapter returns the database adapter.
func (b *BaseSeed) Adapter() Adapter { return b.adapter }

// SetIO sets the console IO.
func (b *BaseSeed) SetIO(io *console.ConsoleIo) *BaseSeed { b.io = io; return b }

// IO returns the console IO.
func (b *BaseSeed) IO() *console.ConsoleIo { return b.io }

// SetConfig sets the migrations configuration.
func (b *BaseSeed) SetConfig(cfg *Config) *BaseSeed { b.config = cfg; return b }

// Config returns the migrations configuration.
func (b *BaseSeed) Config() *Config { return b.config }

// Dependencies returns the names of seeds that must run before this seed.
func (b *BaseSeed) Dependencies() []string { return nil }

// ShouldExecute reports whether the seed should run (true by default).
func (b *BaseSeed) ShouldExecute() bool { return true }

// Table returns a Table builder on the seed's adapter.
func (b *BaseSeed) Table(name string, options Options) *Table {
	return NewTable(name, options, b.adapter)
}

// HasTable reports whether table name exists.
func (b *BaseSeed) HasTable(ctx context.Context, name string) (bool, error) {
	if b.adapter == nil {
		return false, ErrNoAdapter
	}
	return b.adapter.HasTable(ctx, name)
}

// Execute runs a SQL statement and returns the affected row count.
func (b *BaseSeed) Execute(ctx context.Context, sql string, params ...any) (int64, error) {
	if b.adapter == nil {
		return 0, ErrNoAdapter
	}
	return b.adapter.Execute(ctx, sql, params...)
}

// Query runs a SQL query and returns its statement.
func (b *BaseSeed) Query(ctx context.Context, sql string, params ...any) (*database.Statement, error) {
	if b.adapter == nil {
		return nil, ErrNoAdapter
	}
	return b.adapter.Query(ctx, sql, params...)
}

// FetchRow runs a SQL query and returns the first row, or nil.
func (b *BaseSeed) FetchRow(ctx context.Context, sql string, params ...any) (map[string]any, error) {
	if b.adapter == nil {
		return nil, ErrNoAdapter
	}
	return b.adapter.FetchRow(ctx, sql, params...)
}

// FetchAll runs a SQL query and returns all rows.
func (b *BaseSeed) FetchAll(ctx context.Context, sql string, params ...any) ([]map[string]any, error) {
	if b.adapter == nil {
		return nil, ErrNoAdapter
	}
	return b.adapter.FetchAll(ctx, sql, params...)
}

// Insert inserts rows into tableName.
func (b *BaseSeed) Insert(ctx context.Context, tableName string, rows ...Row) error {
	if b.adapter == nil {
		return ErrNoAdapter
	}
	return NewTable(tableName, nil, b.adapter).Insert(rows...).SaveData(ctx)
}

// Call invokes another seeder by name (optionally "Plugin.SeederName") from
// within this seeder, printing seeding/seeded timing lines as BaseSeed::call
// does.
func (b *BaseSeed) Call(ctx context.Context, seeder string, opts ...SeedCallOptions) error {
	if b.io == nil {
		return fmt.Errorf("%w: ConsoleIo is required for calling other seeders", ErrInvalidArgument)
	}
	if b.manager == nil {
		return fmt.Errorf("%w: Manager is required for calling other seeders", ErrInvalidArgument)
	}
	var opt SeedCallOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	pluginName, seedName := splitPluginSeed(seeder)
	if opt.Plugin != "" {
		pluginName = opt.Plugin
	}

	b.io.Out("")
	b.io.Out(fmt.Sprintf(" ==== <info>%s:</info> <comment>seeding</comment>", seeder))
	start := time.Now()

	mgr := b.manager
	if pluginName != "" && mgr.seeds != nil {
		if ps, ok := mgr.seeds.Plugin(pluginName); ok {
			sub := NewManager(mgr.adapter, mgr.source, b.io)
			sub.SetSeeds(ps)
			sub.SetConfig(mgr.config)
			mgr = sub
		} else {
			return fmt.Errorf("%w: plugin %q not found", ErrInvalidArgument, pluginName)
		}
	}
	if err := mgr.Seed(ctx, seedName); err != nil {
		return err
	}
	b.io.Out(fmt.Sprintf(" ==== <info>%s:</info> <comment>seeded %.4fs</comment>", seeder, time.Since(start).Seconds()))
	b.io.Out("")
	return nil
}

func splitPluginSeed(name string) (plugin, seed string) {
	if p, s, ok := strings.Cut(name, "."); ok {
		return p, s
	}
	return "", name
}

// SeedSource holds the registered seeds of an application (and optionally
// plugin or custom-folder seed sources), the Go counterpart of config/Seeds.
type SeedSource struct {
	seeds   []Seed
	plugins map[string]*SeedSource
	folders map[string]*SeedSource
}

// NewSeedSource returns an empty SeedSource.
func NewSeedSource() *SeedSource { return &SeedSource{} }

// Add registers seed under its Go type name. Panics on duplicate names.
func (s *SeedSource) Add(seed Seed) *SeedSource {
	return s.AddNamed(seedTypeName(seed), seed)
}

// AddNamed registers seed under name. Panics on empty or duplicate names.
func (s *SeedSource) AddNamed(name string, seed Seed) *SeedSource {
	if name == "" {
		panic("migrations: seed name must not be empty")
	}
	for _, existing := range s.seeds {
		if existing.seedBase().name == name {
			panic(fmt.Sprintf("migrations: duplicate seed %q", name))
		}
	}
	seed.seedBase().name = name
	s.seeds = append(s.seeds, seed)
	slices.SortFunc(s.seeds, func(a, b Seed) int { return cmp.Compare(a.seedBase().name, b.seedBase().name) })
	return s
}

// AddPlugin registers a SeedSource for a named plugin.
func (s *SeedSource) AddPlugin(plugin string, sub *SeedSource) *SeedSource {
	if s.plugins == nil {
		s.plugins = map[string]*SeedSource{}
	}
	s.plugins[plugin] = sub
	return s
}

// Plugin returns the SeedSource registered for plugin.
func (s *SeedSource) Plugin(plugin string) (*SeedSource, bool) {
	if s == nil || s.plugins == nil {
		return nil, false
	}
	sub, ok := s.plugins[plugin]
	return sub, ok
}

// AddFolder registers a SeedSource for a custom --source folder name.
func (s *SeedSource) AddFolder(folder string, sub *SeedSource) *SeedSource {
	if s.folders == nil {
		s.folders = map[string]*SeedSource{}
	}
	s.folders[folder] = sub
	return s
}

// Folder returns the SeedSource registered for folder.
func (s *SeedSource) Folder(folder string) (*SeedSource, bool) {
	if s == nil || s.folders == nil {
		return nil, false
	}
	sub, ok := s.folders[folder]
	return sub, ok
}

// Seeds returns the registered seeds ordered by their declared dependencies
// (alphabetical when unconstrained), porting Manager::orderSeedsByDependencies.
func (s *SeedSource) Seeds() []Seed {
	if s == nil || len(s.seeds) == 0 {
		return nil
	}
	byName := make(map[string]Seed, len(s.seeds))
	for _, seed := range s.seeds {
		byName[seed.seedBase().name] = seed
	}
	return orderSeedsByDependencies(s.seeds, byName, map[string]bool{})
}

func orderSeedsByDependencies(seeds []Seed, all map[string]Seed, visiting map[string]bool) []Seed {
	var ordered []Seed
	seen := map[string]bool{}
	var add func(seed Seed)
	add = func(seed Seed) {
		name := seed.seedBase().name
		if seen[name] || visiting[name] {
			return
		}
		visiting[name] = true
		if dep, ok := seed.(SeedDepender); ok {
			for _, depName := range dep.Dependencies() {
				if d, ok := all[depName]; ok {
					add(d)
				}
			}
		}
		delete(visiting, name)
		seen[name] = true
		ordered = append(ordered, seed)
	}
	for _, seed := range seeds {
		add(seed)
	}
	return ordered
}

func seedTypeName(s Seed) string {
	t := reflect.TypeOf(s)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Name()
}

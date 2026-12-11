package orm

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/utility"
)

// TableBuilder builds a table for a TableLocator. It gets the locator, so
// that it can fetch the tables its own associations need, and the
// table's configuration: the alias, the registry alias and whatever the
// locator's SetConfig and GetWith options set. A builder passes config
// on to NewTable (or to the application's table constructor) so that
// those options take effect.
type TableBuilder func(tables *TableLocator, config TableConfig) (datasource.Repository, error)

// TableOptions are the options a table is built with, the options array
// of CakePHP's TableLocator::get and setConfig.
type TableOptions struct {
	TableConfig
	// ClassName names the builder to use, CakePHP's className option:
	// "" is the alias itself. A plugin builder is named
	// "Plugin.Comments".
	ClassName string
}

// TableLocator is the locator of the "Table" repository type, CakePHP's
// ORM\Locator\TableLocator. PHP finds a table's class by its name
// (App::className); Go cannot look a type up by name, so an application
// registers a builder per class name ("Articles", "Plugin.Comments") and
// the locator builds each alias once, on first use, with the builder its
// ClassName option (or the alias) names. An alias no builder is
// registered for is built by the fallback builder, if one is set and
// fallbacks are allowed (CakePHP's generic Table), or is a
// *MissingTableClassError. Set stores a table already built. A
// TableLocator is safe for concurrent use.
type TableLocator struct {
	*datasource.RepositoryLocator[TableOptions]

	mu            sync.RWMutex
	builders      map[string]TableBuilder
	config        map[string]TableOptions
	fallback      TableBuilder
	allowFallback bool
	generic       map[string]datasource.Repository
	loading       map[string]chan struct{}
}

// NewTableLocator returns a table locator with no builders, no
// configuration and no fallback builder; fallbacks are allowed, so that
// SetFallback is enough to turn them on.
func NewTableLocator() *TableLocator {
	l := &TableLocator{
		builders:      map[string]TableBuilder{},
		config:        map[string]TableOptions{},
		allowFallback: true,
		generic:       map[string]datasource.Repository{},
		loading:       map[string]chan struct{}{},
	}
	l.RepositoryLocator = datasource.NewRepositoryLocator(l.build)
	return l
}

// Get returns the table stored under alias, building it once on first
// use. Concurrent first Gets of the same alias serialize per alias so
// the builder runs once and GenericInstances holds the table returned.
func (l *TableLocator) Get(alias string) (datasource.Repository, error) {
	return l.GetWith(alias, TableOptions{})
}

// GetWith returns the table stored under alias, building it once with
// options on first use (see RepositoryLocator.GetWith). Concurrent first
// calls for the same alias build the table once without holding the lock
// across the builder, so builders may Get other aliases freely.
func (l *TableLocator) GetWith(alias string, options TableOptions) (datasource.Repository, error) {
	if l.Exists(alias) {
		return l.RepositoryLocator.GetWith(alias, options)
	}
	for {
		l.mu.Lock()
		if l.Exists(alias) {
			l.mu.Unlock()
			return l.RepositoryLocator.GetWith(alias, options)
		}
		if ch, busy := l.loading[alias]; busy {
			l.mu.Unlock()
			<-ch
			continue
		}
		ch := make(chan struct{})
		if l.loading == nil {
			l.loading = map[string]chan struct{}{}
		}
		l.loading[alias] = ch
		l.mu.Unlock()
		defer func() {
			l.mu.Lock()
			delete(l.loading, alias)
			l.mu.Unlock()
			close(ch)
		}()
		return l.RepositoryLocator.GetWith(alias, options)
	}
}

// Register sets the builder of the table class called name ("Articles",
// "Plugin.Comments"), replacing an earlier one; a nil build removes the
// builder. A table already built with it is kept until Remove.
func (l *TableLocator) Register(name string, build TableBuilder) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if build == nil {
		delete(l.builders, name)
		return
	}
	l.builders[name] = build
}

// Registered reports whether a builder is registered under name.
func (l *TableLocator) Registered(name string) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	_, ok := l.builders[name]
	return ok
}

// SetFallback sets the builder of the aliases no builder is registered
// for, TableLocator::setFallbackClassName; nil removes it. CakePHP falls
// back to a generic Table; gocake has none, because a table needs an
// entity type, so there is no fallback until one is set.
func (l *TableLocator) SetFallback(build TableBuilder) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fallback = build
}

// AllowFallback turns the fallback builder on or off,
// TableLocator::allowFallbackClass. With it off, an alias no builder is
// registered for is a *MissingTableClassError even when a fallback
// builder is set.
func (l *TableLocator) AllowFallback(allow bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.allowFallback = allow
}

// SetConfig stores the options alias is built with, TableLocator::setConfig;
// options given to GetWith win over them. Configuring an alias that is
// already built is a *TableConstructedError.
func (l *TableLocator) SetConfig(alias string, options TableOptions) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.Exists(alias) {
		return &TableConstructedError{Alias: alias}
	}
	l.config[alias] = options
	return nil
}

// Config returns the options SetConfig stored for alias; the zero
// options when there are none.
func (l *TableLocator) Config(alias string) TableOptions {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.config[alias]
}

// Configs returns a copy of every alias's stored options,
// TableLocator::getConfig() without an alias.
func (l *TableLocator) Configs() map[string]TableOptions {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return maps.Clone(l.config)
}

// GenericInstances returns the tables the fallback builder built, by
// alias, TableLocator::genericInstances.
func (l *TableLocator) GenericInstances() map[string]datasource.Repository {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return maps.Clone(l.generic)
}

// Remove forgets the table stored under alias and the options it was
// built with.
func (l *TableLocator) Remove(alias string) {
	l.RepositoryLocator.Remove(alias)
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.generic, alias)
}

// Clear forgets every stored table and every alias's configuration, as
// TableLocator::clear does. Registered builders and the fallback stay:
// they stand for PHP's classes, which clear does not unload.
func (l *TableLocator) Clear() {
	l.RepositoryLocator.Clear()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.generic = map[string]datasource.Repository{}
	l.config = map[string]TableOptions{}
}

// build is the RepositoryLocator's CreateFunc, TableLocator::createInstance:
// the table's alias is the alias without its plugin; options given to
// GetWith win over SetConfig's; the builder is the one registered under
// ClassName (default: the alias), else the fallback, which derives the
// table name from the class name.
func (l *TableLocator) build(alias string, options TableOptions) (datasource.Repository, error) {
	_, options.Alias = core.PluginSplit(alias, false, "")
	l.mu.RLock()
	if configured, ok := l.config[alias]; ok {
		options = mergeTableOptions(options, configured)
	}
	className := options.ClassName
	if className == "" {
		className = alias
	}
	build, ok := l.builders[className]
	fallback := !ok && l.allowFallback && l.fallback != nil
	if fallback {
		build = l.fallback
	}
	l.mu.RUnlock()
	if build == nil {
		return nil, &MissingTableClassError{Alias: className}
	}
	if fallback && options.Table == "" {
		_, name := core.PluginSplit(className, false, "")
		options.Table = utility.Underscore(name)
	}
	config := options.TableConfig
	config.RegistryAlias = alias
	repo, err := build(l, config)
	if err != nil || repo == nil || !fallback {
		return repo, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.generic[alias] = repo
	return repo, nil
}

// mergeTableOptions fills the unset fields of options from configured,
// PHP's `$options += $this->_config[$alias]`.
func mergeTableOptions(options, configured TableOptions) TableOptions {
	for _, f := range []struct{ dst, src *string }{
		{&options.ClassName, &configured.ClassName},
		{&options.Table, &configured.Table},
		{&options.Connection, &configured.Connection},
	} {
		if *f.dst == "" {
			*f.dst = *f.src
		}
	}
	if options.PrimaryKey == nil {
		options.PrimaryKey = configured.PrimaryKey
	}
	if options.DisplayField == nil {
		options.DisplayField = configured.DisplayField
	}
	if options.Validators == nil {
		options.Validators = configured.Validators
	}
	if options.EventManager == nil {
		options.EventManager = configured.EventManager
	}
	return options
}

// MissingTableClassError is returned when a TableLocator has no builder
// for a table and may not, or cannot, fall back, CakePHP's
// MissingTableClassException. Alias is the class name asked for: the
// ClassName option, or the alias.
type MissingTableClassError struct {
	Alias string
}

func (e *MissingTableClassError) Error() string {
	return fmt.Sprintf("Table class for alias `%s` could not be found.", e.Alias)
}

// TableConstructedError is returned by SetConfig for an alias whose
// table is already built (TableLocator::setConfig's DatabaseException).
type TableConstructedError struct {
	Alias string
}

func (e *TableConstructedError) Error() string {
	return fmt.Sprintf("You cannot configure `%s`, it has already been constructed.", e.Alias)
}

var (
	tablesMu sync.RWMutex
	tables   = NewTableLocator()
)

// Tables returns the application's table locator, the one registered as
// the "Table" repository type (TableRegistry::getTableLocator).
func Tables() *TableLocator {
	tablesMu.RLock()
	defer tablesMu.RUnlock()
	return tables
}

// SetTables makes l the application's table locator and registers it as
// the "Table" repository type, TableRegistry::setTableLocator. A nil
// locator panics.
func SetTables(l *TableLocator) {
	if l == nil {
		panic("orm: SetTables(nil)")
	}
	tablesMu.Lock()
	defer tablesMu.Unlock()
	tables = l
	datasource.AddFactoryLocator(datasource.DefaultModelType, l)
}

func init() {
	datasource.AddFactoryLocator(datasource.DefaultModelType, tables)
}

// ErrNoTableAlias is returned by LocatorAware.FetchTable when it is given
// no alias and has no default table (LocatorAwareTrait::fetchTable's
// UnexpectedValueException).
var ErrNoTableAlias = errors.New("orm: FetchTable needs an alias, or a default table set with SetDefaultTable")

// LocatorAware is CakePHP's LocatorAwareTrait as a struct to embed: it
// fetches tables by alias from a TableLocator, orm.Tables() unless
// SetTableLocator chose another. It is not safe for concurrent use; one
// belongs to one controller, command or service.
type LocatorAware struct {
	defaultTable string
	locator      *TableLocator
}

// SetDefaultTable sets the alias FetchTable fetches when given "", the
// trait's $defaultTable.
func (a *LocatorAware) SetDefaultTable(alias string) { a.defaultTable = alias }

// SetTableLocator sets the locator FetchTable uses.
func (a *LocatorAware) SetTableLocator(l *TableLocator) { a.locator = l }

// TableLocator returns the locator FetchTable uses: the one
// SetTableLocator set, else orm.Tables() at the time of the first call.
func (a *LocatorAware) TableLocator() *TableLocator {
	if a.locator == nil {
		a.locator = Tables()
	}
	return a.locator
}

// FetchTable returns the table registered or built under alias, or under
// the default table when alias is "" (ErrNoTableAlias when that is ""
// too), LocatorAwareTrait::fetchTable. Options go through
// TableLocator().GetWith.
func (a *LocatorAware) FetchTable(alias string) (datasource.Repository, error) {
	if alias == "" {
		alias = a.defaultTable
	}
	if alias == "" {
		return nil, ErrNoTableAlias
	}
	return a.TableLocator().Get(alias)
}

// TableContainer is a service source for core.Container that provides
// tables, CakePHP's TableContainer: delegated to, it answers ids that
// name a table class ("ArticlesTable", "Plugin.CommentsTable") with the
// table its locator builds for the alias without the suffix. It is safe
// for concurrent use.
type TableContainer struct {
	LocatorAware
	mu sync.RWMutex
}

// SetTableLocator sets the locator TableContainer uses, safely for
// concurrent use.
func (c *TableContainer) SetTableLocator(l *TableLocator) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.LocatorAware.SetTableLocator(l)
}

// TableLocator returns the locator TableContainer uses, initializing it
// to orm.Tables() once without a data race.
func (c *TableContainer) TableLocator() *TableLocator {
	c.mu.RLock()
	l := c.locator
	c.mu.RUnlock()
	if l != nil {
		return l
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.locator == nil {
		c.locator = Tables()
	}
	return c.locator
}

// Has reports whether id names a table class: it ends in "Table" and a
// builder is registered for the rest.
func (c *TableContainer) Has(id string) bool {
	name, ok := strings.CutSuffix(id, "Table")
	return ok && name != "" && c.TableLocator().Registered(name)
}

// Get returns the table that id names (see Has); an id that names none
// is an error.
func (c *TableContainer) Get(_ context.Context, id string) (any, error) {
	if !c.Has(id) {
		return nil, &MissingTableClassError{Alias: id}
	}
	table, err := c.TableLocator().Get(strings.TrimSuffix(id, "Table"))
	if err != nil {
		return nil, err
	}
	return table, nil
}

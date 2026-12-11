package datasource

import (
	"fmt"
	"reflect"
	"sync"
)

// Locator finds repositories by alias and keeps the instances it found,
// CakePHP's Locator\LocatorInterface. orm.TableLocator is the locator of
// the "Table" repository type. A Locator is safe for concurrent use.
//
// PHP's get() also takes an options array; gocake's Get does not,
// because what can be configured depends on the repository type (a
// table's options are an orm.TableOptions). A RepositoryLocator offers
// GetWith beside Get, typed by its options.
type Locator interface {
	// Get returns the repository registered or built under alias.
	Get(alias string) (Repository, error)
	// Set stores repo under alias, replacing an earlier one, and returns
	// it.
	Set(alias string, repo Repository) Repository
	// Exists reports whether an instance is stored under alias.
	Exists(alias string) bool
	// Remove forgets the instance stored under alias.
	Remove(alias string)
	// Clear forgets every stored instance.
	Clear()
}

// CreateFunc builds the repository for an alias that a RepositoryLocator
// has no instance of yet, AbstractLocator::createInstance. options are
// the ones given to GetWith (the zero O for Get).
type CreateFunc[O any] func(alias string, options O) (Repository, error)

// RepositoryLocator is CakePHP's AbstractLocator: it keeps one instance
// per alias and builds a missing one with its CreateFunc. O is the type
// of the options a repository is built with (struct{} for a locator that
// takes none); the options an instance was built with are kept, so that
// asking for it again with other options is an error. It is safe for
// concurrent use; create runs without the lock held, so it may call Get
// for the repositories the new one depends on. When two goroutines build
// the same alias at once, the first instance stored wins and both get it.
type RepositoryLocator[O any] struct {
	create CreateFunc[O]

	mu        sync.RWMutex
	instances map[string]Repository
	options   map[string]O
}

// NewRepositoryLocator returns a locator that builds missing repositories
// with create.
func NewRepositoryLocator[O any](create CreateFunc[O]) *RepositoryLocator[O] {
	return &RepositoryLocator[O]{create: create, instances: map[string]Repository{}, options: map[string]O{}}
}

// Get returns the instance stored under alias, building it with the zero
// options first when there is none. See GetWith.
func (l *RepositoryLocator[O]) Get(alias string) (Repository, error) {
	var none O
	return l.GetWith(alias, none)
}

// GetWith returns the instance stored under alias, building and storing
// it with options first when there is none, AbstractLocator::get. Asking
// for a stored instance with non-zero options that differ from the ones
// it was built with is a *RepositoryExistsError; zero options, or an
// instance stored by Set, never conflict. An error from the CreateFunc is
// returned and nothing is stored; a CreateFunc that returns no repository
// and no error is a *MissingModelError.
func (l *RepositoryLocator[O]) GetWith(alias string, options O) (Repository, error) {
	l.mu.RLock()
	repo, ok, err := l.stored(alias, options)
	l.mu.RUnlock()
	if ok {
		return repo, err
	}
	repo, err = l.create(alias, options)
	if err != nil {
		return nil, err
	}
	if repo == nil {
		return nil, &MissingModelError{Model: alias}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if stored, ok, err := l.stored(alias, options); ok {
		return stored, err
	}
	l.instances[alias] = repo
	l.options[alias] = options
	return repo, nil
}

// stored returns the instance kept under alias, or the conflict between
// options and the ones it was built with; ok is false when there is no
// instance. The caller holds the lock.
func (l *RepositoryLocator[O]) stored(alias string, options O) (Repository, bool, error) {
	repo, ok := l.instances[alias]
	if !ok {
		return nil, false, nil
	}
	built, hasOptions := l.options[alias]
	if hasOptions && !reflect.ValueOf(&options).Elem().IsZero() && !reflect.DeepEqual(built, options) {
		return nil, true, &RepositoryExistsError{Alias: alias}
	}
	return repo, true, nil
}

// Set stores repo under alias and returns it.
func (l *RepositoryLocator[O]) Set(alias string, repo Repository) Repository {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.instances[alias] = repo
	return repo
}

// Exists reports whether an instance is stored under alias.
func (l *RepositoryLocator[O]) Exists(alias string) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	_, ok := l.instances[alias]
	return ok
}

// Remove forgets the instance stored under alias.
func (l *RepositoryLocator[O]) Remove(alias string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.instances, alias)
	delete(l.options, alias)
}

// Clear forgets every stored instance.
func (l *RepositoryLocator[O]) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.instances = map[string]Repository{}
	l.options = map[string]O{}
}

// RepositoryExistsError is returned by GetWith when an instance is
// already stored under Alias with other options, AbstractLocator::get's
// CakeException.
type RepositoryExistsError struct {
	Alias string
}

func (e *RepositoryExistsError) Error() string {
	return fmt.Sprintf("You cannot configure `%s`, it already exists in the registry.", e.Alias)
}

// The factory locator: CakePHP's static FactoryLocator, the locator of
// each repository type ("Table" and any an application adds).
var (
	factoriesMu sync.RWMutex
	factories   = map[string]Locator{}
)

// AddFactoryLocator registers the locator of a repository type,
// FactoryLocator::add. Package orm registers "Table" when it is
// imported.
func AddFactoryLocator(repositoryType string, factory Locator) {
	factoriesMu.Lock()
	defer factoriesMu.Unlock()
	factories[repositoryType] = factory
}

// DropFactoryLocator removes the locator of a repository type,
// FactoryLocator::drop. Dropping a type that is not registered does
// nothing.
func DropFactoryLocator(repositoryType string) {
	factoriesMu.Lock()
	defer factoriesMu.Unlock()
	delete(factories, repositoryType)
}

// FactoryLocator returns the locator of a repository type, FactoryLocator::get.
// An unregistered type is an *UnknownRepositoryTypeError.
func FactoryLocator(repositoryType string) (Locator, error) {
	factoriesMu.RLock()
	defer factoriesMu.RUnlock()
	if f, ok := factories[repositoryType]; ok {
		return f, nil
	}
	return nil, &UnknownRepositoryTypeError{Type: repositoryType}
}

// UnknownRepositoryTypeError is returned for a repository type no locator
// is registered for (FactoryLocator::get's InvalidArgumentException).
type UnknownRepositoryTypeError struct {
	Type string
}

func (e *UnknownRepositoryTypeError) Error() string {
	return fmt.Sprintf("Unknown repository type `%s`. Make sure you register a type before trying to use it.", e.Type)
}

// MissingModelError is returned when a locator cannot find or build a
// repository, CakePHP's MissingModelException.
type MissingModelError struct {
	// Model is the alias that was asked for ("Articles").
	Model string
	// Type is the repository type ("Table"); "" when the locator that
	// failed does not know it.
	Type string
}

func (e *MissingModelError) Error() string {
	if e.Type == "" {
		return fmt.Sprintf("Model class `%s` could not be found.", e.Model)
	}
	return fmt.Sprintf("Model class `%s` of type `%s` could not be found.", e.Model, e.Type)
}

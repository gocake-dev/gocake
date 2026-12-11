package datasource

import "errors"

// ErrModelClassEmpty is returned by ModelAware.FetchModel when neither a
// model nor a default model class is given.
var ErrModelClassEmpty = errors.New("Default modelClass is empty") //nolint:staticcheck // CakePHP's message, kept as it is

// DefaultModelType is the repository type ModelAware fetches when none is
// set: the tables of package orm.
const DefaultModelType = "Table"

// ModelAware is CakePHP's ModelAwareTrait: a type embeds it to fetch
// repositories by name ("Articles", "Plugin.Comments") from the locator
// of a repository type. Its zero value fetches tables from the locator
// registered for "Table" (AddFactoryLocator). A ModelAware belongs to one
// object, such as one controller serving one request, and is not safe for
// concurrent use.
type ModelAware struct {
	modelClass    string
	modelClassSet bool
	modelType     string
	factories     map[string]Locator
}

// SetDefaultModelClass sets the model FetchModel fetches when given none,
// unless one was set before (PHP's _setModelClass, which assigns with
// ??=). A controller sets its own name.
func (m *ModelAware) SetDefaultModelClass(name string) {
	if m.modelClassSet {
		return
	}
	m.modelClass, m.modelClassSet = name, true
}

// ModelClass returns the default model and whether one was set.
func (m *ModelAware) ModelClass() (string, bool) {
	return m.modelClass, m.modelClassSet
}

// ModelType returns the repository type FetchModel uses when given none;
// DefaultModelType unless SetModelType changed it.
func (m *ModelAware) ModelType() string {
	if m.modelType == "" {
		return DefaultModelType
	}
	return m.modelType
}

// SetModelType sets the repository type FetchModel uses when given none.
func (m *ModelAware) SetModelType(modelType string) {
	m.modelType = modelType
}

// ModelFactory sets the locator this object uses for a repository type,
// ahead of the one registered with AddFactoryLocator (ModelAwareTrait's
// modelFactory). PHP also accepts a callable; in Go a Locator is the one
// form (a RepositoryLocator wraps a function).
func (m *ModelAware) ModelFactory(repositoryType string, factory Locator) {
	if m.factories == nil {
		m.factories = map[string]Locator{}
	}
	m.factories[repositoryType] = factory
}

// FetchModel returns the repository named modelClass ("" is the default
// model class) of type modelType ("" is ModelType()). The name, plugin
// prefix included, is what the type's locator is asked for. The locator
// is the one set with ModelFactory, else the registered one
// (FactoryLocator).
// Errors: ErrModelClassEmpty without a name, *UnknownRepositoryTypeError
// for a type without a locator, the locator's own error, and
// *MissingModelError when the locator returns no repository.
func (m *ModelAware) FetchModel(modelClass, modelType string) (Repository, error) {
	if modelClass == "" {
		modelClass = m.modelClass
	}
	if modelClass == "" {
		return nil, ErrModelClassEmpty
	}
	if modelType == "" {
		modelType = m.ModelType()
	}
	factory, ok := m.factories[modelType]
	if !ok {
		var err error
		if factory, err = FactoryLocator(modelType); err != nil {
			return nil, err
		}
	}
	repo, err := factory.Get(modelClass)
	if err != nil {
		return nil, err
	}
	if repo == nil {
		return nil, &MissingModelError{Model: modelClass, Type: modelType}
	}
	return repo, nil
}

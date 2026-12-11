package orm

import (
	"context"
	"maps"
)

// FindOrCreateOption is an option of FindOrCreate and FindOrCreateQuery:
// NewData, NoDefaults, or one of the save options Atomic, CheckRules and
// WithOption, which the save of a new entity gets.
type FindOrCreateOption interface{ applyFindOrCreate(*findOrCreateOptions) }

// findOrCreateOptions is the resolved set of FindOrCreate's options.
type findOrCreateOptions struct {
	// data is NewData's map, merged under the search conditions.
	data map[string]any
	// noDefaults is NoDefaults ('defaults' => false).
	noDefaults bool
	// save are the options the new entity is saved with.
	save []SaveOption
}

type findOrCreateOptionFunc func(*findOrCreateOptions)

func (f findOrCreateOptionFunc) applyFindOrCreate(o *findOrCreateOptions) { f(o) }

// NewData gives FindOrCreate data for a new entity besides the search
// conditions (CakePHP's array $callback): the entity is patched with the
// conditions and data, data winning when both name a field (PHP's
// $callback + $search).
// With FindOrCreateQuery the entity is patched with data alone.
// NoDefaults leaves data out too. The keys are columns, as
// PatchEntity's.
func NewData(data map[string]any) FindOrCreateOption {
	return findOrCreateOptionFunc(func(o *findOrCreateOptions) {
		if o.data == nil {
			o.data = map[string]any{}
		}
		maps.Copy(o.data, data)
	})
}

// NoDefaults makes FindOrCreate leave the search conditions (and
// NewData's data) out of a new entity, 'defaults' => false: only the
// fill callback sets its fields.
func NoDefaults() FindOrCreateOption {
	return findOrCreateOptionFunc(func(o *findOrCreateOptions) { o.noDefaults = true })
}

func (a AtomicOption) applyFindOrCreate(o *findOrCreateOptions) { o.save = append(o.save, a) }

func (c CheckRulesOption) applyFindOrCreate(o *findOrCreateOptions) { o.save = append(o.save, c) }

func (v OptionValue) applyFindOrCreate(o *findOrCreateOptions) { o.save = append(o.save, v) }

// FindOrCreate returns the first row matching the conditions search (a
// Where map), or creates it, Table::findOrCreate. When no row matches, a
// new entity is patched with search (and NewData's data) as request
// data, every key accessible, validated with the default validator;
// then fill, when not nil, sets what else it needs (with the context of
// the transaction; an error from it is returned and rolls the
// transaction back); then it is saved
// with the save options given (Atomic, CheckRules, WithOption). An
// entity that cannot be saved is a *PersistenceFailedError with
// Operation "findOrCreate", listing its errors. Search keys with an
// operator ("title LIKE") are conditions but no column, so a new entity
// ignores them, as PatchEntity ignores unknown keys.
//
// The find and the save run in one transaction unless Atomic(false) is
// given. Model.afterSaveCommit is dispatched once it committed (and not
// inside a caller's transaction), for the entity found as well as for
// the one created, as CakePHP does; with Atomic(false) a created
// entity's Save has dispatched it already, so FindOrCreate does it only
// for a found entity.
func (t *Table[E]) FindOrCreate(ctx context.Context, search map[string]any, fill func(context.Context, *E) error, opts ...FindOrCreateOption) (*E, error) {
	o := newFindOrCreateOptions(opts)
	var data map[string]any
	if o.data != nil || len(search) > 0 {
		// PHP's $callback + $search: NewData's value wins for a field
		// both name.
		data = maps.Clone(search)
		if data == nil {
			data = map[string]any{}
		}
		maps.Copy(data, o.data)
	}
	return t.findOrCreate(ctx, func() *Query[E] { return t.Find().Where(search) }, data, fill, o)
}

// FindOrCreateQuery is FindOrCreate with a query of the table as the
// search (Table::findOrCreate given a SelectQuery or a callable that
// shapes one): the first row it returns is the result. A new entity is
// patched with NewData's data only, the query's conditions being no
// request data. The query runs inside FindOrCreate's transaction.
func (t *Table[E]) FindOrCreateQuery(ctx context.Context, search *Query[E], fill func(context.Context, *E) error, opts ...FindOrCreateOption) (*E, error) {
	o := newFindOrCreateOptions(opts)
	return t.findOrCreate(ctx, func() *Query[E] { return search }, o.data, fill, o)
}

func newFindOrCreateOptions(opts []FindOrCreateOption) *findOrCreateOptions {
	o := &findOrCreateOptions{}
	for _, opt := range opts {
		opt.applyFindOrCreate(o)
	}
	return o
}

// findOrCreate is Table::findOrCreate: _processFindOrCreate in the
// transaction (none with Atomic(false)), then afterSaveCommit.
func (t *Table[E]) findOrCreate(ctx context.Context, query func() *Query[E], data map[string]any, fill func(context.Context, *E) error, o *findOrCreateOptions) (*E, error) {
	conn, err := t.Connection()
	if err != nil {
		return nil, err
	}
	so := newSaveOptions(o.save)
	atomic := so.isAtomic()
	var (
		entity  *E
		created bool
	)
	process := func(ctx context.Context) error {
		entity, created, err = t.processFindOrCreate(ctx, query(), data, fill, o, so)
		return err
	}
	if atomic {
		err = conn.Transactional(ctx, process)
	} else {
		err = process(ctx)
	}
	if err != nil {
		return nil, err
	}
	if !conn.InTransaction(ctx) && (atomic || !created) {
		_, err = t.dispatch(detachOperation(ctx), EventAfterSaveCommit, map[string]any{"entity": entity, "isNew": created, "options": so.eventOptions()})
		err = wrapAfterCommit(EventAfterSaveCommit, err)
	}
	return entity, err
}

// processFindOrCreate is Table::_processFindOrCreate: the first row of
// the query, or a new entity built and saved. created says which.
func (t *Table[E]) processFindOrCreate(ctx context.Context, query *Query[E], data map[string]any, fill func(context.Context, *E) error, o *findOrCreateOptions, so *saveOptions) (*E, bool, error) {
	row, err := query.First(ctx)
	if err != nil || row != nil {
		return row, false, err
	}
	entity := new(E)
	if !o.noDefaults && data != nil {
		access := make(map[string]bool, len(data))
		for k := range data {
			access[k] = true
		}
		if err := t.PatchEntity(ctx, entity, data, AccessibleFields(access)); err != nil {
			return nil, false, err
		}
	}
	if fill != nil {
		if err := fill(ctx, entity); err != nil {
			return nil, false, err
		}
	}
	saved, err := t.save(ctx, entity, so)
	if err != nil {
		return nil, false, err
	}
	if !saved {
		return nil, false, newPersistenceFailedError(entity, "findOrCreate")
	}
	return entity, true, nil
}

package orm

import (
	"context"
	"errors"
	"maps"
	"slices"
)

// UnlinkOption changes what an association's Unlink does, as the
// $options of CakePHP's HasMany::unlink and BelongsToMany::unlink:
// UnlinkKeepProperty, Atomic, CheckRules and WithOption (whose values
// reach the deletes Unlink runs).
type UnlinkOption interface{ applyUnlink(*unlinkOptions) }

// unlinkOptions holds the $options of an Unlink: the caller's values,
// under the keys CakePHP uses ("cleanProperty", "checkRules", ...).
type unlinkOptions struct {
	values Options
}

// set stores one value.
func (o *unlinkOptions) set(key string, value any) {
	if o.values == nil {
		o.values = Options{}
	}
	o.values[key] = value
}

// newUnlinkOptions applies opts.
func newUnlinkOptions(opts []UnlinkOption) unlinkOptions {
	var o unlinkOptions
	for _, opt := range opts {
		opt.applyUnlink(&o)
	}
	return o
}

// deleteOptions is the Options of the deletes Unlink runs: the caller's
// values, with CakePHP's defaults (atomic, checkRules, _primary and
// cleanProperty true) for the keys the caller did not give, as
// $options += [...] fills them.
func (o unlinkOptions) deleteOptions() Options {
	d := maps.Clone(o.values)
	if d == nil {
		d = Options{}
	}
	for _, k := range []string{"atomic", "checkRules", "_primary", "cleanProperty"} {
		if _, set := d[k]; !set {
			d[k] = true
		}
	}
	return d
}

// cleansProperty reports whether Unlink takes the unlinked entities out
// of the source's property: unless cleanProperty is false.
func (o unlinkOptions) cleansProperty() bool {
	clean, ok := o.values["cleanProperty"].(bool)
	return !ok || clean
}

// keepProperty is the UnlinkOption UnlinkKeepProperty returns.
type keepProperty struct{}

func (keepProperty) applyUnlink(o *unlinkOptions) { o.set("cleanProperty", false) }

// UnlinkKeepProperty leaves the unlinked entities in the source entity's
// property, CakePHP's 'cleanProperty' => false; by default Unlink takes
// them out.
func UnlinkKeepProperty() UnlinkOption { return keepProperty{} }

// Link associates source with each of targets, HasMany::link: the targets
// are appended to source's property (a stored target whose primary key
// the property already holds is skipped, a new one never is), and every
// entity of the property is saved with source's binding key in its
// foreign key, as Save's append strategy does, in one transaction; opts
// are the targets' save options. Link does not check that a link is
// unique.
//
//	ok, err := authorArticles.Link(ctx, author, articles)
//
// The saved entities are those in source's property, which is clean
// afterwards; targets itself is not changed. When a target cannot be
// saved (false, or an error) the transaction is rolled back and the
// entities in the property are restored as a failed Save leaves them,
// the one that failed keeping its errors; the property keeps the
// appended list, as CakePHP's does.
func (a *HasMany[S, T]) Link(ctx context.Context, source *S, targets []T, opts ...SaveOption) (bool, error) {
	slot := a.slot(source)
	list := slices.Clone(*slot)
	if len(list) == 0 {
		list = slices.Clone(targets)
	} else {
		// HasMany::link compares the whole primary key, extract($pkFields).
		held := map[string]bool{}
		for i := range list {
			held[tupleKey(columnValues(&list[i], a.target.primaryKey))] = true
		}
		for i := range targets {
			pk := tupleKey(columnValues(&targets[i], a.target.primaryKey))
			if a.target.IsNew(&targets[i]) || !held[pk] {
				list = append(list, targets[i])
			}
		}
	}
	*slot = list
	for i := range *slot {
		cloneEntityState(&(*slot)[i])
	}
	return a.persist(ctx, source, SaveAppend, newSaveOptions(opts))
}

// Replace makes targets the only entities linked to source,
// HasMany::replace: source's property is set to targets and saved with
// the replace strategy whatever SaveStrategy says, so that source's rows
// not among targets are unlinked (their foreign key set to NULL, or
// deleted, as SaveReplace does), the others saved with source's key. A
// stored target is kept as it is, not unlinked and linked again; opts are
// the targets' save options. Unlike CakePHP's, the unlinking and the
// saves run in one transaction, so a target that cannot be saved leaves
// the rows as they were. Inside a caller's transaction a refused delete
// of the unlinking (CascadeCallbacks) makes Replace return false without
// making the caller's commit fail, as Unlink; a target's failed atomic
// save still does, as Save's own transaction does.
//
//	ok, err := authorArticles.Replace(ctx, author, []Article{first, third})
//
// On success the property holds the saved entities and is clean; on
// failure it holds targets, restored as a failed Save leaves them.
func (a *HasMany[S, T]) Replace(ctx context.Context, source *S, targets []T, opts ...SaveOption) (bool, error) {
	slot := a.slot(source)
	*slot = slices.Clone(targets)
	for i := range *slot {
		cloneEntityState(&(*slot)[i])
	}
	return a.persist(ctx, source, SaveReplace, newSaveOptions(opts))
}

// persist saves the entities of source's property with strategy in one
// transaction, the saveAssociated that link and replace call; on success
// the property is clean (setDirty false). A panic during the transaction
// rolls the journal back before propagating, as transactionalSave does.
func (a *HasMany[S, T]) persist(ctx context.Context, source *S, strategy SaveStrategy, o *saveOptions) (bool, error) {
	conn, err := a.target.Connection()
	if err != nil {
		return false, err
	}
	journal, owner, ctx := beginJournal(ctx)
	save := func(ctx context.Context) error {
		ok, err := a.saveTargets(ctx, source, o, strategy)
		if err == nil && !ok {
			err = errSaveAborted
		}
		return err
	}
	run := func() error {
		if owner {
			defer func() {
				if r := recover(); r != nil {
					journal.rollback()
					panic(r)
				}
			}()
		}
		// Link is HasMany::link's transactional, whose false rolls back a
		// caller's transaction too; Replace has none in CakePHP, so its
		// unlink's refused delete (deleteMany's failed entity) must not.
		if strategy == SaveReplace {
			return transactionalList(ctx, conn, errSaveAborted, save)
		}
		return conn.Transactional(ctx, save)
	}
	err = run()
	if err != nil {
		if owner {
			journal.rollback()
		}
		if errors.Is(err, errSaveAborted) {
			return false, nil
		}
		return false, err
	}
	if d, ok := any(source).(DirtyTracker); ok {
		d.SetDirty(a.config.Property, false)
	}
	return true, nil
}

// Unlink removes the links between source and each of targets,
// HasMany::unlink: the rows whose primary key and foreign key are those
// of a target (and that meet the association's Conditions) get a NULL
// foreign key, or are deleted when the association is Dependent or the
// foreign key column is NOT NULL (one by one through the target table
// with CascadeCallbacks, in one transaction; a delete the target refuses
// makes Unlink return false and rolls the others back). Inside a
// caller's transaction a refused delete does not make the caller's
// commit fail, as DeleteMany's does not: without save points the
// deletes before it stay in that transaction. The targets must
// be stored rows with their keys; no targets unlinks nothing.
//
//	ok, err := authorArticles.Unlink(ctx, author, author.Articles)
//
// The unlinked entities are then taken out of source's property, matched
// by primary key (CakePHP compares the objects; Go's targets are copies),
// unless UnlinkKeepProperty is given; the property is clean afterwards.
func (a *HasMany[S, T]) Unlink(ctx context.Context, source *S, targets []T, opts ...UnlinkOption) (bool, error) {
	options := newUnlinkOptions(opts)
	if len(targets) == 0 {
		return true, nil
	}
	conn, err := a.target.Connection()
	if err != nil {
		return false, err
	}
	removed := map[string]bool{}
	pk := a.target.primaryKey
	or := make([]func(field func(string) string) map[string]any, len(targets))
	for i := range targets {
		keys, fks := columnValues(&targets[i], pk), columnValues(&targets[i], a.config.ForeignKey)
		or[i] = func(field func(string) string) map[string]any {
			c := keyEquals(pk, keys, field)
			maps.Copy(c, keyEquals(a.config.ForeignKey, fks, field))
			return c
		}
		removed[tupleKey(keys)] = true
	}
	delOpts := options.deleteOptions()
	runUnlink := func(ctx context.Context) error {
		ok, err := a.unlinkWhere(ctx, delOpts, func(field func(string) string) map[string]any {
			conditions := make([]any, len(or))
			for i, c := range or {
				conditions[i] = c(field)
			}
			return map[string]any{"OR": conditions}
		})
		if err == nil && !ok {
			err = errSaveAborted
		}
		return err
	}
	if delOpts.atomicOf() {
		err = transactionalList(ctx, conn, errSaveAborted, runUnlink)
	} else {
		err = runUnlink(ctx)
	}
	if err != nil {
		if errors.Is(err, errSaveAborted) {
			return false, nil
		}
		return false, err
	}
	slot := a.slot(source)
	if options.cleansProperty() && *slot != nil {
		*slot = slices.DeleteFunc(slices.Clone(*slot), func(t T) bool {
			return removed[tupleKey(columnValues(&t, pk))]
		})
	}
	if d, ok := any(source).(DirtyTracker); ok {
		d.SetDirty(a.config.Property, false)
	}
	return true, nil
}

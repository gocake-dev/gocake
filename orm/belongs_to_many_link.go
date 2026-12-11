package orm

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
)

// ErrSourceNotPersisted is returned by a belongsToMany's Link and Unlink
// for a source entity that has no primary key yet, CakePHP's
// InvalidArgumentException from _checkPersistenceStatus.
var ErrSourceNotPersisted = errors.New("orm: source entity needs to be persisted before links can be created or removed")

// ErrTargetNotPersisted is returned by a belongsToMany's Link and Unlink
// when one of the targets has no primary key yet.
var ErrTargetNotPersisted = errors.New("orm: cannot link entities that have not been persisted yet")

// checkPersisted is BelongsToMany::_checkPersistenceStatus: the source and
// every target must be stored (IsNew false: their keys are set).
func (a *BelongsToMany[S, T]) checkPersisted(source *S, targets []T) error {
	if a.source.IsNew(source) {
		return ErrSourceNotPersisted
	}
	for i := range targets {
		if a.target.IsNew(&targets[i]) {
			return ErrTargetNotPersisted
		}
	}
	return nil
}

// Link creates the links between source and each of targets in the
// junction table, BelongsToMany::link. Source and targets must be stored
// (ErrSourceNotPersisted, ErrTargetNotPersisted); the targets are not
// saved, only their links. They are appended to source's property (Link
// does not look for them there), which is marked dirty, and the links are written in one
// transaction: with Through, each target's junction entity (the one it
// holds in its junction property, or a new one) is saved with the
// source's and the target's keys through the junction table's Save and
// opts, so its rules and events run and a link that already exists is
// updated, not inserted again (Save's check for an existing key); the
// property's copies of the targets then hold their saved junction
// entities. Without Through the links that do not exist yet are inserted.
//
//	ok, err := articleTags.Link(ctx, article, []Tag{*tag})
//
// When the junction table's Save returns false, Link returns false, the
// transaction is rolled back and the junction entities are restored as a
// failed Save leaves them; the property keeps the appended targets, as
// CakePHP's does. targets itself is not changed.
func (a *BelongsToMany[S, T]) Link(ctx context.Context, source *S, targets []T, opts ...SaveOption) (bool, error) {
	if err := a.checkPersisted(source, targets); err != nil {
		return false, err
	}
	slot := a.slot(source)
	start := len(*slot)
	*slot = append(slices.Clone(*slot), targets...)
	for i := start; i < len(*slot); i++ {
		cloneEntityState(&(*slot)[i])
	}
	if d, ok := any(source).(DirtyTracker); ok {
		// link's $sourceEntity->set($property, $links)
		d.SetDirty(a.config.Property, true)
	}
	linked := (*slot)[start:]
	key, _ := a.sourceKeyValues(source)
	conn, err := a.junctionConnection()
	if err != nil {
		return false, err
	}
	tks := a.targetKeys()
	o := newSaveOptions(opts)
	journal, owner, ctx := beginJournal(ctx)
	run := func() error {
		if owner {
			defer func() {
				if r := recover(); r != nil {
					journal.rollback()
					panic(r)
				}
			}()
		}
		return conn.Transactional(ctx, func(ctx context.Context) error {
			if a.through == nil {
				return a.insertLinks(ctx, conn, key, linked)
			}
			for i := range linked {
				tk := columnValues(&linked[i], tks)
				ok, err := a.saveLink(ctx, &linked[i], key, tk, o)
				if err != nil {
					return err
				}
				// With Atomic(false) a refused link does not stop the
				// others (_saveLinks).
				if !ok && o.isAtomic() {
					return errSaveAborted
				}
			}
			return nil
		})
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
	return true, nil
}

// ReplaceLinks makes targets the source's links, BelongsToMany::
// replaceLinks: source's property is set to (a copy of) targets, the
// links of the source the association covers (its conditions and finder,
// as Find sees them) whose target is not among targets are deleted, and
// every target is saved and linked as a SaveReplace save does
// (saveAssociated), whatever the association's SaveStrategy: a new
// target is inserted, a stored one keeps its link, and a target holding a
// junction entity with other keys gets that entity saved as its link.
// Links the association does not cover stay. With Through the deleted
// links go through the junction table's Delete, so its rules and events
// run. Everything happens in one transaction on the junction's
// connection; on success the property is clean.
//
//	ok, err := articleTags.ReplaceLinks(ctx, article, []Tag{*kept, {Name: "new"}})
//
// The source needs its primary key (ErrNoSourceKey); the targets may be
// new. opts are the targets' save options (SaveAssociated() saves none of
// their associations). False from a target's or a junction row's save or
// delete rolls everything back and returns false; the property keeps
// targets with the failing entity's errors, as HasMany.Replace leaves it
// (CakePHP's caller sees the errors on the objects it passed; Go's
// targets are copies, so targets itself is not changed).
func (a *BelongsToMany[S, T]) ReplaceLinks(ctx context.Context, source *S, targets []T, opts ...SaveOption) (bool, error) {
	if _, ok := a.sourceKeyValues(source); !ok {
		return false, ErrNoSourceKey
	}
	slot := a.slot(source)
	*slot = slices.Clone(targets)
	for i := range *slot {
		cloneEntityState(&(*slot)[i])
	}
	conn, err := a.junctionConnection()
	if err != nil {
		return false, err
	}
	o := newSaveOptions(opts)
	journal, owner, ctx := beginJournal(ctx)
	run := func() error {
		if owner {
			defer func() {
				if r := recover(); r != nil {
					journal.rollback()
					panic(r)
				}
			}()
		}
		return conn.Transactional(ctx, func(ctx context.Context) error {
			ok, err := a.saveLinks(ctx, source, o, true)
			if err == nil && !ok {
				err = errSaveAborted
			}
			return err
		})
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
	return true, nil
}

// insertLinks inserts the junction rows between the source key and the
// targets that are not linked to it yet, what the junction table's Save
// does for each link when the junction has no table of its own.
func (a *BelongsToMany[S, T]) insertLinks(ctx context.Context, conn *database.Connection, key []any, targets []T) error {
	tks := a.targetKeys()
	var keys [][]any
	var filterKeys []any
	for i := range targets {
		tk := columnValues(&targets[i], tks)
		keys = append(keys, tk)
		filterKeys = append(filterKeys, filterValue(tk))
	}
	if len(keys) == 0 {
		return nil
	}
	names, types, err := a.junctionKeyTypes(ctx, "")
	if err != nil {
		return err
	}
	inCond, err := keysCondition(a.targetForeignKeys, filterKeys)
	if err != nil {
		return fmt.Errorf("%s: %w", a.name, err)
	}
	sel := conn.SelectQuery().SetTypeBuilder(types.buildType).SetDefaultTypes(names).From(a.junction).
		Where(keyEquals(a.foreignKeys, key, unqualified)).
		Where(inCond)
	for _, tfk := range a.targetForeignKeys {
		sel.Select(tfk)
	}
	rows, err := sel.Execute(ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", a.name, err)
	}
	values, err := rows.FetchAllNum()
	if err != nil {
		return fmt.Errorf("%s: %w", a.name, err)
	}
	existing := map[string]bool{}
	for _, row := range values {
		vals := make([]any, len(a.targetForeignKeys))
		for i, tfk := range a.targetForeignKeys {
			v, err := rowValue(types, tfk, row[i])
			if err != nil {
				return fmt.Errorf("%s: %w", a.name, err)
			}
			vals[i] = v
		}
		existing[tupleKey(vals)] = true
	}
	for _, tk := range keys {
		tkKey := tupleKey(tk)
		if existing[tkKey] {
			continue
		}
		existing[tkKey] = true
		cols, row := a.junctionRowMap(key, tk)
		_, err := conn.InsertQuery(a.junction).SetTypeBuilder(types.buildType).SetDefaultTypes(names).
			Insert(cols...).Values(row).Execute(ctx)
		if err != nil {
			return fmt.Errorf("%s: %w", a.name, err)
		}
	}
	return nil
}

// Unlink removes the links between source and each of targets,
// BelongsToMany::unlink; the targets themselves stay. Source and targets
// must be stored (ErrSourceNotPersisted, ErrTargetNotPersisted). With
// Through the junction entities are collected as _collectJointEntities
// does, the one a target holds in its junction property or else the
// junction rows holding the source's and the target's keys, and deleted
// one by one through the junction table's Delete in one transaction (its
// rules and events run); a delete that returns false makes Unlink return
// false and rolls the others back. Without Through the junction rows
// holding the keys are deleted with one statement. The association's
// conditions do not narrow what is unlinked.
//
//	ok, err := articleTags.Unlink(ctx, article, article.Tags[:1])
//
// The unlinked targets are then taken out of source's property, matched
// by primary key (CakePHP compares the objects; Go's targets are copies),
// and the property is clean, unless UnlinkKeepProperty is given or the
// property is empty; a failed Unlink leaves the property alone.
func (a *BelongsToMany[S, T]) Unlink(ctx context.Context, source *S, targets []T, opts ...UnlinkOption) (bool, error) {
	options := newUnlinkOptions(opts)
	if err := a.checkPersisted(source, targets); err != nil {
		return false, err
	}
	key, _ := a.sourceKeyValues(source)
	tks := a.targetKeys()
	removed := map[string]bool{}
	var filterKeys []any
	for i := range targets {
		tk := columnValues(&targets[i], tks)
		removed[tupleKey(tk)] = true
		filterKeys = append(filterKeys, filterValue(tk))
	}
	conn, err := a.junctionConnection()
	if err != nil {
		return false, err
	}
	delOpts := options.deleteOptions()
	runUnlink := func(ctx context.Context) error {
		if a.through == nil {
			if len(filterKeys) == 0 {
				return nil
			}
			names, types, err := a.junctionKeyTypes(ctx, "")
			if err != nil {
				return err
			}
			inCond, err := keysCondition(a.targetForeignKeys, filterKeys)
			if err != nil {
				return fmt.Errorf("%s: %w", a.name, err)
			}
			_, err = conn.DeleteQuery(a.junction).SetTypeBuilder(types.buildType).SetDefaultTypes(names).
				Where(keyEquals(a.foreignKeys, key, unqualified)).
				Where(inCond).Execute(ctx)
			if err != nil {
				return fmt.Errorf("%s: %w", a.name, err)
			}
			return nil
		}
		joints, err := a.jointEntities(ctx, key, targets)
		if err != nil {
			return err
		}
		for _, j := range joints {
			ok, err := a.through.deleteJunction(ctx, j, delOpts)
			if err != nil {
				return fmt.Errorf("%s: %w", a.name, err)
			}
			if !ok {
				return errDeleteAborted
			}
		}
		return nil
	}
	if delOpts.atomicOf() {
		err = conn.Transactional(ctx, runUnlink)
	} else {
		err = runUnlink(ctx)
	}
	if errors.Is(err, errDeleteAborted) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	slot := a.slot(source)
	if !options.cleansProperty() || len(*slot) == 0 {
		return true, nil
	}
	*slot = slices.DeleteFunc(slices.Clone(*slot), func(t T) bool {
		tk := columnValues(&t, tks)
		return removed[tupleKey(tk)]
	})
	if d, ok := any(source).(DirtyTracker); ok {
		d.SetDirty(a.config.Property, false)
	}
	return true, nil
}

// jointEntities returns the junction entities between the source key and
// targets, BelongsToMany::_collectJointEntities: the one a target holds in
// its junction property when that entity is a stored row of this link
// (storedJoint), then the junction rows read for the other targets (by
// the two key columns, through the junction table's Find, so its
// Model.beforeFind runs).
func (a *BelongsToMany[S, T]) jointEntities(ctx context.Context, key []any, targets []T) ([]any, error) {
	tks := a.targetKeys()
	var joints, missing []any
	for i := range targets {
		tk := columnValues(&targets[i], tks)
		if j := a.joint(&targets[i]); j != nil && a.storedJoint(j, key, tk) {
			joints = append(joints, j)
			continue
		}
		missing = append(missing, filterValue(tk))
	}
	if len(missing) == 0 {
		return joints, nil
	}
	alias := a.through.Alias()
	qual := func(c string) string { return alias + "." + c }
	inCond, err := keysCondition(qualify(a.targetForeignKeys, qual), missing)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", a.name, err)
	}
	found, err := a.through.findJunctions(ctx, keyEquals(a.foreignKeys, key, qual), inCond)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", a.name, err)
	}
	return append(joints, found...), nil
}

// storedJoint reports whether the junction entity j can be deleted as the
// row of the link between the source key and the target key tk: it was
// read or saved (a cleaned DirtyTracker), its primary key was not changed
// since, and it names the link. CakePHP deletes whatever entity the
// target holds (and fails on a new one); gocake's entities have no new
// flag and their fields are open to marshalling, so a _joinData sent by a
// client could otherwise name another source's row by its id (REV-144).
func (a *BelongsToMany[S, T]) storedJoint(j any, key, tk []any) bool {
	d, ok := j.(DirtyTracker)
	if !ok || handBuilt(j) || !a.jointLinks(j, key, tk) {
		return false
	}
	for _, column := range a.through.PrimaryKey() {
		if d.IsDirty(column) {
			return false
		}
	}
	return true
}

// junctionConnection is the connection the junction rows are written on:
// Through's, else the source table's.
func (a *BelongsToMany[S, T]) junctionConnection() (*database.Connection, error) {
	if a.through != nil {
		return a.through.Connection()
	}
	// An implicit junction table gets the source's connection
	// (BelongsToMany::junction).
	return a.source.Connection()
}

// junctionTypes returns the junction table's column types: Through's,
// or for an implicit junction those reflected from its table on the
// junction connection, as CakePHP's generated junction Table reflects
// its schema. The junction keys are bound and read with them, so that a
// binary UUID key is written as its 16 bytes and read as its text.
func (a *BelongsToMany[S, T]) junctionTypes(ctx context.Context) (*columnTypes, error) {
	if a.through != nil {
		return a.through.columnTypes(ctx)
	}
	a.mu.Lock()
	cached := a.types
	a.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	conn, err := a.junctionConnection()
	if err != nil {
		return nil, err
	}
	dialect, err := schema.NewDialect(conn)
	if err != nil {
		return nil, err
	}
	columns, err := dialect.DescribeColumns(ctx, a.junction)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", a.name, err)
	}
	if len(columns) == 0 {
		return nil, fmt.Errorf("orm: the junction table %s of %s has no columns: it does not exist", a.junction, a.name)
	}
	types, err := newColumnTypes(conn, columns)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.types == nil {
		a.types = types
	}
	return a.types, nil
}

// junctionKeyTypes returns the type names of the junction's two key
// columns, ForeignKey and TargetForeignKey, prefixed by prefix (the
// junction's alias and a dot, or nothing), for the type map of a query
// that reads or writes junction rows; and the junction's column types,
// to read the key values back with.
func (a *BelongsToMany[S, T]) junctionKeyTypes(ctx context.Context, prefix string) (map[string]string, *columnTypes, error) {
	types, err := a.junctionTypes(ctx)
	if err != nil {
		return nil, nil, err
	}
	names := map[string]string{}
	for _, c := range uniqueColumns(a.foreignKeys, a.targetForeignKeys) {
		if typ, ok := types.types[c]; ok {
			names[prefix+c] = typ.Name()
		}
	}
	return names, types, nil
}

// findJunctions implements JunctionTable: the rows Find reads under
// conditions, as *E.
func (t *Table[E]) findJunctions(ctx context.Context, conditions ...any) ([]any, error) {
	q := t.Find()
	for _, c := range conditions {
		q.Where(c)
	}
	rows, err := q.All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(rows))
	for i := range rows {
		out[i] = &rows[i]
	}
	return out, nil
}

// deleteJunction implements JunctionTable: Delete on the *E j.
func (t *Table[E]) deleteJunction(ctx context.Context, j any, o Options) (bool, error) {
	return t.delete(ctx, j.(*E), o)
}

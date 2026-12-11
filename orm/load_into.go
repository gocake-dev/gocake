package orm

import (
	"context"
	"fmt"
	"reflect"
)

// LoadInto loads the named associations into entities already read from
// the table, Table::loadInto: the association properties of each entity
// are replaced by what a find containing the same associations reads for
// its primary key, and left clean. Dotted paths load deeper levels
// ("Articles.Tags"), as Contain's do:
//
//	author, err := authors.Get(ctx, 1)
//	...
//	err = authors.LoadInto(ctx, []*Author{author}, "Articles.Tags")
//
// LoadIntoWith takes the contain as a query builder, for contain options
// and query builders.
func (t *Table[E]) LoadInto(ctx context.Context, entities []*E, associations ...string) error {
	return t.LoadIntoWith(ctx, entities, func(q *Query[E]) *Query[E] { return q.Contain(associations...) })
}

// LoadIntoWith is LoadInto with the associations given by contain, which
// adds them to the query of the table it is passed (with Contain,
// ContainWith or ContainWithOptions) and returns it:
//
//	err := authors.LoadIntoWith(ctx, list, func(q *orm.Query[Author]) *orm.Query[Author] {
//		return q.ContainWithOptions("Articles", orm.ContainOptions{Fields: []string{"title", "author_id"}})
//	})
//
// The query finds the entities by their primary keys, as
// LazyEagerLoader::_getQuery does: the entities' properties are copied
// from the entities it reads, so that what LoadInto loads is what Get
// with the same contain reads, joined associations and their query
// builders included. An entity whose key the query does not find (deleted
// since it was read, or a key left nil) keeps its properties; another
// entity with the same key gets a copy of its own.
func (t *Table[E]) LoadIntoWith(ctx context.Context, entities []*E, contain func(*Query[E]) *Query[E]) error {
	if len(entities) == 0 {
		return nil
	}
	if len(t.primaryKey) == 0 {
		return fmt.Errorf("orm: LoadInto on %s: the table has no primary key", t.alias)
	}
	var keys []any
	for i, e := range entities {
		if e == nil {
			return fmt.Errorf("orm: LoadInto on %s: entity %d is nil", t.alias, i)
		}
		values, _, ok := keyTuple(e, t.primaryKey)
		if ok {
			keys = append(keys, filterValue(values))
		}
	}
	if len(keys) == 0 {
		return nil
	}
	where, err := keysCondition(qualify(t.primaryKey, t.AliasField), keys)
	if err != nil {
		return err
	}
	q := contain(t.Find().Where(where))
	if q == nil || q.table != t {
		return fmt.Errorf("%w: the contain of LoadInto on %s did not return a query of the table", ErrQueryBuilder, t.alias)
	}
	loaded, err := q.All(ctx)
	if err != nil {
		return err
	}
	byKey := make(map[string]*E, len(loaded))
	for i := range loaded {
		if _, k, ok := keyTuple(&loaded[i], t.primaryKey); ok {
			byKey[k] = &loaded[i]
		}
	}
	names := q.Contained()
	assocs := make([]association, len(names))
	for i, name := range names {
		if assocs[i], err = t.association(name); err != nil {
			return err
		}
	}
	used := map[string]bool{}
	for _, e := range entities {
		_, k, ok := keyTuple(e, t.primaryKey)
		from, found := byKey[k]
		if !ok || !found {
			continue
		}
		for _, a := range assocs {
			if err := copyProperty(e, from, a.Property()); err != nil {
				return err
			}
			if used[k] {
				a.cloneProperty(e)
			}
			if d, ok := any(e).(DirtyTracker); ok {
				d.SetDirty(a.Property(), false)
			}
		}
		used[k] = true
	}
	return nil
}

// copyProperty sets the association property of dst to that of src, two
// pointers to entities of one type, as LazyEagerLoader::_injectResults
// sets it without setters.
func copyProperty(dst, src any, property string) error {
	d, s := reflect.ValueOf(dst).Elem(), reflect.ValueOf(src).Elem()
	info := infoOf(d.Type())
	if info.err != nil {
		return info.err
	}
	for _, f := range info.properties {
		if f.column == property {
			d.FieldByIndex(f.index).Set(s.FieldByIndex(f.index))
			return nil
		}
	}
	return fmt.Errorf("orm: the entity %s has no property %q", d.Type(), property)
}

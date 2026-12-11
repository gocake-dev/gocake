package orm

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
)

// ErrCounterCache is wrapped by the errors of a CounterCacheBehavior
// configured wrongly: a counter without a field, a counter of an
// association the behavior has none for.
var ErrCounterCache = errors.New("orm: counter cache")

// CounterFunc computes a counter's value itself, CakePHP's closure
// counter: entity is the saved or deleted entity (a pointer to the table's
// entity struct), table the behavior's table, and original is true when
// the value is for the row the entity's foreign key referred to before
// the save changed it. It returns the value to store (a number, or a
// database.Expression such as a SelectQuery), or nil to leave the counter
// as it is (PHP's false).
type CounterFunc func(ctx context.Context, ev *event.Event, entity any, table AnyTable, original bool) (any, error)

// Counter is one counter field kept on an association's target, one entry
// of CounterCacheBehavior's config.
type Counter struct {
	// Field is the target's column holding the count ("post_count").
	Field string
	// Conditions narrow the rows counted (the Where form), added to the
	// foreign key's condition.
	Conditions map[string]any
	// Finder is the name of a finder of the table (Table.AddFinder or a
	// behavior's) applied to the counting query; "" is "all". FinderArgs
	// are its arguments.
	Finder     string
	FinderArgs []any
	// NoSubquery counts with a query of its own and stores the number;
	// by default the UPDATE sets the counter from a subquery
	// (useSubQuery false in CakePHP).
	NoSubquery bool
	// IgnoreDirty leaves the counter alone when the save also writes the
	// field on the associated entity itself.
	IgnoreDirty bool
	// Count, when set, gives the counter's value instead of counting;
	// Conditions, Finder, NoSubquery and IgnoreDirty are then unused.
	Count CounterFunc
}

// CounterCacheBehavior keeps counts of a table's rows in the rows they
// belong to, CakePHP's CounterCacheBehavior: after a save or delete, each
// Counter of an association is set on the target row the entity's
// foreign key refers to, and on the row it referred to before the save
// changed it. Counters maps an association's name to its counters:
//
//	posts.AddBehavior("CounterCache", &orm.CounterCacheBehavior{Counters: map[string][]orm.Counter{
//		"Users": {{Field: "post_count"}, {Field: "published_count", Conditions: map[string]any{"published": true}}},
//	}})
//
// A save or delete whose ctx comes from WithoutCounterCache updates no
// counter. A value serves one table.
type CounterCacheBehavior struct {
	Counters map[string][]Counter

	table AnyTable
}

// counterSave is what BeforeSave or BeforeDelete learnt about an entity
// for AfterSave or AfterDelete: the counters to leave alone (association
// name and field), and the foreign key values of the stored row, by
// association, read before the save or delete changed them. It is kept
// in the operation's callback state (callback_state.go), never on the
// behavior.
type counterSave struct {
	ignore map[[2]string]bool
	stored map[string][]any
}

// counterStateKey keys a counterSave in the callback state: one per
// behavior and entity.
type counterStateKey struct {
	behavior *CounterCacheBehavior
	entity   any
}

type ignoreCounterCacheKey struct{}

// WithoutCounterCache returns a ctx under which Save and Delete update no
// counter cache: the ignoreCounterCache option of CakePHP's save and
// delete, which reaches the saves of associated entities as ctx does.
func WithoutCounterCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, ignoreCounterCacheKey{}, true)
}

func counterCacheIgnored(ctx context.Context) bool {
	ignored, _ := ctx.Value(ignoreCounterCacheKey{}).(bool)
	return ignored
}

// InitializeBehavior keeps the table and checks that every counter names
// its field.
func (b *CounterCacheBehavior) InitializeBehavior(table AnyTable) error {
	for _, name := range b.names() {
		for i, c := range b.Counters[name] {
			if c.Field == "" {
				return fmt.Errorf("%w: counter %d of %s has no field", ErrCounterCache, i, name)
			}
		}
	}
	b.table = table
	return nil
}

// names returns the associations with counters, sorted, so that counters
// are updated in the same order every time.
func (b *CounterCacheBehavior) names() []string {
	return slices.Sorted(maps.Keys(b.Counters))
}

// BeforeSave notes the counters whose field the save writes on the
// associated entity (IgnoreDirty) and, for an update, the stored row's
// foreign keys, so that AfterSave recounts the parent a key referred to
// before the save, however it changed: by PatchEntity, a plain
// assignment, a belongsTo target saved after this event, or a later
// Model.beforeSave listener (Entity::extractOriginalChanged in CakePHP,
// which sees only what the entity recorded). Every call replaces what an
// earlier save of the entity left, so a save that failed after this
// event leaves nothing the next one reads.
func (b *CounterCacheBehavior) BeforeSave(ctx context.Context, _ *event.Event, entity any, isNew bool) error {
	if counterCacheIgnored(ctx) {
		return nil
	}
	if b.table == nil {
		return fmt.Errorf("%w: behavior was not initialized with a table", ErrCounterCache)
	}
	s := &counterSave{ignore: map[[2]string]bool{}}
	for _, name := range b.names() {
		a, err := b.table.GetAssociation(name)
		if err != nil {
			return err
		}
		for _, c := range b.Counters[name] {
			if c.Count != nil || !c.IgnoreDirty {
				continue
			}
			for _, target := range a.Associated(entity) {
				if d, ok := target.(DirtyTracker); ok && d.IsDirty(c.Field) {
					s.ignore[[2]string{name, c.Field}] = true
				}
			}
		}
	}
	if !isNew {
		stored, err := b.storedKeys(ctx, entity)
		if err != nil {
			return err
		}
		s.stored = stored
	}
	putCallbackState(ctx, counterStateKey{b, entity}, s)
	return nil
}

// BeforeDelete reads the stored row's foreign keys, so that AfterDelete
// also recounts the parent a key referred to before the entity's key was
// changed in memory.
func (b *CounterCacheBehavior) BeforeDelete(ctx context.Context, _ *event.Event, entity any) error {
	if counterCacheIgnored(ctx) {
		return nil
	}
	if b.table == nil {
		return fmt.Errorf("%w: behavior was not initialized with a table", ErrCounterCache)
	}
	stored, err := b.storedKeys(ctx, entity)
	if err != nil {
		return err
	}
	putCallbackState(ctx, counterStateKey{b, entity}, &counterSave{stored: stored})
	return nil
}

// storedKeys reads, in one query, the stored values of the foreign key of
// every association with counters whose key columns are columns of
// entity, by association name; nil when the entity has no key or no row.
func (b *CounterCacheBehavior) storedKeys(ctx context.Context, entity any) (map[string][]any, error) {
	where := map[string]any{}
	for _, column := range b.table.PrimaryKey() {
		value, _ := ColumnValue(entity, column)
		if value == nil {
			return nil, nil
		}
		where[column] = value
	}
	var names []string
	var columns []any
	for _, name := range b.names() {
		a, err := b.table.GetAssociation(name)
		if err != nil {
			return nil, err
		}
		fk := a.ForeignKey()
		if !slices.ContainsFunc(fk, func(c string) bool { return !HasColumn(entity, c) }) {
			names = append(names, name)
			for _, c := range fk {
				columns = append(columns, c)
			}
		}
	}
	if len(columns) == 0 {
		return nil, nil
	}
	conn, err := b.table.Connection()
	if err != nil {
		return nil, err
	}
	stmt, err := conn.SelectQuery().Select(columns...).From(b.table.TableName()).
		Where(where).Limit(1).Execute(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stmt.Close() }()
	row, err := stmt.FetchNum()
	if err != nil || row == nil {
		return nil, err
	}
	stored := make(map[string][]any, len(names))
	for _, name := range names {
		a, _ := b.table.GetAssociation(name)
		n := len(a.ForeignKey())
		stored[name], row = row[:n], row[n:]
	}
	return stored, nil
}

// AfterSave updates the counters of the saved entity.
func (b *CounterCacheBehavior) AfterSave(ctx context.Context, ev *event.Event, entity any, _ bool) error {
	s, _ := takeCallbackState(ctx, counterStateKey{b, entity}).(*counterSave)
	if counterCacheIgnored(ctx) {
		return nil
	}
	if b.table == nil {
		return fmt.Errorf("%w: behavior was not initialized with a table", ErrCounterCache)
	}
	if s == nil {
		s = &counterSave{}
	}
	return b.process(ctx, ev, entity, s)
}

// AfterDelete updates the counters of the deleted entity's targets.
func (b *CounterCacheBehavior) AfterDelete(ctx context.Context, ev *event.Event, entity any) error {
	s, _ := takeCallbackState(ctx, counterStateKey{b, entity}).(*counterSave)
	if counterCacheIgnored(ctx) {
		return nil
	}
	if b.table == nil {
		return fmt.Errorf("%w: behavior was not initialized with a table", ErrCounterCache)
	}
	if s == nil {
		s = &counterSave{}
	}
	return b.process(ctx, ev, entity, s)
}

// process updates every counter for the target the entity refers to, and
// for the one it referred to before the save, CounterCacheBehavior::
// _processAssociation. A null key updates nothing.
func (b *CounterCacheBehavior) process(ctx context.Context, ev *event.Event, entity any, s *counterSave) error {
	for _, name := range b.names() {
		a, err := b.table.GetAssociation(name)
		if err != nil {
			return err
		}
		value := columnValues(entity, a.ForeignKey())
		original, changed := changedKey(s.stored, name, value)
		for _, c := range b.Counters[name] {
			if s.ignore[[2]string{name, c.Field}] {
				continue
			}
			if !slices.Contains(value, nil) {
				if err := b.update(ctx, ev, entity, a, c, value, false); err != nil {
					return err
				}
			}
			if changed && !slices.Contains(original, nil) {
				if err := b.update(ctx, ev, entity, a, c, original, true); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// changedKey returns the stored foreign key of the association name when
// it differs from the entity's current values (a null and a value
// differ, two nulls do not).
func changedKey(stored map[string][]any, name string, current []any) ([]any, bool) {
	original, ok := stored[name]
	if !ok {
		return nil, false
	}
	for i := range original {
		o, c := original[i], current[i]
		if (o == nil) != (c == nil) || o != nil && keyOf(o) != keyOf(c) {
			return original, true
		}
	}
	return nil, false
}

// update sets counter c on the target row whose binding key is key.
func (b *CounterCacheBehavior) update(ctx context.Context, ev *event.Event, entity any, a Association, c Counter, key []any, original bool) error {
	var count any
	var err error
	if c.Count != nil {
		count, err = c.Count(ctx, ev, entity, b.table, original)
	} else {
		count, err = b.count(ctx, c, keyCondition(a.ForeignKey(), key))
	}
	if err != nil || count == nil {
		return err
	}
	_, err = a.TargetTable().UpdateAll(ctx, map[string]any{c.Field: count}, keyCondition(a.BindingKey(), key))
	return err
}

// keyCondition is the condition each column = its value, or column IS
// NULL.
func keyCondition(columns []string, values []any) map[string]any {
	c := make(map[string]any, len(columns))
	for i, column := range columns {
		if values[i] == nil {
			c[column+" IS"] = nil
		} else {
			c[column] = values[i]
		}
	}
	return c
}

// count returns c's count of the table's rows matching conditions, merged
// with c.Conditions: a subquery for the UPDATE, or with NoSubquery the
// number, CounterCacheBehavior::_getCount.
func (b *CounterCacheBehavior) count(ctx context.Context, c Counter, conditions map[string]any) (any, error) {
	where := maps.Clone(conditions)
	maps.Copy(where, c.Conditions)
	q := b.table.FindAny(c.Finder, c.FinderArgs...).Where(where)
	if c.NoSubquery {
		return q.Count(ctx)
	}
	sub, ok := q.(interface {
		countSubquery(context.Context) (*database.SelectQuery, error)
	})
	if !ok {
		return nil, fmt.Errorf("%w: the query of %s cannot count in a subquery", ErrCounterCache, b.table.Alias())
	}
	return sub.countSubquery(ctx)
}

// UpdateCounterCache recomputes the counters of association ("" for every
// association) on every target row, CounterCacheBehavior::
// updateCounterCache: the target's rows are read limit at a time (0 is
// 100) in binding key order; page (from 1) updates that page only, 0
// every page. Counters with a Count func are skipped.
func (b *CounterCacheBehavior) UpdateCounterCache(ctx context.Context, association string, limit, page int) error {
	if b.table == nil {
		return fmt.Errorf("%w: behavior was not initialized with a table", ErrCounterCache)
	}
	names := b.names()
	if association != "" {
		if _, ok := b.Counters[association]; !ok {
			return fmt.Errorf("%w: no counters for the association %s", ErrCounterCache, association)
		}
		names = []string{association}
	}
	if limit <= 0 {
		limit = 100
	}
	for _, name := range names {
		a, err := b.table.GetAssociation(name)
		if err != nil {
			return err
		}
		for _, c := range b.Counters[name] {
			if c.Count != nil {
				continue
			}
			if err := b.updateAll(ctx, a, c, limit, page); err != nil {
				return err
			}
		}
	}
	return nil
}

// updateAll recomputes counter c on the target rows of a, page by page,
// CounterCacheBehavior::updateCountForAssociation.
func (b *CounterCacheBehavior) updateAll(ctx context.Context, a Association, c Counter, limit, page int) error {
	target := a.TargetTable()
	single := page > 0
	if !single {
		page = 1
	}
	for {
		q := target.FindAny("")
		for _, column := range a.BindingKey() {
			q = q.OrderByAsc(target.Alias() + "." + column)
		}
		rows, err := q.Limit(limit).Offset((page - 1) * limit).All(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			key := columnValues(row, a.BindingKey())
			count, err := b.count(ctx, c, keyCondition(a.ForeignKey(), key))
			if err != nil {
				return err
			}
			if _, err := target.UpdateAll(ctx, map[string]any{c.Field: count}, keyCondition(a.BindingKey(), key)); err != nil {
				return err
			}
		}
		page++
		if single || len(rows) != limit {
			return nil
		}
	}
}

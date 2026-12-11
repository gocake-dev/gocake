package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
)

// Errors of finders.
var (
	// ErrUnknownFinder is returned (by the query that asked for it) for a
	// finder neither the table nor its behaviors provide, Table::callFinder
	// and BehaviorRegistry::callFinder's BadMethodCallException.
	ErrUnknownFinder = errors.New("orm: unknown finder")
	// ErrDuplicateFinder is returned by Load and Set for a behavior
	// providing a finder another loaded behavior provides already; alias
	// one of them with BehaviorFinders.
	ErrDuplicateFinder = errors.New("orm: duplicate finder")
	// ErrFinderNotCallable is returned by Load for a BehaviorFinders entry
	// naming no finder method of the behavior, Behavior::verifyConfig.
	ErrFinderNotCallable = errors.New("orm: finder method not callable")
	// ErrFinderQuery is returned when a finder answers with a query of
	// another table's entity type than the one it was given.
	ErrFinderQuery = errors.New("orm: finder returned a query of another type")
)

// AnyQuery is a Query seen without its entity type, which is how a
// behavior's finders get it: a behavior serves tables of any entity. Each
// method changes the query as Query's method of the same name does and
// returns it. Query.Any returns the view.
type AnyQuery interface {
	// Table returns the table the query reads.
	Table() AnyTable
	// Repository returns the table as a datasource.Repository.
	Repository() datasource.Repository
	Where(conditions any, types ...map[string]string) AnyQuery
	Select(fields ...any) AnyQuery
	SelectAs(alias string, field any) AnyQuery
	SelectAllExcept(except []string, overwrite bool) AnyQuery
	EnableAutoFields(on bool) AnyQuery
	OrderBy(order any) AnyQuery
	OrderByAsc(field string) AnyQuery
	OrderByDesc(field string) AnyQuery
	HasOrder() bool
	Limit(n int) AnyQuery
	Offset(n int) AnyQuery
	Distinct() AnyQuery
	Contain(associations ...string) AnyQuery
	ContainWith(association string, builder QueryBuilder) AnyQuery
	ContainWithOptions(association string, options ContainOptions) AnyQuery
	ClearContain() AnyQuery
	// IsEagerLoaded is Query.IsEagerLoaded.
	IsEagerLoaded() bool
	// DisableResultsCasting is Query.DisableResultsCasting.
	DisableResultsCasting() AnyQuery
	// EnableResultsCasting is Query.EnableResultsCasting.
	EnableResultsCasting() AnyQuery
	// ResultsCastingEnabled is Query.ResultsCastingEnabled.
	ResultsCastingEnabled() bool
	// Options is Query.Options: a copy of the custom options the query
	// was given.
	Options() map[string]any
	InnerJoinWith(association string, builder ...QueryBuilder) AnyQuery
	LeftJoinWith(association string, builder ...QueryBuilder) AnyQuery
	NotMatching(association string, builder ...QueryBuilder) AnyQuery
	Matching(association string, builder ...QueryBuilder) AnyQuery
	// Find applies another finder, SelectQuery::find.
	Find(finder string, args ...any) AnyQuery
	// All runs the query, as Query.All, and returns pointers to the
	// entities it found.
	All(ctx context.Context) ([]any, error)
	// First runs the query and returns the first entity (*E) or nil.
	First(ctx context.Context) (any, error)
	// AllRows is Query.AllRows.
	AllRows(ctx context.Context) ([]map[string]any, error)
	// ThreadedRows is Query.ThreadedRows.
	ThreadedRows(ctx context.Context, options ThreadOptions) ([]map[string]any, error)
	// Count is Query.Count.
	Count(ctx context.Context) (int, error)
}

// anyQuery is the AnyQuery view of a *Query[E].
type anyQuery[E any] struct{ q *Query[E] }

// Any returns the query as an AnyQuery, the form behavior finders take.
// Changes through the view change q.
func (q *Query[E]) Any() AnyQuery { return anyQuery[E]{q} }

// QueryOf returns the typed query behind an AnyQuery, or false when q
// reads another entity type than E. A contain builder uses it for what
// needs the entity type, such as adding a formatter (FormatResults).
func QueryOf[E any](q AnyQuery) (*Query[E], bool) {
	a, ok := q.(anyQuery[E])
	return a.q, ok
}

func (a anyQuery[E]) Table() AnyTable                   { return a.q.table }
func (a anyQuery[E]) Repository() datasource.Repository { return a.q.table }
func (a anyQuery[E]) Where(c any, types ...map[string]string) AnyQuery {
	a.q.Where(c, types...)
	return a
}
func (a anyQuery[E]) Select(fields ...any) AnyQuery { a.q.Select(fields...); return a }
func (a anyQuery[E]) SelectAs(alias string, field any) AnyQuery {
	a.q.SelectAs(alias, field)
	return a
}
func (a anyQuery[E]) SelectAllExcept(except []string, overwrite bool) AnyQuery {
	a.q.SelectAllExcept(except, overwrite)
	return a
}
func (a anyQuery[E]) EnableAutoFields(on bool) AnyQuery { a.q.EnableAutoFields(on); return a }
func (a anyQuery[E]) DisableResultsCasting() AnyQuery   { a.q.DisableResultsCasting(); return a }
func (a anyQuery[E]) EnableResultsCasting() AnyQuery    { a.q.EnableResultsCasting(); return a }
func (a anyQuery[E]) ResultsCastingEnabled() bool       { return a.q.ResultsCastingEnabled() }
func (a anyQuery[E]) OrderBy(order any) AnyQuery        { a.q.OrderBy(order); return a }
func (a anyQuery[E]) OrderByAsc(field string) AnyQuery  { a.q.OrderByAsc(field); return a }
func (a anyQuery[E]) OrderByDesc(field string) AnyQuery { a.q.OrderByDesc(field); return a }
func (a anyQuery[E]) HasOrder() bool                    { return len(a.q.order) > 0 }
func (a anyQuery[E]) Limit(n int) AnyQuery              { a.q.Limit(n); return a }
func (a anyQuery[E]) Offset(n int) AnyQuery             { a.q.Offset(n); return a }
func (a anyQuery[E]) Distinct() AnyQuery                { a.q.Distinct(); return a }
func (a anyQuery[E]) Contain(names ...string) AnyQuery  { a.q.Contain(names...); return a }
func (a anyQuery[E]) ContainWith(name string, builder QueryBuilder) AnyQuery {
	a.q.ContainWith(name, builder)
	return a
}
func (a anyQuery[E]) ContainWithOptions(name string, options ContainOptions) AnyQuery {
	a.q.ContainWithOptions(name, options)
	return a
}
func (a anyQuery[E]) ClearContain() AnyQuery  { a.q.ClearContain(); return a }
func (a anyQuery[E]) IsEagerLoaded() bool     { return a.q.IsEagerLoaded() }
func (a anyQuery[E]) Options() map[string]any { return a.q.Options() }
func (a anyQuery[E]) InnerJoinWith(name string, builder ...QueryBuilder) AnyQuery {
	a.q.InnerJoinWith(name, builder...)
	return a
}
func (a anyQuery[E]) LeftJoinWith(name string, builder ...QueryBuilder) AnyQuery {
	a.q.LeftJoinWith(name, builder...)
	return a
}
func (a anyQuery[E]) NotMatching(name string, builder ...QueryBuilder) AnyQuery {
	a.q.NotMatching(name, builder...)
	return a
}
func (a anyQuery[E]) Matching(name string, builder ...QueryBuilder) AnyQuery {
	a.q.Matching(name, builder...)
	return a
}
func (a anyQuery[E]) Find(name string, args ...any) AnyQuery {
	return anyQuery[E]{a.q.Find(name, args...)}
}
func (a anyQuery[E]) Count(ctx context.Context) (int, error) { return a.q.Count(ctx) }
func (a anyQuery[E]) First(ctx context.Context) (any, error) {
	e, err := a.q.First(ctx)
	if err != nil || e == nil {
		return nil, err
	}
	return e, nil
}
func (a anyQuery[E]) AllRows(ctx context.Context) ([]map[string]any, error) {
	return a.q.AllRows(ctx)
}
func (a anyQuery[E]) ThreadedRows(ctx context.Context, options ThreadOptions) ([]map[string]any, error) {
	return a.q.ThreadedRows(ctx, options)
}
func (a anyQuery[E]) All(ctx context.Context) ([]any, error) {
	rows, err := a.q.All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(rows))
	for i := range rows {
		out[i] = &rows[i]
	}
	return out, nil
}

func (a anyQuery[E]) setTranslate(tq *translateQuery) {
	a.q.translate = tq
}

func (a anyQuery[E]) addPostLoad(fn func(ctx context.Context, results []any) error) {
	a.q.postLoad = append(a.q.postLoad, fn)
}

// countSubquery is the query as a subquery counting its rows, with no
// order: what SelectQuery::select(['count' => count('*')], true)->
// orderBy([], true) makes, for an UPDATE to set a counter from.
// Model.beforeFind is dispatched for it, as compiling a query does.
func (a anyQuery[E]) countSubquery(ctx context.Context) (*database.SelectQuery, error) {
	if a.q.err != nil {
		return nil, a.q.err
	}
	c := a.q.clone()
	if err := c.triggerBeforeFind(ctx); err != nil {
		return nil, err
	}
	sq, _, _, err := c.selectQuery(ctx)
	if err != nil {
		return nil, err
	}
	sq.Reset(database.ClauseSelect, database.ClauseOrder)
	return sq.SelectAs("count", sq.Func().Count("*")), nil
}

// Find applies the named finder to the query and returns the query the
// finder answers with, SelectQuery::find through Table::callFinder: the
// name is looked up, without regard to case, among the table's own finders
// (Table.AddFinder), then "all" (Table::findAll) leaves the query as it
// is (a table's own "all" runs once per query: after Table.Find, which
// ran it, Find("all") leaves the query alone), then the finders of the table's behaviors (BehaviorRegistry.
// CallFinder); the finder gets args. A finder that does not exist, or
// fails, makes the query's All, First and Count return the error
// (ErrUnknownFinder).
//
//	posts, err := articles.Find().Find("published").Limit(10).All(ctx)
func (q *Query[E]) Find(finder string, args ...any) *Query[E] {
	if q.err != nil {
		return q
	}
	all := strings.EqualFold(finder, "all")
	if all && q.allFound {
		return q
	}
	if fn, ok := q.table.finder(finder); ok {
		res, err := fn(q, args...)
		switch {
		case err != nil:
			q.err = err
		case res == nil:
			q.err = fmt.Errorf("%w: finder `%s` on `%s` returned no query", ErrFinderQuery, finder, q.table.alias)
		default:
			res.allFound = res.allFound || all
			return res
		}
		return q
	}
	if all {
		q.allFound = true
		return q
	}
	reg := q.table.behaviors
	if !reg.HasFinder(finder) {
		q.err = fmt.Errorf("%w: unknown finder method `%s` on `%s`", ErrUnknownFinder, finder, q.table.alias)
		return q
	}
	res, err := reg.CallFinder(finder, q.Any(), args...)
	if err != nil {
		q.err = err
		return q
	}
	view, ok := res.(anyQuery[E])
	if !ok {
		q.err = fmt.Errorf("%w: finder `%s` on `%s` returned %T", ErrFinderQuery, finder, q.table.alias, res)
		return q
	}
	return view.q
}

// FinderFunc is the signature of a behavior finder method: it changes or
// replaces the query it is given, reading what it needs from args (the
// arguments after the finder's name in Query.Find), and returns it.
type FinderFunc = func(q AnyQuery, args ...any) (AnyQuery, error)

var finderType = reflect.TypeFor[FinderFunc]()

// finderCache holds, per behavior type, its finder methods by finder
// name, Behavior::_reflectionCache.
var finderCache sync.Map // reflect.Type -> map[string]string

// ImplementedFinders returns the finders behavior b provides by
// convention, finder name → method name, Behavior::implementedFinders: each
// exported method named Find<Name> with FinderFunc's signature is the
// finder lcfirst(<Name>) ("FindNoSlug" is "noSlug"). The result is computed
// once per type.
func ImplementedFinders(b Behavior) map[string]string {
	if b == nil {
		return map[string]string{}
	}
	t := reflect.TypeOf(b)
	if m, ok := finderCache.Load(t); ok {
		return cloneFinders(m.(map[string]string))
	}
	m := map[string]string{}
	for i := range t.NumMethod() {
		meth := t.Method(i)
		rest, ok := strings.CutPrefix(meth.Name, "Find")
		if !ok || rest == "" || !isFinderMethod(meth) {
			continue
		}
		r, size := utf8.DecodeRuneInString(rest)
		m[string(unicode.ToLower(r))+rest[size:]] = meth.Name
	}
	finderCache.Store(t, m)
	return cloneFinders(m)
}

func cloneFinders(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// isFinderMethod reports whether a method (with its receiver) has the
// signature of a FinderFunc.
func isFinderMethod(m reflect.Method) bool {
	ft := m.Type
	if ft.NumIn() != finderType.NumIn()+1 || ft.NumOut() != finderType.NumOut() || !ft.IsVariadic() {
		return false
	}
	for i := range finderType.NumIn() {
		if ft.In(i+1) != finderType.In(i) {
			return false
		}
	}
	for i := range finderType.NumOut() {
		if ft.Out(i) != finderType.Out(i) {
			return false
		}
	}
	return true
}

// BehaviorFinders sets the finders a loaded behavior provides, finder name
// → method name, the `implementedFinders` config key: it renames them (so
// that two behaviors with a finder of the same name can be loaded), and an
// empty map provides none. Without it a behavior provides
// ImplementedFinders. Load checks each method is a finder method of the
// behavior (Behavior::verifyConfig).
func BehaviorFinders(finders map[string]string) BehaviorOption {
	m := cloneFinders(finders)
	return func(o *behaviorOptions) { o.finders = m }
}

// behaviorFinders returns the finders b provides with the options given,
// keyed by lower-case finder name, or ErrFinderNotCallable for a
// configured method b does not have.
func behaviorFinders(b Behavior, o behaviorOptions) (map[string]string, error) {
	finders := o.finders
	if finders == nil {
		finders = ImplementedFinders(b)
	} else {
		t := reflect.TypeOf(b)
		for _, method := range finders {
			m, ok := t.MethodByName(method)
			if !ok || !isFinderMethod(m) {
				return nil, fmt.Errorf("%w: the method `%s` is not callable on `%T`", ErrFinderNotCallable, method, b)
			}
		}
	}
	out := make(map[string]string, len(finders))
	for name, method := range finders {
		out[strings.ToLower(name)] = method
	}
	return out, nil
}

// checkFinders returns ErrDuplicateFinder when a loaded behavior other
// than the one named name provides one of finders. r.mu is held.
func (r *BehaviorRegistry) checkFinders(name string, b Behavior, finders map[string]string) error {
	for _, lb := range r.loaded {
		if lb.name == name {
			continue
		}
		for f := range finders {
			if _, ok := lb.finders[f]; ok {
				return fmt.Errorf("%w: `%T` contains duplicate finder `%s` which is already provided by `%s`",
					ErrDuplicateFinder, b, f, lb.name)
			}
		}
	}
	return nil
}

// HasFinder reports whether a loaded behavior provides the finder,
// without regard to case, BehaviorRegistry::hasFinder.
func (r *BehaviorRegistry) HasFinder(finder string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, _, ok := r.finder(finder)
	return ok
}

func (r *BehaviorRegistry) finder(name string) (Behavior, string, bool) {
	name = strings.ToLower(name)
	for _, lb := range r.loaded {
		if method, ok := lb.finders[name]; ok {
			return lb.behavior, method, true
		}
	}
	return nil, "", false
}

// CallFinder calls the behavior finder named finder (without regard to
// case) with q and args and returns what it returns,
// BehaviorRegistry::callFinder. A finder no loaded behavior provides is
// ErrUnknownFinder. Query.Find is how an application calls a finder.
func (r *BehaviorRegistry) CallFinder(finder string, q AnyQuery, args ...any) (AnyQuery, error) {
	r.mu.RLock()
	b, method, ok := r.finder(finder)
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: cannot call finder `%s`, it does not belong to any attached behavior",
			ErrUnknownFinder, strings.ToLower(finder))
	}
	fn, ok := reflect.ValueOf(b).MethodByName(method).Interface().(FinderFunc)
	if !ok {
		// behaviorFinders admitted only methods of FinderFunc's signature.
		return nil, fmt.Errorf("%w: the method `%s` is not callable on `%T`", ErrFinderNotCallable, method, b)
	}
	return fn(q, args...)
}

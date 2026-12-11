package orm

import (
	"context"

	"github.com/gocake-dev/gocake/collection"
)

// Shaped is a query whose result is reshaped from its entities into a
// collection of another kind: what SelectQuery::mapReduce gives, and a
// SelectQuery::formatResults callable that returns another shape (indexBy,
// extract, combine). A Formatter keeps the entity type, so it cannot do
// that; the stages of a Shaped run after the query's formatters, on the
// entities All returns. Build one with Reshape or MapReduce on a query,
// and stack further stages with ReshapeMore or MapReduceMore, each on the
// result of the one before (CakePHP's stacked map reducers and
// formatters). Starting again from the query drops the stages (CakePHP's
// $overwrite). A Shaped does not copy the query: changing the query
// changes what the Shaped finds.
type Shaped[E any, K comparable, V any] struct {
	q     *Query[E]
	shape func(entities []E) (collection.Collection[K, V], error)
}

// Reshape returns q with a stage that turns the entities it finds into a
// collection of another shape, a formatter that is not a Formatter: f
// gets the entities (keyed 0, 1, ...) and the query.
//
//	byID := orm.Reshape(authors.Find(), func(c collection.Collection[int, Author], _ orm.AnyQuery) (collection.Collection[int, Author], error) {
//		return collection.IndexBy(c, func(a Author) int { return a.ID })
//	})
func Reshape[E any, K comparable, V any](q *Query[E], f func(collection.Collection[int, E], AnyQuery) (collection.Collection[K, V], error)) *Shaped[E, K, V] {
	return &Shaped[E, K, V]{q: q, shape: func(entities []E) (collection.Collection[K, V], error) {
		return f(collection.New(entities), q.Any())
	}}
}

// ReshapeMore returns s with one more stage, f, which gets the result of
// s's stages and the query.
func ReshapeMore[E any, K comparable, V any, K2 comparable, V2 any](s *Shaped[E, K, V], f func(collection.Collection[K, V], AnyQuery) (collection.Collection[K2, V2], error)) *Shaped[E, K2, V2] {
	return &Shaped[E, K2, V2]{q: s.q, shape: func(entities []E) (collection.Collection[K2, V2], error) {
		c, err := s.shape(entities)
		if err != nil {
			return collection.Collection[K2, V2]{}, err
		}
		return f(c, s.q.Any())
	}}
}

// MapReduce returns q with a map-reduce stage, SelectQuery::mapReduce: the
// entities it finds go through collection.MapReduce with mapper and
// reducer (nil when the mapper emits only results), and the result is
// what they emit.
func MapReduce[E any, B comparable, I, O any](
	q *Query[E],
	mapper func(entity E, index int, e *collection.Emitter[B, I, O]),
	reducer func(values collection.Collection[any, I], bucket B, e *collection.Emitter[B, I, O]),
) *Shaped[E, any, O] {
	return Reshape(q, func(c collection.Collection[int, E], _ AnyQuery) (collection.Collection[any, O], error) {
		return collection.MapReduce(c, mapper, reducer)
	})
}

// MapReduceMore returns s with a map-reduce stage on the result of its
// stages, a second SelectQuery::mapReduce on the same query.
func MapReduceMore[E any, K comparable, V any, B comparable, I, O any](
	s *Shaped[E, K, V],
	mapper func(value V, key K, e *collection.Emitter[B, I, O]),
	reducer func(values collection.Collection[any, I], bucket B, e *collection.Emitter[B, I, O]),
) *Shaped[E, any, O] {
	return ReshapeMore(s, func(c collection.Collection[K, V], _ AnyQuery) (collection.Collection[any, O], error) {
		return collection.MapReduce(c, mapper, reducer)
	})
}

// Query returns the query s reshapes the result of.
func (s *Shaped[E, K, V]) Query() *Query[E] { return s.q }

// All runs the query (or takes the result it keeps, see Query.All) and
// returns its entities through the stages. The stages run on every call;
// they read no database when the query has its result.
func (s *Shaped[E, K, V]) All(ctx context.Context) (collection.Collection[K, V], error) {
	entities, err := s.q.All(ctx)
	if err != nil {
		return collection.Collection[K, V]{}, err
	}
	return s.shape(entities)
}

// First returns the first value of the reshaped result, false when there
// is none, SelectQuery::first on a query with map reducers: as
// Query.First, a query that has no kept result is limited to one entity
// first, so the stages see that entity alone.
func (s *Shaped[E, K, V]) First(ctx context.Context) (V, bool, error) {
	if !s.q.buffered {
		s.q.Limit(1)
	}
	c, err := s.All(ctx)
	if err != nil {
		var zero V
		return zero, false, err
	}
	v, ok := c.First()
	return v, ok, nil
}

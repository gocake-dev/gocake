package orm

import (
	"context"
	"maps"
	"reflect"
)

// saveJournal remembers the state of every entity a Save touches, so that
// when the save's transaction is rolled back they all return to what they
// were before it: no associated entity keeps the key of a row that does
// not exist, or is clean while its changes were never stored. CakePHP gets
// this for hasMany by saving clones (HasMany::_saveTarget with atomic);
// gocake saves in place and undoes instead, for every kind of
// association. The outermost Save owns the journal; nested Saves, run by
// associations with the transaction's context, only add to it.
type saveJournal struct {
	seen map[any]bool
	undo []func()
}

type journalKey struct{}

// beginJournal returns the journal of the save ctx belongs to, or starts
// one, in which case owner is true and the returned context carries it.
func beginJournal(ctx context.Context) (j *saveJournal, owner bool, out context.Context) {
	if j, ok := ctx.Value(journalKey{}).(*saveJournal); ok {
		return j, false, ctx
	}
	j = &saveJournal{seen: map[any]bool{}}
	return j, true, context.WithValue(ctx, journalKey{}, j)
}

// rememberEntity records e's state in the journal of the save ctx belongs
// to; outside a save it does nothing. Associations call it before they set
// a foreign key on a target.
func rememberEntity(ctx context.Context, e any) {
	if j, ok := ctx.Value(journalKey{}).(*saveJournal); ok {
		j.remember(e)
	}
}

// rememberValue records the value of v, a settable field of an entity
// that remember does not cover (an association or junction property), in
// the journal of the save ctx belongs to; outside a save it does nothing.
func rememberValue(ctx context.Context, v reflect.Value) {
	j, ok := ctx.Value(journalKey{}).(*saveJournal)
	if !ok {
		return
	}
	before := reflect.New(v.Type()).Elem()
	before.Set(v)
	j.undo = append(j.undo, func() { v.Set(before) })
}

// remember records the column values and the dirty state of the entity e
// points to, the first time it is seen. Errors are not recorded: those a
// failed save sets say why it failed and stay.
func (j *saveJournal) remember(e any) {
	if j.seen[e] {
		return
	}
	v := reflect.ValueOf(e)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return
	}
	fields, err := fieldsOf(v.Elem().Type())
	if err != nil {
		return
	}
	j.seen[e] = true
	values := make([]reflect.Value, len(fields))
	for i, f := range fields {
		current := v.Elem().FieldByIndex(f.index)
		values[i] = reflect.New(current.Type()).Elem()
		values[i].Set(current)
	}
	var restoreState func()
	if s, ok := e.(stateHolder); ok {
		state := s.trackState()
		restoreState = func() { s.setTrackState(state) }
	}
	j.undo = append(j.undo, func() {
		for i, f := range fields {
			v.Elem().FieldByIndex(f.index).Set(values[i])
		}
		if restoreState != nil {
			restoreState()
		}
	})
}

// rollback returns every remembered entity to its recorded state, the
// last remembered first.
func (j *saveJournal) rollback() {
	for i := len(j.undo) - 1; i >= 0; i-- {
		j.undo[i]()
	}
}

// stateHolder is an entity that embeds Entity: its dirty fields and
// whether it was ever cleaned can be recorded and restored.
type stateHolder interface {
	trackState() trackState
	setTrackState(trackState)
}

// trackState is the part of Entity a rolled-back save restores.
type trackState struct {
	dirty    map[string]bool
	original map[string]any
	snapshot map[string]any
	tracked  bool
}

func (e *Entity) trackState() trackState {
	return trackState{
		dirty:    maps.Clone(e.dirty),
		original: maps.Clone(e.original),
		snapshot: maps.Clone(e.snapshot),
		tracked:  e.tracked,
	}
}

func (e *Entity) setTrackState(s trackState) {
	e.dirty = maps.Clone(s.dirty)
	e.original = maps.Clone(s.original)
	e.snapshot = maps.Clone(s.snapshot)
	e.tracked = s.tracked
}

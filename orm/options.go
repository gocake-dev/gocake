package orm

import (
	"maps"

	"github.com/gocake-dev/gocake/event"
)

// Options is the options of one Save or Delete as its listeners see them,
// CakePHP's $options ArrayObject: "atomic", "checkRules" and "_primary"
// (false for a save or delete an association runs on behalf of another
// one) next to the values given with WithOption. The events of one
// operation share the map, so a value a listener sets is seen by the
// listeners after it; a Delete reads "checkRules" and "atomic" before its
// events run. Read it in a listener with OptionsOf.
type Options map[string]any

// OptionsOf returns the options of a Model.beforeRules, afterRules,
// beforeSave, afterSave, afterSaveCommit, beforeDelete, afterDelete or
// afterDeleteCommit event, nil for an event that carries none.
func OptionsOf(ev *event.Event) Options {
	o, _ := ev.Data("options").(Options)
	return o
}

// flag reads a bool option; a missing or non-bool value is def.
func (o Options) flag(key string, def bool) bool {
	if b, ok := o[key].(bool); ok {
		return b
	}
	return def
}

// nested returns a copy of o for a save or delete an association runs
// for the one o belongs to: the same values with "_primary" false, as
// CakePHP passes ['_primary' => false] + $options down.
func (o Options) nested() Options {
	c := maps.Clone(o)
	if c == nil {
		c = Options{}
	}
	c["_primary"] = false
	return c
}

// OptionValue is a custom option, which Save, Delete, Link, ReplaceLinks
// and Unlink accept: see WithOption.
type OptionValue struct {
	key   string
	value any
}

// WithOption gives a save or delete a custom option, the extra keys of
// CakePHP's $options: its listeners find it in OptionsOf, and the saves
// and deletes the associations run for it (cascades, junction rows) get it
// too. Atomic and CheckRules set the keys Delete itself reads.
//
//	articles.Delete(ctx, article, orm.WithOption("reason", "spam"))
func WithOption(key string, value any) OptionValue {
	return OptionValue{key: key, value: value}
}

// isReservedOption reports whether key is one of the ORM's own option
// keys ("atomic", "checkRules", "_primary"), which Save and Delete set
// exclusively through Atomic, CheckRules and nested calls rather than
// WithOption.
func isReservedOption(key string) bool {
	return key == "atomic" || key == "checkRules" || key == "_primary"
}

func (v OptionValue) applyDelete(o Options) {
	if isReservedOption(v.key) {
		return
	}
	o[v.key] = v.value
}

func (v OptionValue) applySave(o *saveOptions) {
	if isReservedOption(v.key) {
		return
	}
	o.values = maps.Clone(o.values)
	if o.values == nil {
		o.values = Options{}
	}
	o.values[v.key] = v.value
}

func (v OptionValue) applyUnlink(o *unlinkOptions) { o.set(v.key, v.value) }

// DeleteOption changes what Table.Delete does, as the $options of
// CakePHP's Table::delete: Atomic, CheckRules and WithOption.
type DeleteOption interface{ applyDelete(Options) }

// AtomicOption is the option Atomic returns, for a Save or a Delete.
type AtomicOption struct{ atomic bool }

// Atomic(false) runs a Save or a Delete without a transaction of its
// own, 'atomic' => false. A delete that returns false then leaves what
// its cascades removed removed. A save writes each row as it goes: an
// associated entity that cannot be saved does not stop the others (a
// hasMany goes on with the next target, a belongsToMany with the next
// link, and the source is saved whatever its belongsTo parents did) and
// keeps its errors, and nothing that was written is undone or restored.
// The saves and deletes an association runs get the option too, unless
// SaveAssociatedWith gives them their own. Model.afterSaveCommit and
// afterDeleteCommit still run once the primary operation is over, unless a
// caller's transaction is open; the nested ones get none. The default is
// Atomic(true).
func Atomic(atomic bool) AtomicOption { return AtomicOption{atomic: atomic} }

func (a AtomicOption) applyDelete(o Options) { o["atomic"] = a.atomic }

func (a AtomicOption) applySave(o *saveOptions) { o.atomic = &a.atomic }

func (a AtomicOption) applyUnlink(o *unlinkOptions) { o.set("atomic", a.atomic) }

// CheckRulesOption is the option CheckRules returns, for a Save, a
// Delete or an Unlink.
type CheckRulesOption struct{ check bool }

// CheckRules(false) saves or deletes without checking the table's rules,
// 'checkRules' => false; Model.beforeRules and afterRules do not run
// either. The saves an association runs for a Save get it too (a
// belongsToMany's junction rows included), unless SaveAssociatedWith
// gives them their own; given to an Unlink it reaches the deletes the
// Unlink runs. The default is
// CheckRules(true).
func CheckRules(check bool) CheckRulesOption { return CheckRulesOption{check: check} }

func (c CheckRulesOption) applyDelete(o Options) { o["checkRules"] = c.check }

func (c CheckRulesOption) applySave(o *saveOptions) { o.checkRules = &c.check }

func (c CheckRulesOption) applyUnlink(o *unlinkOptions) { o.set("checkRules", c.check) }

// CheckExisting(false) saves a new entity whose key was set in code
// without asking the database whether a row has that key,
// 'checkExisting' => false: Save inserts it. The default, true, runs a
// query that decides between an insert and an update (an imported row
// with a natural key updates its row). The saves an association runs get
// it too, unless SaveAssociatedWith gives them their own.
func CheckExisting(check bool) SaveOption {
	return saveOptionFunc(func(o *saveOptions) { o.checkExisting = &check })
}

// atomicOf returns the "atomic" option of the operation an association's
// save or delete runs for, true when it has none.
func (o Options) atomicOf() bool { return o.flag("atomic", true) }

// newDeleteOptions is the options of a Delete called with opts, CakePHP's
// defaults (atomic, checkRules, _primary) under them.
func newDeleteOptions(opts []DeleteOption) Options {
	o := Options{}
	for _, opt := range opts {
		opt.applyDelete(o)
	}
	for k, v := range map[string]bool{"atomic": true, "checkRules": true, "_primary": true} {
		if _, ok := o[k]; !ok {
			o[k] = v
		}
	}
	return o
}

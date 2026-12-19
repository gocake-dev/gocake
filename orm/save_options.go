package orm

import (
	"context"
	"fmt"
	"maps"
	"strings"
)

// SaveOption changes what Table.Save saves, as the $options array of
// CakePHP's Table::save. Without options Save saves every association
// whose property is dirty, and each associated entity is saved with every
// one of its own ('associated' => true). SaveAssociated,
// SaveAssociatedWith, Atomic, CheckRules, CheckExisting and WithOption are
// save options.
type SaveOption interface{ applySave(*saveOptions) }

// saveOptionFunc is a SaveOption that changes the options directly.
type saveOptionFunc func(*saveOptions)

func (f saveOptionFunc) applySave(o *saveOptions) { f(o) }

// saveOptions is the resolved set of options of one save. The options of
// an association's entities are in associated.
type saveOptions struct {
	// associated lists the associations that are saved, with the options
	// of their entities, when hasAssociated; otherwise every association
	// of the table is, with default options of its own.
	associated    []associatedEntry[saveOptions]
	hasAssociated bool
	// values are the WithOption values, which the saves and deletes the
	// associations run get too.
	values Options
	// nested is set for a save an association runs for another one
	// ('_primary' => false).
	nested bool
	// checkRules is CheckRules' value, nil when not given (true, or the
	// value of the save an association runs for).
	checkRules *bool
	// atomic is Atomic's value, nil when not given (true, or the value of
	// the save an association runs for).
	atomic *bool
	// checkExisting is CheckExisting's value, nil when not given (true,
	// or the value of the save an association runs for).
	checkExisting *bool
	// keepDirty is '_cleanOnSuccess' => false: the save, and those its
	// associations run, leave the entities dirty; SaveMany cleans them
	// once its transaction committed.
	keepDirty bool
	// sourceIsNew reports that the source entity was inserted in the
	// enclosing save (its key was just assigned, so IsNew is already
	// false); cleared for nested children by child().
	sourceIsNew bool
	// writeZero names columns that Save must include even when their Go
	// fields hold a zero value on a new or hand-built entity.
	writeZero map[string]bool
}

// associatedEntry is one entry in an 'associated' option tree, shared by
// saveOptions and marshalOptions.
type associatedEntry[O any] struct {
	name    string
	options *O
}

// insertAssociatedPath adds the dotted path steps to an 'associated' tree
// and returns the options node of its last step.
func insertAssociatedPath[O any](
	root *O,
	steps []string,
	entries func(*O) *[]associatedEntry[O],
	mark func(*O),
	makeNode func() *O,
) *O {
	mark(root)
	list := entries(root)
	for i := range *list {
		if (*list)[i].name == steps[0] {
			if len(steps) == 1 {
				return (*list)[i].options
			}
			return insertAssociatedPath((*list)[i].options, steps[1:], entries, mark, makeNode)
		}
	}
	nested := makeNode()
	*list = append(*list, associatedEntry[O]{name: steps[0], options: nested})
	if len(steps) == 1 {
		return nested
	}
	return insertAssociatedPath(nested, steps[1:], entries, mark, makeNode)
}

// defaultSaveOptions is the options of a Save without any: every
// association, at every depth.
var defaultSaveOptions = &saveOptions{}

// newSaveOptions applies opts to the defaults.
func newSaveOptions(opts []SaveOption) *saveOptions {
	if len(opts) == 0 {
		return defaultSaveOptions
	}
	o := &saveOptions{}
	for _, opt := range opts {
		opt.applySave(o)
	}
	return o
}

// eventOptions is the Options the save's listeners see: the WithOption
// values, atomic and checkRules (a save always has both), and _primary.
func (o *saveOptions) eventOptions() Options {
	e := maps.Clone(o.values)
	if e == nil {
		e = Options{}
	}
	e["atomic"], e["checkRules"], e["_primary"] = o.isAtomic(), o.checksRules(), !o.nested
	return e
}

// isAtomic reports whether the save runs in a transaction of its own.
func (o *saveOptions) isAtomic() bool {
	return o.atomic == nil || *o.atomic
}

// checksExisting reports whether a new entity with a key asks the
// database whether its row exists.
func (o *saveOptions) checksExisting() bool {
	return o.checkExisting == nil || *o.checkExisting
}

// withValue returns a copy of o whose values hold key, leaving o
// unchanged.
func (o *saveOptions) withValue(key string, value any) *saveOptions {
	c := *o
	c.values = maps.Clone(o.values)
	if c.values == nil {
		c.values = Options{}
	}
	c.values[key] = value
	return &c
}

// checksRules reports whether the save checks the table's rules.
func (o *saveOptions) checksRules() bool {
	return o.checkRules == nil || *o.checkRules
}

// child returns the options of an association's entities, entry, with
// the save's own WithOption values under theirs and nested set, as
// AssociationCollection::_save merges the source's options in.
func (o *saveOptions) child(entry *saveOptions) *saveOptions {
	c := *entry
	if c.checkRules == nil {
		c.checkRules = o.checkRules
	}
	if c.atomic == nil {
		c.atomic = o.atomic
	}
	if c.checkExisting == nil {
		c.checkExisting = o.checkExisting
	}
	c.keepDirty = o.keepDirty
	if len(o.values) > 0 {
		c.values = maps.Clone(o.values)
		maps.Copy(c.values, entry.values)
	}
	c.nested = true
	c.sourceIsNew = false
	c.writeZero = nil
	return &c
}

// WriteZero forces Save / SaveOrFail to include the named columns even when
// their Go fields hold a zero value (0, "", false) on a new or hand-built
// entity that has not been marked dirty with SetDirty. Use it when inserting
// explicit zeros into NOT NULL columns that have no database default.
func WriteZero(columns ...string) SaveOption {
	return saveOptionFunc(func(o *saveOptions) {
		if o.writeZero == nil {
			o.writeZero = make(map[string]bool, len(columns))
		}
		for _, c := range columns {
			if c != "" {
				o.writeZero[c] = true
			}
		}
	})
}

// SaveAssociated names the associations whose entities Save saves,
// 'associated' => ['Authors', 'Authors.Supervisors']. A name alone saves
// that association's entities with every association of their own, as
// CakePHP does; a dotted path limits the level before its last name to
// the associations it names ("Authors.Supervisors" saves Authors' entities
// with their Supervisors only). Associations not named are not saved, and
// SaveAssociated() with no paths saves none ('associated' => false); the
// entity's own validation errors are then the only ones that stop the
// save. Naming an association the table does not have makes Save fail
// with ErrUnknownAssociation. A belongsToMany may name its junction
// property ("Tags._joinData.Users", with SaveAssociatedWith to give the
// junction rows' own associations); the junction rows save none
// otherwise.
func SaveAssociated(paths ...string) SaveOption {
	return saveOptionFunc(func(o *saveOptions) {
		o.hasAssociated = true
		for _, p := range paths {
			o.associatedPath(strings.Split(p, "."))
		}
	})
}

// SaveAssociatedWith names one association, as SaveAssociated does, with
// the options its entities are saved with ('associated' => ['Authors' =>
// [...]]):
//
//	articles.Save(ctx, article, orm.SaveAssociatedWith("Authors", orm.SaveAssociated()))
//
// saves the article's author without the author's own associations. name
// may be a dotted path, the options then being those of its last
// association.
func SaveAssociatedWith(name string, opts ...SaveOption) SaveOption {
	return saveOptionFunc(func(o *saveOptions) {
		o.hasAssociated = true
		nested := o.associatedPath(strings.Split(name, "."))
		for _, opt := range opts {
			opt.applySave(nested)
		}
	})
}

// associatedPath adds the dotted path steps to the associated options and
// returns the options of its last step, as _normalizeAssociations nests a
// dotted name: the steps before the last get an 'associated' list.
func (o *saveOptions) associatedPath(steps []string) *saveOptions {
	return insertAssociatedPath(o, steps,
		func(n *saveOptions) *[]associatedEntry[saveOptions] { return &n.associated },
		func(n *saveOptions) { n.hasAssociated = true },
		func() *saveOptions { return &saveOptions{} },
	)
}

// savesNone reports whether no association is saved: 'associated' is
// false or empty, (bool)$options['associated'] in Table::save, which then
// checks the entity's own errors only.
func (o *saveOptions) savesNone() bool {
	return o.hasAssociated && len(o.associated) == 0
}

// without returns o without the entry named name, and that entry's
// options (nil when o has none), leaving o unchanged.
func (o *saveOptions) without(name string) (*saveOptions, *saveOptions) {
	if !o.hasAssociated {
		return o, nil
	}
	for i, entry := range o.associated {
		if entry.name != name {
			continue
		}
		c := *o
		c.associated = append(o.associated[:i:i], o.associated[i+1:]...)
		return &c, entry.options
	}
	return o, nil
}

// saveAssociations saves the associations o names, or every one, whose
// property is dirty and that are saved before the source (parents,
// AssociationCollection::saveParents) or after it (children,
// saveChildren), each with the options of its entities. A name the table
// has no association for is an ErrUnknownAssociation error, in either
// pass, as _saveAssociations looks every name up before it filters by
// side. An entity that is no DirtyTracker saves no associations.
func (t *Table[E]) saveAssociations(ctx context.Context, e *E, parents, sourceIsNew bool, o *saveOptions) error {
	d, tracks := any(e).(DirtyTracker)
	if !tracks {
		return nil
	}
	var list []associatedEntry[saveOptions]
	if o.hasAssociated {
		list = o.associated
	} else {
		for _, a := range t.associationList() {
			list = append(list, associatedEntry[saveOptions]{name: a.Name(), options: defaultSaveOptions})
		}
	}
	for _, entry := range list {
		a := t.associations.find(entry.name)
		if a == nil {
			msg := fmt.Sprintf("Cannot save `%s`, it is not associated to `%s`.", entry.name, t.alias)
			return fmt.Errorf("%w: %s", ErrUnknownAssociation, msg)
		}
		if a.savesBefore() != parents || !d.IsDirty(a.Property()) {
			continue
		}
		childOpts := o.child(entry.options)
		childOpts.sourceIsNew = sourceIsNew
		ok, err := a.saveAssociated(ctx, e, childOpts)
		if err != nil {
			return err
		}
		if !ok {
			return errSaveAborted
		}
	}
	return nil
}

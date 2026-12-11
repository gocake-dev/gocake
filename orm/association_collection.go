package orm

import (
	"fmt"
	"iter"
	"slices"
	"strings"
	"sync"
)

// AssociationCollection holds a table's associations by name,
// CakePHP's AssociationCollection, as Table.Associations returns it.
// Associations are added by AddBelongsTo, AddHasOne, AddHasMany and
// AddBelongsToMany, which build them with their typed target table (so the
// collection needs no table locator, unlike CakePHP's load). Names are
// compared exactly, as in CakePHP 5: "Users" and "users" are different
// associations. It is safe for concurrent use.
type AssociationCollection struct {
	mu    sync.RWMutex
	items []association
}

// add registers a under its name, AssociationCollection::add. The name
// carries no plugin prefix (the Add functions drop it, as
// Association::__construct does). A second association of the same name
// is a set-up mistake and panics.
func (c *AssociationCollection) add(a association) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if slices.ContainsFunc(c.items, func(other association) bool { return other.Name() == a.Name() }) {
		panic(fmt.Sprintf("orm: Association alias `%s` is already set.", a.Name()))
	}
	c.items = append(c.items, a)
}

// find returns the association named name, or nil.
func (c *AssociationCollection) find(name string) association {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, a := range c.items {
		if a.Name() == name {
			return a
		}
	}
	return nil
}

// list returns the associations in the order they were added.
func (c *AssociationCollection) list() []association {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.items)
}

// Get returns the association named name, or nil when there is none,
// AssociationCollection::get. A plugin-prefixed name ("Photos.Photos") is
// not the association's name.
func (c *AssociationCollection) Get(name string) Association {
	if a := c.find(name); a != nil {
		return a
	}
	return nil
}

// Has reports whether there is an association named name,
// AssociationCollection::has.
func (c *AssociationCollection) Has(name string) bool {
	return c.find(name) != nil
}

// GetByProperty returns the association whose entity property is prop
// ("user" for a Users belongsTo), or nil.
func (c *AssociationCollection) GetByProperty(prop string) Association {
	for _, a := range c.list() {
		if a.Property() == prop {
			return a
		}
	}
	return nil
}

// GetByType returns the associations of the given kinds, in the order
// they were added, AssociationCollection::getByType. A kind is CakePHP's
// class name, compared case-insensitively: "BelongsTo", "HasOne",
// "HasMany" or "BelongsToMany" ("belongsto" too). An unknown kind matches
// nothing.
func (c *AssociationCollection) GetByType(kinds ...string) []Association {
	out := []Association{}
	for _, a := range c.list() {
		kind := associationKind(a.Type())
		if slices.ContainsFunc(kinds, func(k string) bool { return strings.EqualFold(k, kind) }) {
			out = append(out, a)
		}
	}
	return out
}

// associationKind is the CakePHP class name of an association type.
func associationKind(t AssociationType) string {
	switch t {
	case ManyToOne:
		return "BelongsTo"
	case OneToOne:
		return "HasOne"
	case OneToMany:
		return "HasMany"
	case ManyToMany:
		return "BelongsToMany"
	}
	return ""
}

// Keys returns the associations' names in the order they were added,
// AssociationCollection::keys.
func (c *AssociationCollection) Keys() []string {
	list := c.list()
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.Name()
	}
	return out
}

// All iterates over the associations by name, in the order they were
// added (AssociationCollection::getIterator). It iterates over a copy:
// the loop may add or remove associations.
func (c *AssociationCollection) All() iter.Seq2[string, Association] {
	return func(yield func(string, Association) bool) {
		for _, a := range c.list() {
			if !yield(a.Name(), a) {
				return
			}
		}
	}
}

// Remove removes the association named name, if there is one,
// AssociationCollection::remove. Queries built afterwards no longer see
// it.
func (c *AssociationCollection) Remove(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = slices.DeleteFunc(c.items, func(a association) bool { return a.Name() == name })
}

// RemoveAll removes every association, AssociationCollection::removeAll.
func (c *AssociationCollection) RemoveAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = nil
}

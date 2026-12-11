package orm

import "maps"

// Accessible is implemented by entities that say which fields request
// data may set, CakePHP's Entity::$_accessible as a class declares it:
// column or property names mapped to true or false, with "*" for every
// field not listed. An entity without it is open to every field, as
// CakePHP's Entity is; applications should close theirs. One entity can
// change its own rules with SetAccess.
type Accessible interface {
	Accessible() map[string]bool
}

// SetAccess opens (set true) or closes the named fields of this entity
// to PatchEntity, Entity::setAccess. The name "*" sets every field: the
// ones already listed (by the type's Accessible or an earlier SetAccess)
// and every other, so SetAccess(false, "*") followed by SetAccess(true,
// "title") leaves only title open. The rules stay with the entity, laid
// over its type's Accessible, until they are changed again; reading,
// saving and Clean keep them. Assigning a field, or SetColumnValue, is
// never guarded, as Entity::set is not.
func (e *Entity) SetAccess(set bool, fields ...string) {
	if e.access == nil {
		e.access = map[string]bool{}
	}
	for _, f := range fields {
		if f == "*" {
			// Every rule listed so far takes the wildcard's value.
			clear(e.access)
		}
		e.access[f] = set
	}
}

// accessOverlay returns the rules SetAccess set on the entity.
func (e *Entity) accessOverlay() map[string]bool { return e.access }

// AccessRules returns the accessible rules of entity,
// Entity::getAccessible: its type's Accessible (or {"*": true} when the
// type has none or it returns nil), with what SetAccess set on the entity laid over them.
// After SetAccess with "*", every rule of the type takes the wildcard's
// value. The map is a copy.
func AccessRules(entity any) map[string]bool {
	rules := map[string]bool{"*": true}
	if a, ok := entity.(Accessible); ok {
		if typeRules := a.Accessible(); typeRules != nil {
			rules = maps.Clone(typeRules)
		}
	}
	h, ok := entity.(interface{ accessOverlay() map[string]bool })
	if !ok {
		return rules
	}
	overlay := h.accessOverlay()
	if star, ok := overlay["*"]; ok {
		for f := range rules {
			rules[f] = star
		}
	}
	maps.Copy(rules, overlay)
	return rules
}

// IsAccessible reports whether PatchEntity may set the named field of
// entity, Entity::isAccessible: its own rule when AccessRules lists it,
// otherwise the "*" rule.
func IsAccessible(entity any, field string) bool {
	return isAccessible(AccessRules(entity), field)
}

// isAccessible is Entity::isAccessible over a rules map.
func isAccessible(rules map[string]bool, field string) bool {
	if v, ok := rules[field]; ok {
		return v
	}
	return rules["*"]
}

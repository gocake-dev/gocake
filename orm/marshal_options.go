package orm

import (
	"fmt"
	"slices"
	"strings"
)

// MarshalOption changes how NewEntity, PatchEntity, NewEntities and
// PatchEntities read request data, as the $options array of CakePHP's
// Marshaller does. Without options the default validator runs, the
// entity's access rules decide which fields are set, and every
// association of the table marshals its property one level deep.
type MarshalOption func(*marshalOptions)

// marshalOptions is the resolved set of options of one marshalling (the
// Marshaller's $options), for the table being marshalled; the options of
// an association's entities are in associated.
type marshalOptions struct {
	// validator is the validator's name; "" is the default one.
	validator string
	// skipValidation is 'validate' => false.
	skipValidation bool
	// fields, when hasFields, is the only fields set ('fields').
	fields    []string
	hasFields bool
	// strictFields validates only fields ('strictFields').
	strictFields bool
	// access is laid over the entity's access rules ('accessibleFields').
	access map[string]bool
	// associated lists the associations that marshal their properties,
	// with their own options, when hasAssociated; otherwise every
	// association of the table does, with none of its own (Table::newEntity
	// defaulting 'associated' to all of them).
	associated    []associatedEntry[marshalOptions]
	hasAssociated bool
	// onlyIDs reads a hasMany or belongsToMany property from "_ids"
	// only ('onlyIds').
	onlyIDs bool
	// forceNew makes belongsToMany rows whose key no stored row has new
	// entities ('forceNew'); it is passed down to every association.
	forceNew bool
	// junctionProperty is the junction property of the belongsToMany
	// association whose targets are being marshalled ('junctionProperty'):
	// 'associated' may name it beside the targets' associations.
	junctionProperty string
	// association is the association whose entities these options
	// marshal ('association'), nil for the table's own NewEntity and
	// PatchEntity; Model.beforeMarshal shows it.
	association Association
	// parentForeignKeys are foreign key columns that an owning HasOne or
	// HasMany association will populate on saveAssociated; missing-presence
	// errors on these keys are suppressed when absent from nested data.
	parentForeignKeys []string
	// noTranslations disables TranslateBehavior marshalling of "_translations"
	// ('translations' => false).
	noTranslations bool
}

// newMarshalOptions applies opts to the defaults.
func newMarshalOptions(opts []MarshalOption) *marshalOptions {
	o := &marshalOptions{}
	for _, opt := range opts {
		opt(o)
	}
	return o
}

// nestedOptions is the options an association's entities are marshalled
// with when the 'associated' option names it without options: they marshal
// none of their own associations ($nested + ['associated' => []]).
func nestedOptions() *marshalOptions {
	return &marshalOptions{hasAssociated: true}
}

// SkipValidation marshals without running a validator, 'validate' =>
// false: no field is refused for a validation error and the entity gets
// none.
func SkipValidation() MarshalOption {
	return func(o *marshalOptions) {
		o.skipValidation = true
		o.validator = ""
	}
}

// ValidateWith validates the data with the table's validator of that name
// (see Table.Validator) instead of the default one, 'validate' => 'name'.
func ValidateWith(name string) MarshalOption {
	return func(o *marshalOptions) {
		o.skipValidation = false
		o.validator = name
	}
}

// Fields sets only the named fields (columns and association properties),
// whatever the entity's access rules say, 'fields'. Data for any other
// field is ignored. All of the data is still validated unless
// StrictFields is given too.
func Fields(fields ...string) MarshalOption {
	return func(o *marshalOptions) {
		o.fields = append(o.fields, fields...)
		o.hasFields = true
	}
}

// StrictFields validates only the fields Fields names, 'strictFields':
// rules on other fields, presence rules included, do not run.
func StrictFields() MarshalOption {
	return func(o *marshalOptions) { o.strictFields = true }
}

// AccessibleFields opens (true) or closes (false) fields of the entity
// being marshalled, 'accessibleFields': the rules are set on the entity
// with SetAccess, so they stay with it, as Entity::setAccess keeps them;
// an entity that does not embed Entity has them for this marshalling
// only. "*" is applied first, so that it does not override the fields
// named beside it.
func AccessibleFields(fields map[string]bool) MarshalOption {
	return func(o *marshalOptions) {
		if o.access == nil {
			o.access = map[string]bool{}
		}
		for f, v := range fields {
			o.access[f] = v
		}
	}
}

// Associated names the associations whose properties are marshalled,
// 'associated' => ['Users', 'Comments.Users']: a dotted path marshals the
// association's own associations too. Associations not named take no part,
// and Associated() with no paths marshals none. A name the table has no
// association for makes marshalling fail with ErrUnknownAssociation;
// names starting with an underscore (_ids, _joinData) are ignored.
func Associated(paths ...string) MarshalOption {
	return func(o *marshalOptions) {
		o.hasAssociated = true
		for _, p := range paths {
			o.associatedPath(strings.Split(p, "."))
		}
	}
}

// AssociatedWith names one association, as Associated does, with the
// options its entities are marshalled with ('associated' => ['Users' =>
// [...]]); they include its own Associated, none by default. name may be
// a dotted path, the options then being those of its last association.
func AssociatedWith(name string, opts ...MarshalOption) MarshalOption {
	return func(o *marshalOptions) {
		o.hasAssociated = true
		nested := o.associatedPath(strings.Split(name, "."))
		for _, opt := range opts {
			opt(nested)
		}
	}
}

// OnlyIDs restricts the data of a hasMany or belongsToMany association to
// its "_ids", 'onlyIds': rows given beside or instead of "_ids" are
// ignored, so that a form choosing which existing rows to link cannot
// create or change any. It is an option of the association's entities:
//
//	articles.NewEntity(ctx, data, orm.AssociatedWith("Comments", orm.OnlyIDs()))
func OnlyIDs() MarshalOption {
	return func(o *marshalOptions) { o.onlyIDs = true }
}

// ForceNew makes a belongsToMany row whose primary key no stored target
// has a new entity with that key, 'forceNew'; without it such a row is
// dropped, so that request data cannot invent keys. It applies to the
// associations of every level below the one it is given to:
//
//	articles.NewEntity(ctx, data, orm.ForceNew())
func ForceNew() MarshalOption {
	return func(o *marshalOptions) { o.forceNew = true }
}

// WithoutTranslations disables TranslateBehavior's marshalling of
// "_translations" (and default-locale hoisting), CakePHP's
// `'translations' => false`.
func WithoutTranslations() MarshalOption {
	return func(o *marshalOptions) { o.noTranslations = true }
}

// associatedPath adds the dotted path steps to the associated options and
// returns the options of its last step.
func (o *marshalOptions) associatedPath(steps []string) *marshalOptions {
	return insertAssociatedPath(o, steps,
		func(n *marshalOptions) *[]associatedEntry[marshalOptions] { return &n.associated },
		func(n *marshalOptions) { n.hasAssociated = true },
		nestedOptions,
	)
}

// setsField reports whether the 'fields' option lets field be set.
func (o *marshalOptions) setsField(field string) bool {
	if !o.hasFields {
		return true
	}
	for _, f := range o.fields {
		if f == field {
			return true
		}
	}
	return false
}

// marshalledAssociation is an association taking part in one
// marshalling, with the options of its entities.
type marshalledAssociation struct {
	association
	options *marshalOptions
}

// marshalledAssociations returns the associations o marshals,
// Marshaller::_buildPropertyMap: every association of t by default, else
// those the 'associated' option names; a name t has no association for is
// an ErrUnknownAssociation error, one starting with "_" or naming the
// junction property of the belongsToMany being marshalled is skipped.
func (t *Table[E]) marshalledAssociations(o *marshalOptions) ([]marshalledAssociation, error) {
	if !o.hasAssociated {
		list := t.associationList()
		out := make([]marshalledAssociation, len(list))
		for i, a := range list {
			out[i] = marshalledAssociation{a, o.passDown(a, nestedOptions())}
		}
		return out, nil
	}
	out := make([]marshalledAssociation, 0, len(o.associated))
	for _, entry := range o.associated {
		a, err := t.association(entry.name)
		if err != nil {
			if strings.HasPrefix(entry.name, "_") || (o.junctionProperty != "" && strings.EqualFold(entry.name, o.junctionProperty)) {
				continue
			}
			msg := fmt.Sprintf("Cannot marshal data for `%s` association. It is not associated with `%s`.", entry.name, t.alias)
			return nil, fmt.Errorf("%w: %s", ErrUnknownAssociation, msg)
		}
		out = append(out, marshalledAssociation{a, o.passDown(a, entry.options)})
	}
	return out, nil
}

// passDown returns the options of the entities of association a: a copy
// of nested, which may be shared, naming a ('association' =>, as
// _buildPropertyMap adds it) and carrying what o hands to every level
// below it (forceNew, which _buildPropertyMap copies).
func (o *marshalOptions) passDown(a Association, nested *marshalOptions) *marshalOptions {
	c := *nested
	c.association = a
	c.forceNew = c.forceNew || o.forceNew
	return &c
}

// MarshalEventOptions are the options of one marshalling as
// Model.beforeMarshal's listeners see them, its "options" (the $options
// ArrayObject of Marshaller::_prepareDataAndOptions). A listener may
// change Validate, Validator and Associated; the marshalling then runs
// with the changed options.
//
// Callers never construct MarshalEventOptions themselves: the ORM always
// populates Validate (true unless SkipValidation) and Translations (true
// unless WithoutTranslations) before dispatching Model.beforeMarshal, so
// Validate mirrors CakePHP's positive `$options['validate']` key directly.
type MarshalEventOptions struct {
	// Validate is false when the data is not validated (SkipValidation).
	Validate bool
	// Validator is the name of the validator the data is validated
	// with, "" for the default one (ValidateWith).
	Validator string
	// Associated names the associations whose properties are
	// marshalled: by default every association of the table on
	// NewEntity and PatchEntity, none for an association's entities
	// unless Associated or AssociatedWith named some below it. A name
	// the listener adds is marshalled with no options of its own; a
	// dotted name marshals the associations below it too.
	Associated []string
	// Association is the association whose entities are being
	// marshalled, nil when NewEntity or PatchEntity was called on the
	// table itself. Changing it changes nothing.
	Association Association
	// Translations is true unless WithoutTranslations was given
	// ('translations' => false). A Model.beforeMarshal listener may set it
	// to false to skip translation marshalling.
	Translations bool
	// IsNew reports whether the marshalling operation is creating a new entity
	// (NewEntity) rather than patching an existing persisted entity (PatchEntity).
	IsNew bool
}

// eventOptions returns the options Model.beforeMarshal shows; names are
// the table's associations, the default 'associated'. Associated is a
// copy of its own, so that withEventOptions sees an edit the listener
// makes in place as a change.
func (o *marshalOptions) eventOptions(names []string, isNew bool) *MarshalEventOptions {
	return &MarshalEventOptions{
		Validate:     !o.skipValidation,
		Validator:    o.validator,
		Associated:   slices.Clone(o.associatedNames(names)),
		Association:  o.association,
		Translations: !o.noTranslations,
		IsNew:        isNew,
	}
}

// associatedNames returns the names of the associated option, or names
// without one.
func (o *marshalOptions) associatedNames(names []string) []string {
	if !o.hasAssociated {
		return names
	}
	out := make([]string, len(o.associated))
	for i, entry := range o.associated {
		out[i] = entry.name
	}
	return out
}

// withEventOptions returns o changed as a Model.beforeMarshal listener
// changed eo, without changing o, which may be shared; names are as
// for eventOptions. A name still in Associated keeps its options.
func (o *marshalOptions) withEventOptions(eo *MarshalEventOptions, names []string) *marshalOptions {
	validationChanged := eo.Validate == o.skipValidation || (eo.Validate && eo.Validator != o.validator)
	associatedChanged := !slices.Equal(eo.Associated, o.associatedNames(names))
	translationsChanged := eo.Translations == o.noTranslations
	if !validationChanged && !associatedChanged && !translationsChanged {
		return o
	}
	c := *o
	if translationsChanged {
		c.noTranslations = !eo.Translations
	}
	if validationChanged {
		c.skipValidation = !eo.Validate
		c.validator = ""
		if eo.Validate {
			c.validator = eo.Validator
		}
	}
	if associatedChanged {
		c.associated = nil
		c.hasAssociated = true
		for _, name := range eo.Associated {
			if kept, ok := o.associatedEntry(name); ok {
				// A deep copy, so that a dotted name after it cannot
				// add to options o shares at any depth.
				c.associated = append(c.associated, associatedEntry[marshalOptions]{kept.name, kept.options.clone()})
				continue
			}
			c.associatedPath(strings.Split(name, "."))
		}
	}
	return &c
}

// clone returns a copy of o whose associated options, at every depth,
// are copies too, so that associatedPath on it leaves o unchanged.
func (o *marshalOptions) clone() *marshalOptions {
	c := *o
	c.associated = make([]associatedEntry[marshalOptions], len(o.associated))
	for i, entry := range o.associated {
		c.associated[i] = associatedEntry[marshalOptions]{entry.name, entry.options.clone()}
	}
	return &c
}

// associatedEntry returns the entry of the associated option named name.
func (o *marshalOptions) associatedEntry(name string) (associatedEntry[marshalOptions], bool) {
	for _, entry := range o.associated {
		if entry.name == name {
			return entry, true
		}
	}
	return associatedEntry[marshalOptions]{}, false
}

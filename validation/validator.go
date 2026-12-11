package validation

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"slices"
)

// Empty flags say what counts as an empty value for a field,
// Validator::EMPTY_*. Without flags only nil is empty.
const (
	EmptyNull   = 0
	EmptyString = 1
	EmptyArray  = 2
	EmptyFile   = 4
	EmptyDate   = 8
	EmptyTime   = 16
)

// Default messages of the Validator.
const (
	defaultRequiredMessage = "This field is required"
	defaultNotEmptyMessage = "This field cannot be left empty"
	defaultInvalidMessage  = "The provided value is invalid"
)

// Validator holds the rules of each field and validates data against
// them, CakePHP's Validator. Build it once, when the table is set up;
// Validate may then be called from many goroutines.
//
//	v := validation.NewValidator()
//	v.Email("email").RequirePresence("email", validation.On(validation.OnCreate))
//	v.NotEmptyString("password").MinLength("password", 8)
type Validator struct {
	fields           []string
	sets             map[string]*ValidationSet
	presenceMessages map[string]string
	emptyMessages    map[string]string
	emptyFlags       map[string]int
	stopOnFailure    bool
}

// NewValidator returns a validator without rules.
func NewValidator() *Validator {
	return &Validator{
		sets:             map[string]*ValidationSet{},
		presenceMessages: map[string]string{},
		emptyMessages:    map[string]string{},
		emptyFlags:       map[string]int{},
	}
}

// Option adjusts a rule a Validator helper adds: its message, and when
// it applies.
type Option func(*ruleOptions)

type ruleOptions struct {
	message    string
	messageSet bool
	last       *bool
	when       When
}

// Message sets the message shown when the rule fails, instead of the
// helper's default.
func Message(m string) Option { return func(o *ruleOptions) { o.message = m; o.messageSet = true } }

// On sets when the rule applies: for a rule, when it runs; for
// RequirePresence, when the field is required; for AllowEmptyString,
// when the field may be empty; for NotEmptyString, when it may not.
func On(w When) Option { return func(o *ruleOptions) { o.when = w } }

func collect(opts []Option) ruleOptions {
	var o ruleOptions
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// SetStopOnFailure makes rules added from now on stop their field's
// validation when they fail, Validator::setStopOnFailure.
func (v *Validator) SetStopOnFailure(stop bool) *Validator {
	v.stopOnFailure = stop
	return v
}

// Field returns the rule set of a field, creating an empty one.
func (v *Validator) Field(name string) *ValidationSet {
	if s, ok := v.sets[name]; ok {
		return s
	}
	s := NewValidationSet()
	v.sets[name] = s
	v.fields = append(v.fields, name)
	return s
}

// SetField gives a field the rule set set when it has none yet, and
// returns the field's set, Validator::field with a set. As in CakePHP, a
// field that already has a set keeps it.
func (v *Validator) SetField(name string, set *ValidationSet) *ValidationSet {
	if s, ok := v.sets[name]; ok {
		return s
	}
	v.sets[name] = set
	v.fields = append(v.fields, name)
	return set
}

// HasField reports whether the validator has a rule set for a field.
func (v *Validator) HasField(name string) bool {
	_, ok := v.sets[name]
	return ok
}

// Fields iterates over the fields and their rule sets in the order they
// were first named.
func (v *Validator) Fields() iter.Seq2[string, *ValidationSet] {
	return func(yield func(string, *ValidationSet) bool) {
		for _, f := range v.fields {
			if !yield(f, v.sets[f]) {
				return
			}
		}
	}
}

// Clone returns a copy of the validator that shares nothing it can
// change with v: adding or removing a rule, or changing a field's
// presence or empty setting, or a rule's fields, on one does not show on
// the other.
func (v *Validator) Clone() *Validator {
	c := &Validator{
		fields:           slices.Clone(v.fields),
		sets:             make(map[string]*ValidationSet, len(v.sets)),
		presenceMessages: maps.Clone(v.presenceMessages),
		emptyMessages:    maps.Clone(v.emptyMessages),
		emptyFlags:       maps.Clone(v.emptyFlags),
		stopOnFailure:    v.stopOnFailure,
	}
	for name, s := range v.sets {
		rules := make([]namedRule, len(s.rules))
		for i, r := range s.rules {
			rule := *r.rule
			rules[i] = namedRule{name: r.name, rule: &rule}
		}
		c.sets[name] = &ValidationSet{rules: rules, presenceRequire: s.presenceRequire, emptyAllowed: s.emptyAllowed}
	}
	return c
}

// Len returns the number of fields with a rule set.
func (v *Validator) Len() int { return len(v.fields) }

// Add adds a rule called name to field, Validator::add. The rule stops
// the field's validation on failure when SetStopOnFailure is on, unless
// it says Last itself. A duplicate name panics (see ValidationSet.Add).
func (v *Validator) Add(field, name string, rule Rule) *Validator {
	if !rule.lastSet {
		rule.Last = rule.Last || v.stopOnFailure
	}
	v.Field(field).Add(name, rule)
	return v
}

// Remove removes a field's rule called rule, or the whole field when rule
// is "", Validator::remove.
func (v *Validator) Remove(field, rule string) *Validator {
	if rule != "" {
		v.Field(field).Remove(rule)
		return v
	}
	if _, ok := v.sets[field]; ok {
		delete(v.sets, field)
		v.fields = slices.DeleteFunc(v.fields, func(f string) bool { return f == field })
	}
	return v
}

// RequirePresence makes field required in the data, Validator::
// requirePresence: always, or when the On option says. Message replaces
// "This field is required".
func (v *Validator) RequirePresence(field string, opts ...Option) *Validator {
	o := collect(opts)
	if o.when == nil {
		o.when = Always
	}
	v.Field(field).RequirePresence(o.when)
	if o.message != "" {
		v.presenceMessages[field] = o.message
	}
	return v
}

// AllowEmptyFor lets field be empty, Validator::allowEmptyFor: flags say
// what is empty (string, array, file, date or time). EmptyNull matches only nil. When
// says when (nil is always), message replaces "This field cannot be left
// empty" when the field is empty and may not be.
func (v *Validator) AllowEmptyFor(field string, flags any, when When, message string) *Validator {
	if when == nil {
		when = Always
	}
	v.Field(field).AllowEmpty(when)
	if message != "" {
		v.emptyMessages[field] = message
	}
	if flags != nil {
		n, ok := flags.(int)
		if !ok {
			panic("validation: empty flags must be int or nil")
		}
		v.emptyFlags[field] = n
	}
	return v
}

// AllowEmptyString lets field be nil or "", Validator::allowEmptyString;
// On says when (always by default).
func (v *Validator) AllowEmptyString(field string, opts ...Option) *Validator {
	return v.setEmpty(field, EmptyString, true, opts)
}

// NotEmptyString makes field fail when it is nil or "",
// Validator::notEmptyString; On says when it may not be empty (always by
// default), and Message replaces "This field cannot be left empty".
func (v *Validator) NotEmptyString(field string, opts ...Option) *Validator {
	return v.setEmpty(field, EmptyString, false, opts)
}

// addRule adds one of the helpers' rules with its default message.
func (v *Validator) addRule(field, name, defaultMessage string, check RuleFunc, opts []Option) *Validator {
	return v.addRuleKind(field, name, name, defaultMessage, check, opts)
}

func (v *Validator) addRuleKind(field, name, kind, defaultMessage string, check RuleFunc, opts []Option) *Validator {
	o := collect(opts)
	if !o.messageSet {
		o.message = defaultMessage
	}
	rule := Rule{Func: check, Kind: kind, Message: o.message, On: o.when}
	if o.last != nil {
		rule = rule.WithLast(*o.last)
	}
	return v.Add(field, name, rule)
}

// NotBlank adds the rule "notBlank" (Validation.NotBlank),
// Validator::notBlank.
func (v *Validator) NotBlank(field string, opts ...Option) *Validator {
	return v.addRule(field, "notBlank", "This field cannot be left empty",
		func(value any, _ *Context) (bool, string) { return NotBlank(value), "" }, opts)
}

// Email adds the rule "email" (Validation.Email), Validator::email.
func (v *Validator) Email(field string, opts ...Option) *Validator {
	return v.addRule(field, "email", "The provided value must be an e-mail address",
		func(value any, _ *Context) (bool, string) { return Email(value), "" }, opts)
}

// MinLength adds the rule "minLength" (Validation.MinLength),
// Validator::minLength.
func (v *Validator) MinLength(field string, min int, opts ...Option) *Validator {
	return v.addRule(field, "minLength", fmt.Sprintf("The provided value must be at least `%d` characters long", min),
		func(value any, _ *Context) (bool, string) { return MinLength(value, min), "" }, opts)
}

// MaxLength adds the rule "maxLength" (Validation.MaxLength),
// Validator::maxLength.
func (v *Validator) MaxLength(field string, max int, opts ...Option) *Validator {
	return v.addRule(field, "maxLength", fmt.Sprintf("The provided value must be at most `%d` characters long", max),
		func(value any, _ *Context) (bool, string) { return MaxLength(value, max), "" }, opts)
}

// MinLengthBytes adds the rule "minLengthBytes", Validator::minLengthBytes.
func (v *Validator) MinLengthBytes(field string, min int, opts ...Option) *Validator {
	return v.addRule(field, "minLengthBytes", fmt.Sprintf("The provided value must be at least `%d` bytes long", min),
		func(value any, _ *Context) (bool, string) { return MinLengthBytes(value, min), "" }, opts)
}

// MaxLengthBytes adds the rule "maxLengthBytes", Validator::maxLengthBytes.
func (v *Validator) MaxLengthBytes(field string, max int, opts ...Option) *Validator {
	return v.addRule(field, "maxLengthBytes", fmt.Sprintf("The provided value must be at most `%d` bytes long", max),
		func(value any, _ *Context) (bool, string) { return MaxLengthBytes(value, max), "" }, opts)
}

// LengthBetween adds the rule "lengthBetween", Validator::lengthBetween.
func (v *Validator) LengthBetween(field string, min, max int, opts ...Option) *Validator {
	return v.addRule(field, "lengthBetween", fmt.Sprintf("The length of the provided value must be between `%d` and `%d`, inclusively", min, max),
		func(value any, _ *Context) (bool, string) { return LengthBetween(value, min, max), "" }, opts)
}

// Decimal adds the rule "decimal" (Validation.Decimal), Validator::decimal:
// a number with exactly places decimal places, or with any number when
// places is AnyPlaces. SomePlaces is for the function only, as PHP's
// Validator::decimal takes ?int; it panics here.
func (v *Validator) Decimal(field string, places int, opts ...Option) *Validator {
	if places == SomePlaces {
		panic("validation: Validator.Decimal takes a count of places or AnyPlaces")
	}
	message := "The provided value must be decimal with any number of decimal places, including none"
	if places != AnyPlaces {
		message = fmt.Sprintf("The provided value must be decimal with `%d` decimal places", places)
	}
	re := decimalPattern(places)
	return v.addRule(field, "decimal", message,
		func(value any, _ *Context) (bool, string) { return decimalMatch(value, places, re), "" }, opts)
}

// MaxDecimalPlaces adds the rule "maxDecimalPlaces": a decimal number with
// at most maxPlaces fractional digits (for example, DECIMAL(12, 2) columns
// accept 100, 100.5 and 100.50, and reject 100.555).
func (v *Validator) MaxDecimalPlaces(field string, maxPlaces int, opts ...Option) *Validator {
	re := maxDecimalPattern(maxPlaces)
	message := fmt.Sprintf("The provided value must be a decimal with at most %d decimal places", maxPlaces)
	return v.addRule(field, "maxDecimalPlaces", message,
		func(value any, _ *Context) (bool, string) { return decimalMatch(value, AnyPlaces, re), "" }, opts)
}

// Numeric adds the rule "numeric" (Validation.Numeric), Validator::numeric.
func (v *Validator) Numeric(field string, opts ...Option) *Validator {
	return v.addRule(field, "numeric", "The provided value must be numeric",
		func(value any, _ *Context) (bool, string) { return Numeric(value), "" }, opts)
}

// Integer adds the rule "integer" (IsInteger), Validator::integer.
func (v *Validator) Integer(field string, opts ...Option) *Validator {
	return v.addRuleKind(field, "integer", "isInteger", "The provided value must be an integer",
		func(value any, _ *Context) (bool, string) { return IsInteger(value), "" }, opts)
}

// GreaterThan adds the rule "greaterThan", Validator::greaterThan.
func (v *Validator) GreaterThan(field string, value any, opts ...Option) *Validator {
	return v.addComparison(field, "greaterThan", "The provided value must be greater than `%s`", CompareGreater, value, opts)
}

// GreaterThanOrEqual adds the rule "greaterThanOrEqual",
// Validator::greaterThanOrEqual.
func (v *Validator) GreaterThanOrEqual(field string, value any, opts ...Option) *Validator {
	return v.addComparison(field, "greaterThanOrEqual", "The provided value must be greater than or equal to `%s`", CompareGreaterOrEqual, value, opts)
}

// LessThan adds the rule "lessThan", Validator::lessThan.
func (v *Validator) LessThan(field string, value any, opts ...Option) *Validator {
	return v.addComparison(field, "lessThan", "The provided value must be less than `%s`", CompareLess, value, opts)
}

// LessThanOrEqual adds the rule "lessThanOrEqual",
// Validator::lessThanOrEqual.
func (v *Validator) LessThanOrEqual(field string, value any, opts ...Option) *Validator {
	return v.addComparison(field, "lessThanOrEqual", "The provided value must be less than or equal to `%s`", CompareLessOrEqual, value, opts)
}

// Equals uses PHP loose ==: true equals any non-empty string, and "0123" equals "123".
// Equals adds the rule "equals" (==), Validator::equals.
func (v *Validator) Equals(field string, value any, opts ...Option) *Validator {
	return v.addComparison(field, "equals", "The provided value must be equal to `%s`", CompareEqual, value, opts)
}

// NotEquals negates PHP loose == (see Equals), rather than comparing Go types.
// NotEquals adds the rule "notEquals" (!=), Validator::notEquals.
func (v *Validator) NotEquals(field string, value any, opts ...Option) *Validator {
	return v.addComparison(field, "notEquals", "The provided value must not be equal to `%s`", CompareNotEqual, value, opts)
}

// addComparison adds a Comparison rule (PHP's rule 'comparison', so its
// Kind) under name; format gets the value as PHP prints it.
func (v *Validator) addComparison(field, name, format string, op CompareOp, value any, opts []Option) *Validator {
	o := collect(opts)
	if !o.messageSet {
		printed, _ := scalarString(value)
		o.message = fmt.Sprintf(format, printed)
	}
	check := func(input any, _ *Context) (bool, string) { return Comparison(input, op, value), "" }
	rule := Rule{Func: check, Kind: "comparison", Message: o.message, On: o.when}
	if o.last != nil {
		rule = rule.WithLast(*o.last)
	}
	return v.Add(field, name, rule)
}

// IsPresenceRequired reports whether field must be present in data for a
// new or an existing record.
// Unlike CakePHP's, which creates the field's set, it only reads the
// validator, so it is safe beside concurrent Validate calls.
func (v *Validator) IsPresenceRequired(field string, newRecord bool) bool {
	return v.fieldOrEmpty(field).PresenceRequired()(&Context{Data: map[string]any{}, NewRecord: newRecord, Field: field})
}

// IsEmptyAllowed reports whether field may be empty for a new or an
// existing record. Like IsPresenceRequired it only reads the validator.
func (v *Validator) IsEmptyAllowed(field string, newRecord bool) bool {
	return v.fieldOrEmpty(field).EmptyAllowed()(&Context{Data: map[string]any{}, NewRecord: newRecord, Field: field})
}

// fieldOrEmpty returns field's set, or a new empty set that is not
// added to the validator.
func (v *Validator) fieldOrEmpty(field string) *ValidationSet {
	if s, ok := v.sets[field]; ok {
		return s
	}
	return NewValidationSet()
}

// RequiredMessage returns the message for a missing field, "" when the
// validator has no rules for it.
func (v *Validator) RequiredMessage(field string) string {
	if !v.HasField(field) {
		return ""
	}
	if m, ok := v.presenceMessages[field]; ok {
		return m
	}
	return defaultRequiredMessage
}

// NotEmptyMessage returns the message for an empty field, "" when the
// validator has no rules for it: the message of a notBlank rule, else the
// one given to AllowEmpty*/NotEmpty*, else the default.
func (v *Validator) NotEmptyMessage(field string) string {
	set, ok := v.sets[field]
	if !ok {
		return ""
	}
	for _, r := range set.rules {
		if r.rule.Kind == "notBlank" && r.rule.Message != "" {
			return r.rule.Message
		}
	}
	if m, ok := v.emptyMessages[field]; ok {
		return m
	}
	return defaultNotEmptyMessage
}

// Validate checks data and returns the errors by field, Validator::
// validate; an empty result means the data is valid. A missing field
// that is required fails with the rule name "_required"; an empty field
// that may not be empty fails with "_empty"; neither runs the field's
// rules. An empty field that may be empty, and a missing field that is
// not required, pass. Naming fields validates only those (the context's
// 'fields'; the ORM's StrictFields); none validates every field.
//
// Validate runs under context.Background; ValidateContext is the same
// check under a context.Context, with the rest of CakePHP's $context.
func (v *Validator) Validate(data map[string]any, newRecord bool, fields ...string) Errors {
	return v.ValidateContext(context.Background(), data, newRecord, ValidateOptions{Fields: fields})
}

// ValidateOptions is the rest of CakePHP's $context argument to
// Validator::validate.
type ValidateOptions struct {
	// Fields, when not empty, are the only fields validated.
	Fields []string
	// Entity is given to the rules as Context.Entity.
	Entity any
}

// ValidateContext is Validate under ctx, which the rules read with
// Context.Context: a rule that queries a database is cancelled with ctx.
func (v *Validator) ValidateContext(ctx context.Context, data map[string]any, newRecord bool, opts ValidateOptions) Errors {
	return v.validate(data, newRecord, opts.Fields, nil, nil, ctx, opts.Entity)
}

// validate checks data; parent and index place nested data in its
// enclosing field, whose context.Context (rc) the nested rules inherit.
func (v *Validator) validate(data map[string]any, newRecord bool, fields []string, parent *Context, index any, rc context.Context, entity any) Errors {
	errs := Errors{}
	for _, name := range v.fields {
		if len(fields) > 0 && !slices.Contains(fields, name) {
			continue
		}
		set := v.sets[name]
		ctx := &Context{Data: data, NewRecord: newRecord, Field: name, ParentContext: parent, NestedManyIndex: index, Entity: entity, ctx: rc}
		value, present := data[name]
		if !present {
			if set.PresenceRequired()(ctx) {
				errs[name] = FieldErrors{{Rule: "_required", Message: v.RequiredMessage(name)}}
			}
			continue
		}
		allowEmpty := set.EmptyAllowed()(ctx)
		empty := isEmpty(value, v.emptyFlags[name])
		if empty && !allowEmpty {
			errs[name] = FieldErrors{{Rule: "_empty", Message: v.NotEmptyMessage(name)}}
			continue
		}
		if empty {
			continue
		}
		if fe := processRules(set, value, ctx); len(fe) > 0 {
			errs[name] = fe
		}
	}
	return errs
}

// processRules runs a field's rules in order, Validator::_processRules.
func processRules(set *ValidationSet, value any, ctx *Context) FieldErrors {
	var errs FieldErrors
	for _, r := range set.rules {
		ok, msg, children := r.rule.process(value, ctx)
		if ok {
			continue
		}
		if children != nil {
			errs = children
			if _, exists := children.Get(r.name); msg != "" && !exists {
				errs = append(errs, RuleError{Rule: r.name, Message: msg})
			}
		} else {
			if msg == "" {
				msg = defaultInvalidMessage
			}
			failure := RuleError{Rule: r.name, Message: msg}
			// A later rule may have the same name as a nested child field.
			if i := slices.IndexFunc(errs, func(e RuleError) bool { return e.Rule == r.name }); i >= 0 {
				errs[i] = failure
			} else {
				errs = append(errs, failure)
			}
		}
		if r.rule.Last {
			break
		}
	}
	return errs
}

// NamedRule assigns a name to a rule in an ordered batch.
type NamedRule struct {
	Name string
	Rule Rule
}

// AddRules appends rules to a field in the supplied order.
func (v *Validator) AddRules(field string, rules ...NamedRule) *Validator {
	for _, r := range rules {
		if r.Name == "" {
			panic("validation: cannot add rules without a name")
		}
		v.Add(field, r.Name, r.Rule)
	}
	return v
}

// ReplaceField assigns a rule set, retaining the field's position in iteration order.
func (v *Validator) ReplaceField(field string, set *ValidationSet) *Validator {
	if set == nil {
		panic("validation: nil field rule set")
	}
	if !v.HasField(field) {
		v.fields = append(v.fields, field)
	}
	v.sets[field] = set
	return v
}

// Last overrides the stop-on-failure default for a helper rule.
func Last(last bool) Option { return func(o *ruleOptions) { o.last = &last } }

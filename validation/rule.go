package validation

import "context"

// Context is what a rule and a When condition know about the validation
// in progress, CakePHP's $context array: all the data, whether it is for
// a new record, and the field being checked.
type Context struct {
	// ParentContext is the enclosing field when validating nested data.
	ParentContext *Context
	// NestedManyIndex is the row index or map key when validating a collection.
	NestedManyIndex any
	// Data is the whole data set being validated, often the request body.
	// Rules must treat it as read-only.
	Data map[string]any
	// NewRecord is true when the data creates a record.
	NewRecord bool
	// Field is the field being validated ("" for a presence or
	// emptiness condition asked outside Validate).
	Field string
	// Entity is the entity the data is for, CakePHP's $context['entity']:
	// the ORM's NewEntity and PatchEntity set it to the entity being
	// built or patched. It is nil outside the ORM and in nested data.
	Entity any

	ctx context.Context
}

// Context returns the context.Context the validation runs under, the one
// given to ValidateContext (nested data inherits it), so that a rule that
// reads a database (orm's Table.ValidateUnique) can be cancelled with the
// request. It is context.Background for Validate.
func (c *Context) Context() context.Context {
	if c.ctx == nil {
		return context.Background()
	}
	return c.ctx
}

// When decides from the context whether something applies: whether a
// rule runs, a field is required, or a field may be empty. CakePHP takes
// true, false, 'create', 'update' or a closure; Go takes Always, Never,
// OnCreate, OnUpdate or any function.
type When func(ctx *Context) bool

// Always applies in every case (CakePHP's true).
func Always(*Context) bool { return true }

// Never applies in no case (CakePHP's false).
func Never(*Context) bool { return false }

// OnCreate applies when the data creates a record (CakePHP's 'create').
func OnCreate(ctx *Context) bool { return ctx.NewRecord }

// OnUpdate applies when the data updates a record (CakePHP's 'update').
func OnUpdate(ctx *Context) bool { return !ctx.NewRecord }

// not inverts w, Validator::invertWhenClause.
func not(w When) When {
	return func(ctx *Context) bool { return !w(ctx) }
}

// RuleFunc checks a value. It returns true when the value passes, or
// false and a message; an empty message means the rule's own message, or
// the validator's default "The provided value is invalid" when the rule
// has none. A message returned by the function wins over the rule's, as a
// string returned by a CakePHP rule does.
type RuleFunc func(value any, ctx *Context) (ok bool, message string)

// Rule is one validation rule of a field, CakePHP's ValidationRule.
type Rule struct {
	nested func(any, *Context) (bool, FieldErrors)
	// Func checks the value of an ordinary rule. Use Process for nested rules.
	Func RuleFunc
	// Kind names the check for code that asks about it, CakePHP's
	// 'rule' key when it names a method of the Validation class
	// ("notBlank", "email", ...). The Validator's helpers set it.
	Kind string
	// Message is shown when Func fails without a message of its own.
	Message string
	// On says when the rule runs; nil is always.
	On When
	// Last stops the field's remaining rules when this one fails.
	Last    bool
	lastSet bool
}

// Process runs the rule on value, ValidationRule::process: true when the
// rule passes or is skipped by On, otherwise false and the message (""
// when neither the function nor the rule has one).
func (r *Rule) Process(value any, ctx *Context) (bool, string) {
	ok, message, _ := r.process(value, ctx)
	return ok, message
}

func (r *Rule) process(value any, ctx *Context) (bool, string, FieldErrors) {
	if r.On != nil && !r.On(ctx) {
		return true, "", nil
	}
	if r.nested != nil {
		ok, children := r.nested(value, ctx)
		if ok {
			return true, "", nil
		}
		return false, r.Message, children
	}
	ok, msg := r.Func(value, ctx)
	if ok {
		return true, "", nil
	}
	if msg == "" {
		msg = r.Message
	}
	return false, msg, nil
}

// WithLast explicitly overrides the validator stop-on-failure default.
func (r Rule) WithLast(last bool) Rule { r.Last, r.lastSet = last, true; return r }

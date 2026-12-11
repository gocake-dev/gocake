package validation

import (
	"context"
	"testing"
)

type ctxKey struct{}

// ValidateContext gives every rule the caller's context.Context, nested
// data included, so a rule that queries a database is cancelled with the
// request; the entity reaches the top-level rules only, as CakePHP's
// nested validators get no extra context.
func TestValidateContextReachesRules(t *testing.T) {
	ctx := context.WithValue(context.Background(), ctxKey{}, "request")
	entity := &struct{ Name string }{}
	type seen struct {
		value  any
		entity any
	}
	var top, nested seen
	child := NewValidator()
	child.Add("street", "probe", Rule{Func: func(_ any, c *Context) (bool, string) {
		nested = seen{c.Context().Value(ctxKey{}), c.Entity}
		return true, ""
	}})
	v := NewValidator()
	v.Add("name", "probe", Rule{Func: func(_ any, c *Context) (bool, string) {
		top = seen{c.Context().Value(ctxKey{}), c.Entity}
		return true, ""
	}})
	v.AddNested("address", child)

	data := map[string]any{"name": "x", "address": map[string]any{"street": "y"}}
	if errs := v.ValidateContext(ctx, data, true, ValidateOptions{Entity: entity}); len(errs) != 0 {
		t.Fatalf("errors %v", errs)
	}
	if top.value != "request" || top.entity != any(entity) {
		t.Errorf("top-level rule saw %+v, want the request context and the entity", top)
	}
	if nested.value != "request" || nested.entity != nil {
		t.Errorf("nested rule saw %+v, want the request context and no entity", nested)
	}

	v.Validate(data, true)
	if top.value != nil || top.entity != nil {
		t.Errorf("Validate gave the rule %+v, want a background context and no entity", top)
	}
	if got := (&Context{}).Context(); got != context.Background() {
		t.Errorf("a zero Context's Context() = %v, want context.Background()", got)
	}
}

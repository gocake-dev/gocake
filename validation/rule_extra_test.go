package validation

import "testing"

// Ports: Validation/ValidationRuleTest::testCustomMethods, Validation/ValidationRuleTest::testCustomMethodNoProvider
//
// Custom RuleFunc closures can pass, fail with the rule's configured message,
// fail with a dynamic message, and run without any provider registry.
func TestRuleCustomMethods(t *testing.T) {
	ctx := &Context{NewRecord: true, Field: "custom"}

	failRule := &Rule{Func: func(any, *Context) (bool, string) { return false, "" }}
	if ok, msg := failRule.Process("some data", ctx); ok || msg != "" {
		t.Errorf("failRule = (%v, %q), want (false, \"\")", ok, msg)
	}

	passRule := &Rule{Func: func(any, *Context) (bool, string) { return true, "" }}
	if ok, msg := passRule.Process("some data", ctx); !ok || msg != "" {
		t.Errorf("passRule = (%v, %q), want (true, \"\")", ok, msg)
	}

	msgFuncRule := &Rule{Func: func(any, *Context) (bool, string) { return false, "string" }}
	if ok, msg := msgFuncRule.Process("some data", ctx); ok || msg != "string" {
		t.Errorf("msgFuncRule = (%v, %q), want (false, \"string\")", ok, msg)
	}

	fallbackRule := &Rule{
		Func:    func(any, *Context) (bool, string) { return false, "" },
		Message: "foo",
	}
	if ok, msg := fallbackRule.Process("some data", ctx); ok || msg != "foo" {
		t.Errorf("fallbackRule = (%v, %q), want (false, \"foo\")", ok, msg)
	}
}

// Ports: Validation/ValidationRuleTest::testHasName
//
// ValidationSet.Has reports whether a rule with the given name is present.
func TestValidationSetHasName(t *testing.T) {
	rules := NewValidationSet()
	rules.Add("myUniqueName", Rule{Func: func(any, *Context) (bool, string) { return false, "" }})
	if !rules.Has("myUniqueName") {
		t.Error("Has(myUniqueName) = false, want true")
	}
	if rules.Has("myMadeUpName") {
		t.Error("Has(myMadeUpName) = true, want false")
	}
}

package validation

import "testing"

// Group defaults and field overrides let one form require different fields on create and update.
// Ports: Validation/ValidatorTest::testRequirePresenceAsArray, Validation/ValidatorTest::testRequirePresenceAsArrayWithIntegerKey
func TestPresenceFields(t *testing.T) {
	v := NewValidator().RequirePresenceFields([]PresenceField{{Name: "title"}, {Name: "created"}})
	for _, f := range []string{"title", "created"} {
		if !v.IsPresenceRequired(f, true) {
			t.Fatal(f)
		}
	}
	v.RequirePresenceFields([]PresenceField{{"title", []Option{On(Never)}}, {"content", []Option{On(OnUpdate)}}, {Name: "subject"}}, On(Always))
	v.RequirePresenceFields([]PresenceField{{Name: "0"}, {"1", []Option{On(Never)}}, {Name: "another_field"}})
	for _, tc := range []struct {
		name           string
		create, update bool
	}{{"title", false, false}, {"content", false, true}, {"subject", true, true}, {"0", true, true}, {"1", false, false}} {
		if v.IsPresenceRequired(tc.name, true) != tc.create || v.IsPresenceRequired(tc.name, false) != tc.update {
			t.Errorf("%s presence mode", tc.name)
		}
	}
}

// An individual required-field message takes precedence over its group's message.
// Ports: Validation/ValidatorTest::testCustomErrorsWithPresenceRequiredAsArray
func TestPresenceFieldMessages(t *testing.T) {
	fields := []PresenceField{{Name: "title"}, {Name: "content"}}
	v := NewValidator()
	for _, message := range []string{"Custom message", "Test message"} {
		if message != "Custom message" {
			fields[0].Options = []Option{Message(message)}
		}
		v.RequirePresenceFields(fields, Message("Custom message"))
		requireErrorsJSON(t, v.Validate(map[string]any{"foo": "something"}, true), `{"content":{"_required":"Custom message"},"title":{"_required":"`+message+`"}}`)
	}
}

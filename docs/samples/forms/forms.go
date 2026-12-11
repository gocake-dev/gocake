// Package forms is the sample for the forms documentation page: a modelless
// contact form with schema, validator, process action, and FormProtector.
package forms

import (
	"context"

	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/validation"
)

// NewContactForm returns a modelless form that validates a sender's name,
// email and message before invoking send.
func NewContactForm(send func(ctx context.Context, data map[string]any) error) *form.Form {
	return &form.Form{
		BuildSchema: func(s *form.Schema) *form.Schema {
			return s.AddFields(
				form.FieldDefinition{Name: "name", Attributes: map[string]any{"type": "string", "length": 100}},
				form.FieldDefinition{Name: "email", Attributes: "string"},
				form.FieldDefinition{Name: "body", Attributes: "text"},
			)
		},
		BuildValidators: map[string]func(*validation.Validator){
			form.DefaultValidator: func(v *validation.Validator) {
				v.RequirePresence("name", validation.On(validation.Always)).NotEmptyString("name")
				v.RequirePresence("email", validation.On(validation.Always)).Email("email")
				v.RequirePresence("body", validation.On(validation.Always)).MinLength("body", 10)
			},
		},
		Process: func(ctx context.Context, data map[string]any) (bool, error) {
			if err := send(ctx, data); err != nil {
				return false, err
			}
			return true, nil
		},
	}
}

// ProtectToken builds signed _Token fields for a form submission.
func ProtectToken(action, sessionID string, fields ...string) (map[string]any, error) {
	p := form.NewFormProtector(false)
	for _, f := range fields {
		p.AddField(f, true, nil)
	}
	tok, err := p.BuildTokenData(action, sessionID)
	if err != nil {
		return nil, err
	}
	delete(tok, "debug")
	return tok, nil
}

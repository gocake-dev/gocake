---
title: "Modelless Forms"
linkTitle: "Forms"
group: "The Basics"
weight: 55
description: "The form package: modelless forms with field schemas, validation, processing hooks, and FormProtector tampering checks."
---

The package `github.com/gocake-dev/gocake/form` ports CakePHP's
`Cake\Form`: modelless forms backed by a `form.Schema` and
`validation.Validator`, plus `form.FormProtector` for HMAC-signed form
tampering protection.

| CakePHP | gocake |
|---|---|
| `Cake\Form\Form` | `form.Form` with `BuildSchema`, `BuildValidators`, `Process` |
| `Cake\Form\Schema` | `form.Schema` (`AddField`, `AddFields`, `Field`, `FieldType`) |
| `$form->execute($data)` | `f.Execute(ctx, data, form.ExecuteOptions{})` |
| `Cake\Form\FormProtector` | `form.NewFormProtector(debug, unlocked...)` |

## Building and executing a modelless form

Define a form by wiring its schema, default validator, and `Process`
action. `Execute` clones the submitted data, validates it, and invokes
`Process` only when validation passes:

```go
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
```

## Form tampering protection

`FormProtector` signs the expected fields, locked hidden values, action
URL and session ID with HMAC-SHA1 keyed by `utility.Salt()`, and verifies
submissions with constant-time comparison:

```go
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
```

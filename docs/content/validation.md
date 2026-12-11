---
title: "Validation"
linkTitle: "Validation"
group: "Digging Deeper"
weight: 20
description: "The validation package: Validator, ValidationSet, presence and empty rules, type/number/date checks, MaxDecimalPlaces, and nested validators."
---

The package `github.com/gocake-dev/gocake/validation` ports CakePHP 5's
`Cake\Validation` (`Validator`, `ValidationSet`, `ValidationRule`, and
standalone predicate functions).

| CakePHP | gocake |
|---|---|
| `new Validator()` | `validation.NewValidator()` |
| `requirePresence($field, 'create')` | `v.RequirePresence(field, validation.On(validation.OnCreate))` |
| `allowEmptyString` / `notEmptyString` | `v.AllowEmptyString` / `v.NotEmptyString` |
| `decimal($field, $places)` | `v.Decimal(field, places)` or `v.MaxDecimalPlaces(field, max)` |
| `date($field, ['ymd'])` | `v.Date(field, nil)` |
| `addNested` / `addNestedMany` | `v.AddNested` / `v.AddNestedMany` |

## Validating fields and decimal scale

`Validator.MaxDecimalPlaces` accepts integers and decimals up to a column's
declared scale (e.g., `DECIMAL(12, 2)` accepts `4800`, `4800.5`, and
`4800.50`, and rejects `4800.555`), which `cake bake model` generates
automatically for scaled decimal columns:

```go
// NewDealValidator validates deal payloads including scaled DECIMAL(12, 2)
// amounts and optional ISO dates.
func NewDealValidator() *validation.Validator {
	v := validation.NewValidator()
	v.RequirePresence("company_id", validation.On(validation.OnCreate)).
		Integer("company_id").
		NotEmptyString("company_id")
	v.RequirePresence("title", validation.On(validation.OnCreate)).
		MaxLength("title", 120).
		NotEmptyString("title")
	v.MaxDecimalPlaces("value", 2).
		GreaterThanOrEqual("value", 0).
		NotEmptyString("value")
	v.Date("expected_close", nil).
		AllowEmptyString("expected_close")
	return v
}
```

## Rule evaluation and PHP compatibility

Build a `validation.Validator` once, then call `Validate` or `ValidateContext`
for submitted records. `Context.Data` is the submitted data; rules must treat it
as read-only. Fields and rules run in their definition order.

`SetStopOnFailure(true)` supplies a default for subsequently added rules.
Use `Last(false)` on a helper or `Rule.WithLast(false)` on a custom rule to
continue collecting failures. `Message("")` removes the helper message and
uses the default `"The provided value is invalid"`.

`Equals` and `NotEquals` use PHP's loose comparison: `true` equals a non-empty
string, and `"0123"` equals `"123"`. Comparison helpers accept integer bounds
without converting them to `float64`.

`Email` and `Decimal` preserve CakePHP's PCRE `$` behavior: they accept one
trailing newline. Apply explicit normalization or a stricter custom rule when
input must have no trailing newline. `DecimalForLocale` accepts a locale per
call.

`EmailDeepResult` checks absolute DNS names with a five-second timeout and
returns resolver failures as errors. `EmailDeep` retains its bool API and
returns false for resolver failures. Custom resolvers must honor their context.

`UploadedFile` checks upload size and MIME options when the rule is defined.
File rules accept parsed uploads or an already opened reader.

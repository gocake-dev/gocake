package validationsamples

import "github.com/gocake-dev/gocake/validation"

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

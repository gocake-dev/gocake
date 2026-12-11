package validation_test

import (
	"testing"

	"github.com/gocake-dev/gocake/validation"
)

func TestMaxDecimalPlaces(t *testing.T) {
	valid := []any{"0", "100", "100.5", "100.50", "-42.99", "+3.1", ".5", ".25", 100, 12.5, 12.34}
	for _, v := range valid {
		if !validation.MaxDecimalPlaces(v, 2) {
			t.Errorf("MaxDecimalPlaces(%v, 2) = false, want true", v)
		}
	}
	invalid := []any{"100.555", "0.001", "abc", "", "1e2", "12.34.56", "12.", true}
	for _, v := range invalid {
		if validation.MaxDecimalPlaces(v, 2) {
			t.Errorf("MaxDecimalPlaces(%v, 2) = true, want false", v)
		}
	}
	if !validation.MaxDecimalPlaces("42", 0) || validation.MaxDecimalPlaces("42.5", 0) {
		t.Error("MaxDecimalPlaces(..., 0) should accept whole numbers and reject fractions")
	}

	v := validation.NewValidator().MaxDecimalPlaces("amount", 2)
	if errs := v.Validate(map[string]any{"amount": "1250.5"}, true); len(errs) != 0 {
		t.Fatalf("valid amount errors: %v", errs)
	}
	if errs := v.Validate(map[string]any{"amount": "1250.555"}, true); len(errs["amount"]) == 0 {
		t.Fatal("expected validation error for 3 decimal places")
	}
}

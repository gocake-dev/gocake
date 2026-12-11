package validationsamples

import "testing"

func TestValidationSamples(t *testing.T) {
	v := NewDealValidator()

	if errs := v.Validate(map[string]any{
		"company_id":     "1",
		"title":          "Annual Plan",
		"value":          "4800.50",
		"expected_close": "2027-01-20",
	}, true); len(errs) != 0 {
		t.Fatalf("valid payload errors: %v", errs)
	}

	errs := v.Validate(map[string]any{
		"title":          "Annual Plan",
		"value":          "4800.555",
		"expected_close": "not-a-date",
	}, true)
	for _, field := range []string{"company_id", "value", "expected_close"} {
		if len(errs[field]) == 0 {
			t.Errorf("expected error on %q; got %v", field, errs)
		}
	}
}

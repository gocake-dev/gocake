package validation

import "testing"

// Review 350: a float is checked as the text PHP's (string) cast gives
// it. 0.00001 is "1.0E-5" in PHP, which Decimal accepts with one place
// (the exponent form is a decimal) and which is six characters long; Go's
// "1E-05" failed both.
func TestFloatCheckedAsPHPText(t *testing.T) {
	if !Decimal(0.00001, 1) {
		t.Error("Decimal(0.00001, 1) should be true as in PHP")
	}
	if !MinLength(0.00001, 6) {
		t.Error("MinLength(0.00001, 6) should be true as in PHP")
	}
}

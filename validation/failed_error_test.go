package validation_test

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/gocake-dev/gocake/validation"
)

func TestFailedErrorCarriesFieldErrorsAndStatus(t *testing.T) {
	err := fmt.Errorf("submit: %w", validation.NewFieldError("email", "email", "must be an email address"))
	carrier, ok := errors.AsType[validation.ErrorsCarrier](err)
	if !ok {
		t.Fatal("a wrapped FailedError is not an ErrorsCarrier")
	}
	if msg, ok := carrier.ValidationErrors()["email"].Get("email"); !ok || msg != "must be an email address" {
		t.Fatalf("errors = %v", carrier.ValidationErrors())
	}
	failed, _ := errors.AsType[*validation.FailedError](err)
	if failed.StatusCode() != http.StatusUnprocessableEntity || failed.Error() != "validation failed" {
		t.Fatalf("status %d, message %q", failed.StatusCode(), failed.Error())
	}
	if got := validation.NewFailedError(validation.Errors{"a": nil}).ValidationErrors(); len(got) != 1 {
		t.Fatalf("NewFailedError errors = %v", got)
	}
}

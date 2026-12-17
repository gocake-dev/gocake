package validation_test

import (
	"testing"

	"github.com/gocake-dev/gocake/validation"
)

func TestErrorsMessagesHelpers(t *testing.T) {
	errs := validation.Errors{
		"email": {
			{Rule: "required", Message: "email is required"},
			{Rule: "email", Message: "invalid email format"},
		},
		"name": {
			{Rule: "notBlank", Message: "name is required"},
		},
	}
	first := errs.Messages()
	if first["email"] != "email is required" || first["name"] != "name is required" {
		t.Fatalf("Messages() = %+v", first)
	}
	all := errs.AllMessages()
	if len(all["email"]) != 2 || all["email"][1] != "invalid email format" {
		t.Fatalf("AllMessages() = %+v", all)
	}
}

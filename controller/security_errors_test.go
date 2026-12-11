package controller_test

import (
	"net/http"
	"testing"

	"github.com/gocake-dev/gocake/controller"
)

// Ports: Controller/Exception/SecurityExceptionTest::testGetType, Controller/Exception/SecurityExceptionTest::testSetMessage, Controller/Exception/SecurityExceptionTest::testSetGetReason
// SecurityError defaults to type "secure" and HTTP 400 while allowing callers to update its message and reason.
func TestSecurityError(t *testing.T) {
	err := controller.NewSecurityError("")
	if err.Type() != "secure" {
		t.Errorf("Type() = %q, want secure", err.Type())
	}
	if err.StatusCode() != http.StatusBadRequest {
		t.Errorf("StatusCode() = %d, want 400", err.StatusCode())
	}
	err.SetMessage("foo")
	if err.Error() != "foo" {
		t.Errorf("Error() = %q, want foo", err.Error())
	}
	if ret := err.SetReason("canary"); ret != err {
		t.Error("SetReason should return receiver")
	}
	if err.Reason() != "canary" {
		t.Errorf("Reason() = %q, want canary", err.Reason())
	}
}

// Ports: Controller/Exception/AuthSecurityExceptionTest::testGetType
// AuthSecurityError reports type "auth" to distinguish authentication security failures from general ones.
func TestAuthSecurityError(t *testing.T) {
	err := controller.NewAuthSecurityError("")
	if err.Type() != "auth" {
		t.Errorf("Type() = %q, want auth", err.Type())
	}
	if err.StatusCode() != http.StatusBadRequest {
		t.Errorf("StatusCode() = %d, want 400", err.StatusCode())
	}
}

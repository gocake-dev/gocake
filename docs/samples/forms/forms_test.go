package forms

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/utility"
)

func TestContactForm(t *testing.T) {
	ctx := context.Background()
	var sent map[string]any
	f := NewContactForm(func(_ context.Context, data map[string]any) error {
		sent = data
		return nil
	})

	if ok, err := f.Execute(ctx, map[string]any{"name": "", "email": "bad", "body": "short"}, form.ExecuteOptions{}); err != nil || ok {
		t.Fatalf("invalid Execute = (%v, %v)", ok, err)
	}
	if len(f.Error("email")) == 0 || len(f.Error("body")) == 0 {
		t.Errorf("expected email and body errors, got %#v", f.Errors())
	}

	ok, err := f.Execute(ctx, map[string]any{
		"name":  "Ada",
		"email": "ada@example.com",
		"body":  "Hello from the contact page.",
	}, form.ExecuteOptions{})
	if err != nil || !ok || sent["email"] != "ada@example.com" {
		t.Fatalf("valid Execute = (%v, %v), sent=%#v", ok, err, sent)
	}

	prevSalt, _ := utility.Salt()
	utility.SetSalt("0123456789abcdef0123456789abcdef")
	t.Cleanup(func() { utility.SetSalt(prevSalt) })

	token, err := ProtectToken("/contact", "sess-1", "name", "email", "body")
	if err != nil {
		t.Fatal(err)
	}
	p := form.NewFormProtector(false)
	if !p.Validate(map[string]any{
		"name":   "Ada",
		"email":  "ada@example.com",
		"body":   "Hello from the contact page.",
		"_Token": token,
	}, "/contact", "sess-1") {
		t.Fatalf("Validate failed: %s", p.GetError())
	}
}

package mailersamples

import (
	"context"
	"strings"
	"testing"
)

func TestMailerSamples(t *testing.T) {
	res, err := SendWelcome(context.Background(), "ada@example.com", "Ada")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Headers, "ada@example.com") || !strings.Contains(res.Message, "Thanks for signing up, Ada.") {
		t.Fatalf("unexpected delivery result: %+v", res)
	}
}

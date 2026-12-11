package i18nsamples

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/i18n"
)

func TestI18nSamples(t *testing.T) {
	t.Cleanup(i18n.Clear)
	i18n.SetTranslator("default", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{
			"Hello {0}": {Singular: "Bonjour {0}"},
		}), nil
	}, "fr_FR")

	if got := GreetUser(context.Background(), "fr_FR", "Ada"); got != "Bonjour Ada" {
		t.Fatalf("GreetUser = %q, want Bonjour Ada", got)
	}
	if got := FormatOrderTotal(12.5, "USD", "en_US"); !strings.Contains(got, "12.50") {
		t.Fatalf("FormatOrderTotal = %q, want formatted USD amount", got)
	}
}

package i18nsamples

import (
	"context"

	"github.com/gocake-dev/gocake/i18n"
)

// GreetUser formats a translated greeting using a request-scoped locale on ctx.
func GreetUser(ctx context.Context, locale, name string) string {
	ctx = i18n.WithLocale(ctx, locale)
	return i18n.TContext(ctx, "Hello {0}", name)
}

// FormatOrderTotal formats an amount as currency in the given locale.
func FormatOrderTotal(amount float64, currency, locale string) string {
	return i18n.Currency(amount, currency, i18n.WithNumberLocale(locale))
}

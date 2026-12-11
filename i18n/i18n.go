package i18n

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/gocake-dev/gocake/cache"
)

const (
	// DefaultLocaleValue is the fallback locale when none is configured ("en_US").
	DefaultLocaleValue = "en_US"

	// DefaultCacheConfig is the default cache pool name used by the I18n facade.
	DefaultCacheConfig = "_cake_translations_"
)

type localeContextKey struct{}

// WithLocale returns a derived context carrying locale for request-scoped
// translations via TContext, TnContext, TdContext, etc.
func WithLocale(ctx context.Context, locale string) context.Context {
	return context.WithValue(ctx, localeContextKey{}, locale)
}

// LocaleFromContext retrieves a locale stored with WithLocale.
func LocaleFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	v, ok := ctx.Value(localeContextKey{}).(string)
	if !ok || v == "" {
		return "", false
	}
	return v, true
}

var (
	facadeMu       sync.RWMutex
	facadeRegistry *TranslatorRegistry
	facadeLocale   = DefaultLocaleValue
	facadeDefault  = DefaultLocaleValue
	facadeCacheCfg = DefaultCacheConfig
)

// Translators returns the shared TranslatorRegistry, initializing it lazily
// and attaching the configured cache pool if registered in package cache.
func Translators() *TranslatorRegistry {
	facadeMu.Lock()
	defer facadeMu.Unlock()
	return translatorsLocked()
}

func translatorsLocked() *TranslatorRegistry {
	if facadeRegistry != nil {
		return facadeRegistry
	}
	r := NewTranslatorRegistry(NewPackageLocator(), defaultFormatterLocator(), facadeLocale)
	if engine, err := cache.Pool(facadeCacheCfg); err == nil && engine != nil {
		r.SetCacher(engine)
	}
	facadeRegistry = r
	return r
}

// SetCacheConfig sets the cache pool name used when lazily building the shared
// TranslatorRegistry. It returns ErrCacheConfigLocked if the registry has
// already been constructed; call Clear() first to reconfigure.
func SetCacheConfig(name string) error {
	facadeMu.Lock()
	defer facadeMu.Unlock()
	if facadeRegistry != nil {
		return fmt.Errorf("%w: SetCacheConfig() must be called before the translators registry is built; call Clear() first", ErrCacheConfigLocked)
	}
	facadeCacheCfg = name
	return nil
}

// Clear drops the shared TranslatorRegistry so it will be rebuilt on next use.
// Configured default locale and cache config name are preserved.
func Clear() {
	facadeMu.Lock()
	facadeRegistry = nil
	facadeMu.Unlock()
}

// SetLocale sets the active global locale and updates the shared registry if built.
func SetLocale(locale string) {
	if locale == "" {
		locale = DefaultLocaleValue
	}
	facadeMu.Lock()
	facadeLocale = locale
	reg := facadeRegistry
	facadeMu.Unlock()
	if reg != nil {
		reg.SetLocale(locale)
	}
}

// GetLocale returns the active global locale.
func GetLocale() string {
	facadeMu.RLock()
	loc := facadeLocale
	facadeMu.RUnlock()
	if loc == "" {
		return DefaultLocaleValue
	}
	return loc
}

// DefaultLocale returns the configured application default locale. It is not
// changed by SetLocale calls.
func DefaultLocale() string {
	facadeMu.RLock()
	def := facadeDefault
	facadeMu.RUnlock()
	if def == "" {
		return DefaultLocaleValue
	}
	return def
}

// SetDefaultLocale sets the application default locale returned by DefaultLocale.
func SetDefaultLocale(locale string) {
	if locale == "" {
		locale = DefaultLocaleValue
	}
	facadeMu.Lock()
	facadeDefault = locale
	facadeMu.Unlock()
}

// GetDefaultFormatter returns the default formatter name on the shared registry.
func GetDefaultFormatter() string {
	return Translators().DefaultFormatter()
}

// SetDefaultFormatter sets the default formatter name on the shared registry.
func SetDefaultFormatter(name string) {
	Translators().SetDefaultFormatter(name)
}

// UseFallback enables or disables falling back to the "default" domain on the
// shared registry.
func UseFallback(enable bool) {
	Translators().UseFallback(enable)
}

// Config registers a DomainLoader for domain name (or FallbackLoaderName) on
// the shared registry.
func Config(name string, loader DomainLoader) {
	Translators().RegisterLoader(name, loader)
}

// SetTranslator registers a lazy PackageLoader for domain name and optional
// locale (defaults to GetLocale()) on the shared registry.
func SetTranslator(name string, loader PackageLoader, locale ...string) {
	loc := ""
	if len(locale) > 0 {
		loc = locale[0]
	}
	if loc == "" {
		loc = GetLocale()
	}
	reg := Translators()
	wrapped := reg.SetLoaderFallback(name, loader)
	reg.Packages().SetLoader(name, loc, wrapped)
}

// GetTranslator returns the Translator for domain name (defaults to "default")
// and optional locale (defaults to GetLocale()).
func GetTranslator(name string, locale ...string) (*Translator, error) {
	return GetTranslatorContext(context.Background(), name, locale...)
}

// GetTranslatorContext returns the Translator for domain name and optional
// locale using ctx for file/cache I/O. When no explicit locale is passed, it
// checks LocaleFromContext(ctx) before falling back to GetLocale().
func GetTranslatorContext(ctx context.Context, name string, locale ...string) (*Translator, error) {
	if name == "" {
		name = "default"
	}
	loc := ""
	if len(locale) > 0 {
		loc = locale[0]
	}
	if loc == "" {
		if ctxLoc, ok := LocaleFromContext(ctx); ok {
			loc = ctxLoc
		} else {
			loc = GetLocale()
		}
	}
	return Translators().Get(ctx, name, loc)
}

// unpackArgs normalizes variadic translation arguments into a tokenValues map.
// A single map[string]any preserves named placeholders; a single []any or
// []string unpacks into "0", "1", ...; otherwise positional args map to "0", "1", ...
func unpackArgs(args []any) map[string]any {
	if len(args) == 0 {
		return nil
	}
	if len(args) == 1 {
		switch x := args[0].(type) {
		case map[string]any:
			return cloneAnyMap(x)
		case []any:
			m := make(map[string]any, len(x))
			for i, v := range x {
				m[strconv.Itoa(i)] = v
			}
			return m
		case []string:
			m := make(map[string]any, len(x))
			for i, v := range x {
				m[strconv.Itoa(i)] = v
			}
			return m
		}
	}
	m := make(map[string]any, len(args))
	for i, v := range args {
		m[strconv.Itoa(i)] = v
	}
	return m
}

func translateHelper(ctx context.Context, domain, key string, extra map[string]any, args []any) string {
	if key == "" {
		return ""
	}
	tr, err := GetTranslatorContext(ctx, domain)
	if err != nil {
		return key
	}
	vars := unpackArgs(args)
	if len(extra) > 0 {
		if vars == nil {
			vars = make(map[string]any, len(extra))
		}
		for k, v := range extra {
			vars[k] = v
		}
	}
	out, err := tr.Translate(key, vars)
	if err != nil {
		return key
	}
	return out
}

// T translates a singular message in the "default" domain (port of __).
func T(singular string, args ...any) string {
	return TContext(context.Background(), singular, args...)
}

// TContext translates a singular message in the "default" domain using ctx.
func TContext(ctx context.Context, singular string, args ...any) string {
	return translateHelper(ctx, "default", singular, nil, args)
}

// Tn translates a singular/plural message in the "default" domain (port of __n).
func Tn(singular, plural string, count int, args ...any) string {
	return TnContext(context.Background(), singular, plural, count, args...)
}

// TnContext translates a singular/plural message in the "default" domain using ctx.
func TnContext(ctx context.Context, singular, plural string, count int, args ...any) string {
	if singular == "" {
		return ""
	}
	return translateHelper(ctx, "default", plural, map[string]any{
		"_count":    count,
		"_singular": singular,
	}, args)
}

// Td translates a message in a specific domain (port of __d).
func Td(domain, msg string, args ...any) string {
	return TdContext(context.Background(), domain, msg, args...)
}

// TdContext translates a message in a specific domain using ctx.
func TdContext(ctx context.Context, domain, msg string, args ...any) string {
	return translateHelper(ctx, domain, msg, nil, args)
}

// Tdn translates a singular/plural message in a specific domain (port of __dn).
func Tdn(domain, singular, plural string, count int, args ...any) string {
	return TdnContext(context.Background(), domain, singular, plural, count, args...)
}

// TdnContext translates a singular/plural message in a specific domain using ctx.
func TdnContext(ctx context.Context, domain, singular, plural string, count int, args ...any) string {
	if singular == "" {
		return ""
	}
	return translateHelper(ctx, domain, plural, map[string]any{
		"_count":    count,
		"_singular": singular,
	}, args)
}

// Tx translates a contextual message in the "default" domain (port of __x).
func Tx(msgCtx, singular string, args ...any) string {
	return TxContext(context.Background(), msgCtx, singular, args...)
}

// TxContext translates a contextual message in the "default" domain using ctx.
func TxContext(ctx context.Context, msgCtx, singular string, args ...any) string {
	return translateHelper(ctx, "default", singular, map[string]any{
		"_context": msgCtx,
	}, args)
}

// Txn translates a contextual singular/plural message in the "default" domain (port of __xn).
func Txn(msgCtx, singular, plural string, count int, args ...any) string {
	return TxnContext(context.Background(), msgCtx, singular, plural, count, args...)
}

// TxnContext translates a contextual singular/plural message in the "default" domain using ctx.
func TxnContext(ctx context.Context, msgCtx, singular, plural string, count int, args ...any) string {
	if singular == "" {
		return ""
	}
	return translateHelper(ctx, "default", plural, map[string]any{
		"_count":    count,
		"_singular": singular,
		"_context":  msgCtx,
	}, args)
}

// Tdx translates a contextual message in a specific domain (port of __dx).
func Tdx(domain, msgCtx, msg string, args ...any) string {
	return TdxContext(context.Background(), domain, msgCtx, msg, args...)
}

// TdxContext translates a contextual message in a specific domain using ctx.
func TdxContext(ctx context.Context, domain, msgCtx, msg string, args ...any) string {
	return translateHelper(ctx, domain, msg, map[string]any{
		"_context": msgCtx,
	}, args)
}

// Tdxn translates a contextual singular/plural message in a specific domain (port of __dxn).
func Tdxn(domain, msgCtx, singular, plural string, count int, args ...any) string {
	return TdxnContext(context.Background(), domain, msgCtx, singular, plural, count, args...)
}

// TdxnContext translates a contextual singular/plural message in a specific domain using ctx.
func TdxnContext(ctx context.Context, domain, msgCtx, singular, plural string, count int, args ...any) string {
	if singular == "" {
		return ""
	}
	return translateHelper(ctx, domain, plural, map[string]any{
		"_count":    count,
		"_singular": singular,
		"_context":  msgCtx,
	}, args)
}

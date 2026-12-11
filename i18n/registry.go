package i18n

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/cache"
)

const (
	// FallbackLoaderName is the special domain key used to register a custom
	// fallback loader in TranslatorRegistry (mirrors CakePHP's FALLBACK_LOADER).
	FallbackLoaderName = "_fallback"

	defaultBucket = "_default_"
)

var cacheKeyPrefixPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// DomainLoader creates a Package for a given domain name and locale.
type DomainLoader func(ctx context.Context, name, locale string) (*Package, error)

// TranslatorRegistry manages cached Translator instances, package loaders,
// formatters, and optional persistent caching (port of Cake\I18n\TranslatorRegistry).
type TranslatorRegistry struct {
	mu               sync.RWMutex
	packages         *PackageLocator
	formatters       *FormatterLocator
	locale           string
	defaultFormatter string
	useFallback      bool
	cacher           cache.Engine
	cacheKeyPrefix   string
	cacheKeyPrefixFn func(name, locale string) string
	loaders          map[string]DomainLoader
	// registry[bucket][domain][locale] = *Translator
	registry map[string]map[string]map[string]*Translator
}

// NewTranslatorRegistry creates a TranslatorRegistry with default file loaders
// (.mo preferred over .po).
func NewTranslatorRegistry(packages *PackageLocator, formatters *FormatterLocator, locale string) *TranslatorRegistry {
	if packages == nil {
		packages = NewPackageLocator()
	}
	if formatters == nil {
		formatters = defaultFormatterLocator()
	}
	if locale == "" {
		locale = DefaultLocaleValue
	}
	r := &TranslatorRegistry{
		packages:         packages,
		formatters:       formatters,
		locale:           locale,
		defaultFormatter: DefaultFormatterName,
		useFallback:      true,
		loaders:          make(map[string]DomainLoader),
		registry:         make(map[string]map[string]map[string]*Translator),
	}
	r.loaders[FallbackLoaderName] = r.defaultFallbackLoader
	return r
}

func defaultFormatterLocator() *FormatterLocator {
	return NewFormatterLocator(map[string]Formatter{
		DefaultFormatterName: IcuFormatter{},
		SprintfFormatterName: SprintfFormatter{},
	})
}

func (r *TranslatorRegistry) defaultFallbackLoader(ctx context.Context, name, locale string) (*Package, error) {
	moLoader := NewMessagesFileLoader(name, locale, "mo")
	poLoader := NewMessagesFileLoader(name, locale, "po")
	chain := NewChainMessagesLoader(moLoader.Load, poLoader.Load)

	pkg, err := chain.Load(ctx)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		pkg = NewPackage(DefaultFormatterName, "", nil)
	}
	// The "cake" framework domain always uses the default ICU formatter.
	formatter := r.DefaultFormatter()
	if name == "cake" {
		formatter = DefaultFormatterName
	}
	pkg.SetFormatter(formatter)
	return pkg, nil
}

// SetLocale updates the default locale used by Get when no explicit locale is given.
func (r *TranslatorRegistry) SetLocale(locale string) {
	r.mu.Lock()
	r.locale = locale
	r.mu.Unlock()
}

// Locale returns the registry's active locale.
func (r *TranslatorRegistry) Locale() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.locale
}

// Packages returns the registry's PackageLocator.
func (r *TranslatorRegistry) Packages() *PackageLocator {
	return r.packages
}

// Formatters returns the registry's FormatterLocator.
func (r *TranslatorRegistry) Formatters() *FormatterLocator {
	return r.formatters
}

// SetCacher configures the cache.Engine used to cache built Translator instances.
func (r *TranslatorRegistry) SetCacher(cacher cache.Engine) {
	r.mu.Lock()
	r.cacher = cacher
	r.mu.Unlock()
}

// SetCacheKeyPrefix sets a static cache key prefix. An empty string disables
// prefixing. Disallowed characters return ErrInvalidPrefix.
func (r *TranslatorRegistry) SetCacheKeyPrefix(prefix string) error {
	if prefix != "" {
		if err := validateCacheKeyPrefix(prefix); err != nil {
			return err
		}
	}
	r.mu.Lock()
	r.cacheKeyPrefix = prefix
	r.cacheKeyPrefixFn = nil
	r.mu.Unlock()
	return nil
}

// SetCacheKeyPrefixFunc sets a dynamic cache key prefix resolver evaluated on
// every Get call. Returning "" disables prefixing for that lookup; returning
// disallowed characters causes Get to fail with ErrInvalidPrefix.
func (r *TranslatorRegistry) SetCacheKeyPrefixFunc(fn func(name, locale string) string) {
	r.mu.Lock()
	r.cacheKeyPrefix = ""
	r.cacheKeyPrefixFn = fn
	r.mu.Unlock()
}

func validateCacheKeyPrefix(prefix string) error {
	if !cacheKeyPrefixPattern.MatchString(prefix) {
		return fmt.Errorf("%w: translator cache key prefix `%s` contains invalid characters; allowed: A-Z, a-z, 0-9, `.`, `_`, `-`", ErrInvalidPrefix, prefix)
	}
	return nil
}

func (r *TranslatorRegistry) resolveCacheKeyPrefix(name, locale string) (string, error) {
	r.mu.RLock()
	fn := r.cacheKeyPrefixFn
	staticPrefix := r.cacheKeyPrefix
	r.mu.RUnlock()

	if fn != nil {
		p := fn(name, locale)
		if p != "" {
			if err := validateCacheKeyPrefix(p); err != nil {
				return "", err
			}
		}
		return p, nil
	}
	return staticPrefix, nil
}

// Clear drops all cached in-memory Translator entries while preserving the
// configured cacher, cache key prefix, packages, loaders, and options.
func (r *TranslatorRegistry) Clear() {
	r.mu.Lock()
	r.registry = make(map[string]map[string]map[string]*Translator)
	r.mu.Unlock()
}

// RegisterLoader registers a custom DomainLoader for domain name (or
// FallbackLoaderName to override the default file loader).
func (r *TranslatorRegistry) RegisterLoader(name string, loader DomainLoader) {
	r.mu.Lock()
	r.loaders[name] = loader
	r.mu.Unlock()
}

// DefaultFormatter returns the default formatter name for newly loaded packages.
func (r *TranslatorRegistry) DefaultFormatter() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.defaultFormatter
}

// SetDefaultFormatter sets the default formatter name for newly loaded packages.
func (r *TranslatorRegistry) SetDefaultFormatter(name string) {
	r.mu.Lock()
	r.defaultFormatter = name
	r.mu.Unlock()
}

// UseFallback enables or disables falling back to the "default" domain when a
// message is missing from a non-default domain.
func (r *TranslatorRegistry) UseFallback(enable bool) {
	r.mu.Lock()
	r.useFallback = enable
	r.mu.Unlock()
}

// SetLoaderFallback wraps loader so that if it returns a nil Package or one
// without an explicit fallback domain, the fallback is set to "default" when
// fallback is enabled and name != "default".
func (r *TranslatorRegistry) SetLoaderFallback(name string, loader PackageLoader) PackageLoader {
	r.mu.RLock()
	useFallback := r.useFallback
	r.mu.RUnlock()

	if !useFallback || name == "default" {
		return loader
	}
	return func(ctx context.Context) (*Package, error) {
		pkg, err := loader(ctx)
		if err != nil {
			return nil, err
		}
		if pkg == nil {
			pkg = NewPackage(DefaultFormatterName, "", nil)
		}
		if pkg.Fallback() == "" {
			pkg.SetFallback("default")
		}
		return pkg, nil
	}
}

func (r *TranslatorRegistry) applyFallbackPackage(name string, pkg *Package) *Package {
	if pkg == nil {
		pkg = NewPackage(DefaultFormatterName, "", nil)
	}
	if pkg.Fallback() != "" {
		return pkg
	}
	r.mu.RLock()
	useFallback := r.useFallback
	r.mu.RUnlock()
	if useFallback && name != "default" {
		pkg.SetFallback("default")
	}
	return pkg
}

// Get returns the Translator for domain name and locale (defaulting to the
// registry's current locale when locale is "").
func (r *TranslatorRegistry) Get(ctx context.Context, name, locale string) (*Translator, error) {
	if locale == "" {
		locale = r.Locale()
	}
	prefix, err := r.resolveCacheKeyPrefix(name, locale)
	if err != nil {
		return nil, err
	}
	bucket := defaultBucket
	if prefix != "" {
		bucket = prefix
	}

	r.mu.RLock()
	if byDomain, ok := r.registry[bucket]; ok {
		if byLocale, ok := byDomain[name]; ok {
			if tr, ok := byLocale[locale]; ok {
				r.mu.RUnlock()
				return tr, nil
			}
		}
	}
	cacher := r.cacher
	r.mu.RUnlock()

	if cacher == nil {
		tr, err := r.buildTranslator(ctx, name, locale)
		if err != nil {
			return nil, err
		}
		r.storeInMemory(bucket, name, locale, tr)
		return tr, nil
	}

	keyName := strings.ReplaceAll(name, "/", ".")
	cacheKey := fmt.Sprintf("translations.%s.%s", keyName, locale)
	if prefix != "" {
		cacheKey = fmt.Sprintf("translations.%s.%s.%s", prefix, keyName, locale)
	}

	cached, ok, err := cacher.Get(ctx, cacheKey)
	if err == nil && ok {
		if tr, valid := cached.(*Translator); valid && tr != nil {
			r.storeInMemory(bucket, name, locale, tr)
			return tr, nil
		}
	}

	tr, err := r.buildTranslator(ctx, name, locale)
	if err != nil {
		return nil, err
	}
	_ = cacher.Set(ctx, cacheKey, tr, 0)
	r.storeInMemory(bucket, name, locale, tr)
	return tr, nil
}

func (r *TranslatorRegistry) storeInMemory(bucket, name, locale string, tr *Translator) {
	r.mu.Lock()
	if r.registry[bucket] == nil {
		r.registry[bucket] = make(map[string]map[string]*Translator)
	}
	if r.registry[bucket][name] == nil {
		r.registry[bucket][name] = make(map[string]*Translator)
	}
	r.registry[bucket][name][locale] = tr
	r.mu.Unlock()
}

func (r *TranslatorRegistry) buildTranslator(ctx context.Context, name, locale string) (*Translator, error) {
	if r.packages.Has(name, locale) {
		return r.createInstance(ctx, name, locale)
	}

	r.mu.RLock()
	loader := r.loaders[name]
	if loader == nil {
		loader = r.loaders[FallbackLoaderName]
	}
	r.mu.RUnlock()

	var pkg *Package
	if loader != nil {
		var err error
		pkg, err = loader(ctx, name, locale)
		if err != nil {
			return nil, err
		}
	}
	pkg = r.applyFallbackPackage(name, pkg)
	r.packages.Set(name, locale, pkg)
	return r.createInstance(ctx, name, locale)
}

func (r *TranslatorRegistry) createInstance(ctx context.Context, name, locale string) (*Translator, error) {
	pkg, err := r.packages.Get(ctx, name, locale)
	if err != nil {
		return nil, err
	}
	var fallback *Translator
	if fb := pkg.Fallback(); fb != "" && fb != name {
		fallback, err = r.Get(ctx, fb, locale)
		if err != nil {
			return nil, err
		}
	}
	formatter, err := r.formatters.Get(pkg.Formatter())
	if err != nil {
		return nil, err
	}
	return NewTranslator(locale, pkg, formatter, fallback), nil
}

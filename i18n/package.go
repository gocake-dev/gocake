package i18n

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
)

// MessageEntry represents a single translation entry in a Package.
// It may hold a simple singular string, a plural slice, or context-keyed
// singular/plural variants (mirroring CakePHP's string | []string | _context map).
type MessageEntry struct {
	// Singular holds the translation when the entry has no explicit context map.
	Singular string
	// Plural holds plural forms indexed by plural rule number when not context-keyed.
	Plural []string
	// Contexts maps context names ("" for the default/uncontextualized entry)
	// to their singular or plural translations.
	Contexts map[string]ContextValue
	// ContextOrder preserves insertion order of Contexts keys so uncontextualized
	// lookups fall back to the first declared context just like PHP's current().
	ContextOrder []string
}

// ContextValue holds either a singular string or plural forms for one context.
type ContextValue struct {
	Singular string
	Plural   []string
	IsPlural bool
}

// StringMessage constructs a simple singular MessageEntry.
func StringMessage(s string) MessageEntry {
	return MessageEntry{Singular: s}
}

// PluralMessage constructs a plural-forms MessageEntry.
func PluralMessage(forms ...string) MessageEntry {
	return MessageEntry{Plural: slices.Clone(forms)}
}

// ContextMessage constructs a MessageEntry with context-keyed singular strings.
func ContextMessage(contexts map[string]string) MessageEntry {
	e := MessageEntry{
		Contexts: make(map[string]ContextValue, len(contexts)),
	}
	keys := make([]string, 0, len(contexts))
	for k := range contexts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		e.Contexts[k] = ContextValue{Singular: contexts[k]}
		e.ContextOrder = append(e.ContextOrder, k)
	}
	return e
}

// ContextPluralMessage constructs a MessageEntry with context-keyed plural slices.
func ContextPluralMessage(contexts map[string][]string) MessageEntry {
	e := MessageEntry{
		Contexts: make(map[string]ContextValue, len(contexts)),
	}
	keys := make([]string, 0, len(contexts))
	for k := range contexts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		e.Contexts[k] = ContextValue{Plural: slices.Clone(contexts[k]), IsPlural: true}
		e.ContextOrder = append(e.ContextOrder, k)
	}
	return e
}

func (e MessageEntry) isEmpty() bool {
	if len(e.Contexts) > 0 {
		return false
	}
	if len(e.Plural) > 0 {
		return false
	}
	return e.Singular == ""
}

func (e MessageEntry) clone() MessageEntry {
	out := MessageEntry{
		Singular:     e.Singular,
		Plural:       slices.Clone(e.Plural),
		ContextOrder: slices.Clone(e.ContextOrder),
	}
	if e.Contexts != nil {
		out.Contexts = make(map[string]ContextValue, len(e.Contexts))
		for k, v := range e.Contexts {
			out.Contexts[k] = ContextValue{
				Singular: v.Singular,
				Plural:   slices.Clone(v.Plural),
				IsPlural: v.IsPlural,
			}
		}
	}
	return out
}

// setContext inserts or optionally skips a context entry while preserving insertion order.
func (e *MessageEntry) setContext(ctx string, val ContextValue, overwrite bool) {
	if e.Contexts == nil {
		e.Contexts = make(map[string]ContextValue)
	}
	if _, exists := e.Contexts[ctx]; exists {
		if !overwrite {
			return
		}
		e.Contexts[ctx] = val
		return
	}
	e.Contexts[ctx] = val
	e.ContextOrder = append(e.ContextOrder, ctx)
}

// Package holds the messages, formatter name, and optional fallback domain for
// a single translation domain and locale (port of Cake\I18n\Package).
type Package struct {
	mu        sync.RWMutex
	formatter string
	fallback  string
	messages  map[string]MessageEntry
}

// NewPackage creates a Package with the given formatter name (defaults to "default"),
// optional fallback domain name, and optional initial messages.
func NewPackage(formatter string, fallback string, messages map[string]MessageEntry) *Package {
	if formatter == "" {
		formatter = DefaultFormatterName
	}
	p := &Package{
		formatter: formatter,
		fallback:  fallback,
		messages:  make(map[string]MessageEntry, len(messages)),
	}
	for k, v := range messages {
		p.messages[k] = v.clone()
	}
	return p
}

// SetMessages replaces all messages in the package.
func (p *Package) SetMessages(messages map[string]MessageEntry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.messages = make(map[string]MessageEntry, len(messages))
	for k, v := range messages {
		p.messages[k] = v.clone()
	}
}

// AddMessage sets a single message entry by key.
func (p *Package) AddMessage(key string, entry MessageEntry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.messages == nil {
		p.messages = make(map[string]MessageEntry)
	}
	p.messages[key] = entry.clone()
}

// AddMessages merges messages into the package, overwriting matching keys.
func (p *Package) AddMessages(messages map[string]MessageEntry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.messages == nil {
		p.messages = make(map[string]MessageEntry, len(messages))
	}
	for k, v := range messages {
		p.messages[k] = v.clone()
	}
}

// Messages returns a shallow-cloned snapshot of all messages in the package.
func (p *Package) Messages() map[string]MessageEntry {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make(map[string]MessageEntry, len(p.messages))
	for k, v := range p.messages {
		out[k] = v.clone()
	}
	return out
}

// Message returns the entry for key and whether it exists.
func (p *Package) Message(key string) (MessageEntry, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	entry, ok := p.messages[key]
	if !ok {
		return MessageEntry{}, false
	}
	return entry.clone(), true
}

// Formatter returns the formatter name configured on this package.
func (p *Package) Formatter() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.formatter == "" {
		return DefaultFormatterName
	}
	return p.formatter
}

// SetFormatter sets the formatter name used for this package.
func (p *Package) SetFormatter(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.formatter = name
}

// Fallback returns the fallback domain name, or "" if none is set.
func (p *Package) Fallback() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.fallback
}

// SetFallback sets the fallback domain name ("" disables fallback).
func (p *Package) SetFallback(domain string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fallback = domain
}

// PackageLoader loads a Package lazily, returning nil when no messages exist.
type PackageLoader func(ctx context.Context) (*Package, error)

type packageSpec struct {
	pkg       *Package
	loader    PackageLoader
	converted bool
}

// PackageLocator stores packages and lazy package loaders keyed by domain name and locale.
type PackageLocator struct {
	mu       sync.Mutex
	registry map[string]map[string]*packageSpec
}

// NewPackageLocator constructs an empty PackageLocator.
func NewPackageLocator() *PackageLocator {
	return &PackageLocator{
		registry: make(map[string]map[string]*packageSpec),
	}
}

// Set registers an already-constructed Package for (name, locale).
func (l *PackageLocator) Set(name, locale string, pkg *Package) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.registry[name] == nil {
		l.registry[name] = make(map[string]*packageSpec)
	}
	l.registry[name][locale] = &packageSpec{pkg: pkg, converted: true}
}

// SetLoader registers a lazy PackageLoader for (name, locale).
func (l *PackageLocator) SetLoader(name, locale string, loader PackageLoader) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.registry[name] == nil {
		l.registry[name] = make(map[string]*packageSpec)
	}
	l.registry[name][locale] = &packageSpec{loader: loader, converted: false}
}

// Has reports whether a package or loader is registered for (name, locale).
func (l *PackageLocator) Has(name, locale string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.registry[name][locale]
	return ok
}

// Get retrieves the Package for (name, locale), invoking and caching a lazy loader
// on first access.
func (l *PackageLocator) Get(ctx context.Context, name, locale string) (*Package, error) {
	l.mu.Lock()
	spec, ok := l.registry[name][locale]
	if !ok {
		l.mu.Unlock()
		return nil, fmt.Errorf("%w: package `%s` with locale `%s` is not registered", ErrNotFound, name, locale)
	}
	if spec.converted {
		pkg := spec.pkg
		l.mu.Unlock()
		return pkg, nil
	}
	loader := spec.loader
	l.mu.Unlock()

	pkg, err := loader(ctx)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		pkg = NewPackage(DefaultFormatterName, "", nil)
	}

	l.mu.Lock()
	if l.registry[name] == nil {
		l.registry[name] = make(map[string]*packageSpec)
	}
	l.registry[name][locale] = &packageSpec{pkg: pkg, converted: true}
	l.mu.Unlock()
	return pkg, nil
}

// CloneMap returns a shallow copy of a string-keyed map (internal helper).
func cloneAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	return maps.Clone(m)
}

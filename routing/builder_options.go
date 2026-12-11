package routing

import "maps"

// SetOptions replaces the defaults for routes connected in this scope and its children.
func (b *RouteBuilder) SetOptions(opts RouteOptions) *RouteBuilder {
	b.defaultOptions = opts.clone()
	return b
}

// NamePrefix returns the prefix for subsequently connected route names.
func (b *RouteBuilder) NamePrefix() string { return b.namePrefix }

// SetNamePrefix replaces the prefix for subsequently connected route names.
func (b *RouteBuilder) SetNamePrefix(prefix string) *RouteBuilder { b.namePrefix = prefix; return b }

// NameExists reports whether a fully qualified name is already connected.
func (b *RouteBuilder) NameExists(name string) bool { _, ok := b.collection.named[name]; return ok }

func (defaults RouteOptions) overlay(o RouteOptions) RouteOptions {
	if o.Patterns == nil {
		o.Patterns = defaults.Patterns
	} else if len(defaults.Patterns) > 0 {
		p := maps.Clone(defaults.Patterns)
		maps.Copy(p, o.Patterns)
		o.Patterns = p
	}
	if o.Pass == nil {
		o.Pass = defaults.Pass
	}
	if o.Methods == nil {
		o.Methods = defaults.Methods
	}
	if o.PassDefaults == nil {
		o.PassDefaults = defaults.PassDefaults
	}
	if o.Extensions == nil {
		o.Extensions = defaults.Extensions
	}
	if o.Middleware == nil {
		o.Middleware = defaults.Middleware
	}
	if o.Persist == nil {
		o.Persist = defaults.Persist
	}
	if o.RedirectClass == nil {
		o.RedirectClass = defaults.RedirectClass
	}
	if o.Host == "" {
		o.Host = defaults.Host
	}
	if o.Name == "" {
		o.Name = defaults.Name
	}
	if o.Status == 0 {
		o.Status = defaults.Status
	}
	// RawSegments is a plain bool, so a parent scope enabling it is OR-inherited.
	o.RawSegments = o.RawSegments || defaults.RawSegments
	return o
}

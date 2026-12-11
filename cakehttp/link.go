package cakehttp

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// LinkInterface represents a hypermedia link (PSR-13 LinkInterface).
type LinkInterface interface {
	Href() string
	IsTemplated() bool
	Rels() []string
	Attributes() map[string]any
}

// EvolvableLinkInterface represents an immutable hypermedia link that returns
// modified copies (PSR-13 EvolvableLinkInterface).
type EvolvableLinkInterface interface {
	LinkInterface
	WithHref(href string) *Link
	WithRel(rel string) *Link
	WithoutRel(rel string) *Link
	WithAttribute(attribute string, value any) *Link
	WithoutAttribute(attribute string) *Link
}

// LinkProviderInterface provides a collection of hypermedia links (PSR-13).
type LinkProviderInterface interface {
	Links() []LinkInterface
	LinksByRel(rel string) []LinkInterface
}

// EvolvableLinkProviderInterface provides an immutable LinkProvider (PSR-13).
type EvolvableLinkProviderInterface interface {
	LinkProviderInterface
	WithLink(link LinkInterface) *LinkProvider
	WithoutLink(link LinkInterface) *LinkProvider
}

// Link is CakePHP's Http\Link\Link (PSR-13 EvolvableLinkInterface).
type Link struct {
	href       string
	rels       []string
	attributes map[string]any
}

var (
	_ LinkInterface          = (*Link)(nil)
	_ EvolvableLinkInterface = (*Link)(nil)
)

// NewLink constructs a Link with the given href, relations, and attributes.
func NewLink(href string, rels []string, attributes map[string]any) *Link {
	l := &Link{
		href:       href,
		rels:       slices.Clone(rels),
		attributes: maps.Clone(attributes),
	}
	if l.rels == nil {
		l.rels = []string{}
	}
	if l.attributes == nil {
		l.attributes = map[string]any{}
	}
	return l
}

// NewRelLink constructs a Link with a single relation and optional attributes.
func NewRelLink(href, rel string, attributes map[string]any) *Link {
	var rels []string
	if rel != "" {
		rels = []string{rel}
	}
	return NewLink(href, rels, attributes)
}

// Href returns the link URI.
func (l *Link) Href() string { return l.href }

// IsTemplated reports whether the href appears to be an RFC 6570 URI template.
func (l *Link) IsTemplated() bool {
	return strings.Contains(l.href, "{") && strings.Contains(l.href, "}")
}

// Rels returns the link's relation types.
func (l *Link) Rels() []string { return slices.Clone(l.rels) }

// Attributes returns a copy of the link's attributes.
func (l *Link) Attributes() map[string]any { return maps.Clone(l.attributes) }

// WithHref returns a copy with href set.
func (l *Link) WithHref(href string) *Link {
	c := l.clone()
	c.href = href
	return c
}

// WithRel returns a copy with rel added if not already present.
func (l *Link) WithRel(rel string) *Link {
	c := l.clone()
	if !slices.Contains(c.rels, rel) {
		c.rels = append(c.rels, rel)
	}
	return c
}

// WithoutRel returns a copy with rel removed.
func (l *Link) WithoutRel(rel string) *Link {
	c := l.clone()
	out := make([]string, 0, len(c.rels))
	for _, r := range c.rels {
		if r != rel {
			out = append(out, r)
		}
	}
	c.rels = out
	return c
}

// WithAttribute returns a copy with attribute set to value.
func (l *Link) WithAttribute(attribute string, value any) *Link {
	c := l.clone()
	if s, ok := value.(fmt.Stringer); ok {
		value = s.String()
	}
	c.attributes[attribute] = value
	return c
}

// WithoutAttribute returns a copy without attribute.
func (l *Link) WithoutAttribute(attribute string) *Link {
	c := l.clone()
	delete(c.attributes, attribute)
	return c
}

func (l *Link) clone() *Link {
	return NewLink(l.href, l.rels, l.attributes)
}

// LinkProvider is CakePHP's Http\Link\LinkProvider (PSR-13).
type LinkProvider struct {
	links []LinkInterface
}

var (
	_ LinkProviderInterface          = (*LinkProvider)(nil)
	_ EvolvableLinkProviderInterface = (*LinkProvider)(nil)
)

// NewLinkProvider returns a LinkProvider initialized with links.
func NewLinkProvider(links ...LinkInterface) *LinkProvider {
	if links == nil {
		links = []LinkInterface{}
	}
	return &LinkProvider{links: slices.Clone(links)}
}

// Links returns all links in the provider.
func (p *LinkProvider) Links() []LinkInterface {
	return slices.Clone(p.links)
}

// LinksByRel returns all links matching rel.
func (p *LinkProvider) LinksByRel(rel string) []LinkInterface {
	out := []LinkInterface{}
	for _, l := range p.links {
		if slices.Contains(l.Rels(), rel) {
			out = append(out, l)
		}
	}
	return out
}

// WithLink returns a copy with link added if not already present (by identity).
func (p *LinkProvider) WithLink(link LinkInterface) *LinkProvider {
	c := &LinkProvider{links: slices.Clone(p.links)}
	for _, existing := range c.links {
		if existing == link {
			return c
		}
	}
	c.links = append(c.links, link)
	return c
}

// WithoutLink returns a copy without link (matched by identity).
func (p *LinkProvider) WithoutLink(link LinkInterface) *LinkProvider {
	out := make([]LinkInterface, 0, len(p.links))
	for _, l := range p.links {
		if l != link {
			out = append(out, l)
		}
	}
	return &LinkProvider{links: out}
}

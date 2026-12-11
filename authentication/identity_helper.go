package authentication

import (
	"reflect"
	"strings"

	"github.com/gocake-dev/gocake/view"
)

// IdentityHelperConfig configures an IdentityHelper.
type IdentityHelperConfig struct {
	// IdentityAttribute is the request attribute holding the identity;
	// "" is "identity".
	IdentityAttribute string
}

// IdentityHelper gives templates the logged-in identity, the plugin's
// IdentityHelper. An application adds it to its templates:
//
//	templates.AddHelper("identity", func(v *view.View) any {
//		return authentication.NewIdentityHelper(v, authentication.IdentityHelperConfig{})
//	})
//
// and a layout writes {{if (identity).IsLoggedIn}}...{{end}}.
type IdentityHelper struct {
	identity Identity
}

// NewIdentityHelper returns the helper for v, reading the identity from
// the request v renders for (none when v has no request).
func NewIdentityHelper(v *view.View, config IdentityHelperConfig) *IdentityHelper {
	if config.IdentityAttribute == "" {
		config.IdentityAttribute = "identity"
	}
	h := &IdentityHelper{}
	if req := v.Request(); req != nil {
		attr, _ := req.Attribute(config.IdentityAttribute)
		h.identity, _ = attr.(Identity)
	}
	return h
}

// IsLoggedIn reports whether somebody is logged in.
func (h *IdentityHelper) IsLoggedIn() bool { return h.identity != nil }

// ID returns the identifier of the identity, or nil when nobody is logged
// in (IdentityHelper::getId).
func (h *IdentityHelper) ID() any {
	if h.identity == nil {
		return nil
	}
	return h.identity.Identifier()
}

// Is reports whether the identity's field (by default "id") equals id.
// The comparison is strict, as PHP's ===: values of different types are
// never equal (an int is not the same number as a string or a float64;
// an identity read back from the session holds JSON numbers, float64).
func (h *IdentityHelper) Is(id any, field ...string) bool {
	path := "id"
	if len(field) > 0 {
		path = field[0]
	}
	v := h.Get(path)
	if v == nil || id == nil || reflect.TypeOf(v) != reflect.TypeOf(id) || !reflect.TypeOf(v).Comparable() {
		return false
	}
	return v == id
}

// Get returns the identity's field at a dotted path ("profile.name"),
// or, with no path, the data the identity wraps. It returns nil when
// nobody is logged in or the field does not exist.
func (h *IdentityHelper) Get(path ...string) any {
	if h.identity == nil {
		return nil
	}
	if len(path) == 0 {
		return h.identity.OriginalData()
	}
	return identityPath(h.identity, path[0])
}

// identityPath reads a dotted path from an identity, Hash::get with a
// plain path: the first segment through the identity (and its field map),
// the rest through maps and entities. A missing segment gives nil.
func identityPath(id Identity, path string) any {
	segments := strings.Split(path, ".")
	value := id.Get(segments[0])
	for _, s := range segments[1:] {
		if value == nil {
			return nil
		}
		value = fieldValue(value, s)
	}
	return value
}

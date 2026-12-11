package view

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"net/http"
	"reflect"
	"slices"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility/cakehash"
	"github.com/gocake-dev/gocake/utility/cakexml"
)

// XMLView renders view variables as XML, CakePHP's XmlView. Its options
// (Builder.SetOption):
//
//   - "serialize": string, []string, [][2]string (alias -> var), true (all
//     vars), or false/nil (render template from "xml" subDir).
//   - "rootNode": root element name when wrapping multiple or scalar/list
//     values (default "response").
//   - "xmlOptions": cakexml.ArrayOptions or map[string]any ("format":
//     "tags"|"attributes", "pretty": bool, "version": string, "encoding": string).
var XMLView Class = xmlView{}

type xmlView struct{}

func (xmlView) ContentType() string { return "application/xml" }

func (xmlView) Render(ctx context.Context, v *View) (string, error) {
	v.layoutPath = "xml"
	return renderSerialized(ctx, v, "xml", func(data any) (string, error) {
		return encodeXML(v)
	})
}

// encodeXML serializes view vars according to XmlView::_serialize.
func encodeXML(v *View) (string, error) {
	rootNode := "response"
	if rn, ok := v.GetConfig("rootNode").(string); ok && rn != "" {
		rootNode = rn
	}

	var single string
	var pairs [][2]string
	isSingle := false

	switch s := v.GetConfig("serialize").(type) {
	case bool:
		if s {
			names := slices.Sorted(maps.Keys(v.vars))
			if len(names) == 1 {
				single = names[0]
				isSingle = true
			} else {
				for _, name := range names {
					pairs = append(pairs, [2]string{name, name})
				}
			}
		}
	case string:
		single = s
		isSingle = true
	case []string:
		if len(s) == 0 {
			single = ""
			isSingle = true
		} else if len(s) == 1 {
			single = s[0]
			isSingle = true
		} else {
			for _, name := range s {
				pairs = append(pairs, [2]string{name, name})
			}
		}
	case [][2]string:
		if len(s) == 0 {
			single = ""
			isSingle = true
		} else if len(s) == 1 {
			single = s[0][1]
			isSingle = true
		} else {
			pairs = s
		}
	default:
		return "", fmt.Errorf("%w: %T", ErrSerializeOption, s)
	}

	var root any
	if isSingle {
		val, exists := v.vars[single]
		if !exists {
			val = []any{}
		}
		val = xmlNormalizeValue(val)
		if isSingleRootMap(val) {
			root = val
		} else {
			root = &xmlOrderedMap{
				keys: []string{rootNode},
				vals: []any{&xmlOrderedMap{keys: []string{single}, vals: []any{val}}},
			}
		}
	} else {
		inner := &xmlOrderedMap{}
		for _, p := range pairs {
			if val, ok := v.vars[p[1]]; ok {
				inner.keys = append(inner.keys, p[0])
				inner.vals = append(inner.vals, xmlNormalizeValue(val))
			}
		}
		root = &xmlOrderedMap{keys: []string{rootNode}, vals: []any{inner}}
	}

	opts := parseXMLOptions(v.GetConfig("xmlOptions"))
	if v.templates != nil && v.templates.debug {
		opts.Pretty = true
	}

	doc, err := cakexml.FromArray(root, opts)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrSerializationFailure, err)
	}
	return doc.XML(), nil
}

// xmlOrderedMap implements cakehash.Container so cakexml preserves key order.
type xmlOrderedMap struct {
	keys []string
	vals []any
}

func (m *xmlOrderedMap) Lookup(key string) (any, bool) {
	for i, k := range m.keys {
		if k == key {
			return m.vals[i], true
		}
	}
	return nil, false
}

func (m *xmlOrderedMap) All() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		for i, k := range m.keys {
			if !yield(k, m.vals[i]) {
				return
			}
		}
	}
}

var _ cakehash.Container = (*xmlOrderedMap)(nil)

// isSingleRootMap reports whether v is a non-empty associative map/container
// with string keys (not a list/slice) and exactly one root key suitable as
// top-level XML root.
func isSingleRootMap(v any) bool {
	if v == nil {
		return false
	}
	if c, ok := v.(cakehash.Container); ok {
		n := 0
		for range c.All() {
			n++
		}
		return n == 1
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Map && rv.Type().Key().Kind() == reflect.String && rv.Len() == 1 {
		return true
	}
	return false
}

// xmlNormalizeValue converts ORM entities, structs, and typed slices into
// cakehash-compatible values (maps/slices) so cakexml can serialize them.
func xmlNormalizeValue(v any) any {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, []byte:
		return x
	case cakehash.Container:
		return x
	case interface{ ToArray() map[string]any }:
		return xmlNormalizeValue(x.ToArray())
	case interface{ All() ([]any, error) }:
		items, err := x.All()
		if err != nil {
			return nil
		}
		return xmlNormalizeValue(items)
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return nil
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make([]any, rv.Len())
		for i := range rv.Len() {
			out[i] = xmlNormalizeValue(rv.Index(i).Interface())
		}
		return out
	case reflect.Map:
		if rv.Type().Key().Kind() == reflect.String {
			out := make(map[string]any, rv.Len())
			iter := rv.MapRange()
			for iter.Next() {
				out[iter.Key().String()] = xmlNormalizeValue(iter.Value().Interface())
			}
			return out
		}
	case reflect.Struct:
		if s, ok := v.(fmt.Stringer); ok {
			return s.String()
		}
		return structToOrderedMap(rv)
	}
	return v
}

func structToOrderedMap(rv reflect.Value) *xmlOrderedMap {
	rt := rv.Type()
	m := &xmlOrderedMap{}
	for i := range rt.NumField() {
		f := rt.Field(i)
		if !f.IsExported() || f.Anonymous {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name := f.Name
		if tag != "" {
			for j := 0; j < len(tag); j++ {
				if tag[j] == ',' {
					tag = tag[:j]
					break
				}
			}
			if tag != "" {
				name = tag
			}
		} else if dbTag := f.Tag.Get("db"); dbTag != "" && dbTag != "-" {
			name = dbTag
		}
		m.keys = append(m.keys, name)
		m.vals = append(m.vals, xmlNormalizeValue(rv.Field(i).Interface()))
	}
	return m
}

func parseXMLOptions(raw any) cakexml.ArrayOptions {
	switch o := raw.(type) {
	case cakexml.ArrayOptions:
		return o
	case *cakexml.ArrayOptions:
		if o != nil {
			return *o
		}
	case map[string]any:
		var opts cakexml.ArrayOptions
		if f, ok := o["format"].(string); ok && f == "attributes" {
			opts.Format = cakexml.Attributes
		}
		if p, ok := o["pretty"].(bool); ok {
			opts.Pretty = p
		}
		if ver, ok := o["version"].(string); ok {
			opts.Version = ver
		}
		if enc, ok := o["encoding"].(string); ok {
			opts.Encoding = enc
		}
		return opts
	}
	return cakexml.ArrayOptions{}
}

// AjaxView renders AJAX HTML responses with the "ajax" layout by default,
// CakePHP's AjaxView.
var AjaxView Class = ajaxView{}

type ajaxView struct{}

func (ajaxView) ContentType() string { return "text/html" }

func (ajaxView) DefaultLayout() string { return "ajax" }

func (ajaxView) Render(ctx context.Context, v *View) (string, error) {
	return v.RenderTemplate(ctx)
}

// NegotiationRequiredView responds to any content type (TypeMatchAll) with
// an empty body and HTTP 406 Not Acceptable, CakePHP's NegotiationRequiredView.
var NegotiationRequiredView Class = negotiationRequiredView{}

type negotiationRequiredView struct{}

func (negotiationRequiredView) ContentType() string { return TypeMatchAll }

func (negotiationRequiredView) ModifyResponse(r *cakehttp.Response) *cakehttp.Response {
	return r.SetStatus(http.StatusNotAcceptable)
}

func (negotiationRequiredView) Render(_ context.Context, v *View) (string, error) {
	if v.response != nil {
		v.response.SetStatus(http.StatusNotAcceptable)
	}
	return "", nil
}

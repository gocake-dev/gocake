package cakehash

import (
	"iter"
	"reflect"
	"strconv"
	"testing"
)

// arrayObject is an ordered Container, the test's stand-in for PHP's
// ArrayObject and for entities.
type arrayObject struct {
	keys []string
	vals map[string]any
}

// obj builds an arrayObject from key, value pairs.
func obj(kv ...any) *arrayObject {
	o := &arrayObject{vals: map[string]any{}}
	for i := 0; i < len(kv); i += 2 {
		k := kv[i].(string)
		o.keys = append(o.keys, k)
		o.vals[k] = kv[i+1]
	}
	return o
}

// list builds an arrayObject with the keys 0, 1, ...
func list(vs ...any) *arrayObject {
	o := &arrayObject{vals: map[string]any{}}
	for i, v := range vs {
		k := strconv.Itoa(i)
		o.keys = append(o.keys, k)
		o.vals[k] = v
	}
	return o
}

func (o *arrayObject) Lookup(key string) (any, bool) {
	v, ok := o.vals[key]
	return v, ok
}

func (o *arrayObject) All() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		for _, k := range o.keys {
			if !yield(k, o.vals[k]) {
				return
			}
		}
	}
}

func (o *arrayObject) Set(key string, value any) {
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = value
}

func (o *arrayObject) Delete(key string) {
	if _, ok := o.vals[key]; !ok {
		return
	}
	delete(o.vals, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

// readOnly is a Container that cannot be written.
type readOnly struct{ o *arrayObject }

func (r readOnly) Lookup(key string) (any, bool) { return r.o.Lookup(key) }
func (r readOnly) All() iter.Seq2[string, any]   { return r.o.All() }

type m = map[string]any
type l = []any

func articleData() []any {
	return l{
		m{
			"Article": m{"id": "1", "user_id": "1", "title": "First Article", "body": "First Article Body"},
			"User":    m{"id": "1", "user": "mariano", "password": "5f4dcc3b5aa765d61d8327deb882cf99"},
			"Comment": l{
				m{"id": "1", "article_id": "1", "user_id": "2", "comment": "First Comment for First Article"},
				m{"id": "2", "article_id": "1", "user_id": "4", "comment": "Second Comment for First Article"},
			},
			"Tag": l{m{"id": "1", "tag": "tag1"}, m{"id": "2", "tag": "tag2"}},
			"Deep": m{"Nesting": m{"test": m{
				"1": "foo",
				"2": m{"and": m{"more": "stuff"}},
			}}},
		},
		m{
			"Article": m{"id": "2", "user_id": "1", "title": "Second Article", "body": "Second Article Body", "published": "Y"},
			"User":    m{"id": "2", "user": "mariano", "password": "5f4dcc3b5aa765d61d8327deb882cf99"},
			"Comment": l{},
			"Tag":     l{},
		},
		articleN("3", "Third"),
		articleN("4", "Fourth"),
		articleN("5", "Fifth"),
	}
}

func articleN(id, name string) map[string]any {
	return m{
		"Article": m{"id": id, "user_id": "1", "title": name + " Article", "body": name + " Article Body"},
		"User":    m{"id": id, "user": "mariano", "password": "5f4dcc3b5aa765d61d8327deb882cf99"},
		"Comment": l{},
		"Tag":     l{},
	}
}

func articleDataObject() *arrayObject {
	n := func(id, name string) *arrayObject {
		return obj(
			"Article", obj("id", id, "user_id", "1", "title", name+" Article", "body", name+" Article Body"),
			"User", obj("id", id, "user", "mariano", "password", "5f4dcc3b5aa765d61d8327deb882cf99"),
			"Comment", obj(),
			"Tag", obj(),
		)
	}
	return list(
		obj(
			"Article", obj("id", "1", "user_id", "1", "title", "First Article", "body", "First Article Body"),
			"User", obj("id", "1", "user", "mariano", "password", "5f4dcc3b5aa765d61d8327deb882cf99"),
			"Comment", list(
				obj("id", "1", "article_id", "1", "user_id", "2", "comment", "First Comment for First Article"),
				obj("id", "2", "article_id", "1", "user_id", "4", "comment", "Second Comment for First Article"),
			),
			"Tag", list(obj("id", "1", "tag", "tag1"), obj("id", "2", "tag", "tag2")),
			"Deep", obj("Nesting", obj("test", obj(
				"1", "foo",
				"2", obj("and", obj("more", "stuff")),
			))),
		),
		obj(
			"Article", obj("id", "2", "user_id", "1", "title", "Second Article", "body", "Second Article Body", "published", "Y"),
			"User", obj("id", "2", "user", "mariano", "password", "5f4dcc3b5aa765d61d8327deb882cf99"),
			"Comment", obj(),
			"Tag", obj(),
		),
		n("3", "Third"),
		n("4", "Fourth"),
		n("5", "Fifth"),
	)
}

func userData() []any {
	return l{
		m{"User": m{"id": 2, "group_id": 1, "Data": m{"user": "mariano.iglesias", "name": "Mariano Iglesias"}}},
		m{"User": m{"id": 14, "group_id": 2, "Data": m{"user": "phpnut", "name": "Larry E. Masters"}}},
		m{"User": m{"id": 25, "group_id": 1, "Data": m{"user": "gwoo", "name": "The Gwoo"}}},
	}
}

// articleDataSets is the articleDataSets provider: the same articles as
// plain Go values and as Containers.
func articleDataSets() map[string]any {
	return map[string]any{"array": articleData(), "object": articleDataObject()}
}

// at walks data by keys with Get, for building expectations.
func at(data any, keys ...string) any {
	return GetParts(data, keys, nil)
}

func same(t *testing.T, want, got any) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		t.Errorf("want %#v\n got %#v", want, got)
	}
}

package cakehttp

import "github.com/gocake-dev/gocake/utility/cakehash"

// The session reads and writes its data with CakePHP's Hash dot paths
// ("Auth.User.id") via utility/cakehash.

// pathGet delegates to cakehash.Get: the value at the dot path, or nil.
func pathGet(data map[string]any, path string) any {
	if len(data) == 0 {
		return nil
	}
	return cakehash.Get(data, path, nil)
}

// pathInsert delegates to cakehash.Insert: it returns data with value stored
// at path, copying containers along the way.
func pathInsert(data map[string]any, path string, value any) map[string]any {
	if data == nil {
		data = map[string]any{}
	}
	out, err := cakehash.Insert(data, path, value)
	if err != nil {
		return data
	}
	if m, ok := out.(map[string]any); ok {
		return m
	}
	return data
}

// pathRemove delegates to cakehash.Remove: it returns data without the value
// at path. For plain dot paths, parents stay even when they become empty.
func pathRemove(data map[string]any, path string) map[string]any {
	if len(data) == 0 {
		return map[string]any{}
	}
	out, err := cakehash.Remove(data, path)
	if err != nil {
		return data
	}
	if m, ok := out.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

package cakehash

import "slices"

// MergeVars ports CakePHP's MergeVariablesTrait::_mergeVars over explicit
// property layers ordered from most-derived (layers[0]) to base ancestor
// (layers[len-1]). For each property in properties that exists on layers[0]
// with a value other than nil or false, it merges parent layers' non-empty
// array values into it:
//
//   - List mode (default): parent values are prepended via PHP array_merge
//     semantics, so base ancestor entries appear first.
//   - Associative mode (property listed in associative): each layer is passed
//     through Normalize(val, true, nil) and missing or nil keys in the child
//     are filled from parent layers without overwriting existing non-nil keys.
//
// Returns a copy of layers[0] with the requested properties merged.
func MergeVars(layers []map[string]any, properties []string, associative ...string) (map[string]any, error) {
	if len(layers) == 0 {
		return map[string]any{}, nil
	}
	out := make(map[string]any, len(layers[0]))
	for k, v := range layers[0] {
		out[k] = v
	}
	parents := layers[1:]
	for _, prop := range properties {
		cur, exists := out[prop]
		if !exists || cur == nil || cur == false {
			continue
		}
		isAssoc := slices.Contains(associative, prop)
		if isAssoc {
			norm, err := Normalize(cur, true, nil)
			if err != nil {
				return nil, err
			}
			cur = norm
		}
		for _, parent := range parents {
			pv, ok := parent[prop]
			if !ok || !phpBool(pv) || !isArray(pv) {
				continue
			}
			if !isAssoc {
				merged, err := arrayMerge(pv, cur)
				if err != nil {
					return nil, err
				}
				cur = merged
				continue
			}
			pnorm, err := Normalize(pv, true, nil)
			if err != nil {
				return nil, err
			}
			curMap, _ := cur.(map[string]any)
			if curMap == nil {
				curMap = map[string]any{}
			}
			for k, v := range each(pnorm) {
				if curMap[k] == nil {
					curMap[k] = v
				}
			}
			cur = curMap
		}
		out[prop] = cur
	}
	return out, nil
}

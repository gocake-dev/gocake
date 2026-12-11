package cakehash

import (
	"reflect"
	"testing"
)

func mergeVarsGrandchildLayers() []map[string]any {
	grandchild := map[string]any{
		"listProperty": []any{"Four", "Five"},
		"assocProperty": map[string]any{
			"Green":  []any{"apple"},
			"Yellow": []any{"banana"},
		},
		"nestedProperty": map[string]any{
			"Red":   map[string]any{"citrus": "blood orange"},
			"Green": map[string]any{"citrus": "key lime"},
		},
	}
	child := map[string]any{
		"hasBoolean":   []any{"test"},
		"listProperty": []any{"Two", "Three"},
		"assocProperty": map[string]any{
			"Green": []any{"lime"},
			"0":     "Orange",
		},
		"nestedProperty": map[string]any{
			"Red":   map[string]any{"apple": "gala"},
			"Green": map[string]any{"citrus": "lime"},
		},
	}
	base := map[string]any{
		"hasBoolean":    false,
		"listProperty":  []any{"One"},
		"assocProperty": []any{"Red"},
	}
	return []map[string]any{grandchild, child, base}
}

// Ports: Utility/MergeVariablesTraitTest::testMergeVarsAsList
func TestMergeVarsAsList(t *testing.T) {
	got, err := MergeVars(mergeVarsGrandchildLayers(), []string{"listProperty"})
	if err != nil {
		t.Fatal(err)
	}
	want := []any{"One", "Two", "Three", "Four", "Five"}
	if !reflect.DeepEqual(got["listProperty"], want) {
		t.Errorf("listProperty = %#v, want %#v", got["listProperty"], want)
	}
}

// Ports: Utility/MergeVariablesTraitTest::testMergeVarsAsAssoc
func TestMergeVarsAsAssoc(t *testing.T) {
	got, err := MergeVars(mergeVarsGrandchildLayers(), []string{"assocProperty"}, "assocProperty")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"Red":    nil,
		"Orange": nil,
		"Green":  []any{"apple"},
		"Yellow": []any{"banana"},
	}
	if !reflect.DeepEqual(got["assocProperty"], want) {
		t.Errorf("assocProperty = %#v, want %#v", got["assocProperty"], want)
	}
}

// Ports: Utility/MergeVariablesTraitTest::testMergeVarsAsAssocWithKeyValues
func TestMergeVarsAsAssocWithKeyValues(t *testing.T) {
	got, err := MergeVars(mergeVarsGrandchildLayers(), []string{"nestedProperty"}, "nestedProperty")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"Red":   map[string]any{"citrus": "blood orange"},
		"Green": map[string]any{"citrus": "key lime"},
	}
	if !reflect.DeepEqual(got["nestedProperty"], want) {
		t.Errorf("nestedProperty = %#v, want %#v", got["nestedProperty"], want)
	}
}

// Ports: Utility/MergeVariablesTraitTest::testMergeVarsMixedModes
func TestMergeVarsMixedModes(t *testing.T) {
	got, err := MergeVars(mergeVarsGrandchildLayers(), []string{"assocProperty", "listProperty"}, "assocProperty")
	if err != nil {
		t.Fatal(err)
	}
	wantAssoc := map[string]any{
		"Red":    nil,
		"Orange": nil,
		"Green":  []any{"apple"},
		"Yellow": []any{"banana"},
	}
	if !reflect.DeepEqual(got["assocProperty"], wantAssoc) {
		t.Errorf("assocProperty = %#v, want %#v", got["assocProperty"], wantAssoc)
	}
	wantList := []any{"One", "Two", "Three", "Four", "Five"}
	if !reflect.DeepEqual(got["listProperty"], wantList) {
		t.Errorf("listProperty = %#v, want %#v", got["listProperty"], wantList)
	}
}

// Ports: Utility/MergeVariablesTraitTest::testMergeVarsWithBoolean
func TestMergeVarsWithBoolean(t *testing.T) {
	layers := mergeVarsGrandchildLayers()[1:] // Child + Base
	got, err := MergeVars(layers, []string{"hasBoolean"})
	if err != nil {
		t.Fatal(err)
	}
	want := []any{"test"}
	if !reflect.DeepEqual(got["hasBoolean"], want) {
		t.Errorf("hasBoolean = %#v, want %#v", got["hasBoolean"], want)
	}
}

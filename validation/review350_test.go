package validation

import (
	"sync"
	"testing"
)

// Review 350: IsPresenceRequired and IsEmptyAllowed read like queries, so
// a form helper may call them per request on a shared validator. They
// must not add the field: that grew Len (which decides whether a save
// validates at all) and raced concurrent Validate calls into a fatal
// "concurrent map writes".
func TestQueriesDoNotAddFields(t *testing.T) {
	v := NewValidator()
	v.RequirePresence("title")
	if !v.IsPresenceRequired("title", true) {
		t.Fatal("title should be required")
	}
	if v.IsPresenceRequired("other", true) || v.IsEmptyAllowed("other", false) {
		t.Fatal("an unknown field is neither required nor allowed empty")
	}
	if v.HasField("other") || v.Len() != 1 {
		t.Fatalf("queries added a field: HasField=%v Len=%d", v.HasField("other"), v.Len())
	}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := string(rune('a' + i))
			for range 200 {
				v.IsPresenceRequired(name, true)
				v.IsEmptyAllowed(name, false)
				v.Validate(map[string]any{"title": "x"}, true)
			}
		}()
	}
	wg.Wait()
}

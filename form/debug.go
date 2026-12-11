package form

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// CakePHP encodes a PHP array as a JSON list only when its keys are 0..n-1.
// Keep the field registration order even when hidden fields or holes turn it
// into an object: that order determines the missing-field diagnostic.
func debugFieldJSON(fields []tokenField) (json.RawMessage, error) {
	list := true
	for i, field := range fields {
		if field.value != nil || field.index != i {
			list = false
			break
		}
	}
	var buf bytes.Buffer
	if list {
		buf.WriteByte('[')
	} else {
		buf.WriteByte('{')
	}
	for i, field := range fields {
		if i > 0 {
			buf.WriteByte(',')
		}
		var value any = field.name
		if !list {
			key := field.name
			value = field.value
			if value == nil {
				key = strconv.Itoa(field.index)
				value = field.name
			}
			b, err := json.Marshal(key)
			if err != nil {
				return nil, err
			}
			buf.Write(b)
			buf.WriteByte(':')
		}
		b, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		buf.Write(b)
	}
	if list {
		buf.WriteByte(']')
	} else {
		buf.WriteByte('}')
	}
	return buf.Bytes(), nil
}

func encodeDebug(action string, fields []tokenField, unlocked []string) (string, error) {
	fieldJSON, err := debugFieldJSON(fields)
	if err != nil {
		return "", err
	}
	if unlocked == nil {
		unlocked = []string{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode([]any{action, fieldJSON, unlocked}); err != nil {
		return "", err
	}
	encoded := strings.TrimSuffix(buf.String(), "\n")
	return utility.URLEncode(strings.ReplaceAll(encoded, "/", `\/`)), nil
}

const invalidDebugMessage = "Invalid form protection debug token."

// debugEntry retains both the key kind and insertion order of a PHP array.
type debugEntry struct {
	name    string
	value   any
	locked  bool
	matched bool
}

func readDebugFields(raw json.RawMessage) ([]debugEntry, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	opening, err := dec.Token()
	if err != nil || (opening != json.Delim('[') && opening != json.Delim('{')) {
		return nil, false
	}
	var entries []debugEntry
	for dec.More() {
		var entry debugEntry
		if opening == json.Delim('{') {
			key, err := dec.Token()
			if err != nil {
				return nil, false
			}
			entry.name, _ = key.(string)
			index, err := strconv.ParseInt(entry.name, 10, 64)
			entry.locked = err != nil || strconv.FormatInt(index, 10) != entry.name
		}
		// Read one scalar token. Nested objects in client-provided diagnostic
		// data are invalid and never gain application-defined behavior.
		v, err := dec.Token()
		if err != nil {
			return nil, false
		}
		entry.value = v
		if !entry.locked {
			name, ok := v.(string)
			if !ok {
				return nil, false
			}
			entry.name = name
		} else if _, nested := v.(json.Delim); nested {
			return nil, false
		}
		entries = append(entries, entry)
	}
	_, err = dec.Token()
	return entries, err == nil
}

func debugMismatch(encoded, action string, plain []string, locked map[string]any, unlocked []string) string {
	var parts []json.RawMessage
	if err := json.Unmarshal([]byte(utility.URLDecode(encoded)), &parts); err != nil || len(parts) != 3 {
		return invalidDebugMessage
	}
	var expectedURL *string
	if err := json.Unmarshal(parts[0], &expectedURL); err != nil || expectedURL == nil {
		return invalidDebugMessage
	}
	expected, ok := readDebugFields(parts[1])
	if !ok {
		return invalidDebugMessage
	}
	expectedUnlocked, ok := readDebugFields(parts[2])
	if !ok {
		return invalidDebugMessage
	}
	var messages []string
	if *expectedURL != action {
		messages = append(messages, fmt.Sprintf("URL mismatch in POST data (expected `%s` but found `%s`)", *expectedURL, action))
	}
	messages = append(messages, debugCheckFields(plain, locked, expected, false)...)
	messages = append(messages, debugCheckFields(unlocked, nil, expectedUnlocked, true)...)
	return strings.Join(messages, ", ")
}

func debugCheckFields(plain []string, locked map[string]any, expected []debugEntry, unlocked bool) []string {
	byValue := make(map[string][]int)
	byKey := make(map[string]int)
	for i, entry := range expected {
		// PHP array_search matches by value, even for associative keys.
		if s, ok := entry.value.(string); ok {
			byValue[s] = append(byValue[s], i)
		}
		if entry.locked {
			byKey[entry.name] = i
		}
	}
	kind := "field"
	if unlocked {
		kind = "unlocked field"
	}
	var messages []string
	for _, name := range plain {
		indexes := byValue[name]
		if len(indexes) == 0 {
			messages = append(messages, fmt.Sprintf("Unexpected %s `%s` in POST data", kind, name))
			continue
		}
		expected[indexes[0]].matched = true
		byValue[name] = indexes[1:]
	}
	for _, name := range slices.Sorted(maps.Keys(locked)) {
		i, ok := byKey[name]
		if !ok || expected[i].matched {
			continue
		}
		expected[i].matched = true
		want, got := expected[i].value, locked[name]
		if want != nil && !debugValuesEqual(want, got) {
			messages = append(messages, fmt.Sprintf("Tampered field `%s` in POST data (expected value `%s` but found `%s`)", name, debugValue(want), debugValue(got)))
		}
	}
	var missing []string
	for _, entry := range expected {
		if !entry.matched {
			missing = append(missing, entry.name)
		}
	}
	if len(missing) > 0 {
		names := strings.Join(missing, ", ")
		if unlocked {
			messages = append(messages, fmt.Sprintf("Missing unlocked field: `%s`", names))
		} else {
			messages = append(messages, fmt.Sprintf("Missing field `%s` in POST data", names))
		}
	}
	return messages
}

func debugValuesEqual(expected, actual any) bool {
	// JSON preserves the scalar type, unlike a comparison of display values.
	a, err := json.Marshal(actual)
	if err != nil {
		return false
	}
	b, err := json.Marshal(expected)
	return err == nil && bytes.Equal(a, b)
}

func debugValue(v any) string {
	switch v := v.(type) {
	case bool:
		if v {
			return "1"
		}
		return ""
	case nil:
		return ""
	case []any, []string, map[string]any:
		return "Array"
	default:
		return fmt.Sprint(v)
	}
}

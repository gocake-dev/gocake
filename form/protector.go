package form

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // CakePHP's form token wire format requires HMAC-SHA1.
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/utility/cakehash"
)

// FormProtector tracks the controls in a single form and verifies submitted tokens.
// Each renderer or request owns its own protector.
type FormProtector struct {
	debug     bool
	fields    []tokenField
	nextIndex int
	unlocked  []string
	message   string
}

type tokenField struct {
	name  string
	value any // nil signs the field name only
	index int
}

// NewFormProtector creates a protector. Configured unlocked fields may be absent from a submission.
func NewFormProtector(debug bool, unlocked ...string) *FormProtector {
	return &FormProtector{debug: debug, unlocked: slices.Clone(unlocked)}
}

var (
	trailingIndexes  = regexp.MustCompile(`(\.[0-9]+)+$`)
	submittedIndexes = regexp.MustCompile(`(\.[0-9]+){1,10}$`)
)

// Validate checks that submitted form data carries a valid _Token matching the
// action URL, session ID, submitted fields, locked field values, and unlocked
// fields. When validation fails, GetError returns the structural or debug
// diagnostic.
func (p *FormProtector) Validate(formData any, action, sessionID string) bool {
	p.message = ""

	extractedToken, lockedRaw, unlockedRaw, debugVal, ok := p.extractToken(formData)
	if !ok {
		return false
	}

	plain, locked := p.extractFields(formData, lockedRaw, unlockedRaw)
	sortedUnlocked := sortedUnlockedFields(unlockedRaw)

	generatedToken, err := fieldDigest(action, sessionID, plain, locked, sortedUnlocked)
	if err != nil {
		return false
	}
	if hmac.Equal([]byte(generatedToken), []byte(extractedToken)) {
		return true
	}

	if p.debug {
		debugStr, ok := debugVal.(string)
		if !ok {
			p.message = invalidDebugMessage
		} else if msg := debugMismatch(debugStr, action, plain, locked, sortedUnlocked); msg != "" {
			p.message = msg
		}
	}
	return false
}

func (p *FormProtector) extractToken(formData any) (token, lockedRaw, unlockedRaw string, debugVal any, ok bool) {
	if !cakehash.IsContainer(formData) {
		p.message = "Request data is not an array."
		return "", "", "", nil, false
	}
	tokenObj, hasToken := lookupKey(formData, "_Token")
	if !hasToken || tokenObj == nil {
		p.message = "`_Token` was not found in request data."
		return "", "", "", nil, false
	}
	fieldsVal, hasFields := lookupKey(tokenObj, "fields")
	if !hasFields || fieldsVal == nil {
		p.message = "`_Token.fields` was not found in request data."
		return "", "", "", nil, false
	}
	fieldsStr, isString := fieldsVal.(string)
	if !isString {
		p.message = "`_Token.fields` is invalid."
		return "", "", "", nil, false
	}
	unlockedVal, hasUnlocked := lookupKey(tokenObj, "unlocked")
	if !hasUnlocked || unlockedVal == nil {
		p.message = "`_Token.unlocked` was not found in request data."
		return "", "", "", nil, false
	}
	unlockedStr, isString := unlockedVal.(string)
	if !isString {
		p.message = "`_Token.unlocked` is invalid."
		return "", "", "", nil, false
	}
	debugVal, hasDebug := lookupKey(tokenObj, "debug")
	debugPresent := hasDebug && debugVal != nil
	if p.debug && !debugPresent {
		p.message = "`_Token.debug` was not found in request data."
		return "", "", "", nil, false
	}
	if !p.debug && debugPresent {
		p.message = "Unexpected `_Token.debug` found in request data"
		return "", "", "", nil, false
	}

	decoded := utility.URLDecode(fieldsStr)
	token, lockedRaw, _ = strings.Cut(decoded, ":")
	if token == "" || token == "0" {
		return "", "", "", nil, false
	}
	return token, lockedRaw, unlockedStr, debugVal, true
}

func (p *FormProtector) extractFields(formData any, lockedRaw, unlockedRaw string) ([]string, map[string]any) {
	var lockedNames []string
	if lockedRaw != "" {
		lockedNames = strings.Split(lockedRaw, "|")
	}
	var tokenUnlocked []string
	if decoded := utility.URLDecode(unlockedRaw); decoded != "" {
		tokenUnlocked = strings.Split(decoded, "|")
	}

	withoutToken := make(map[string]any)
	for k, v := range cakehash.Each(formData) {
		if k == "_Token" {
			continue
		}
		withoutToken[k] = v
	}

	flattened := cakehash.Flatten(withoutToken, ".")
	fieldList := make([]string, 0, len(flattened))
	var multi []string
	for _, key := range slices.Sorted(maps.Keys(flattened)) {
		if submittedIndexes.MatchString(key) {
			base := submittedIndexes.ReplaceAllString(key, "")
			if !slices.Contains(multi, base) {
				multi = append(multi, base)
			}
			continue
		}
		fieldList = append(fieldList, key)
	}
	fieldList = append(fieldList, multi...)

	allUnlocked := make([]string, 0, len(p.unlocked)+len(tokenUnlocked))
	allUnlocked = append(allUnlocked, p.unlocked...)
	for _, u := range tokenUnlocked {
		if !slices.Contains(allUnlocked, u) {
			allUnlocked = append(allUnlocked, u)
		}
	}

	plain := make([]string, 0, len(fieldList))
	locked := make(map[string]any)
	for _, key := range fieldList {
		isLocked := slices.Contains(lockedNames, key)
		isUnlocked := matchesUnlocked(strings.Split(key, "."), allUnlocked)
		if isUnlocked || isLocked {
			if isLocked {
				locked[key] = flattened[key]
			}
			continue
		}
		plain = append(plain, key)
	}
	slices.Sort(plain)
	return plain, locked
}

func sortedUnlockedFields(unlockedRaw string) []string {
	decoded := utility.URLDecode(unlockedRaw)
	if decoded == "" {
		return nil
	}
	unlocked := strings.Split(decoded, "|")
	slices.Sort(unlocked)
	return unlocked
}

func lookupKey(data any, key string) (any, bool) {
	if m, ok := data.(map[string]any); ok {
		v, exists := m[key]
		return v, exists
	}
	for k, v := range cakehash.Each(data) {
		if k == key {
			return v, true
		}
	}
	return nil, false
}

// AddField registers a dot path or HTML bracket name. A non-nil value locks its
// value as well. A control added with lock=false is unlocked.
func (p *FormProtector) AddField(name string, lock bool, value any) *FormProtector {
	var parts []string
	if strings.Contains(name, "[") {
		for part := range strings.SplitSeq(name, "[") {
			if part = strings.Trim(part, "]"); part != "" {
				parts = append(parts, part)
			}
		}
	} else {
		parts = strings.FieldsFunc(name, func(r rune) bool { return r == '.' })
	}
	if len(parts) == 0 || matchesUnlocked(parts, p.unlocked) {
		return p
	}
	name = trailingIndexes.ReplaceAllString(strings.Join(parts, "."), "")
	if !lock {
		return p.UnlockField(name)
	}
	for i, f := range p.fields {
		if f.name != name {
			continue
		}
		if f.value == nil {
			return p
		}
		if value != nil {
			p.fields[i].value = value
			return p
		}
		p.fields = slices.Delete(p.fields, i, i+1)
		break
	}
	f := tokenField{name: name, value: value}
	if value == nil {
		f.index = p.nextIndex
		p.nextIndex++
	}
	p.fields = append(p.fields, f)
	return p
}

// UnlockField excludes a field from the list of required controls.
func (p *FormProtector) UnlockField(name string) *FormProtector {
	if !slices.Contains(p.unlocked, name) {
		p.unlocked = append(p.unlocked, name)
	}
	p.fields = slices.DeleteFunc(p.fields, func(f tokenField) bool { return f.name == name })
	return p
}

func matchesUnlocked(parts, unlocked []string) bool {
	for _, path := range unlocked {
		want := strings.Split(path, ".")
		// Cake compares the ordered intersection to the entire unlocked path.
		i := 0
		for _, part := range parts {
			if !slices.Contains(want, part) {
				continue
			}
			if i == len(want) || want[i] != part {
				i = -1
				break
			}
			i++
		}
		if i == len(want) {
			return true
		}
	}
	return false
}

// GetError returns the structural or debug diagnostic for the last validation.
func (p *FormProtector) GetError() string { return p.message }

// DebugInfo returns a printable snapshot of the protector's fields, unlocked
// fields, and last diagnostic message.
func (p *FormProtector) DebugInfo() map[string]any {
	fields := make(map[string]any, len(p.fields))
	for _, f := range p.fields {
		if f.value == nil {
			fields[strconv.Itoa(f.index)] = f.name
		} else {
			fields[f.name] = f.value
		}
	}
	return map[string]any{
		"fields":         fields,
		"unlockedFields": slices.Clone(p.unlocked),
		"debugMessage":   p.message,
	}
}

// BuildTokenData returns the encoded _Token inputs. Render the debug input only
// in debug mode. The action and session ID must match those passed to Validate.
func (p *FormProtector) BuildTokenData(action, sessionID string) (map[string]any, error) {
	plain := make([]string, 0, len(p.fields))
	locked := map[string]any{}
	for _, f := range p.fields {
		if f.value == nil {
			plain = append(plain, f.name)
			continue
		}
		if strings.Contains(f.name, "|") {
			return nil, errors.New("locked field names cannot contain |")
		}
		switch reflect.TypeOf(f.value).Kind() {
		case reflect.Bool:
			if reflect.ValueOf(f.value).Bool() {
				locked[f.name] = "1"
			} else {
				locked[f.name] = "0"
			}
		case reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64:
			locked[f.name] = cakehash.String(f.value)
		default:
			return nil, fmt.Errorf("locked field %q requires a scalar value", f.name)
		}
	}
	for _, name := range p.unlocked {
		if strings.Contains(name, "|") || name == "" {
			return nil, errors.New("unlocked field names must be nonempty and cannot contain |")
		}
	}
	unlocked := slices.Clone(p.unlocked)
	slices.Sort(plain)
	slices.Sort(unlocked)
	digest, err := fieldDigest(action, sessionID, plain, locked, unlocked)
	if err != nil {
		return nil, err
	}
	debug, err := encodeDebug(action, p.fields, p.unlocked)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"fields":   utility.URLEncode(digest + ":" + strings.Join(slices.Sorted(maps.Keys(locked)), "|")),
		"unlocked": utility.URLEncode(strings.Join(unlocked, "|")),
		"debug":    debug,
	}, nil
}

// fieldDigest writes only the narrow PHP serialization grammar used for form
// controls. Submitted strings never go through a deserializer.
func fieldDigest(action, sessionID string, plain []string, locked map[string]any, unlocked []string) (string, error) {
	salt, err := utility.Salt()
	if err != nil {
		return "", err
	}
	if salt == "" {
		return "", errors.New("form protection requires a nonempty salt")
	}

	lockedKeys := make([]string, 0, len(locked))
	for _, name := range slices.Sorted(maps.Keys(locked)) {
		if n, err := strconv.ParseInt(name, 10, 64); err == nil && strconv.FormatInt(n, 10) == name && n >= 0 && n < int64(len(plain)) {
			// PHP's $fieldList += $lockedFields preserves existing integer keys in $fieldList.
			continue
		}
		lockedKeys = append(lockedKeys, name)
	}

	var b strings.Builder
	b.WriteString(action)
	fmt.Fprintf(&b, "a:%d:{", len(plain)+len(lockedKeys))
	for i, name := range plain {
		fmt.Fprintf(&b, "i:%d;", i)
		writePHPString(&b, name)
	}
	for _, name := range lockedKeys {
		writePHPKey(&b, name)
		writePHPValue(&b, locked[name])
	}
	b.WriteString("}")
	b.WriteString(strings.Join(unlocked, "|"))
	b.WriteString(sessionID)
	mac := hmac.New(sha1.New, []byte(salt))
	_, _ = mac.Write([]byte(b.String()))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func writePHPString(b *strings.Builder, s string) {
	fmt.Fprintf(b, "s:%d:\"%s\";", len(s), s)
}

func writePHPKey(b *strings.Builder, key string) {
	if n, err := strconv.ParseInt(key, 10, 64); err == nil && strconv.FormatInt(n, 10) == key {
		fmt.Fprintf(b, "i:%d;", n)
		return
	}
	writePHPString(b, key)
}

func writePHPValue(b *strings.Builder, v any) {
	if v == nil {
		b.WriteString("N;")
		return
	}
	if cakehash.IsContainer(v) {
		type kv struct {
			k string
			v any
		}
		var entries []kv
		for k, elem := range cakehash.Each(v) {
			entries = append(entries, kv{k, elem})
		}
		fmt.Fprintf(b, "a:%d:{", len(entries))
		for _, e := range entries {
			writePHPKey(b, e.k)
			writePHPValue(b, e.v)
		}
		b.WriteString("}")
		return
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Bool:
		if rv.Bool() {
			b.WriteString("b:1;")
		} else {
			b.WriteString("b:0;")
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		fmt.Fprintf(b, "i:%d;", rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		fmt.Fprintf(b, "i:%d;", rv.Uint())
	case reflect.Float32, reflect.Float64:
		fmt.Fprintf(b, "d:%s;", strconv.FormatFloat(rv.Float(), 'g', -1, 64))
	case reflect.String:
		writePHPString(b, rv.String())
	default:
		writePHPString(b, cakehash.String(v))
	}
}

package form_test

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/utility"
)

const (
	testProtectorURL     = "/articles/index"
	testProtectorSession = "cli"
	testProtectorSalt    = "foo!"
)

func setTestSalt(t *testing.T) {
	t.Helper()
	prev, err := utility.Salt()
	utility.SetSalt(testProtectorSalt)
	t.Cleanup(func() {
		if err == nil {
			utility.SetSalt(prev)
		}
	})
}

func validateWithProtector(t *testing.T, debug bool, action string, data any, wantErr string) {
	t.Helper()
	p := form.NewFormProtector(debug)
	ok := p.Validate(data, action, testProtectorSession)
	if wantErr == "" {
		if !ok {
			t.Fatalf("Validate() = false (error: %q), want true", p.GetError())
		}
		return
	}
	if ok {
		t.Fatalf("Validate() = true, want false with error %q", wantErr)
	}
	if got := p.GetError(); got != wantErr {
		t.Fatalf("GetError() = %q, want %q", got, wantErr)
	}
}

func phpDebugToken(t *testing.T, parts ...any) string {
	t.Helper()
	b, err := json.Marshal(parts)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return utility.URLEncode(strings.ReplaceAll(string(b), "/", `\/`))
}

func hmacSHA1Hex(payload, salt string) string {
	mac := hmac.New(sha1.New, []byte(salt))
	_, _ = mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

func rot13(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
			b.WriteByte('a' + (c-'a'+13)%26)
		case c >= 'A' && c <= 'Z':
			b.WriteByte('A' + (c-'A'+13)%26)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// Validate accepts a submission whose fields and locked values match the HMAC-SHA1 token.
// Ports: Form/FormProtectorTest::testValidate
func TestProtectorValidate(t *testing.T) {
	setTestSalt(t)
	data := map[string]any{
		"Model": map[string]any{"username": "nate", "password": "foo", "valid": "0"},
		"_Token": map[string]any{
			"fields":   "4697b45f7f430ff3ab73018c20f315eecb0ba5a6%3AModel.valid",
			"unlocked": "",
			"debug":    "",
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "")
}

// Validate rejects submissions missing the _Token.unlocked field.
// Ports: Form/FormProtectorTest::testValidateNoUnlockedInRequestData
func TestProtectorValidateNoUnlockedInRequestData(t *testing.T) {
	setTestSalt(t)
	data := map[string]any{
		"Model": map[string]any{"username": "nate", "password": "foo", "valid": "0"},
		"_Token": map[string]any{
			"fields": "a5475372b40f6e3ccbf9f8af191f20e1642fd877%3AModel.valid",
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "`_Token.unlocked` was not found in request data.")
}

// Validate rejects submissions missing the _Token.fields field.
// Ports: Form/FormProtectorTest::testValidateFormHacking
func TestProtectorValidateFormHacking(t *testing.T) {
	setTestSalt(t)
	data := map[string]any{
		"Model": map[string]any{"username": "nate", "password": "foo", "valid": "0"},
		"_Token": map[string]any{
			"unlocked": "",
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "`_Token.fields` was not found in request data.")
}

// Validate rejects an empty submission with a missing _Token diagnostic.
// Ports: Form/FormProtectorTest::testValidateEmptyForm
func TestProtectorValidateEmptyForm(t *testing.T) {
	setTestSalt(t)
	validateWithProtector(t, true, testProtectorURL, map[string]any{}, "`_Token` was not found in request data.")
}

// Validate rejects non-string _Token.fields values such as an array.
// Ports: Form/FormProtectorTest::testValidateInvalidFields
func TestProtectorValidateInvalidFields(t *testing.T) {
	setTestSalt(t)
	data := map[string]any{
		"_Token": map[string]any{
			"debug":    "",
			"unlocked": "",
			"fields":   []any{},
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "`_Token.fields` is invalid.")
}

// Validate safely rejects serialized-object injection payloads in _Token.fields without deserializing untrusted input.
// Ports: Form/FormProtectorTest::testValidateObjectDeserialize
func TestProtectorValidateObjectDeserialize(t *testing.T) {
	setTestSalt(t)
	attack := `O:3:"App":1:{s:5:"__map";a:1:{s:3:"foo";s:7:"Hacked!";s:1:"fail"}}`
	fields := "a5475372b40f6e3ccbf9f8af191f20e1642fd877" + utility.URLEncode(":"+rot13(attack))
	debug := phpDebugToken(t, "/articles/index", []string{"Model.password", "Model.username", "Model.valid"}, []string{})

	data := map[string]any{
		"Model": map[string]any{"username": "mark", "password": "foo", "valid": "0"},
		"_Token": map[string]any{
			"fields":   fields,
			"unlocked": "",
			"debug":    debug,
		},
	}

	p := form.NewFormProtector(true)
	if p.Validate(data, testProtectorURL, testProtectorSession) {
		t.Fatal("Validate() = true, want false for serialized object injection payload")
	}
}

// Validate collapses trailing numeric indexes on array/checkbox inputs regardless of sparse keys.
// Ports: Form/FormProtectorTest::testValidateArray
func TestProtectorValidateArray(t *testing.T) {
	setTestSalt(t)
	fields := "f95b472a63f1d883b9eaacaf8a8e36e325e3fe82%3A"
	debug := phpDebugToken(t, "some-action", []string{}, []string{})

	data := map[string]any{
		"Model": map[string]any{"multi_field": []string{"1", "3"}},
		"_Token": map[string]any{
			"fields":   fields,
			"unlocked": "",
			"debug":    debug,
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "")

	dataSparse := map[string]any{
		"Model": map[string]any{"multi_field": map[int]string{12: "1", 20: "3"}},
		"_Token": map[string]any{
			"fields":   fields,
			"unlocked": "",
			"debug":    debug,
		},
	}
	validateWithProtector(t, true, testProtectorURL, dataSparse, "")
}

// Validate hashes top-level integer field names as strings without stripping them as trailing array indexes.
// Ports: Form/FormProtectorTest::testValidateIntFieldName
func TestProtectorValidateIntFieldName(t *testing.T) {
	setTestSalt(t)
	debug := phpDebugToken(t, "some-action", []string{}, []string{})
	data := map[string]any{
		"1": "value,",
		"_Token": map[string]any{
			"fields":   "11f87a5962db9ac26405e460cd3063bb6ff76cf8%3A",
			"unlocked": "",
			"debug":    debug,
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "")
}

// Validate works for flat forms that do not group controls under a model prefix.
// Ports: Form/FormProtectorTest::testValidateNoModel
func TestProtectorValidateNoModel(t *testing.T) {
	setTestSalt(t)
	data := map[string]any{
		"anything": "some_data",
		"_Token": map[string]any{
			"fields":   "a2a942f587deb20e90241c51b59d901d8a7f796b%3A",
			"unlocked": "",
			"debug":    "not used",
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "")
}

// Validate binds the token digest to the full subdirectory action path.
// Ports: Form/FormProtectorTest::testValidateSubdirectory
func TestProtectorValidateSubdirectory(t *testing.T) {
	setTestSalt(t)
	data := map[string]any{
		"Model": map[string]any{"username": "", "password": ""},
		"_Token": map[string]any{
			"fields":   "cc9b6af3f33147235ae8f8037b0a71399a2425f2%3A",
			"unlocked": "",
			"debug":    "",
		},
	}
	validateWithProtector(t, true, "/subdir"+testProtectorURL, data, "")
}

// Validate verifies multi-record submissions containing both plain inputs and locked primary keys.
// Ports: Form/FormProtectorTest::testValidateComplex
func TestProtectorValidateComplex(t *testing.T) {
	setTestSalt(t)
	data := map[string]any{
		"Addresses": map[string]any{
			"0": map[string]any{
				"id": "123456", "title": "", "first_name": "", "last_name": "",
				"address": "", "city": "", "phone": "", "primary": "",
			},
			"1": map[string]any{
				"id": "654321", "title": "", "first_name": "", "last_name": "",
				"address": "", "city": "", "phone": "", "primary": "",
			},
		},
		"_Token": map[string]any{
			"fields":   "b00b7e5c2e3bf8bc474fb7cfde6f9c2aa06ab9bc%3AAddresses.0.id%7CAddresses.1.id",
			"unlocked": "",
			"debug":    "not used",
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "")
}

// Validate accepts varying numbers of selected items in multiple-select controls under a single token.
// Ports: Form/FormProtectorTest::testValidateMultipleSelect
func TestProtectorValidateMultipleSelect(t *testing.T) {
	setTestSalt(t)
	fields := "28dd05f0af314050784b18b3366857e8e8c78e73%3A"
	for _, tags := range [][]int{{1, 2}, {1, 2, 3}, {1, 2, 3, 4}} {
		data := map[string]any{
			"Tag": map[string]any{"Tag": tags},
			"_Token": map[string]any{
				"fields":   fields,
				"unlocked": "",
				"debug":    "not used",
			},
		}
		validateWithProtector(t, true, testProtectorURL, data, "")
	}

	dataWithDotted := map[string]any{
		"User.password": "bar",
		"User.name":     "foo",
		"User.is_valid": "1",
		"Tag":           map[string]any{"Tag": []int{1}},
		"_Token": map[string]any{
			"fields":   "1e4c9269b64756e9b141d364497c5f037b428a37%3A",
			"unlocked": "",
			"debug":    "not used",
		},
	}
	validateWithProtector(t, true, testProtectorURL, dataWithDotted, "")
}

// Validate accepts both locked hidden-fallback and unlocked checkbox submissions.
// Ports: Form/FormProtectorTest::testValidateCheckbox
func TestProtectorValidateCheckbox(t *testing.T) {
	setTestSalt(t)
	lockedData := map[string]any{
		"Model": map[string]any{"username": "", "password": "", "valid": "0"},
		"_Token": map[string]any{
			"fields":   "4697b45f7f430ff3ab73018c20f315eecb0ba5a6%3AModel.valid",
			"unlocked": "",
			"debug":    "not used",
		},
	}
	validateWithProtector(t, true, testProtectorURL, lockedData, "")

	plainData := map[string]any{
		"Model": map[string]any{"username": "", "password": "", "valid": "0"},
		"_Token": map[string]any{
			"fields":   "3f368401f9a8610bcace7746039651066cdcdc38%3A",
			"unlocked": "",
			"debug":    "not used",
		},
	}
	validateWithProtector(t, true, testProtectorURL, plainData, "")
}

// Validate verifies multiple locked hidden fields signed together in _Token.fields.
// Ports: Form/FormProtectorTest::testValidateHidden
func TestProtectorValidateHidden(t *testing.T) {
	setTestSalt(t)
	data := map[string]any{
		"Model": map[string]any{
			"username":     "",
			"password":     "",
			"hidden":       "0",
			"other_hidden": "some hidden value",
		},
		"_Token": map[string]any{
			"fields":   "96e61bded2b62b0c420116a0eb06a3b3acddb8f1%3AModel.hidden%7CModel.other_hidden",
			"unlocked": "",
			"debug":    "not used",
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "")
}

// Validate excludes fields listed in _Token.unlocked from the required field list while signing the unlocked list.
// Ports: Form/FormProtectorTest::testValidateDisabledFieldsInData
func TestProtectorValidateDisabledFieldsInData(t *testing.T) {
	setTestSalt(t)
	unlocked := "Model.username"
	serializedFields := `a:2:{i:0;s:12:"Model.hidden";i:1;s:14:"Model.password";}`
	fields := utility.URLEncode(hmacSHA1Hex("/articles/index"+serializedFields+unlocked+"cli", testProtectorSalt))

	data := map[string]any{
		"Model": map[string]any{
			"username": "mark",
			"password": "sekret",
			"hidden":   "0",
		},
		"_Token": map[string]any{
			"fields":   fields,
			"unlocked": unlocked,
			"debug":    "not used",
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "")
}

// Validate fails when _Token.unlocked is omitted from a submission.
// Ports: Form/FormProtectorTest::testValidateFailNoDisabled
func TestProtectorValidateFailNoDisabled(t *testing.T) {
	setTestSalt(t)
	data := map[string]any{
		"Model": map[string]any{
			"username": "mark",
			"password": "sekret",
			"hidden":   "0",
		},
		"_Token": map[string]any{
			"fields": "invalid-hash",
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "`_Token.unlocked` was not found in request data.")
}

// Validate requires _Token.debug when debug mode is enabled.
// Ports: Form/FormProtectorTest::testValidateFailNoDebug
func TestProtectorValidateFailNoDebug(t *testing.T) {
	setTestSalt(t)
	data := map[string]any{
		"Model": map[string]any{
			"username": "mark",
			"password": "sekret",
			"hidden":   "0",
		},
		"_Token": map[string]any{
			"fields":   "invalid-hash",
			"unlocked": "",
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "`_Token.debug` was not found in request data.")
}

// Validate does not complain about a missing _Token.debug when debug mode is disabled, failing only on token mismatch.
// Ports: Form/FormProtectorTest::testValidateFailNoDebugMode
func TestProtectorValidateFailNoDebugMode(t *testing.T) {
	setTestSalt(t)
	data := map[string]any{
		"Model": map[string]any{
			"username": "mark",
			"password": "sekret",
			"hidden":   "0",
		},
		"_Token": map[string]any{
			"fields":   "invalid-hash",
			"unlocked": "",
		},
	}
	p := form.NewFormProtector(false)
	if p.Validate(data, testProtectorURL, testProtectorSession) {
		t.Fatal("Validate() = true, want false")
	}
	if got := p.GetError(); got != "" {
		t.Fatalf("GetError() = %q, want empty in non-debug mode", got)
	}
}

// Validate detects tampering with _Token.unlocked and explains both the missing field and unexpected unlocked field.
// Ports: Form/FormProtectorTest::testValidateFailDisabledFieldTampering
func TestProtectorValidateFailDisabledFieldTampering(t *testing.T) {
	setTestSalt(t)
	debug := phpDebugToken(t, "/articles/index", []string{"Model.hidden", "Model.password"}, []string{"Model.username"})
	data := map[string]any{
		"Model": map[string]any{
			"username": "mark",
			"password": "sekret",
			"hidden":   "0",
		},
		"_Token": map[string]any{
			"fields":   "invalid-hash",
			"unlocked": "Model.username|Model.password",
			"debug":    debug,
		},
	}
	validateWithProtector(
		t,
		true,
		testProtectorURL,
		data,
		"Missing field `Model.password` in POST data, Unexpected unlocked field `Model.password` in POST data",
	)
}

// Validate verifies locked hidden fields spread across multiple model prefixes.
// Ports: Form/FormProtectorTest::testValidateHiddenMultipleModel
func TestProtectorValidateHiddenMultipleModel(t *testing.T) {
	setTestSalt(t)
	data := map[string]any{
		"Model":  map[string]any{"username": "", "password": "", "valid": "0"},
		"Model2": map[string]any{"valid": "0"},
		"Model3": map[string]any{"valid": "0"},
		"_Token": map[string]any{
			"fields":   "642b7a6db3b848fab88952b86ea36c572f93df40%3AModel.valid%7CModel2.valid%7CModel3.valid",
			"unlocked": "",
			"debug":    "not used",
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "")
}

// Validate verifies locked fields on indexed hasMany model rows.
// Ports: Form/FormProtectorTest::testValidateHasManyModel
func TestProtectorValidateHasManyModel(t *testing.T) {
	setTestSalt(t)
	fields := "792324c8a374772ad82acfb28f0e77e70f8ed3af%3AModel.0.hidden%7CModel.0.valid" +
		"%7CModel.1.hidden%7CModel.1.valid"
	data := map[string]any{
		"Model": []any{
			map[string]any{"username": "username", "password": "password", "hidden": "value", "valid": "0"},
			map[string]any{"username": "username", "password": "password", "hidden": "value", "valid": "0"},
		},
		"_Token": map[string]any{
			"fields":   fields,
			"unlocked": "",
			"debug":    "not used",
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "")
}

// Validate passes for hasMany record collections when locked ids and flags match the signed values.
// Ports: Form/FormProtectorTest::testValidateHasManyRecordsPass
func TestProtectorValidateHasManyRecordsPass(t *testing.T) {
	setTestSalt(t)
	fields := "7f4bff67558e25ebeea44c84ea4befa8d50b080c%3AAddress.0.id%7CAddress.0.primary%7C" +
		"Address.1.id%7CAddress.1.primary"
	data := map[string]any{
		"Address": []any{
			map[string]any{
				"id": "123", "title": "home", "first_name": "Bilbo", "last_name": "Baggins",
				"address": "23 Bag end way", "city": "the shire", "phone": "N/A", "primary": "1",
			},
			map[string]any{
				"id": "124", "title": "home", "first_name": "Frodo", "last_name": "Baggins",
				"address": "50 Bag end way", "city": "the shire", "phone": "N/A", "primary": "1",
			},
		},
		"_Token": map[string]any{
			"fields":   fields,
			"unlocked": "",
			"debug":    "not used",
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "")
}

// Validate fails for hasMany record collections when a locked hidden field value has been altered.
// Ports: Form/FormProtectorTest::testValidateHasManyRecordsFail
func TestProtectorValidateHasManyRecordsFail(t *testing.T) {
	setTestSalt(t)
	fields := "7a203edb3d345bbf38fe0dccae960da8842e11d7%3AAddress.0.id%7CAddress.0.primary%7C" +
		"Address.1.id%7CAddress.1.primary"
	debug := phpDebugToken(t, "/articles/index", map[string]any{
		"0": "Address.0.address", "1": "Address.0.city", "2": "Address.0.first_name",
		"3": "Address.0.last_name", "4": "Address.0.phone", "5": "Address.0.title",
		"6": "Address.1.address", "7": "Address.1.city", "8": "Address.1.first_name",
		"9": "Address.1.last_name", "10": "Address.1.phone", "11": "Address.1.title",
		"Address.0.id": "123", "Address.0.primary": "5",
		"Address.1.id": "124", "Address.1.primary": "1",
	}, []string{})

	data := map[string]any{
		"Address": []any{
			map[string]any{
				"id": "123", "title": "home", "first_name": "Bilbo", "last_name": "Baggins",
				"address": "23 Bag end way", "city": "the shire", "phone": "N/A", "primary": "5",
			},
			map[string]any{
				"id": "124", "title": "home", "first_name": "Frodo", "last_name": "Baggins",
				"address": "50 Bag end way", "city": "the shire", "phone": "N/A", "primary": "1",
			},
		},
		"_Token": map[string]any{
			"fields":   fields,
			"unlocked": "",
			"debug":    debug,
		},
	}
	p := form.NewFormProtector(true)
	if p.Validate(data, testProtectorURL, testProtectorSession) {
		t.Fatal("Validate() = true, want false when hidden hasMany field was altered")
	}
}

// Validate rejects a missing radio button submission and accepts any chosen radio option once submitted.
// Ports: Form/FormProtectorTest::testValidateRadio
func TestProtectorValidateRadio(t *testing.T) {
	setTestSalt(t)
	fields := "a709dfdee0a0cce52c4c964a1b8a56159bb081b4%3An%3A0%3A%7B%7D"
	debug := phpDebugToken(t, "/articles/index", []string{}, []string{})

	missing := map[string]any{
		"_Token": map[string]any{"fields": fields, "unlocked": "", "debug": debug},
	}
	p := form.NewFormProtector(true)
	if p.Validate(missing, testProtectorURL, testProtectorSession) {
		t.Fatal("Validate() = true, want false when radio input is omitted")
	}

	for _, choice := range []string{"", "1", "2"} {
		data := map[string]any{
			"_Token": map[string]any{"fields": fields, "unlocked": "", "debug": debug},
			"Test":   map[string]any{"test": choice},
		}
		validateWithProtector(t, true, testProtectorURL, data, "")
	}
}

// Validate includes the target URL in the token digest and reports URL mismatches in debug mode.
// Ports: Form/FormProtectorTest::testValidateUrlAsHashInput
func TestProtectorValidateURLAsHashInput(t *testing.T) {
	setTestSalt(t)
	debug := phpDebugToken(t, "another-url", []string{"Model.username", "Model.password"}, []string{})
	data := map[string]any{
		"Model": map[string]any{"username": "", "password": ""},
		"_Token": map[string]any{
			"fields":   "de2ca3670dd06c29558dd98482c8739e86da2c7c%3A",
			"unlocked": "",
			"debug":    debug,
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "")
	validateWithProtector(
		t,
		true,
		"/posts/index?page=1",
		data,
		"URL mismatch in POST data (expected `another-url` but found `/posts/index?page=1`)",
	)
	validateWithProtector(
		t,
		true,
		"/posts/edit/1",
		data,
		"URL mismatch in POST data (expected `another-url` but found `/posts/edit/1`)",
	)
}

// Validate reports an invalid debug token when the JSON payload does not have exactly three elements.
// Ports: Form/FormProtectorTest::testValidateDebugFormat
func TestProtectorValidateDebugFormat(t *testing.T) {
	setTestSalt(t)
	debug := phpDebugToken(
		t,
		"/articles/index",
		[]string{"Model.hidden", "Model.password"},
		[]string{"Model.username"},
		[]string{"not expected"},
	)
	data := map[string]any{
		"Model": map[string]any{
			"username": "mark",
			"password": "sekret",
			"hidden":   "0",
		},
		"_Token": map[string]any{
			"fields":   "invalid-hash",
			"unlocked": "Model.username",
			"debug":    debug,
		},
	}
	validateWithProtector(t, true, testProtectorURL, data, "Invalid form protection debug token.")
}

// Validate reports the expected and submitted values when a locked hidden field is tampered with.
// Ports: Form/FormProtectorTest::testValidateFailTampering
func TestProtectorValidateFailTampering(t *testing.T) {
	setTestSalt(t)
	lockedFields := map[string]any{"Model.hidden": "value", "Model.id": "1"}
	debug := phpDebugToken(t, "/articles/index", lockedFields, []string{})
	data := map[string]any{
		"Model": map[string]any{
			"hidden": "tampered",
			"id":     "1",
		},
		"_Token": map[string]any{
			"fields":   "invalid-hash" + utility.URLEncode(":Model.hidden|Model.id"),
			"unlocked": "",
			"debug":    debug,
		},
	}
	validateWithProtector(
		t,
		true,
		testProtectorURL,
		data,
		"Tampered field `Model.hidden` in POST data (expected value `value` but found `tampered`)",
	)
}

// Validate reports both the unexpected nested key and missing scalar field when a locked input is mutated into an array.
// Ports: Form/FormProtectorTest::testValidateFailTamperingMutatedIntoArray
func TestProtectorValidateFailTamperingMutatedIntoArray(t *testing.T) {
	setTestSalt(t)
	lockedFields := map[string]any{"Model.hidden": "value", "Model.id": "1"}
	debug := phpDebugToken(t, "/articles/index", lockedFields, []string{})
	data := map[string]any{
		"Model": map[string]any{
			"hidden": map[string]any{"some-key": "some-value"},
			"id":     "1",
		},
		"_Token": map[string]any{
			"fields":   "invalid-hash" + utility.URLEncode(":Model.hidden|Model.id"),
			"unlocked": "",
			"debug":    debug,
		},
	}
	validateWithProtector(
		t,
		true,
		testProtectorURL,
		data,
		"Unexpected field `Model.hidden.some-key` in POST data, Missing field `Model.hidden` in POST data",
	)
}

// Validate rejects requests that carry _Token.debug when debug mode is disabled.
// Ports: Form/FormProtectorTest::testValidateUnexpectedDebugToken
func TestProtectorValidateUnexpectedDebugToken(t *testing.T) {
	setTestSalt(t)
	lockedFields := map[string]any{"Model.hidden": "value", "Model.id": "1"}
	debug := phpDebugToken(t, "/articles/index", lockedFields, []string{})
	data := map[string]any{
		"Model": map[string]any{
			"hidden": map[string]any{"some-key": "some-value"},
			"id":     "1",
		},
		"_Token": map[string]any{
			"fields":   "invalid-hash" + utility.URLEncode(":Model.hidden|Model.id"),
			"unlocked": "",
			"debug":    debug,
		},
	}
	validateWithProtector(t, false, testProtectorURL, data, "Unexpected `_Token.debug` found in request data")
}

// BuildTokenData generates tokens that Validate accepts, and rejects tampered or malformed submissions cleanly.
func TestProtectorRoundTripAndHostileInputs(t *testing.T) {
	setTestSalt(t)

	builder := form.NewFormProtector(true)
	builder.AddField("Model[username]", true, nil).
		AddField("Model.password", true, nil).
		AddField("Model.valid", true, false).
		AddField("Model.id", true, 42).
		AddField("Model.notes", false, nil)

	tokenData, err := builder.BuildTokenData("/posts/edit?a=1&b=2", "sess-1")
	if err != nil {
		t.Fatalf("BuildTokenData() error = %v", err)
	}

	submitted := map[string]any{
		"Model": map[string]any{
			"username": "alice",
			"password": "secret",
			"valid":    "0",
			"id":       "42",
			"notes":    "anything",
		},
		"_Token": tokenData,
	}
	verifier := form.NewFormProtector(true)
	if !verifier.Validate(submitted, "/posts/edit?a=1&b=2", "sess-1") {
		t.Fatalf("round-trip Validate() failed: %q", verifier.GetError())
	}

	// Non-array request data must fail cleanly without panicking.
	validateWithProtector(t, true, testProtectorURL, "not-an-array", "Request data is not an array.")
	validateWithProtector(t, true, testProtectorURL, nil, "Request data is not an array.")

	// Non-string _Token.unlocked and non-string _Token.debug must fail cleanly without panicking.
	badUnlocked := map[string]any{
		"_Token": map[string]any{"fields": "abc", "unlocked": []string{"x"}, "debug": ""},
	}
	validateWithProtector(t, true, testProtectorURL, badUnlocked, "`_Token.unlocked` is invalid.")

	badDebug := map[string]any{
		"_Token": map[string]any{"fields": "abc", "unlocked": "", "debug": map[string]any{"bad": 1}},
	}
	validateWithProtector(t, true, testProtectorURL, badDebug, "Invalid form protection debug token.")

	// DebugInfo reports fields, unlockedFields, and debugMessage.
	info := builder.DebugInfo()
	if _, ok := info["fields"]; !ok {
		t.Fatal("DebugInfo() missing fields")
	}
	if _, ok := info["unlockedFields"]; !ok {
		t.Fatal("DebugInfo() missing unlockedFields")
	}

	// Server-configured unlocked fields allow extra submitted fields not listed in _Token.unlocked.
	baseBuilder := form.NewFormProtector(true)
	baseBuilder.AddField("Model.name", true, nil)
	baseTok, err := baseBuilder.BuildTokenData(testProtectorURL, testProtectorSession)
	if err != nil {
		t.Fatalf("BuildTokenData() error = %v", err)
	}
	serverUnlocked := form.NewFormProtector(true, "Model.extra")
	withExtra := map[string]any{
		"Model":  map[string]any{"name": "ok", "extra": "dynamic"},
		"_Token": baseTok,
	}
	if !serverUnlocked.Validate(withExtra, testProtectorURL, testProtectorSession) {
		t.Fatalf("Validate with server-configured unlocked field failed: %q", serverUnlocked.GetError())
	}

	// Locked field transitions to plain when re-added with nil value, and UnlockField removes it.
	trans := form.NewFormProtector(true)
	trans.AddField("Model.flag", true, "0").AddField("Model.flag", true, nil)
	tok, err := trans.BuildTokenData(testProtectorURL, testProtectorSession)
	if err != nil {
		t.Fatalf("BuildTokenData() error = %v", err)
	}
	if !form.NewFormProtector(true).Validate(map[string]any{
		"Model":  map[string]any{"flag": "1"},
		"_Token": tok,
	}, testProtectorURL, testProtectorSession) {
		t.Fatal("expected plain field after nil re-add to accept changed value")
	}
	trans.UnlockField("Model.flag")
	if _, err := form.NewFormProtector(true).AddField("Bad|Name", true, "1").BuildTokenData(testProtectorURL, testProtectorSession); err == nil {
		t.Fatal("expected error for pipe in locked field name")
	}
	if _, err := form.NewFormProtector(true).AddField("Model.arr", true, []string{"a"}).BuildTokenData(testProtectorURL, testProtectorSession); err == nil {
		t.Fatal("expected error for non-scalar locked field value")
	}
}

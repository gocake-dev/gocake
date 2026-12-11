package hashpaths

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestMailHost(t *testing.T) {
	config := map[string]any{"Email": map[string]any{"default": map[string]any{"host": "mail.internal"}}}
	if got := MailHost(config); got != "mail.internal" {
		t.Errorf("MailHost = %q", got)
	}
	if got := MailHost(map[string]any{}); got != "localhost" {
		t.Errorf("MailHost of no config = %q", got)
	}
}

func TestActiveNames(t *testing.T) {
	var team map[string]any
	doc := `{"members": [
		{"name": "a", "active": true},
		{"name": "b", "active": false},
		{"name": "c", "active": true}]}`
	if err := json.Unmarshal([]byte(doc), &team); err != nil {
		t.Fatal(err)
	}
	want := []any{"a", "c"}
	if got := ActiveNames(team); !reflect.DeepEqual(got, want) {
		t.Errorf("ActiveNames = %v, want %v", got, want)
	}
}

func TestMarkAllRead(t *testing.T) {
	inbox := map[string]any{"messages": []any{
		map[string]any{"id": 1, "draft": "x"},
		map[string]any{"id": 2},
	}}
	got, err := MarkAllRead(inbox)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"messages": []any{
		map[string]any{"id": 1, "read": true},
		map[string]any{"id": 2, "read": true},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("MarkAllRead = %v, want %v", got, want)
	}
	if _, ok := inbox["messages"].([]any)[0].(map[string]any)["read"]; ok {
		t.Error("MarkAllRead changed its argument")
	}
}

func TestCityOptions(t *testing.T) {
	cities := []any{
		map[string]any{"id": 1, "name": "Lyon", "country": "FR", "region": "Europe"},
		map[string]any{"id": 2, "name": "Lima", "country": "PE", "region": "Americas"},
		map[string]any{"id": 3, "name": "Graz", "country": "AT", "region": "Europe"},
	}
	got, err := CityOptions(cities)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"Europe":   map[string]any{"1": "Lyon (FR)", "3": "Graz (AT)"},
		"Americas": map[string]any{"2": "Lima (PE)"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CityOptions = %v, want %v", got, want)
	}
}

func TestSettings(t *testing.T) {
	defaults := map[string]any{"Session": map[string]any{"timeout": 120, "cookie": "app"}, "debug": false}
	app := map[string]any{"Session": map[string]any{"timeout": 30}}
	want := map[string]any{"Session": map[string]any{"timeout": 30, "cookie": "app"}, "debug": false}
	if got := Settings(defaults, app); !reflect.DeepEqual(got, want) {
		t.Errorf("Settings = %v, want %v", got, want)
	}
	if defaults["Session"].(map[string]any)["timeout"] != 120 {
		t.Error("Settings changed the defaults")
	}
}

func TestFormFields(t *testing.T) {
	record := map[string]any{"title": "Hi", "author": map[string]any{"name": "Ann"}, "tags": []any{"a", "b"}}
	fields := FormFields(record)
	want := map[string]any{"title": "Hi", "author.name": "Ann", "tags.0": "a", "tags.1": "b"}
	if !reflect.DeepEqual(fields, want) {
		t.Errorf("FormFields = %v, want %v", fields, want)
	}
	back, err := Nested(fields)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, record) {
		t.Errorf("Nested = %v, want %v", back, record)
	}
}

func TestThread(t *testing.T) {
	rows := []any{
		map[string]any{"id": 1, "reply_to": nil, "body": "First"},
		map[string]any{"id": 2, "reply_to": 1, "body": "Agreed"},
		map[string]any{"id": 3, "reply_to": nil, "body": "Second"},
	}
	got, err := Thread(rows)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{"id": 1, "reply_to": nil, "body": "First", "replies": []any{
			map[string]any{"id": 2, "reply_to": 1, "body": "Agreed", "replies": []any{}},
		}},
		map[string]any{"id": 3, "reply_to": nil, "body": "Second", "replies": []any{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Thread = %v, want %v", got, want)
	}
}

func TestMenuByWeight(t *testing.T) {
	menus := map[string]any{
		"blogs":    map[string]any{"title": "Blogs", "weight": 3},
		"comments": map[string]any{"title": "Comments", "weight": 2},
		"users":    map[string]any{"title": "Users", "weight": 1},
	}
	got := MenuByWeight(menus)
	if want := []string{"users", "comments", "blogs"}; !reflect.DeepEqual(got.Keys(), want) {
		t.Errorf("MenuByWeight keys = %v, want %v", got.Keys(), want)
	}
	if v, _ := got.Lookup("users"); !reflect.DeepEqual(v, menus["users"]) {
		t.Errorf("users = %v", v)
	}
}

func TestByFilename(t *testing.T) {
	uploads := []any{
		map[string]any{"file": "IMG10.jpg"},
		map[string]any{"file": "img2.jpg"},
		map[string]any{"file": "img1.jpg"},
	}
	want := []any{uploads[2], uploads[1], uploads[0]}
	if got := ByFilename(uploads); !reflect.DeepEqual(got, want) {
		t.Errorf("ByFilename = %v, want %v", got, want)
	}
}

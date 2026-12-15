package orm_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type cfLead struct {
	orm.Entity
	ID           int             `json:"id" orm:"id"`
	Name         string          `json:"name" orm:"name"`
	CustomFields json.RawMessage `json:"custom_fields" orm:"custom_fields"`
}

func TestCustomFieldsBehaviorAllDatabases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		connName := "orm_cf_" + kind
		datasource.Drop(connName)
		if err := datasource.SetConfig(connName, map[string]any{"url": dsn}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(connName) })

		raw, err := datasource.Get(connName)
		if err != nil {
			t.Fatal(err)
		}
		conn := raw.(*database.Connection)
		ddl := `CREATE TABLE cf_leads (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(100) NOT NULL, custom_fields JSON)`
		switch kind {
		case "mysql":
			ddl = `CREATE TABLE cf_leads (id INT AUTO_INCREMENT PRIMARY KEY, name VARCHAR(100) NOT NULL, custom_fields JSON)`
		case "postgres":
			ddl = `CREATE TABLE cf_leads (id SERIAL PRIMARY KEY, name VARCHAR(100) NOT NULL, custom_fields JSONB)`
		}
		if _, err := conn.Execute(ctx, ddl); err != nil {
			t.Fatal(err)
		}

		reg := orm.NewCustomFieldRegistry()
		reg.Register("CfLeads",
			orm.CustomFieldDef{Key: "industry", Label: "Industry", Type: orm.CustomFieldSelect, Required: true, Options: []string{"saas", "fintech", "retail"}},
			orm.CustomFieldDef{Key: "seats", Label: "Seats", Type: orm.CustomFieldInt, Default: 5},
			orm.CustomFieldDef{Key: "arr", Label: "ARR", Type: orm.CustomFieldDecimal},
			orm.CustomFieldDef{Key: "vip", Label: "VIP", Type: orm.CustomFieldBool, Default: false},
			orm.CustomFieldDef{Key: "renewal_date", Label: "Renewal Date", Type: orm.CustomFieldDate},
			orm.CustomFieldDef{Key: "code", Label: "Code", Type: orm.CustomFieldString, MaxLength: 6},
		)

		leads := orm.NewTable[cfLead](orm.TableConfig{
			Alias: "CfLeads", Table: "cf_leads", Connection: connName,
		})
		leads.AddBehavior("CustomFields", &orm.CustomFieldsBehavior{
			Registry: reg,
		})

		// 1. Validation failures: missing required, invalid int/date/select/maxlength, unknown key.
		bad, err := leads.NewEntity(ctx, map[string]any{
			"name": "Bad Corp",
			"custom_fields": map[string]any{
				"seats":        "not-an-int",
				"renewal_date": "12/31/2026",
				"code":         "TOOLONG123",
				"extra_bogus":  "x",
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		saved, err := leads.Save(ctx, bad)
		if err != nil {
			t.Fatalf("Save bad: %v", err)
		}
		if saved {
			t.Fatal("expected Save to fail validation")
		}
		for _, field := range []string{
			"custom_fields.industry",
			"custom_fields.seats",
			"custom_fields.renewal_date",
			"custom_fields.code",
			"custom_fields.extra_bogus",
		} {
			if len(bad.FieldErrors(field)) == 0 {
				t.Errorf("expected error on %s; got errors=%v", field, bad.Errors())
			}
		}

		// 2. Valid create applies defaults ("seats": 5, "vip": false) and coerces types.
		good, err := leads.NewEntity(ctx, map[string]any{
			"name": "Acme Corp",
			"custom_fields": map[string]any{
				"industry":     "saas",
				"arr":          "12500.50",
				"renewal_date": "2027-03-15",
				"code":         "ACME01",
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		saved, err = leads.Save(ctx, good)
		if err != nil || !saved {
			t.Fatalf("Save good: saved=%v err=%v errors=%v", saved, err, good.Errors())
		}

		loaded, err := leads.Get(ctx, good.ID)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := orm.ParseCustomFields(loaded.CustomFields)
		if err != nil {
			t.Fatalf("ParseCustomFields: %v", err)
		}
		if parsed["industry"] != "saas" || parsed["code"] != "ACME01" || parsed["renewal_date"] != "2027-03-15" {
			t.Fatalf("unexpected parsed fields: %#v", parsed)
		}
		if n, ok := parsed["seats"].(json.Number); !ok || n.String() != "5" {
			t.Fatalf("expected default seats=5, got %#v", parsed["seats"])
		}
		if parsed["vip"] != false {
			t.Fatalf("expected default vip=false, got %#v", parsed["vip"])
		}
		if arr, ok := parsed["arr"].(json.Number); !ok || arr.String() != "12500.50" {
			// MySQL/Postgres JSONB may normalize trailing zero in 12500.50 -> 12500.5.
			if !ok || (arr.String() != "12500.50" && arr.String() != "12500.5") {
				t.Fatalf("expected arr=12500.50, got %#v", parsed["arr"])
			}
		}

		// 3. StripUnknown mode strips unknown keys silently.
		leads.RemoveBehavior("CustomFields")
		leads.AddBehavior("CustomFields", &orm.CustomFieldsBehavior{
			Registry:     reg,
			StripUnknown: true,
		})
		stripped, err := leads.NewEntity(ctx, map[string]any{
			"name": "Strip Corp",
			"custom_fields": map[string]any{
				"industry": "fintech",
				"seats":    "42",
				"vip":      "1",
				"ignored":  "drop-me",
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if saved, err := leads.Save(ctx, stripped); err != nil || !saved {
			t.Fatalf("Save stripped: saved=%v err=%v errors=%v", saved, err, stripped.Errors())
		}
		gotStripped, err := leads.Get(ctx, stripped.ID)
		if err != nil {
			t.Fatal(err)
		}
		parsedStripped, err := orm.ParseCustomFields(gotStripped.CustomFields)
		if err != nil {
			t.Fatal(err)
		}
		if _, hasIgnored := parsedStripped["ignored"]; hasIgnored {
			t.Fatalf("expected unknown key to be stripped: %#v", parsedStripped)
		}
		if parsedStripped["vip"] != true {
			t.Fatalf("expected vip=true, got %#v", parsedStripped["vip"])
		}
	})
}

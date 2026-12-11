package savetest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type jsonRawEvent struct {
	orm.Entity
	ID       int             `json:"id" orm:"id"`
	Title    string          `json:"title" orm:"title"`
	Metadata json.RawMessage `json:"metadata" orm:"metadata"`
}

func TestJSONRawMessageRoundTripAllDatabases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := "orm_json_raw_" + kind
		cfg, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		datasource.Drop(name)
		if err := datasource.SetConfig(name, cfg); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(name) })
		raw, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		conn := raw.(*database.Connection)
		ctx := context.Background()

		ddl := `CREATE TABLE json_events (id INTEGER PRIMARY KEY AUTOINCREMENT, title VARCHAR(100) NOT NULL, metadata JSON)`
		switch kind {
		case "mysql":
			ddl = `CREATE TABLE json_events (id INT AUTO_INCREMENT PRIMARY KEY, title VARCHAR(100) NOT NULL, metadata JSON)`
		case "postgres":
			ddl = `CREATE TABLE json_events (id SERIAL PRIMARY KEY, title VARCHAR(100) NOT NULL, metadata JSONB)`
		}
		if _, err := conn.Execute(ctx, ddl); err != nil {
			t.Fatal(err)
		}

		events := orm.NewTable[jsonRawEvent](orm.TableConfig{
			Alias: "JsonEvents", Table: "json_events", Connection: name,
		})

		// 1. Direct Go struct with json.RawMessage stores and reads back without double-encoding.
		e1 := &jsonRawEvent{Title: "Summit", Metadata: json.RawMessage(`{"wifi":true,"seats":[1,2]}`)}
		if _, err := events.Save(ctx, e1); err != nil {
			t.Fatalf("save e1: %v", err)
		}
		got1, err := events.Get(ctx, e1.ID)
		if err != nil {
			t.Fatalf("get e1: %v", err)
		}
		var m1 map[string]any
		if err := json.Unmarshal(got1.Metadata, &m1); err != nil {
			t.Fatalf("stored metadata is not a JSON object (%q): %v", string(got1.Metadata), err)
		}
		if m1["wifi"] != true {
			t.Fatalf("m1 = %v, want wifi=true", m1)
		}

		// 2. Marshaling from decoded JSON API payload (map[string]any).
		e2, err := events.NewEntity(ctx, map[string]any{
			"title":    "API Event",
			"metadata": map[string]any{"tier": "vip", "early": true},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := events.Save(ctx, e2); err != nil {
			t.Fatalf("save e2: %v", err)
		}
		got2, err := events.Get(ctx, e2.ID)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(got2)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), `\"tier\"`) || !strings.Contains(string(encoded), `"tier":"vip"`) {
			t.Fatalf("entity JSON leaked double-encoded metadata: %s", encoded)
		}

		// 3. Marshaling from form string and empty string -> NULL.
		e3, err := events.NewEntity(ctx, map[string]any{
			"title":    "Form Event",
			"metadata": `{"rooms":4}`,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := events.Save(ctx, e3); err != nil {
			t.Fatal(err)
		}
		got3, err := events.Get(ctx, e3.ID)
		if err != nil {
			t.Fatal(err)
		}
		var m3 map[string]any
		if err := json.Unmarshal(got3.Metadata, &m3); err != nil || m3["rooms"] != float64(4) {
			t.Fatalf("got3.Metadata = %q, err=%v", got3.Metadata, err)
		}

		e4, err := events.NewEntity(ctx, map[string]any{
			"title":    "Empty Meta",
			"metadata": "",
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := events.Save(ctx, e4); err != nil {
			t.Fatal(err)
		}
		got4, err := events.Get(ctx, e4.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(got4.Metadata) != 0 {
			t.Fatalf("expected NULL/empty metadata, got %q", got4.Metadata)
		}

		// 4. Invalid JSON string fails marshaling conversion with an entity error.
		bad, err := events.NewEntity(ctx, map[string]any{
			"title":    "Bad Meta",
			"metadata": `{invalid`,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !bad.HasErrors() || len(bad.FieldErrors("metadata")) == 0 {
			t.Fatalf("expected entity error on invalid metadata JSON, got %v", bad.Errors())
		}
	})
}

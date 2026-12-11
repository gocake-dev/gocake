package typetest

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

func TestJSONTypeRawMessageNoDoubleEncoding(t *testing.T) {
	jt := database.NewJSONType("json")

	got, err := jt.ToDatabase(json.RawMessage(`{"wifi":true,"count":3}`), nil)
	if err != nil {
		t.Fatalf("ToDatabase(json.RawMessage): %v", err)
	}
	if got != `{"wifi":true,"count":3}` {
		t.Fatalf("ToDatabase = %q, want raw JSON object without double-encoding", got)
	}

	raw := json.RawMessage(`[1,"two"]`)
	gotPtr, err := jt.ToDatabase(&raw, nil)
	if err != nil {
		t.Fatalf("ToDatabase(*json.RawMessage): %v", err)
	}
	if gotPtr != `[1,"two"]` {
		t.Fatalf("ToDatabase(*raw) = %q, want [1,\"two\"]", gotPtr)
	}

	if gotNil, err := jt.ToDatabase(json.RawMessage(nil), nil); err != nil || gotNil != nil {
		t.Fatalf("ToDatabase(nil RawMessage) = %v, %v; want nil, nil", gotNil, err)
	}
	if gotEmpty, err := jt.ToDatabase(json.RawMessage{}, nil); err != nil || gotEmpty != nil {
		t.Fatalf("ToDatabase(empty RawMessage) = %v, %v; want nil, nil", gotEmpty, err)
	}

	if _, err := jt.ToDatabase(json.RawMessage(`{not-json`), nil); !errors.Is(err, database.ErrTypeConversion) {
		t.Fatalf("invalid json.RawMessage: err = %v, want ErrTypeConversion", err)
	}
}

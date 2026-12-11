package typetest

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
)

type reviewCents int

func (reviewCents) String() string { return "wrong" }

func TestReviewDateTimeAndUUIDBoundaries(t *testing.T) {
	dt := database.NewDateTimeType("datetime")
	date := database.NewDateType("date")
	const oversized = "9223372036854775807"
	if dt.Marshal(oversized) != nil || date.Marshal(oversized) != nil {
		t.Fatal("out-of-range timestamp marshaled")
	}
	for _, typ := range []database.Type{dt, date} {
		if _, err := typ.ToDatabase(oversized, nil); !errors.Is(err, database.ErrTypeConversion) {
			t.Fatalf("oversized numeric string: %v", err)
		}
		if _, err := typ.ToDatabase(int64(math.MaxInt64), nil); !errors.Is(err, database.ErrTypeConversion) {
			t.Fatalf("timestamp conversion: %v", err)
		}
	}
	for _, part := range []map[string]any{
		{"year": 2024, "month": 1, "day": 1, "hour": nil},
		{"year": 2024, "month": "1e30", "day": 1},
		{"year": 2024, "month": 1, "day": 1, "microsecond": 1000000},
	} {
		if got := dt.Marshal(part); got != nil {
			t.Fatalf("bad datetime parts: %#v -> %v", part, got)
		}
	}
	if date.Marshal(map[string]any{"year": 2024, "month": "1e30", "day": 1}) != nil {
		t.Fatal("unconvertible date part accepted")
	}
	tm := database.NewTimeType("time")
	if tm.Marshal(map[string]any{"hour": 1, "minute": 2, "microsecond": 1000000}) != nil || tm.Marshal(map[string]any{"hour": "1e30", "minute": 2}) != nil {
		t.Fatal("bad time part accepted")
	}
	if _, err := database.NewBinaryUUIDType("binaryuuid").ToDatabase(strings.Repeat("-", 36), nil); !errors.Is(err, database.ErrTypeConversion) {
		t.Fatalf("UUID: %v", err)
	}
	fractional := database.NewDateTimeFractionalType("datetimefractional")
	got, err := fractional.ToDatabase(1700000000.123456, nil)
	if err != nil || !strings.HasSuffix(got.(string), ".123456") {
		t.Fatalf("fraction lost: %v %v", got, err)
	}
	if got := database.NewDecimalType("decimal").Marshal(reviewCents(150)); got != "150" {
		t.Fatalf("named number cast: %v", got)
	}
}

func TestReviewSchemaLiteralSafetyAndTranslation(t *testing.T) {
	d := schemaValueDriver(t)
	for _, v := range []any{math.NaN(), math.Inf(1), math.Inf(-1), float32(math.Inf(1))} {
		if _, err := database.SchemaValue(d, v); !errors.Is(err, database.ErrTypeConversion) {
			t.Fatalf("non-finite literal: %v", err)
		}
	}
	value := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	if sql, err := database.SchemaValue(d, value); err != nil || sql != "'2024-01-02 03:04:05'" {
		t.Fatalf("time literal: %s %v", sql, err)
	}
	mysql, _ := database.NewDriver("Mysql", nil)
	expr := database.NewDistinctComparisonExpression("a", database.NewIdentifierExpression("b"), "", "IS NOT DISTINCT FROM")
	if sql, err := database.SchemaValue(mysql, expr); err != nil || sql != "a <=> b" {
		t.Fatalf("untranslated schema expression: %s %v", sql, err)
	}
}

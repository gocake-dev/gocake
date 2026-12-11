package marshaltest

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Measure has float columns of each kind a form can reach.
type Measure struct {
	orm.Entity
	ID     int
	Ratio  float64
	Share  *float64
	Small  float32
	Amount float64
}

// Float fields take what FloatType::marshal takes (a number, or text PHP's
// is_numeric accepts) and nothing else: Go's ParseFloat would also read
// "NaN", "Inf", hex floats and digit separators, and a NaN or an infinity
// stored from a form makes every later JSON response with the row fail.
// A value that does not convert is nil for a pointer and zero otherwise.
func TestNewEntityMarshalsFloats(t *testing.T) {
	measures := orm.NewTable[Measure](orm.TableConfig{Alias: "Measures"})
	cases := []struct {
		in   any
		want *float64
	}{
		{"2.51", ormtest.Ptr(2.51)}, {" -1.5e3 ", ormtest.Ptr(-1500.0)}, {".5", ormtest.Ptr(0.5)}, {int64(3), ormtest.Ptr(3.0)}, {float64(0.25), ormtest.Ptr(0.25)},
		{"", nil}, {nil, nil}, {"some data", nil}, {"3.5 bears", nil}, {"1 230,73", nil}, {[]any{"3", "4"}, nil}, {true, nil},
		{"NaN", nil}, {"nan", nil}, {"Inf", nil}, {"-Infinity", nil}, {"+Inf", nil}, {"0x1p3", nil}, {"1_0", nil}, {"1e400", nil},
		{math.NaN(), nil}, {math.Inf(1), nil}, {math.Inf(-1), nil},
	}
	for _, c := range cases {
		m := ormtest.MustNewEntity(t, measures, map[string]any{"ratio": c.in, "share": c.in})
		if (c.want == nil) != (m.Share == nil) || (c.want != nil && *c.want != *m.Share) {
			t.Errorf("%#v: share = %v, want %v", c.in, ormtest.Deref(m.Share), ormtest.Deref(c.want))
		}
		want := 0.0
		if c.want != nil {
			want = *c.want
		}
		if m.Ratio != want {
			t.Errorf("%#v: ratio = %v, want %v", c.in, m.Ratio, want)
		}
	}
	if m := ormtest.MustNewEntity(t, measures, map[string]any{"small": "1e39"}); m.Small != 0 {
		t.Errorf("a value outside float32 should be zero, got %v", m.Small)
	}
	// PatchEntity replaces a stored value with the zero value, as for any
	// value that does not convert, and never with NaN.
	m := &Measure{ID: 1, Ratio: 1.5}
	if err := measures.PatchEntity(context.Background(), m, map[string]any{"ratio": "NaN"}); err != nil {
		t.Fatal(err)
	}
	if m.Ratio != 0 {
		t.Errorf("patched ratio = %v, want 0", m.Ratio)
	}
}

// Request data with NaN or infinities never reaches the database through
// marshalling, so the saved row reads back as an entity that encodes as
// JSON: one submission cannot break every page that shows the row.
func TestFloatMarshalKeepsRowsEncodable(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "ratio DOUBLE PRECISION, share DOUBLE PRECISION, small REAL, amount NUMERIC(10,2)", "measures")
		measures := orm.NewTable[Measure](orm.TableConfig{Alias: "Measures", Connection: name})
		m, err := measures.NewEntity(ctx, map[string]any{"ratio": "NaN", "share": math.Inf(1), "small": "-Infinity", "amount": math.NaN()})
		if err != nil {
			t.Fatal(err)
		}
		if saved, err := measures.Save(ctx, m); err != nil || !saved {
			t.Fatal(saved, err)
		}
		got, err := measures.Get(ctx, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Ratio != 0 || got.Share != nil || got.Small != 0 || got.Amount != 0 {
			t.Errorf("stored %v %v %v %v, want zero values and NULL", got.Ratio, ormtest.Deref(got.Share), got.Small, got.Amount)
		}
		if _, err := json.Marshal(got); err != nil {
			t.Errorf("the saved row does not encode as JSON: %v", err)
		}
	})
}

// PostgreSQL stores NaN in double precision and numeric columns (written
// there by something other than marshalling); reading such a row is no
// error, and the field holds NaN as the database does.
func TestHydratePostgresNaN(t *testing.T) {
	dsn := testdb.New(t, "postgres")
	ctx := context.Background()
	name := ormtest.CreateTable(t, "postgres", dsn, "ratio DOUBLE PRECISION, share DOUBLE PRECISION, small REAL, amount NUMERIC(10,2)", "measures")
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.(*database.Connection).Execute(ctx, "INSERT INTO measures (ratio, share, small, amount) VALUES ('NaN', 'NaN', 'NaN', 'NaN')"); err != nil {
		t.Fatal(err)
	}
	measures := orm.NewTable[Measure](orm.TableConfig{Alias: "Measures", Connection: name})
	got, err := measures.Find().First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !math.IsNaN(got.Ratio) || got.Share == nil || !math.IsNaN(*got.Share) || !math.IsNaN(float64(got.Small)) || !math.IsNaN(got.Amount) {
		t.Errorf("read %v %v %v %v, want NaN everywhere", got.Ratio, ormtest.Deref(got.Share), got.Small, got.Amount)
	}
}

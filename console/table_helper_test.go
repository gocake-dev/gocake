package console_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// newTable returns a TableHelper on a recording output.
func newTable() (*console.TableHelper, *consoletest.StubOutput) {
	out := consoletest.NewStubOutput()
	return console.NewTableHelper(console.NewConsoleIo(out, out, nil)), out
}

// sampleTable is the header and rows most TableHelper tests print.
var sampleTable = [][]string{
	{"Header 1", "Header", "Long Header"},
	{"short", "Longish thing", "short"},
	{"Longer thing", "short", "Longest Value"},
}

func checkTable(t *testing.T, h *console.TableHelper, out *consoletest.StubOutput, rows [][]string, want []string) {
	t.Helper()
	if err := h.Output(rows); err != nil {
		t.Fatal(err)
	}
	if got := out.Messages(); !reflect.DeepEqual(got, want) {
		t.Errorf("table =\n%q\nwant\n%q", got, want)
	}
}

// Columns are as wide as their widest cell and the header is styled but
// padded by its visible width; `cake routes` and every listing command
// depend on this layout. Empty cells (PHP's nulls too) are blank padding.
//
// Ports: Console/Helper/TableHelperTest::testOutputDefaultOutput, Console/Helper/TableHelperTest::testOutputEmptyStrings, Console/Helper/TableHelperTest::testNullValues, Console/Helper/TableHelperTest::testRowValueNull
func TestTableHelperOutput(t *testing.T) {
	h, out := newTable()
	checkTable(t, h, out, sampleTable, []string{
		"+--------------+---------------+---------------+",
		"| <info>Header 1</info>     | <info>Header</info>        | <info>Long Header</info>   |",
		"+--------------+---------------+---------------+",
		"| short        | Longish thing | short         |",
		"| Longer thing | short         | Longest Value |",
		"+--------------+---------------+---------------+",
	})

	h, out = newTable()
	checkTable(t, h, out, [][]string{
		{"Header 1", "Header", "Empty"},
		{"short", "Longish thing", ""},
		{"Longer thing", "short", ""},
	}, []string{
		"+--------------+---------------+-------+",
		"| <info>Header 1</info>     | <info>Header</info>        | <info>Empty</info> |",
		"+--------------+---------------+-------+",
		"| short        | Longish thing |       |",
		"| Longer thing | short         |       |",
		"+--------------+---------------+-------+",
	})

	h, out = newTable()
	checkTable(t, h, out, [][]string{{"Item", "Quantity"}, {"Cakes", ""}}, []string{
		"+-------+----------+",
		"| <info>Item</info>  | <info>Quantity</info> |",
		"+-------+----------+",
		"| Cakes |          |",
		"+-------+----------+",
	})
}

// Width is what a terminal shows: multi-byte letters count one, East Asian
// wide characters two, so columns stay aligned for non-English data.
//
// Ports: Console/Helper/TableHelperTest::testOutputUtf8, Console/Helper/TableHelperTest::testOutputFullwidth
func TestTableHelperWidths(t *testing.T) {
	h, out := newTable()
	checkTable(t, h, out, [][]string{
		{"Header 1", "Head", "Long Header"},
		{"short", "ÄÄÄÜÜÜ", "short"},
		{"Longer thing", "longerish", "Longest Value"},
	}, []string{
		"+--------------+-----------+---------------+",
		"| <info>Header 1</info>     | <info>Head</info>      | <info>Long Header</info>   |",
		"+--------------+-----------+---------------+",
		"| short        | ÄÄÄÜÜÜ    | short         |",
		"| Longer thing | longerish | Longest Value |",
		"+--------------+-----------+---------------+",
	})

	h, out = newTable()
	checkTable(t, h, out, [][]string{
		{"Header 1", "Head", "Long Header"},
		{"short", "竜頭蛇尾", "short"},
		{"Longer thing", "longerish", "Longest Value"},
	}, []string{
		"+--------------+-----------+---------------+",
		"| <info>Header 1</info>     | <info>Head</info>      | <info>Long Header</info>   |",
		"+--------------+-----------+---------------+",
		"| short        | 竜頭蛇尾  | short         |",
		"| Longer thing | longerish | Longest Value |",
		"+--------------+-----------+---------------+",
	})
}

// The header style can be changed or removed, and the header row turned
// off, so the helper serves tables without a header too.
//
// Ports: Console/Helper/TableHelperTest::testOutputWithoutHeaderStyle, Console/Helper/TableHelperTest::testOutputWithDifferentHeaderStyle, Console/Helper/TableHelperTest::testOutputWithoutHeaders
func TestTableHelperHeaders(t *testing.T) {
	h, out := newTable()
	h.HeaderStyle = ""
	checkTable(t, h, out, sampleTable, []string{
		"+--------------+---------------+---------------+",
		"| Header 1     | Header        | Long Header   |",
		"+--------------+---------------+---------------+",
		"| short        | Longish thing | short         |",
		"| Longer thing | short         | Longest Value |",
		"+--------------+---------------+---------------+",
	})

	h, out = newTable()
	h.HeaderStyle = "error"
	checkTable(t, h, out, sampleTable, []string{
		"+--------------+---------------+---------------+",
		"| <error>Header 1</error>     | <error>Header</error>        | <error>Long Header</error>   |",
		"+--------------+---------------+---------------+",
		"| short        | Longish thing | short         |",
		"| Longer thing | short         | Longest Value |",
		"+--------------+---------------+---------------+",
	})

	h, out = newTable()
	h.Headers = false
	checkTable(t, h, out, sampleTable[1:], []string{
		"+--------------+---------------+---------------+",
		"| short        | Longish thing | short         |",
		"| Longer thing | short         | Longest Value |",
		"+--------------+---------------+---------------+",
	})
}

// Style tags in cells are kept but do not count towards the width, so
// coloured cells line up with plain ones.
//
// Ports: Console/Helper/TableHelperTest::testOutputWithFormattedCells
func TestTableHelperFormattedCells(t *testing.T) {
	h, out := newTable()
	h.Headers = false
	checkTable(t, h, out, [][]string{
		{"short", "Longish thing", "<info>short</info>"},
		{"Longer thing", "short", "<warning>Longest</warning> <error>Value</error>"},
	}, []string{
		"+--------------+---------------+---------------+",
		"| short        | Longish thing | <info>short</info>         |",
		"| Longer thing | short         | <warning>Longest</warning> <error>Value</error> |",
		"+--------------+---------------+---------------+",
	})
}

// With RowSeparator every row is followed by a separator line, and the
// closing line is not doubled.
//
// Ports: Console/Helper/TableHelperTest::testOutputWithRowSeparator, Console/Helper/TableHelperTest::testOutputWithRowSeparatorAndHeaders
func TestTableHelperRowSeparator(t *testing.T) {
	h, out := newTable()
	h.RowSeparator = true
	checkTable(t, h, out, sampleTable, []string{
		"+--------------+---------------+---------------+",
		"| <info>Header 1</info>     | <info>Header</info>        | <info>Long Header</info>   |",
		"+--------------+---------------+---------------+",
		"| short        | Longish thing | short         |",
		"+--------------+---------------+---------------+",
		"| Longer thing | short         | Longest Value |",
		"+--------------+---------------+---------------+",
	})
}

// No rows print nothing, with or without headers; a header alone is a
// closed box.
//
// Ports: Console/Helper/TableHelperTest::testOutputWithNoData, Console/Helper/TableHelperTest::testOutputWithHeaderAndNoData, Console/Helper/TableHelperTest::testOutputHeaderDisabledNoData
func TestTableHelperNoData(t *testing.T) {
	h, out := newTable()
	checkTable(t, h, out, nil, nil)

	h, out = newTable()
	h.Headers = false
	checkTable(t, h, out, [][]string{}, nil)

	h, out = newTable()
	checkTable(t, h, out, sampleTable[:1], []string{
		"+----------+--------+-------------+",
		"| <info>Header 1</info> | <info>Header</info> | <info>Long Header</info> |",
		"+----------+--------+-------------+",
	})
}

// <text-right> right-aligns a cell (prices, counts); text outside the tag
// cannot be aligned and is an error rather than a garbled table.
//
// Ports: Console/Helper/TableHelperTest::testTextRightStyle, Console/Helper/TableHelperTest::testTextRightsideTheTextRightTag, Console/Helper/TableHelperTest::testTextLeftsideTheTextRightTag
func TestTableHelperTextRight(t *testing.T) {
	h, out := newTable()
	checkTable(t, h, out, [][]string{
		{"Item", "Price per piece (yen)"},
		{"Apple", "<text-right><info>¥</info> 200</text-right>"},
		{"Orange", "100"},
	}, []string{
		"+--------+-----------------------+",
		"| <info>Item</info>   | <info>Price per piece (yen)</info> |",
		"+--------+-----------------------+",
		"| Apple  |                 <info>¥</info> 200 |",
		"| Orange | 100                   |",
		"+--------+-----------------------+",
	})

	for _, cell := range []string{"<text-right>some</text-right>text", "text<text-right>some</text-right>"} {
		h, _ := newTable()
		err := h.Output([][]string{{"Item", "Price per piece (yen)"}, {"Apple", cell}})
		if !errors.Is(err, console.ErrTextRight) {
			t.Errorf("Output(%q) = %v, want ErrTextRight", cell, err)
		}
	}
}

// OutputAny accepts rows of arbitrary values (PHP string cast: nil/false as "",
// true as "1", numbers as decimal strings) and keyed cells whose keys are
// ignored so columns align by position (REV-142).
//
// Ports: Console/Helper/TableHelperTest::testRowValueInteger, Console/Helper/TableHelperTest::testOutputInconsistentKeys
func TestTableHelperAnyAndInconsistentKeys(t *testing.T) {
	h, out := newTable()
	if err := h.OutputAny([][]any{
		{"Item", "Quantity"},
		{"Cakes", 2},
	}); err != nil {
		t.Fatal(err)
	}
	wantInt := []string{
		"+-------+----------+",
		"| <info>Item</info>  | <info>Quantity</info> |",
		"+-------+----------+",
		"| Cakes | 2        |",
		"+-------+----------+",
	}
	if got := out.Messages(); !reflect.DeepEqual(got, wantInt) {
		t.Errorf("integer table =\n%q\nwant\n%q", got, wantInt)
	}

	h, out = newTable()
	if err := h.OutputAny([][]any{
		{"Header 1", "Header", "Long Header"},
		{console.TableCell{Key: "a", Value: "short"}, console.TableCell{Key: "b", Value: "Longish thing"}, console.TableCell{Key: "c", Value: "short"}},
		{console.TableCell{Key: "c", Value: "Longer thing"}, console.TableCell{Key: "a", Value: "short"}, console.TableCell{Key: "b", Value: "Longest Value"}},
	}); err != nil {
		t.Fatal(err)
	}
	wantKeys := []string{
		"+--------------+---------------+---------------+",
		"| <info>Header 1</info>     | <info>Header</info>        | <info>Long Header</info>   |",
		"+--------------+---------------+---------------+",
		"| short        | Longish thing | short         |",
		"| Longer thing | short         | Longest Value |",
		"+--------------+---------------+---------------+",
	}
	if got := out.Messages(); !reflect.DeepEqual(got, wantKeys) {
		t.Errorf("inconsistent keys table =\n%q\nwant\n%q", got, wantKeys)
	}

	// Verify nil, bool, float casts match PHP's (string)$v.
	h, out = newTable()
	if err := h.OutputAny([][]any{
		{"A", "B", "C", "D"},
		{nil, true, false, 1.5},
	}); err != nil {
		t.Fatal(err)
	}
	wantCast := []string{
		"+---+---+---+-----+",
		"| <info>A</info> | <info>B</info> | <info>C</info> | <info>D</info>   |",
		"+---+---+---+-----+",
		"|   | 1 |   | 1.5 |",
		"+---+---+---+-----+",
	}
	if got := out.Messages(); !reflect.DeepEqual(got, wantCast) {
		t.Errorf("cast table =\n%q\nwant\n%q", got, wantCast)
	}
}

type tableNamedInteger int

func (tableNamedInteger) String() string { return "wrong" }

func TestTableHelperPHPValueCasts(t *testing.T) {
	h, out := newTable()
	if err := h.OutputAny([][]any{{"A", "B", "C"}, {tableNamedInteger(150), []int{1}, 1e25}}); err != nil {
		t.Fatal(err)
	}
	line := strings.Join(out.Messages(), "\n")
	for _, value := range []string{"150", "Array", "1.0E+25"} {
		if !strings.Contains(line, value) {
			t.Fatalf("missing PHP cast %q in %s", value, line)
		}
	}
	if strings.Contains(line, "wrong") {
		t.Fatal("numeric Stringer won over underlying value")
	}
}

package utility

import (
	"strings"
	"testing"
	"unicode/utf8"
)

const song = "This is the song that never ends. This is the song that never ends. This is the song that never ends."

func wantText(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Ports: Utility/TextTest::testWordWrap
//
// CakePHP's WordWrap is checked against PHP's built-in wordwrap; the expected
// values here are what wordwrap returns. Long words must stay whole when not
// cutting, or console help would split option names.
func TestWordWrap(t *testing.T) {
	cases := []struct {
		text  string
		width int
		want  string
	}{
		{"The quick brown fox jumped over the lazy dog.", 33, "The quick brown fox jumped over\nthe lazy dog."},
		{"A very long woooooooooooord.", 8, "A very\nlong\nwoooooooooooord."},
		{"A very long woooooooooooord. Right.", 8, "A very\nlong\nwoooooooooooord.\nRight."},
	}
	for _, c := range cases {
		wantText(t, WordWrap(c.text, c.width, "\n", false), c.want)
	}
}

// Ports: Utility/TextTest::testWordWrapUnicodeAware
//
// Widths count characters, so Cyrillic text wraps at the same column as
// ASCII text would.
func TestWordWrapUnicodeAware(t *testing.T) {
	text := "Но вим омниюм факёльиси элыктрам, мюнырэ лэгыры векж ыт. Выльёт квюандо нюмквуам ты кюм. Зыд эю рыбюм."
	wantText(t, WordWrap(text, 33, "\n", true),
		"Но вим омниюм факёльиси элыктрам,\nмюнырэ лэгыры векж ыт. Выльёт квю\nандо нюмквуам ты кюм. Зыд эю рыбю\nм.")
	wantText(t, WordWrap(text, 33, "\n", false),
		"Но вим омниюм факёльиси элыктрам,\nмюнырэ лэгыры векж ыт. Выльёт\nквюандо нюмквуам ты кюм. Зыд эю\nрыбюм.")
}

// Ports: Utility/TextTest::testWordWrapNewlineAware
//
// Existing line breaks are kept and each line is wrapped on its own.
func TestWordWrapNewlineAware(t *testing.T) {
	text := "This is a line that is almost the 55 chars long.\nThis is a new sentence which is manually newlined, but is so long it needs two lines."
	wantText(t, WordWrap(text, 55, "\n", false),
		"This is a line that is almost the 55 chars long.\nThis is a new sentence which is manually newlined, but\nis so long it needs two lines.")
}

// Ports: Utility/TextTest::testWrap
//
// Wrap breaks at words by default and every Width-1 bytes with HardWrap.
func TestWrap(t *testing.T) {
	wantText(t, Wrap(song, WrapOptions{Width: 33}),
		"This is the song that never ends.\nThis is the song that never ends.\nThis is the song that never ends.")
	wantText(t, Wrap(song, WrapOptions{Width: 20, HardWrap: true}),
		"This is the song th\nat never ends. This\n is the song that n\never ends. This is \nthe song that never\n ends.")
}

// Ports: Utility/TextTest::testWrapIndent
//
// Wrap indents the lines from IndentAt on, after wrapping.
func TestWrapIndent(t *testing.T) {
	wantText(t, Wrap(song, WrapOptions{Width: 33, Indent: "\t", IndentAt: 1}),
		"This is the song that never ends.\n\tThis is the song that never ends.\n\tThis is the song that never ends.")
}

// Ports: Utility/TextTest::testWrapBlockIndenticalToWrap
//
// Without an indent, WrapBlock is Wrap.
func TestWrapBlockIdenticalToWrap(t *testing.T) {
	wantText(t, WrapBlock(song, WrapOptions{Width: 33}), Wrap(song, WrapOptions{Width: 33}))
	wantText(t, WrapBlock(song, WrapOptions{Width: 33, IndentAt: 0}), Wrap(song, WrapOptions{Width: 33, IndentAt: 0}))
}

// Ports: Utility/TextTest::testWrapBlockWithIndentAt0, Utility/TextTest::testWrapBlockWithIndentAt1
//
// WrapBlock keeps indented lines within the width, which is how console help
// lines its option descriptions up in a column.
func TestWrapBlockIndent(t *testing.T) {
	wantText(t, WrapBlock(song, WrapOptions{Width: 33, Indent: "\t", IndentAt: 0}),
		"\tThis is the song that never\n\tends. This is the song that\n\tnever ends. This is the song\n\tthat never ends.")
	wantText(t, WrapBlock(song, WrapOptions{Width: 33, Indent: "\t", IndentAt: 1}),
		"This is the song that never ends.\n\tThis is the song that never\n\tends. This is the song that\n\tnever ends.")
}

// Ports: Utility/TextTest::testWrapBlockIndentWithMultibyte
//
// The indent's length is counted in characters, so a multi-byte indent does
// not shorten the lines more than a single-byte one would.
func TestWrapBlockIndentWithMultibyte(t *testing.T) {
	text := "This is the song that never ends. 这是永远不会结束的歌曲。 This is the song that never ends."
	wantText(t, WrapBlock(text, WrapOptions{Width: 33, Indent: " → ", IndentAt: 1}),
		"This is the song that never ends.\n → 这是永远不会结束的歌曲。 This is the song\n → that never ends.")
}

// A zero Width is the default width, and HardWrap below width 2 is a
// programming error that panics rather than looping.
func TestWrapWidthLimits(t *testing.T) {
	long := strings.Repeat("word ", 30)
	wantText(t, Wrap(long, WrapOptions{}), Wrap(long, WrapOptions{Width: DefaultWrapWidth}))
	wantText(t, WordWrap("ab cd", 0, "\n", true), "a\nb\nc\nd")
	wantText(t, WordWrap("ab cd", -3, "", false), "ab\ncd")
	defer func() {
		if recover() == nil {
			t.Error("Wrap with HardWrap and Width 1 did not panic")
		}
	}()
	Wrap(long, WrapOptions{Width: 1, HardWrap: true})
}

// WordWrap must end on any input (CakePHP's loops for ever on some), and a
// cutting wrap never makes a line longer than the width.
func FuzzWordWrap(f *testing.F) {
	f.Add("The quick brown fox", 5, true)
	f.Add("\t\t x y  ", 2, false)
	f.Add("Но вим омниюм", 0, false)
	f.Fuzz(func(t *testing.T, text string, width int, cut bool) {
		if !utf8.ValidString(text) || width > 1000 || width < -1000 {
			return
		}
		got := WordWrap(text, width, "\n", cut)
		if !cut {
			return
		}
		for _, line := range strings.Split(got, "\n") {
			if n := utf8.RuneCountInString(line); n > max(width, 1) {
				t.Fatalf("WordWrap(%q, %d, cut) has a line of %d characters: %q", text, width, n, line)
			}
		}
	})
}

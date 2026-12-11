package utility

import (
	"fmt"
	"strings"
)

// DefaultWrapWidth is the width Wrap and WrapBlock use when
// WrapOptions.Width is zero.
const DefaultWrapWidth = 72

// phpTrimSet is what PHP's trim() removes by default.
const phpTrimSet = " \t\n\r\x00\x0B"

// WrapOptions configure Wrap and WrapBlock (CakePHP's Text::wrap options).
type WrapOptions struct {
	// Width is the line width in characters; 0 means DefaultWrapWidth.
	Width int
	// HardWrap breaks the text every Width-1 bytes, inside words too
	// (CakePHP's `'wordWrap' => false`, which uses chunk_split). Width must
	// then be at least 2.
	HardWrap bool
	// Indent is put in front of every line from line IndentAt (0-based) on.
	Indent   string
	IndentAt int
}

// WordWrap wraps each line of text (lines are separated by brk) at width
// characters, breaking at spaces. A word longer than width stays whole
// unless cut is true, in which case lines are cut at exactly width
// characters. It counts characters, not bytes, so multi-byte text wraps at
// the same column as ASCII text. An empty brk means "\n"; a width below 1 is
// taken as 1 when cutting and as 0 otherwise (CakePHP loops for ever on a
// zero-width cut).
func WordWrap(text string, width int, brk string, cut bool) string {
	if brk == "" {
		brk = "\n"
	}
	paragraphs := strings.Split(text, brk)
	for i, p := range paragraphs {
		paragraphs[i] = wordWrapParagraph([]rune(p), width, brk, cut)
	}
	return strings.Join(paragraphs, brk)
}

func wordWrapParagraph(text []rune, width int, brk string, cut bool) string {
	var parts []string
	if cut {
		width = max(width, 1)
		for len(text) > 0 {
			n := min(width, len(text))
			parts = append(parts, string(phpTrimRunes(text[:n])))
			text = phpTrimRunes(text[n:])
		}
		return strings.Join(parts, brk)
	}
	width = max(width, 0)
	for len(text) > 0 {
		if width >= len(text) {
			parts = append(parts, string(phpTrimRunes(text)))
			break
		}
		part := text[:width]
		if text[width] != ' ' {
			breakAt := lastIndexRune(part, ' ')
			if breakAt < 0 {
				breakAt = indexRuneFrom(text, ' ', width)
			}
			if breakAt < 0 {
				parts = append(parts, string(phpTrimRunes(text)))
				break
			}
			part = text[:breakAt]
		}
		trimmed := phpTrimRunes(part)
		parts = append(parts, string(trimmed))
		// CakePHP cuts the trimmed part's length from the untrimmed text.
		text = phpTrimRunes(text[len(trimmed):])
	}
	return strings.Join(parts, brk)
}

// Wrap wraps text to a width, at word breaks unless HardWrap is set, and
// indents the lines from IndentAt on. It panics when HardWrap is set with a
// Width below 2, as strings.Repeat panics on a negative count.
func Wrap(text string, opts WrapOptions) string {
	if opts.Width == 0 {
		opts.Width = DefaultWrapWidth
	}
	return wrap(text, opts)
}

func wrap(text string, opts WrapOptions) string {
	var wrapped string
	if opts.HardWrap {
		length := opts.Width - 1
		if length < 1 {
			panic(fmt.Sprintf("utility: Wrap with HardWrap needs a Width of at least 2, got %d", opts.Width))
		}
		wrapped = strings.Trim(chunkSplit(text, length, "\n"), phpTrimSet)
	} else {
		wrapped = WordWrap(text, opts.Width, "\n", false)
	}
	if opts.Indent != "" {
		chunks := strings.Split(wrapped, "\n")
		for i := max(opts.IndentAt, 0); i < len(chunks); i++ {
			chunks[i] = opts.Indent + chunks[i]
		}
		wrapped = strings.Join(chunks, "\n")
	}
	return wrapped
}

// WrapBlock wraps text like Wrap, but treats the indented lines as one
// block: they are wrapped again to Width minus the indent's length, so that
// indent and text together stay within Width.
func WrapBlock(text string, opts WrapOptions) string {
	if opts.Width == 0 {
		opts.Width = DefaultWrapWidth
	}
	wrapped := wrap(text, opts)
	if opts.Indent == "" {
		return wrapped
	}
	indentLen := len([]rune(opts.Indent))
	chunks := strings.Split(wrapped, "\n")
	if len(chunks) < 2 {
		return wrapped
	}
	start := min(max(opts.IndentAt, 0), len(chunks))
	var toRewrap strings.Builder
	for _, chunk := range chunks[start:] {
		r := []rune(chunk)
		toRewrap.WriteString(string(r[min(indentLen, len(r)):]))
		toRewrap.WriteByte(' ')
	}
	opts.Width -= indentLen
	if opts.HardWrap && opts.Width < 2 {
		opts.Width = 2
	}
	opts.IndentAt = 0
	rewrapped := wrap(toRewrap.String(), opts)
	return strings.Join(append(chunks[:start:start], strings.Split(rewrapped, "\n")...), "\n")
}

// chunkSplit is PHP's chunk_split: end appended after every length bytes and
// after the rest.
func chunkSplit(s string, length int, end string) string {
	var b strings.Builder
	for len(s) > length {
		b.WriteString(s[:length])
		b.WriteString(end)
		s = s[length:]
	}
	b.WriteString(s)
	b.WriteString(end)
	return b.String()
}

func phpTrim(s string) string { return strings.Trim(s, phpTrimSet) }

func isPHPTrimRune(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == 0 || r == '\x0B'
}

func phpTrimRunes(r []rune) []rune {
	start := 0
	for start < len(r) && isPHPTrimRune(r[start]) {
		start++
	}
	end := len(r)
	for end > start && isPHPTrimRune(r[end-1]) {
		end--
	}
	return r[start:end]
}

func lastIndexRune(r []rune, c rune) int {
	for i := len(r) - 1; i >= 0; i-- {
		if r[i] == c {
			return i
		}
	}
	return -1
}

func indexRuneFrom(r []rune, c rune, from int) int {
	for i := from; i < len(r); i++ {
		if r[i] == c {
			return i
		}
	}
	return -1
}

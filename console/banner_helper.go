package console

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// BannerHelper formats one or more lines of text into a padded banner with
// blank lines above and below, porting CakePHP's BannerHelper.
type BannerHelper struct {
	io      *ConsoleIo
	padding int
	style   string
}

// NewBannerHelper returns a BannerHelper writing to io with CakePHP's defaults
// (padding 2, style "success.bg").
func NewBannerHelper(io *ConsoleIo) *BannerHelper {
	return &BannerHelper{
		io:      io,
		padding: 2,
		style:   "success.bg",
	}
}

// WithPadding sets the horizontal padding added to each side of the longest
// line and returns h. A negative padding panics with ErrInvalidDefinition, as
// CakePHP throws InvalidArgumentException.
func (h *BannerHelper) WithPadding(padding int) *BannerHelper {
	if padding < 0 {
		panic(fmt.Errorf("%w: padding must be greater than 0", ErrInvalidDefinition))
	}
	h.padding = padding
	return h
}

// WithStyle sets the console output style tag wrapped around each banner line
// and returns h.
func (h *BannerHelper) WithStyle(style string) *BannerHelper {
	h.style = style
	return h
}

// Output writes lines formatted as a padded banner to the helper's ConsoleIo.
// At least one line is required; an empty slice returns an error wrapping
// ErrConsole.
func (h *BannerHelper) Output(lines []string) error {
	if len(lines) == 0 {
		return consoleError("at least one argument is required")
	}
	maxLen := 0
	for _, line := range lines {
		if n := utf8.RuneCountInString(line); n > maxLen {
			maxLen = n
		}
	}
	bannerLen := maxLen + h.padding*2
	start := "<" + h.style + ">"
	end := "</" + h.style + ">"
	blank := start + strings.Repeat(" ", bannerLen) + end

	out := make([]string, 0, len(lines)+4)
	out = append(out, "", blank)
	leftPad := strings.Repeat(" ", h.padding)
	for _, line := range lines {
		lineLen := utf8.RuneCountInString(line)
		rightPad := max(h.padding, bannerLen-lineLen-h.padding)
		out = append(out, start+leftPad+line+strings.Repeat(" ", rightPad)+end)
	}
	out = append(out, blank, "")

	h.io.Out(out...)
	return nil
}

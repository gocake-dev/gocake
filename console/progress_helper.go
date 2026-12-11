package console

import (
	"math"
	"strconv"
	"strings"
)

// Default progress bar settings, matching CakePHP's ProgressHelper constants.
const (
	DefaultProgressTotal = 100
	DefaultProgressWidth = 80
)

// ProgressOptions configures ProgressHelper.Init and ProgressHelper.Output.
type ProgressOptions struct {
	// Total is the total number of items (default 100 when <= 0).
	Total int
	// Width is the total character width of the rendered bar (default 80 when <= 0).
	Width int
	// Callback is invoked repeatedly by Output until progress reaches Total.
	Callback func(*ProgressHelper)
}

// ProgressHelper renders an in-place terminal progress bar using
// ConsoleIo.Overwrite, porting CakePHP's ProgressHelper.
type ProgressHelper struct {
	io       *ConsoleIo
	progress float64
	total    int
	width    int
}

// NewProgressHelper returns a ProgressHelper writing to io with CakePHP's
// default total (100) and width (80).
func NewProgressHelper(io *ConsoleIo) *ProgressHelper {
	return &ProgressHelper{
		io:    io,
		total: DefaultProgressTotal,
		width: DefaultProgressWidth,
	}
}

// Init resets progress to zero and applies optional total/width settings,
// returning h for chaining.
func (h *ProgressHelper) Init(opts ...ProgressOptions) *ProgressHelper {
	total := DefaultProgressTotal
	width := DefaultProgressWidth
	if len(opts) > 0 {
		if opts[0].Total > 0 {
			total = opts[0].Total
		}
		if opts[0].Width > 0 {
			width = opts[0].Width
		}
	}
	h.progress = 0
	h.total = total
	h.width = width
	return h
}

// Increment advances the progress bar by num, clamped to [0, total], and
// returns h for chaining.
func (h *ProgressHelper) Increment(num float64) *ProgressHelper {
	next := h.progress + num
	if next < 0 {
		next = 0
	}
	if maxVal := float64(h.total); next > maxVal {
		next = maxVal
	}
	h.progress = next
	return h
}

// Draw renders the current progress bar via ConsoleIo.Overwrite and returns h.
func (h *ProgressHelper) Draw() *ProgressHelper {
	const numberLen = len(" 100%")
	total := float64(h.total)
	if total <= 0 {
		total = DefaultProgressTotal
	}
	complete := math.Round((h.progress/total)*100) / 100
	barLen := float64(h.width-numberLen) * h.progress / total
	var bar strings.Builder
	if barLen > 1 {
		bar.WriteString(strings.Repeat("=", int(barLen)-1))
		bar.WriteByte('>')
	}
	pad := int(math.Ceil(float64(h.width-numberLen) - barLen))
	if pad > 0 {
		bar.WriteString(strings.Repeat(" ", pad))
	}
	pct := strconv.Itoa(int(math.Round(complete*100))) + "%"
	if len(pct) < numberLen {
		bar.WriteString(strings.Repeat(" ", numberLen-len(pct)))
	}
	bar.WriteString(pct)

	h.io.Overwrite(0, 0, bar.String())
	return h
}

// Output runs opts.Callback in a loop until progress reaches total, redrawing
// the bar after each call. A nil Callback returns an error wrapping ErrConsole.
func (h *ProgressHelper) Output(opts ProgressOptions) error {
	if opts.Callback == nil {
		return consoleError("callback option must be a callable")
	}
	h.Init(opts)
	h.io.Print(Normal, 0, "")
	for h.progress < float64(h.total) {
		opts.Callback(h)
		h.Draw()
	}
	h.io.Out("")
	return nil
}

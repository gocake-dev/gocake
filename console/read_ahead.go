package console

import (
	"io"
	"time"
)

// DataAvailable reports whether a read would not block, waiting up to
// timeout for input to arrive, ConsoleInput::dataAvailable (stream_select
// on the stream). Like select, the end of the input and a read error count
// as available: the next ReadLine returns them at once.
//
// Go cannot poll an io.Reader, so the first call that finds nothing
// buffered starts one background read of the stream; ReadLine takes its
// result, and the read is never repeated or lost. A timeout of 0 reports
// only what that background read has already received, so input that
// arrives just before the call may need a positive timeout to be seen.
// The background read lasts until the stream yields something; for
// standard input that may be the life of the process.
func (in *ConsoleInput) DataAvailable(timeout time.Duration) bool {
	if in.r.Buffered() > 0 {
		return true
	}
	return in.ahead.ready(timeout)
}

// readResult is what one Read of the source returned.
type readResult struct {
	data []byte
	err  error
}

// readAhead is the reader under ConsoleInput's bufio.Reader. Read passes
// through to src, except that ready may start one read of src in the
// background, whose result the following Read returns. Like the bufio
// reader over it, it is not safe for concurrent use.
type readAhead struct {
	src      io.Reader
	inFlight chan readResult // the background read, nil when none
	held     *readResult     // a background result not yet returned
}

// ready reports whether a background read has a result, starting one if
// none is running and waiting up to timeout for it.
func (a *readAhead) ready(timeout time.Duration) bool {
	if a.held != nil {
		return true
	}
	if a.inFlight == nil {
		ch := make(chan readResult, 1)
		a.inFlight = ch
		go func() {
			buf := make([]byte, 4096)
			n, err := a.src.Read(buf)
			ch <- readResult{data: buf[:n], err: err}
		}()
	}
	if timeout <= 0 {
		select {
		case r := <-a.inFlight:
			a.take(r)
			return true
		default:
			return false
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-a.inFlight:
		a.take(r)
		return true
	case <-timer.C:
		return false
	}
}

// take holds a finished background read until Read returns it.
func (a *readAhead) take(r readResult) {
	a.inFlight = nil
	a.held = &r
}

// Read returns the held background result first, then waits for a
// background read still running, and otherwise reads src directly.
func (a *readAhead) Read(p []byte) (int, error) {
	if a.held == nil && a.inFlight != nil {
		a.take(<-a.inFlight)
	}
	if a.held == nil {
		return a.src.Read(p)
	}
	n := copy(p, a.held.data)
	a.held.data = a.held.data[n:]
	if len(a.held.data) > 0 {
		return n, nil
	}
	err := a.held.err
	a.held = nil
	return n, err
}

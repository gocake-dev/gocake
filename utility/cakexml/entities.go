package cakexml

import (
	"errors"
	"io"
)

// libxml's entity amplification limit: the text that entity references
// expand to may pass allowedExpansion bytes only while it stays within
// maxAmplification times the size of the input.
const (
	allowedExpansion = 1_000_000
	maxAmplification = 5
)

var errAmplification = errors.New("maximum entity amplification factor exceeded")

// entityCounter caps what the declared entities of a document expand to
// when Build loads them. encoding/xml expands a reference while it reads
// a text or attribute value, so the cap is applied on the bytes the
// decoder reads, before it can see them: a reference that would pass the
// limit is held back and the read fails instead.
//
// The counter sees references wherever they are written, comments and
// CDATA sections included, so it can only overcount. A reference to an
// entity declared later (the decoder reads ahead of the DOCTYPE token) is
// kept pending and counted when the declaration arrives.
type entityCounter struct {
	values  map[string]string
	pending map[string]int
	total   int
	limit   int
	inRef   bool
	name    []byte
}

func newEntityCounter(values map[string]string, inputSize int) *entityCounter {
	return &entityCounter{
		values:  values,
		pending: map[string]int{},
		limit:   max(allowedExpansion, maxAmplification*inputSize),
	}
}

// declare counts the references already read to an entity just declared.
func (c *entityCounter) declare(name string) error {
	if n := c.pending[name]; n > 0 {
		delete(c.pending, name)
		c.total += n * len(c.values[name])
	}
	return c.check()
}

func (c *entityCounter) check() error {
	if c.total > c.limit {
		return errAmplification
	}
	return nil
}

// reset forgets what was read so far: the decoder switches to a reader
// that decodes another charset and reads the rest of the input again.
func (c *entityCounter) reset() {
	clear(c.pending)
	c.total, c.inRef, c.name = 0, false, c.name[:0]
}

// scan counts the references in b and returns how many bytes may be
// passed on: all of b, or the bytes before the ';' of the reference that
// passes the limit, with the error.
func (c *entityCounter) scan(b []byte) (int, error) {
	for i, ch := range b {
		if !c.inRef {
			if ch == '&' {
				c.inRef, c.name = true, c.name[:0]
			}
			continue
		}
		switch ch {
		case ';':
			c.inRef = false
			if v, ok := c.values[string(c.name)]; ok {
				c.total += len(v)
				if err := c.check(); err != nil {
					return i, err
				}
			} else {
				c.pending[string(c.name)]++
			}
		case '&':
			c.name = c.name[:0]
		case '<', '>', '"', '\'', ' ', '\t', '\r', '\n':
			c.inRef = false
		default:
			c.name = append(c.name, ch)
		}
	}
	return len(b), nil
}

// countingReader passes the bytes of r through an entityCounter.
type countingReader struct {
	r   io.Reader
	c   *entityCounter
	off bool
	err error
}

func (r *countingReader) Read(b []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	n, err := r.r.Read(b)
	if r.off {
		return n, err
	}
	ok, scanErr := r.c.scan(b[:n])
	if scanErr != nil {
		r.err = scanErr
		return ok, scanErr
	}
	return n, err
}

package cakehttp

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

// restoreMimeTypes puts the process-wide map back after a test changes
// it, as the PHP test restores the static property.
func restoreMimeTypes(t *testing.T) {
	t.Helper()
	mimeTypes.Lock()
	order := slices.Clone(mimeTypes.order)
	types := map[string][]string{}
	for k, v := range mimeTypes.types {
		types[k] = slices.Clone(v)
	}
	mimeTypes.Unlock()
	t.Cleanup(func() {
		mimeTypes.Lock()
		defer mimeTypes.Unlock()
		mimeTypes.order, mimeTypes.types = order, types
	})
}

// Ports: Http/MimeTypeTest::testModernImageMimeTypes
//
// Modern image formats must be served with their own types, or browsers
// refuse them.
func TestMimeModernImageTypes(t *testing.T) {
	for ext, want := range map[string]string{"jxl": "image/jxl", "webp": "image/webp", "avif": "image/avif", "avifs": "image/avif"} {
		if got := MimeTypes(ext); !slices.Equal(got, []string{want}) {
			t.Errorf("MimeTypes(%q) = %v, want [%s]", ext, got, want)
		}
		if got, _ := MimeType(ext); got != want {
			t.Errorf("MimeType(%q) = %q, want %q", ext, got, want)
		}
	}
	for mime, want := range map[string]string{"image/jxl": "jxl", "image/webp": "webp", "image/avif": "avif"} {
		if got, ok := MimeExtension(mime); !ok || got != want {
			t.Errorf("MimeExtension(%q) = %q, %v, want %q", mime, got, ok, want)
		}
	}
}

// Ports: Http/MimeTypeTest::testGetMimeTypes, Http/MimeTypeTest::testGetMimeTypesAll
//
// Content negotiation reads every type an extension accepts.
func TestMimeTypes(t *testing.T) {
	if got := MimeTypes("html"); !slices.Equal(got, []string{"text/html", "*/*"}) {
		t.Errorf("html: %v", got)
	}
	if got := MimeTypes("json"); !slices.Equal(got, []string{"application/json"}) {
		t.Errorf("json: %v", got)
	}
	if got := MimeTypes("unknown"); got != nil {
		t.Errorf("unknown: %v, want nil", got)
	}
	all := AllMimeTypes()
	if len(all) == 0 {
		t.Fatal("AllMimeTypes is empty")
	}
	// The copy is the caller's to change.
	all["html"][0] = "changed"
	if got, _ := MimeType("html"); got != "text/html" {
		t.Errorf("changing the copy changed the map: %q", got)
	}
}

// Ports: Http/MimeTypeTest::testGetMimeType
//
// The preferred type is the one a response is sent with.
func TestMimeType(t *testing.T) {
	if got, ok := MimeType("html"); !ok || got != "text/html" {
		t.Errorf("html: %q %v", got, ok)
	}
	if got, ok := MimeType("json"); !ok || got != "application/json" {
		t.Errorf("json: %q %v", got, ok)
	}
	if got, ok := MimeType("unknown"); ok || got != "" {
		t.Errorf("unknown: %q %v", got, ok)
	}
}

// Ports: Http/MimeTypeTest::testAddMimeTypes
//
// Applications teach the framework new types at start-up.
func TestMimeAddMimeTypes(t *testing.T) {
	restoreMimeTypes(t)
	AddMimeTypes("html", "foo/bar")
	if !slices.Contains(MimeTypes("html"), "foo/bar") {
		t.Errorf("html: %v", MimeTypes("html"))
	}
	AddMimeTypes("newext", "application/new", "text/new")
	if got := MimeTypes("newext"); !slices.Equal(got, []string{"application/new", "text/new"}) {
		t.Errorf("newext: %v", got)
	}
	if got, ok := MimeExtension("text/new"); !ok || got != "newext" {
		t.Errorf("MimeExtension(text/new) = %q %v", got, ok)
	}
}

// Ports: Http/MimeTypeTest::testSetMimeTypes
//
// Setting replaces what an extension maps to.
func TestMimeSetMimeTypes(t *testing.T) {
	restoreMimeTypes(t)
	SetMimeTypes("html", "application/xhtml+xml")
	if got := MimeTypes("html"); !slices.Equal(got, []string{"application/xhtml+xml"}) {
		t.Errorf("html: %v", got)
	}
	SetMimeTypes("newext", "application/new", "text/new")
	if got := MimeTypes("newext"); !slices.Equal(got, []string{"application/new", "text/new"}) {
		t.Errorf("newext: %v", got)
	}
}

// Ports: Http/MimeTypeTest::testGetExtension
//
// The reverse lookup takes the first extension in the map's order.
func TestMimeExtension(t *testing.T) {
	for mime, want := range map[string]string{"text/html": "html", "application/json": "json", "text/xml": "xml"} {
		if got, ok := MimeExtension(mime); !ok || got != want {
			t.Errorf("MimeExtension(%q) = %q %v, want %q", mime, got, ok, want)
		}
	}
	if got, ok := MimeExtension("unknown/mime"); ok || got != "" {
		t.Errorf("unknown: %q %v", got, ok)
	}
}

// Ports: Http/MimeTypeTest::testGetMimeTypeForFile
//
// A served file's type comes from its extension, and from its content when
// the extension is unknown. CakePHP asks libmagic, which calls the .ini
// file us-ascii; Go's content sniffing calls all plain text utf-8.
func TestMimeTypeForFile(t *testing.T) {
	fsys := os.DirFS("testdata")
	if got := MimeTypeForFile(fsys, "json_test.json", "application/octet-stream"); got != "application/json" {
		t.Errorf("json: %q", got)
	}
	if got := MimeTypeForFile(fsys, "no_section.ini", "application/octet-stream"); got != "text/plain; charset=utf-8" {
		t.Errorf("ini: %q", got)
	}
	if got := MimeTypeForFile(fsys, "missing.ini", "fallback/type"); got != "fallback/type" {
		t.Errorf("missing: %q", got)
	}
	// The extension is compared lower-cased.
	if got := MimeTypeForFile(fsys, "STYLE.CSS", "x/y"); got != "text/css" {
		t.Errorf("upper-case extension: %q", got)
	}
}

type closeRecorder struct {
	*strings.Reader
	closed bool
}

func (c *closeRecorder) Close() error { c.closed = true; return nil }

// A streamed body is written after the buffered one and closed, so a file
// is sent without being held in memory and without leaking its handle.
func TestResponseWriteToStream(t *testing.T) {
	stream := &closeRecorder{Reader: strings.NewReader("streamed")}
	resp := NewResponse().SetBodyStream(stream)
	if _, err := resp.WriteString("buffered "); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	n, err := resp.WriteTo(&out)
	if err != nil || out.String() != "buffered streamed" || n != int64(out.Len()) {
		t.Fatalf("got %q (%d), %v", out.String(), n, err)
	}
	if !stream.closed {
		t.Error("the stream was not closed")
	}
	// Replacing a stream closes it too.
	other := &closeRecorder{Reader: strings.NewReader("x")}
	NewResponse().SetBodyStream(other).SetBody("plain")
	if !other.closed {
		t.Error("a replaced stream was not closed")
	}
}

type failingWriter struct{}

var errWrite = errors.New("write failed")

func (failingWriter) Write([]byte) (int, error) { return 0, errWrite }

// A failed write is reported and still closes the stream.
func TestResponseWriteToError(t *testing.T) {
	stream := &closeRecorder{Reader: strings.NewReader("streamed")}
	_, err := NewResponse().SetBodyStream(stream).WriteTo(failingWriter{})
	if !errors.Is(err, errWrite) || !stream.closed {
		t.Fatalf("err %v, closed %v", err, stream.closed)
	}
}

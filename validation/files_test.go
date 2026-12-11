package validation

import (
	"bytes"
	"image"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"regexp"
	"testing"
)

func testUpload(t *testing.T, name, contentType string, contents []byte) *multipart.FileHeader {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", multipart.FileContentDisposition("upload", name))
	header.Set("Content-Type", contentType)
	part, err := w.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(contents); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	form, err := multipart.NewReader(&body, w.Boundary()).ReadForm(1024 * 1024)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := form.RemoveAll(); err != nil {
			t.Error(err)
		}
	})
	return form.File["upload"][0]
}

// The reference GIF is 201 bytes. Pad a GIF header to the same size for
// length and MIME tests without relying on the PHP checkout.
func gifData() []byte {
	data := make([]byte, 201)
	copy(data, "GIF89a")
	return data
}

// openGIF stands for the reference's path to cake.power.gif: a server-side
// file is opened by the caller and passed as an *os.File.
func openGIF(t *testing.T) *os.File {
	t.Helper()
	return openFixture(t, "cake.power.gif", gifData())
}

func gifUpload(t *testing.T) *multipart.FileHeader {
	t.Helper()
	header := testUpload(t, "cake.power.gif", "image/lies", gifData())
	header.Size = 1000
	return header
}

// Lists and nested upload fields use only their first file's client filename.
// Ports: Validation/ValidationTest::testExtension
func TestExtension(t *testing.T) {
	jpg := map[string]string{"name": "file.jpg"}
	gif := map[string]string{"name": "file.gif"}
	withPath := map[string]string{"name": "cats.gif", "tmp_name": "/var/private/secret-file"}
	for _, tc := range []struct {
		check      any
		extensions []string
		want       bool
	}{
		{"extension.jpeg", nil, true}, {"extension.JPEG", nil, true}, {"extension.gif", nil, true}, {"extension.GIF", nil, true},
		{"extension.png", nil, true}, {"extension.jpg", nil, true}, {"extension.JPG", nil, true},
		{"extension.jxl", nil, true}, {"extension.webp", nil, true}, {"extension.avif", nil, true}, {"extension.AVIF", nil, true},
		{"extension.avifs", nil, true}, {"extension.AVIFS", nil, true},
		{"extension.avif", []string{"jpg"}, false}, {"extension.avifs", []string{"jpg"}, false},
		{"noextension", nil, false}, {"extension.pdf", []string{"PDF"}, true}, {"extension.jpg", []string{"GIF"}, false},
		{[]string{"extension.JPG", "extension.gif", "extension.png"}, nil, true},
		{[]string{"extension.JPG", "extension.gif", "extension.png"}, []string{"gif"}, false},
		{[]any{jpg}, nil, true}, {[]any{jpg, jpg, jpg}, nil, true}, {[]any{jpg, gif}, []string{"gif"}, false},
		{[]any{gif, jpg}, []string{"gif"}, true}, {withPath, nil, true}, {[]any{withPath}, nil, true},
		{[]string{"noextension", "extension.JPG"}, nil, false}, {[]string{"extension.pdf", "extension.JPG"}, nil, false},
	} {
		if got := Extension(tc.check, tc.extensions...); got != tc.want {
			t.Errorf("Extension(%#v, %v) = %t, want %t", tc.check, tc.extensions, got, tc.want)
		}
	}
}

// A multipart upload exposes the original filename independently of its server path.
// Ports: Validation/ValidationTest::testExtensionPsr7
func TestExtensionUpload(t *testing.T) {
	for _, tc := range []struct {
		name, contentType string
		want              bool
	}{{"extension.jpeg", "image/jpeg", true}, {"no_php_extension", "text/plain", false}} {
		if got := Extension(testUpload(t, tc.name, tc.contentType, nil)); got != tc.want {
			t.Errorf("Extension(%s) = %t, want %t", tc.name, got, tc.want)
		}
	}
}

// Validation checks actual bytes and supports both byte counts and human-readable sizes.
// Ports: Validation/ValidationTest::testFileSize, Validation/ValidationTest::testFileSizePsr7
func TestFileSize(t *testing.T) {
	name, file := openGIF(t), gifUpload(t)
	for _, tc := range []struct {
		check any
		op    CompareOp
		size  any
		want  bool
	}{
		{name, CompareLess, 1024, true}, {name, CompareLess, "1KB", true}, {name, CompareGreaterOrEqual, 200, true},
		{name, CompareEqual, 201, true}, {name, CompareEqual, "201B", true}, {name, CompareGreater, 1024, false},
		{file, CompareEqual, 201, true}, {file, CompareLess, 1024, true}, {file, CompareGreater, 202, false}, {file, CompareGreater, 1000, false},
	} {
		if got := FileSize(tc.check, tc.op, tc.size); got != tc.want {
			t.Errorf("FileSize(%T, %s, %v) = %t, want %t", tc.check, tc.op, tc.size, got, tc.want)
		}
	}
}

// MIME restrictions inspect file contents even when the upload header claims another type.
// Ports: Validation/ValidationTest::testMimeType, Validation/ValidationTest::testMimeTypePsr7
func TestMimeType(t *testing.T) {
	name, file := openGIF(t), gifUpload(t)
	for _, tc := range []struct {
		check, types any
		want         bool
	}{
		{name, []string{"image/gif"}, true}, {name, regexp.MustCompile("image/.+"), true},
		{name, []string{"image/GIF"}, true}, {name, []string{"image/png"}, false},
		{map[string]any{"tmp_name": writeFixture(t, "cake.power.gif", gifData())}, []string{"image/png"}, false}, {[]any{}, []string{"image/png"}, false},
		{file, []string{"image/gif"}, true}, {file, []string{"image/png"}, false},
		{multipart.ErrMessageTooLarge, []string{"image/gif"}, false},
	} {
		got, err := MimeType(tc.check, tc.types)
		if got != tc.want || err != nil {
			t.Errorf("MimeType(%T, %v) = (%t, %v), want (%t, nil)", tc.check, tc.types, got, err, tc.want)
		}
	}
}

// A string in request data is never opened as a path: a form field naming a
// readable server file must fail every file rule without the file being read,
// or a client could probe the server's files through validation (SEC-01).
func TestFileRulesNeverOpenStrings(t *testing.T) {
	secret := writeFixture(t, "secret.gif", gifData())
	data := map[string]any{"photo": secret}
	v := NewValidator().
		Add("photo", "size", Rule{Func: func(value any, _ *Context) (bool, string) {
			return FileSize(value, CompareEqual, 201), ""
		}}).
		Add("photo", "mime", Rule{Func: func(value any, _ *Context) (bool, string) {
			ok, err := MimeType(value, []string{"image/gif"})
			if err != nil {
				return false, err.Error()
			}
			return ok, ""
		}}).
		Add("photo", "image", Rule{Func: func(value any, _ *Context) (bool, string) {
			return ImageWidth(value, CompareGreaterOrEqual, 0), ""
		}}).
		Add("photo", "upload", Rule{Func: func(value any, _ *Context) (bool, string) {
			ok, err := UploadedFile(value, UploadOptions{MaxSize: 1000, Types: []string{"image/gif"}})
			return ok && err == nil, ""
		}})
	errs := v.Validate(data, true)
	for _, rule := range []string{"size", "mime", "image", "upload"} {
		if _, failed := errs["photo"].Get(rule); !failed {
			t.Errorf("rule %s accepted the path %q from request data: %v", rule, secret, errs)
		}
	}
	// The same file opened by the server passes, so the failures above come
	// from refusing the string, not from the file.
	if f := openFixture(t, "own.gif", gifData()); !FileSize(f, CompareEqual, 201) {
		t.Error("FileSize(*os.File) failed on the file the server opened")
	}
}

// Optional uploads permit the missing-file condition while preserving other read errors.
// Ports: Validation/ValidationTest::testUploadError, Validation/ValidationTest::testUploadErrorPsr7
func TestUploadError(t *testing.T) {
	for _, tc := range []struct {
		err            error
		optional, want bool
	}{
		{nil, false, true}, {multipart.ErrMessageTooLarge, false, false}, {http.ErrMissingFile, false, false},
		{multipart.ErrMessageTooLarge, true, false}, {http.ErrBodyReadAfterClose, true, false},
		{os.ErrNotExist, true, false}, {io.ErrUnexpectedEOF, true, false}, {http.ErrMissingFile, true, true},
	} {
		if got := UploadError(tc.err, tc.optional); got != tc.want {
			t.Errorf("UploadError(%v, %t) = %t", tc.err, tc.optional, got)
		}
	}
}

// Real upload bytes must satisfy every configured size and MIME restriction.
// Ports: Validation/ValidationTest::testUploadedFile, Validation/ValidationTest::testUploadedFileFailure, Validation/ValidationTest::testUploadedFileNoFile
func TestUploadedFile(t *testing.T) {
	file := gifUpload(t)
	for _, tc := range []struct {
		check any
		opts  UploadOptions
		want  bool
	}{
		{"derp", UploadOptions{}, false}, {map[string]any{"name": "testing"}, UploadOptions{}, false},
		{http.ErrMissingFile, UploadOptions{Optional: true, MinSize: 500, Types: []string{"image/gif", "image/png"}}, true},
		{http.ErrMissingFile, UploadOptions{}, false},
		{file, UploadOptions{MinSize: 500}, false}, {file, UploadOptions{MinSize: 190}, true},
		{file, UploadOptions{MaxSize: 100}, false}, {file, UploadOptions{MaxSize: 202}, true},
		{file, UploadOptions{Types: []string{"text/plain"}}, false},
		{file, UploadOptions{Types: regexp.MustCompile("^text.*$")}, false},
		{file, UploadOptions{Types: regexp.MustCompile("^image.*$")}, true},
		{file, UploadOptions{Types: []string{"image/gif", "image/png"}}, true},
	} {
		got, err := UploadedFile(tc.check, tc.opts)
		if got != tc.want || err != nil {
			t.Errorf("UploadedFile(%T, %+v) = (%t, %v), want (%t, nil)", tc.check, tc.opts, got, err, tc.want)
		}
	}
}

// Omitting both size constraints is a rule-definition error even for an invalid upload.
// Ports: Validation/ValidationTest::testImageSizeInvalidArgumentException
func TestImageSizeRequiresDimension(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("ImageSize without dimensions did not panic")
		}
	}()
	ImageSize([]any{}, ImageDimensions{})
}

func jpegUpload(t *testing.T) *multipart.FileHeader {
	t.Helper()
	var data bytes.Buffer
	if err := jpeg.Encode(&data, image.NewGray(image.Rect(0, 0, 300, 300)), nil); err != nil {
		t.Fatal(err)
	}
	return testUpload(t, "test.jpg", "image/jpeg", data.Bytes())
}

// Both width and height restrictions must hold, including at the boundary.
// Ports: Validation/ValidationTest::testImageSize
func TestImageSize(t *testing.T) {
	file := jpegUpload(t)
	for _, tc := range []struct {
		width, height Dimension
		want          bool
	}{
		{Dimension{CompareGreater, 100}, Dimension{CompareGreater, 100}, true},
		{Dimension{CompareGreater, 100}, Dimension{CompareLess, 100}, false},
		{Dimension{CompareEqual, 100}, Dimension{CompareEqual, 300}, false},
		{Dimension{CompareGreaterOrEqual, 300}, Dimension{CompareGreaterOrEqual, 300}, true},
		{Dimension{CompareLessOrEqual, 300}, Dimension{CompareLessOrEqual, 300}, true},
		{Dimension{CompareLessOrEqual, 300}, Dimension{CompareGreaterOrEqual, 300}, true},
		{Dimension{CompareLessOrEqual, 299}, Dimension{CompareGreaterOrEqual, 300}, false},
	} {
		if got := ImageSize(file, ImageDimensions{&tc.width, &tc.height}); got != tc.want {
			t.Errorf("ImageSize(width=%v, height=%v) = %t", tc.width, tc.height, got)
		}
	}
}

// Single-dimension checks allow width and height policies to be applied independently.
// Ports: Validation/ValidationTest::testImageWidth, Validation/ValidationTest::testImageHeight
func TestImageWidthAndHeight(t *testing.T) {
	file := jpegUpload(t)
	for _, tc := range []struct {
		op     CompareOp
		pixels int
		want   bool
	}{
		{CompareGreater, 100, true}, {CompareLess, 2000, true}, {CompareEqual, 300, true},
		{CompareLess, 100, false}, {CompareGreater, 2000, false}, {CompareEqual, 3000, false},
	} {
		if got := ImageWidth(file, tc.op, tc.pixels); got != tc.want {
			t.Errorf("ImageWidth(%s, %d) = %t", tc.op, tc.pixels, got)
		}
		if got := ImageHeight(file, tc.op, tc.pixels); got != tc.want {
			t.Errorf("ImageHeight(%s, %d) = %t", tc.op, tc.pixels, got)
		}
	}
}

// MIME allowlists match the detected type regardless of capitalization. The
// reference case uses an Algol 68 source file that libmagic recognises by its
// keywords; gocake's detector does not (specs/deviations/Validation.tsv), so
// a detected SVG file carries the same assertions.
func TestMimeTypeCaseInsensitive(t *testing.T) {
	path := openFixture(t, "drawing.svg", []byte(svgFixture))
	for _, tc := range []struct {
		allowed string
		want    bool
	}{
		{"image/svg+xml", true}, {"image/SVG+xml", true}, {"IMAGE/SVG+XML", true}, {"image/png", false},
	} {
		if got, err := MimeType(path, []string{tc.allowed}); err != nil || got != tc.want {
			t.Errorf("MimeType(svg, %q) = %t, %v; want %t", tc.allowed, got, err, tc.want)
		}
	}
}

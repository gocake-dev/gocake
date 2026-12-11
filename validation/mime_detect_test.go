package validation

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

const svgFixture = `<?xml version="1.0" encoding="UTF-8"?>
<!-- drawn by hand -->
<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">
<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>
`

func writeFixture(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// openFixture writes a fixture and opens it, as a caller holding a server
// path does before handing the file to a rule.
func openFixture(t *testing.T, name string, data []byte) *os.File {
	t.Helper()
	f, err := os.Open(writeFixture(t, name, data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// zipFixture builds an archive whose entries are written in order; a
// "mimetype" entry is stored uncompressed as ODF and EPUB require.
func zipFixture(t *testing.T, entries ...[2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		method := zip.Deflate
		if e[0] == "mimetype" {
			method = zip.Store
		}
		f, err := w.CreateHeader(&zip.FileHeader{Name: e[0], Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// webpVP8X is a WebP file holding only an extended-format header, which is
// all a size check reads.
func webpVP8X(width, height int) []byte {
	chunk := make([]byte, 10)
	chunk[0] = 0x10 // alpha flag
	put24 := func(b []byte, v int) { b[0], b[1], b[2] = byte(v), byte(v>>8), byte(v>>16) }
	put24(chunk[4:], width-1)
	put24(chunk[7:], height-1)
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(4+8+len(chunk)))
	buf.WriteString("WEBPVP8X")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(chunk)))
	buf.Write(chunk)
	return buf.Bytes()
}

// Uploads of SVG drawings and office documents must be recognised by their
// contents, as libmagic does; the WHATWG table alone reports them as XML or
// zip, so an allowlist naming their real types would reject every one.
func TestMimeTypeDetectsBeyondSniffingTable(t *testing.T) {
	docx := zipFixture(t, [2]string{"[Content_Types].xml", "<Types/>"}, [2]string{"word/document.xml", "<w:document/>"})
	xlsx := zipFixture(t, [2]string{"[Content_Types].xml", "<Types/>"}, [2]string{"xl/workbook.xml", "<workbook/>"})
	pptx := zipFixture(t, [2]string{"[Content_Types].xml", "<Types/>"}, [2]string{"ppt/presentation.xml", "<p/>"})
	odt := zipFixture(t, [2]string{"mimetype", "application/vnd.oasis.opendocument.text"}, [2]string{"content.xml", "<x/>"})
	plainZip := zipFixture(t, [2]string{"readme.txt", "hello"})
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"drawing.svg", []byte(svgFixture), "image/svg+xml"},
		{"bare.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), "image/svg+xml"},
		{"feed.xml", []byte(`<?xml version="1.0"?><rss><svg/></rss>`), "text/xml"},
		{"notes.txt", []byte("svg is a format"), "text/plain"},
		{"image.webp", webpVP8X(40, 30), "image/webp"},
		{"report.docx", docx, "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"sheet.xlsx", xlsx, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
		{"slides.pptx", pptx, "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
		{"letter.odt", odt, "application/vnd.oasis.opendocument.text"},
		{"archive.zip", plainZip, "application/zip"},
	} {
		f := openFixture(t, tc.name, tc.data)
		if got, err := MimeType(f, []string{tc.want}); err != nil || !got {
			detected, _ := detectMIME(f)
			t.Errorf("%s: MimeType(%q) = %t, %v; detected %q", tc.name, tc.want, got, err, detected)
		}
	}
	// An upload is detected the same way as an opened file.
	upload := testUpload(t, "report.docx", "application/octet-stream", docx)
	if got, err := MimeType(upload, []string{"application/vnd.openxmlformats-officedocument.wordprocessingml.document"}); err != nil || !got {
		t.Errorf("docx upload = %t, %v", got, err)
	}
}

// Size limits on WebP uploads must apply like those on GIF, JPEG and PNG.
func TestImageSizeReadsWebP(t *testing.T) {
	path := openFixture(t, "image.webp", webpVP8X(400, 250))
	if !ImageSize(path, ImageDimensions{&Dimension{CompareEqual, 400}, &Dimension{CompareEqual, 250}}) {
		t.Error("WebP 400x250 not measured")
	}
	if !ImageWidth(path, CompareLessOrEqual, 400) || ImageWidth(path, CompareLess, 400) {
		t.Error("WebP width comparison wrong")
	}
	if !ImageHeight(path, CompareGreater, 249) || ImageHeight(path, CompareGreater, 250) {
		t.Error("WebP height comparison wrong")
	}
}

package validation

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
)

// svgSniffLimit bounds how much of an XML or text file is read looking for
// its root element: prologs (declaration, comments, doctype) fit easily.
const svgSniffLimit = 64 << 10

// zipMimetypeLimit bounds the ODF/EPUB "mimetype" entry that is read.
const zipMimetypeLimit = 256

// ooxmlParts maps the main part of an Office Open XML package to the
// media type libmagic reports for it.
var ooxmlParts = []struct{ part, mediaType string }{
	{"word/document.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
	{"xl/workbook.xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
	{"ppt/presentation.xml", "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
}

// detectMIME reports a file's media type from its contents. It starts from
// http.DetectContentType (the WHATWG sniffing table) and refines the two
// results that table leaves generic: XML or text whose root element is <svg>
// is image/svg+xml, and a zip archive that is an Office Open XML package, or
// an ODF/EPUB container with a stored "mimetype" entry, gets that type.
func detectMIME(f io.ReadSeeker) (string, error) {
	header := make([]byte, 512)
	n, err := io.ReadFull(f, header)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	detected, _, err := mime.ParseMediaType(http.DetectContentType(header[:n]))
	if err != nil {
		return "", err
	}
	switch detected {
	case "text/xml", "text/plain":
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
		if isSVG(io.LimitReader(f, svgSniffLimit)) {
			return "image/svg+xml", nil
		}
	case "application/zip":
		if ra, ok := f.(io.ReaderAt); ok {
			size, err := f.Seek(0, io.SeekEnd)
			if err != nil {
				return "", err
			}
			if t := zipContainerType(ra, size); t != "" {
				return t, nil
			}
		}
	}
	return detected, nil
}

// isSVG reports whether the first element of an XML document is svg.
func isSVG(r io.Reader) bool {
	dec := xml.NewDecoder(r)
	dec.Strict = false
	for {
		tok, err := dec.RawToken()
		if err != nil {
			return false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return strings.EqualFold(t.Name.Local, "svg")
		case xml.CharData:
			if len(bytes.TrimSpace(t)) != 0 {
				return false
			}
		}
	}
}

// zipContainerType names the document format a zip archive packages, or ""
// when it is a plain archive (or not readable as one).
func zipContainerType(ra io.ReaderAt, size int64) string {
	archive, err := zip.NewReader(ra, size)
	if err != nil {
		return ""
	}
	names := make(map[string]*zip.File, len(archive.File))
	for _, file := range archive.File {
		names[file.Name] = file
	}
	if _, ok := names["[Content_Types].xml"]; ok {
		for _, p := range ooxmlParts {
			if _, ok := names[p.part]; ok {
				return p.mediaType
			}
		}
	}
	// ODF and EPUB store their media type, uncompressed, as the first entry.
	if len(archive.File) != 0 && archive.File[0].Name == "mimetype" && archive.File[0].Method == zip.Store {
		rc, err := archive.File[0].Open()
		if err != nil {
			return ""
		}
		defer func() { _ = rc.Close() }()
		data, err := io.ReadAll(io.LimitReader(rc, zipMimetypeLimit))
		if err != nil {
			return ""
		}
		if t, _, err := mime.ParseMediaType(strings.TrimSpace(string(data))); err == nil && strings.HasPrefix(t, "application/") {
			return t
		}
	}
	return ""
}

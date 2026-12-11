package cakehttp

import (
	"io"
	"io/fs"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
)

// The MIME type map is CakePHP's MimeType class: file extensions (without
// the dot) to their MIME types, the preferred type first. It is
// process-wide, as CakePHP's static map is, and safe for concurrent use;
// AddMimeTypes and SetMimeTypes are meant for start-up.
var mimeTypes = struct {
	sync.RWMutex
	order []string // extensions in insertion order, for MimeExtension
	types map[string][]string
}{types: map[string][]string{}}

func init() {
	for _, e := range defaultMimeTypes {
		mimeTypes.order = append(mimeTypes.order, e.ext)
		mimeTypes.types[e.ext] = e.types
	}
}

// AllMimeTypes returns a copy of the whole map, MimeType::getMimeTypes()
// without an extension.
func AllMimeTypes() map[string][]string {
	mimeTypes.RLock()
	defer mimeTypes.RUnlock()
	all := maps.Clone(mimeTypes.types)
	for ext, types := range all {
		all[ext] = slices.Clone(types)
	}
	return all
}

// MimeTypes returns the MIME types of ext, preferred first, or nil when
// the extension is unknown.
func MimeTypes(ext string) []string {
	mimeTypes.RLock()
	defer mimeTypes.RUnlock()
	return slices.Clone(mimeTypes.types[ext])
}

// MimeType returns the preferred MIME type of ext, and false when the
// extension is unknown.
func MimeType(ext string) (string, bool) {
	mimeTypes.RLock()
	defer mimeTypes.RUnlock()
	if types := mimeTypes.types[ext]; len(types) > 0 {
		return types[0], true
	}
	return "", false
}

// AddMimeTypes appends types to those of ext, adding the extension when it
// is new.
func AddMimeTypes(ext string, types ...string) {
	mimeTypes.Lock()
	defer mimeTypes.Unlock()
	if _, ok := mimeTypes.types[ext]; !ok {
		mimeTypes.order = append(mimeTypes.order, ext)
	}
	mimeTypes.types[ext] = append(slices.Clone(mimeTypes.types[ext]), types...)
}

// SetMimeTypes replaces the MIME types of ext.
func SetMimeTypes(ext string, types ...string) {
	mimeTypes.Lock()
	defer mimeTypes.Unlock()
	if _, ok := mimeTypes.types[ext]; !ok {
		mimeTypes.order = append(mimeTypes.order, ext)
	}
	mimeTypes.types[ext] = slices.Clone(types)
}

// MimeExtension returns the first extension, in the map's order, that
// lists mimeType, and false when none does.
func MimeExtension(mimeType string) (string, bool) {
	mimeTypes.RLock()
	defer mimeTypes.RUnlock()
	for _, ext := range mimeTypes.order {
		if slices.Contains(mimeTypes.types[ext], mimeType) {
			return ext, true
		}
	}
	return "", false
}

// MimeTypeForFile returns the MIME type of the file name in fsys: the
// preferred type of its (lower-cased) extension, or else the type sniffed
// from its first 512 bytes. CakePHP asks libmagic there; Go sniffs with
// the WHATWG algorithm of http.DetectContentType, so plain text is
// "text/plain; charset=utf-8". When the file cannot be read, def is
// returned.
func MimeTypeForFile(fsys fs.FS, name, def string) string {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if t, ok := MimeType(ext); ok {
		return t
	}
	f, err := fsys.Open(name)
	if err != nil {
		return def
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF { //nolint:errorlint // io.ReadFull returns these sentinels unwrapped
		return def
	}
	return http.DetectContentType(head[:n])
}

// defaultMimeTypes is CakePHP's map, in its order.
var defaultMimeTypes = []struct {
	ext   string
	types []string
}{
	{"html", []string{"text/html", "*/*"}},
	{"json", []string{"application/json"}},
	{"xml", []string{"application/xml", "text/xml"}},
	{"xhtml", []string{"application/xhtml+xml", "application/xhtml", "text/xhtml"}},
	{"webp", []string{"image/webp"}},
	{"rss", []string{"application/rss+xml"}},
	{"ai", []string{"application/postscript"}},
	{"bcpio", []string{"application/x-bcpio"}},
	{"bin", []string{"application/octet-stream"}},
	{"ccad", []string{"application/clariscad"}},
	{"cdf", []string{"application/x-netcdf"}},
	{"class", []string{"application/octet-stream"}},
	{"cpio", []string{"application/x-cpio"}},
	{"cpt", []string{"application/mac-compactpro"}},
	{"csh", []string{"application/x-csh"}},
	{"csv", []string{"text/csv", "application/vnd.ms-excel"}},
	{"dcr", []string{"application/x-director"}},
	{"dir", []string{"application/x-director"}},
	{"dms", []string{"application/octet-stream"}},
	{"doc", []string{"application/msword"}},
	{"docx", []string{"application/vnd.openxmlformats-officedocument.wordprocessingml.document"}},
	{"drw", []string{"application/drafting"}},
	{"dvi", []string{"application/x-dvi"}},
	{"dwg", []string{"application/acad"}},
	{"dxf", []string{"application/dxf"}},
	{"dxr", []string{"application/x-director"}},
	{"eot", []string{"application/vnd.ms-fontobject"}},
	{"eps", []string{"application/postscript"}},
	{"exe", []string{"application/octet-stream"}},
	{"ez", []string{"application/andrew-inset"}},
	{"flv", []string{"video/x-flv"}},
	{"gtar", []string{"application/x-gtar"}},
	{"gz", []string{"application/x-gzip"}},
	{"bz2", []string{"application/x-bzip"}},
	{"7z", []string{"application/x-7z-compressed"}},
	{"hal", []string{"application/hal+xml", "application/vnd.hal+xml"}},
	{"haljson", []string{"application/hal+json", "application/vnd.hal+json"}},
	{"halxml", []string{"application/hal+xml", "application/vnd.hal+xml"}},
	{"hdf", []string{"application/x-hdf"}},
	{"hqx", []string{"application/mac-binhex40"}},
	{"ico", []string{"image/x-icon"}},
	{"ips", []string{"application/x-ipscript"}},
	{"ipx", []string{"application/x-ipix"}},
	{"js", []string{"application/javascript"}},
	{"cjs", []string{"application/javascript"}},
	{"mjs", []string{"application/javascript"}},
	{"jsonapi", []string{"application/vnd.api+json"}},
	{"latex", []string{"application/x-latex"}},
	{"jsonld", []string{"application/ld+json"}},
	{"kml", []string{"application/vnd.google-earth.kml+xml"}},
	{"kmz", []string{"application/vnd.google-earth.kmz"}},
	{"lha", []string{"application/octet-stream"}},
	{"lsp", []string{"application/x-lisp"}},
	{"lzh", []string{"application/octet-stream"}},
	{"man", []string{"application/x-troff-man"}},
	{"me", []string{"application/x-troff-me"}},
	{"mif", []string{"application/vnd.mif"}},
	{"ms", []string{"application/x-troff-ms"}},
	{"nc", []string{"application/x-netcdf"}},
	{"oda", []string{"application/oda"}},
	{"otf", []string{"font/otf"}},
	{"pdf", []string{"application/pdf"}},
	{"pgn", []string{"application/x-chess-pgn"}},
	{"pot", []string{"application/vnd.ms-powerpoint"}},
	{"pps", []string{"application/vnd.ms-powerpoint"}},
	{"ppt", []string{"application/vnd.ms-powerpoint"}},
	{"pptx", []string{"application/vnd.openxmlformats-officedocument.presentationml.presentation"}},
	{"ppz", []string{"application/vnd.ms-powerpoint"}},
	{"pre", []string{"application/x-freelance"}},
	{"prt", []string{"application/pro_eng"}},
	{"ps", []string{"application/postscript"}},
	{"roff", []string{"application/x-troff"}},
	{"scm", []string{"application/x-lotusscreencam"}},
	{"set", []string{"application/set"}},
	{"sh", []string{"application/x-sh"}},
	{"shar", []string{"application/x-shar"}},
	{"sit", []string{"application/x-stuffit"}},
	{"skd", []string{"application/x-koan"}},
	{"skm", []string{"application/x-koan"}},
	{"skp", []string{"application/x-koan"}},
	{"skt", []string{"application/x-koan"}},
	{"smi", []string{"application/smil"}},
	{"smil", []string{"application/smil"}},
	{"sol", []string{"application/solids"}},
	{"spl", []string{"application/x-futuresplash"}},
	{"src", []string{"application/x-wais-source"}},
	{"step", []string{"application/STEP"}},
	{"stl", []string{"application/SLA"}},
	{"stp", []string{"application/STEP"}},
	{"sv4cpio", []string{"application/x-sv4cpio"}},
	{"sv4crc", []string{"application/x-sv4crc"}},
	{"svg", []string{"image/svg+xml"}},
	{"svgz", []string{"image/svg+xml"}},
	{"swf", []string{"application/x-shockwave-flash"}},
	{"t", []string{"application/x-troff"}},
	{"tar", []string{"application/x-tar"}},
	{"tcl", []string{"application/x-tcl"}},
	{"tex", []string{"application/x-tex"}},
	{"texi", []string{"application/x-texinfo"}},
	{"texinfo", []string{"application/x-texinfo"}},
	{"tr", []string{"application/x-troff"}},
	{"tsp", []string{"application/dsptype"}},
	{"ttc", []string{"font/ttf"}},
	{"ttf", []string{"font/ttf"}},
	{"unv", []string{"application/i-deas"}},
	{"ustar", []string{"application/x-ustar"}},
	{"vcd", []string{"application/x-cdlink"}},
	{"vda", []string{"application/vda"}},
	{"xlc", []string{"application/vnd.ms-excel"}},
	{"xll", []string{"application/vnd.ms-excel"}},
	{"xlm", []string{"application/vnd.ms-excel"}},
	{"xls", []string{"application/vnd.ms-excel"}},
	{"xlsx", []string{"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"}},
	{"xlsm", []string{"application/vnd.ms-excel.sheet.macroEnabled.12"}},
	{"xlw", []string{"application/vnd.ms-excel"}},
	{"zip", []string{"application/zip"}},
	{"aif", []string{"audio/x-aiff"}},
	{"aifc", []string{"audio/x-aiff"}},
	{"aiff", []string{"audio/x-aiff"}},
	{"au", []string{"audio/basic"}},
	{"kar", []string{"audio/midi"}},
	{"mid", []string{"audio/midi"}},
	{"midi", []string{"audio/midi"}},
	{"mp2", []string{"audio/mpeg"}},
	{"mp3", []string{"audio/mpeg"}},
	{"mpga", []string{"audio/mpeg"}},
	{"ogg", []string{"audio/ogg"}},
	{"oga", []string{"audio/ogg"}},
	{"spx", []string{"audio/ogg"}},
	{"ra", []string{"audio/x-realaudio"}},
	{"ram", []string{"audio/x-pn-realaudio"}},
	{"rm", []string{"audio/x-pn-realaudio"}},
	{"rpm", []string{"audio/x-pn-realaudio-plugin"}},
	{"snd", []string{"audio/basic"}},
	{"tsi", []string{"audio/TSP-audio"}},
	{"wav", []string{"audio/x-wav"}},
	{"aac", []string{"audio/aac"}},
	{"asc", []string{"text/plain"}},
	{"c", []string{"text/plain"}},
	{"cc", []string{"text/plain"}},
	{"css", []string{"text/css"}},
	{"etx", []string{"text/x-setext"}},
	{"f", []string{"text/plain"}},
	{"f90", []string{"text/plain"}},
	{"h", []string{"text/plain"}},
	{"hh", []string{"text/plain"}},
	{"htm", []string{"text/html", "*/*"}},
	{"ics", []string{"text/calendar"}},
	{"m", []string{"text/plain"}},
	{"rtf", []string{"text/rtf"}},
	{"rtx", []string{"text/richtext"}},
	{"sgm", []string{"text/sgml"}},
	{"sgml", []string{"text/sgml"}},
	{"tsv", []string{"text/tab-separated-values"}},
	{"tpl", []string{"text/template"}},
	{"txt", []string{"text/plain"}},
	{"text", []string{"text/plain"}},
	{"avi", []string{"video/x-msvideo"}},
	{"fli", []string{"video/x-fli"}},
	{"mov", []string{"video/quicktime"}},
	{"movie", []string{"video/x-sgi-movie"}},
	{"mpe", []string{"video/mpeg"}},
	{"mpeg", []string{"video/mpeg"}},
	{"mpg", []string{"video/mpeg"}},
	{"qt", []string{"video/quicktime"}},
	{"viv", []string{"video/vnd.vivo"}},
	{"vivo", []string{"video/vnd.vivo"}},
	{"ogv", []string{"video/ogg"}},
	{"webm", []string{"video/webm"}},
	{"mp4", []string{"video/mp4"}},
	{"m4v", []string{"video/mp4"}},
	{"f4v", []string{"video/mp4"}},
	{"f4p", []string{"video/mp4"}},
	{"m4a", []string{"audio/mp4"}},
	{"f4a", []string{"audio/mp4"}},
	{"f4b", []string{"audio/mp4"}},
	{"gif", []string{"image/gif"}},
	{"ief", []string{"image/ief"}},
	{"jpg", []string{"image/jpeg"}},
	{"jpeg", []string{"image/jpeg"}},
	{"jpe", []string{"image/jpeg"}},
	{"jxl", []string{"image/jxl"}},
	{"avif", []string{"image/avif"}},
	{"avifs", []string{"image/avif"}},
	{"pbm", []string{"image/x-portable-bitmap"}},
	{"pgm", []string{"image/x-portable-graymap"}},
	{"png", []string{"image/png"}},
	{"pnm", []string{"image/x-portable-anymap"}},
	{"ppm", []string{"image/x-portable-pixmap"}},
	{"ras", []string{"image/cmu-raster"}},
	{"rgb", []string{"image/x-rgb"}},
	{"tif", []string{"image/tiff"}},
	{"tiff", []string{"image/tiff"}},
	{"xbm", []string{"image/x-xbitmap"}},
	{"xpm", []string{"image/x-xpixmap"}},
	{"xwd", []string{"image/x-xwindowdump"}},
	{"psd", []string{"application/photoshop", "application/psd", "image/psd", "image/x-photoshop", "image/photoshop", "zz-application/zz-winassoc-psd"}},
	{"ice", []string{"x-conference/x-cooltalk"}},
	{"iges", []string{"model/iges"}},
	{"igs", []string{"model/iges"}},
	{"mesh", []string{"model/mesh"}},
	{"msh", []string{"model/mesh"}},
	{"silo", []string{"model/mesh"}},
	{"vrml", []string{"model/vrml"}},
	{"wrl", []string{"model/vrml"}},
	{"mime", []string{"www/mime"}},
	{"pdb", []string{"chemical/x-pdb"}},
	{"xyz", []string{"chemical/x-pdb"}},
	{"javascript", []string{"application/javascript"}},
	{"form", []string{"application/x-www-form-urlencoded"}},
	{"file", []string{"multipart/form-data"}},
	{"xhtml-mobile", []string{"application/vnd.wap.xhtml+xml"}},
	{"atom", []string{"application/atom+xml"}},
	{"amf", []string{"application/x-amf"}},
	{"wap", []string{"text/vnd.wap.wml", "text/vnd.wap.wmlscript", "image/vnd.wap.wbmp"}},
	{"wml", []string{"text/vnd.wap.wml"}},
	{"wmlscript", []string{"text/vnd.wap.wmlscript"}},
	{"wbmp", []string{"image/vnd.wap.wbmp"}},
	{"woff", []string{"application/x-font-woff"}},
	{"appcache", []string{"text/cache-manifest"}},
	{"manifest", []string{"text/cache-manifest"}},
	{"htc", []string{"text/x-component"}},
	{"rdf", []string{"application/xml"}},
	{"crx", []string{"application/x-chrome-extension"}},
	{"oex", []string{"application/x-opera-extension"}},
	{"xpi", []string{"application/x-xpinstall"}},
	{"safariextz", []string{"application/octet-stream"}},
	{"webapp", []string{"application/x-web-app-manifest+json"}},
	{"vcf", []string{"text/x-vcard"}},
	{"vtt", []string{"text/vtt"}},
	{"mkv", []string{"video/x-matroska"}},
	{"pkpass", []string{"application/vnd.apple.pkpass"}},
	{"ajax", []string{"text/html"}},
	{"bmp", []string{"image/bmp"}},
}

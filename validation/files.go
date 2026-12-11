package validation

import (
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/utility"
	_ "golang.org/x/image/webp" // ImageSize reads WebP headers
)

// Extension checks a filename, a multipart upload's client filename, or the
// first entry of an ordered list. Defaults to CakePHP's image extensions.
func Extension(check any, extensions ...string) bool {
	if extensions == nil {
		extensions = []string{"gif", "jpeg", "png", "jpg", "jxl", "webp", "avif", "avifs"}
	}
	var name string
	switch f := check.(type) {
	case string:
		name = f
	case *multipart.FileHeader:
		if f == nil {
			return false
		}
		name = f.Filename
	case map[string]any:
		name, _ = f["name"].(string)
	case map[string]string:
		name = f["name"]
	default:
		v := reflect.ValueOf(check)
		if v.IsValid() && (v.Kind() == reflect.Array || v.Kind() == reflect.Slice) && v.Len() != 0 {
			return Extension(v.Index(0).Interface(), extensions...)
		}
	}
	if name == "" || name == "0" {
		return false
	}
	ext := strings.TrimPrefix(filepath.Ext(name), ".")
	return slices.ContainsFunc(extensions, func(candidate string) bool { return strings.EqualFold(candidate, ext) })
}

// openValidationFile accepts a multipart upload or an io.ReadSeeker the
// caller opened. A string is never a path: request data carries strings, and
// a rule that opened them would read any file the server can (SEC-01). The
// returned release closes what openValidationFile opened and leaves a
// caller's reader open; an unreadable upload is an upload failure (nil file).
func openValidationFile(check any) (io.ReadSeeker, func(), error) {
	switch f := check.(type) {
	case *multipart.FileHeader:
		if f != nil {
			file, err := f.Open()
			if err == nil {
				return file, func() { _ = file.Close() }, nil
			}
		}
	case io.ReadSeeker:
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, nil, err
		}
		return f, func() {}, nil
	}
	return nil, nil, nil
}

// FileSize compares the actual length of a file against bytes or a
// human-readable limit such as "1KB". check is a *multipart.FileHeader or an
// io.ReadSeeker such as an *os.File the caller opened; any other value,
// including a string, fails. An invalid size expression is a rule error.
func FileSize(check any, op CompareOp, size any) bool {
	f, release, err := openValidationFile(check)
	if err != nil || f == nil {
		return false
	}
	defer release()
	if s, ok := size.(string); ok {
		b, err := utility.ParseFileSize(s)
		if err != nil {
			panic(err)
		}
		size = b
	}
	end, err := f.Seek(0, io.SeekEnd)
	return err == nil && Comparison(end, op, size)
}

// MimeType checks a file's contents against an allowlist or a *regexp.Regexp.
// check is a *multipart.FileHeader or an io.ReadSeeker the caller opened;
// any other value, including a string, fails without opening anything.
// Read failures return errors. Upload failures return false.
func MimeType(check any, types any) (bool, error) {
	f, release, err := openValidationFile(check)
	if err != nil || f == nil {
		return false, err
	}
	defer release()
	detected, err := detectMIME(f)
	if err != nil {
		return false, err
	}
	return mimeMatches(detected, types), nil
}

func mimeMatches(detected string, types any) bool {
	switch t := types.(type) {
	case []string:
		return slices.ContainsFunc(t, func(want string) bool { return strings.EqualFold(want, detected) })
	case *regexp.Regexp:
		return t != nil && t.MatchString(detected)
	}
	return false
}

// UploadError checks the error from a multipart file lookup. With allowNoFile,
// a missing multipart file also passes.
func UploadError(err error, allowNoFile ...bool) bool {
	return err == nil || len(allowNoFile) != 0 && allowNoFile[0] && errors.Is(err, http.ErrMissingFile)
}

// UploadOptions specify inclusive size bounds and an allowed MIME list or pattern.
// A nil bound or Types value disables the corresponding check.
type UploadOptions struct {
	MinSize  any
	MaxSize  any
	Types    any
	Optional bool
}

// UploadedFile checks a parsed *multipart.FileHeader or the error returned by
// http.Request.FormFile. An optional missing file bypasses all other checks.
func UploadedFile(check any, options UploadOptions) (bool, error) {
	if err, ok := check.(error); ok {
		return UploadError(err, options.Optional), nil
	}
	file, ok := check.(*multipart.FileHeader)
	if !ok || file == nil {
		return false, nil
	}
	if options.MinSize != nil && !FileSize(file, CompareGreaterOrEqual, options.MinSize) ||
		options.MaxSize != nil && !FileSize(file, CompareLessOrEqual, options.MaxSize) {
		return false, nil
	}
	if options.Types != nil {
		return MimeType(file, options.Types)
	}
	return true, nil
}

// Dimension is a comparison applied to an image's width or height in pixels.
type Dimension struct {
	Op     CompareOp
	Pixels int
}

// ImageDimensions specifies the dimensions to check. At least one is required.
type ImageDimensions struct {
	Width, Height *Dimension
}

// ImageSize validates the width and/or height from an image's header. check
// is a *multipart.FileHeader or an io.ReadSeeker the caller opened. GIF,
// JPEG, PNG and WebP are supported by default; image.RegisterFormat adds decoders.
func ImageSize(check any, dims ImageDimensions) bool {
	if dims.Height == nil && dims.Width == nil {
		panic("validation: missing width and/or height in image size parameters")
	}
	f, release, err := openValidationFile(check)
	if f == nil || err != nil {
		return false
	}
	defer release()
	config, _, err := image.DecodeConfig(f)
	if err != nil {
		return false
	}
	return (dims.Width == nil || Comparison(config.Width, dims.Width.Op, dims.Width.Pixels)) &&
		(dims.Height == nil || Comparison(config.Height, dims.Height.Op, dims.Height.Pixels))
}

// ImageWidth checks one width constraint against the actual image.
func ImageWidth(check any, op CompareOp, pixels int) bool {
	return ImageSize(check, ImageDimensions{Width: &Dimension{op, pixels}})
}

// ImageHeight checks one height constraint against the actual image.
func ImageHeight(check any, op CompareOp, pixels int) bool {
	return ImageSize(check, ImageDimensions{Height: &Dimension{op, pixels}})
}

// validateUploadOptions refuses invalid rule configuration at construction time.
func validateUploadOptions(options UploadOptions) {
	for _, size := range []any{options.MinSize, options.MaxSize} {
		if size == nil {
			continue
		}
		if text, ok := size.(string); ok {
			if _, err := utility.ParseFileSize(text); err != nil {
				panic(err)
			}
			continue
		}
		if !Numeric(size) {
			panic("validation: upload size must be numeric or a file size string")
		}
	}
	switch types := options.Types.(type) {
	case nil, []string:
	case *regexp.Regexp:
		if types == nil {
			panic("validation: nil upload MIME pattern")
		}
	default:
		panic("validation: upload types must be []string or *regexp.Regexp")
	}
}

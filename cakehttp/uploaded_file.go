package cakehttp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
)

// PHP upload error codes mirrored by UploadedFile (PSR-7 UploadedFileInterface).
const (
	UploadErrOK        = 0
	UploadErrIniSize   = 1
	UploadErrFormSize  = 2
	UploadErrPartial   = 3
	UploadErrNoFile    = 4
	UploadErrNoTmpDir  = 6
	UploadErrCantWrite = 7
	UploadErrExtension = 8
)

// ErrInvalidUploadedFile is returned when uploaded file specs or values are invalid.
var ErrInvalidUploadedFile = errors.New("invalid value in files specification")

// UploadedFile represents an uploaded file (PSR-7 UploadedFileInterface).
type UploadedFile struct {
	stream          *Stream
	filePath        string
	size            int64
	hasSize         bool
	errCode         int
	clientFilename  string
	clientMediaType string
	moved           bool
}

// NewUploadedFile creates an UploadedFile backed by stream.
func NewUploadedFile(stream *Stream, size int64, errCode int, clientFilename, clientMediaType string) *UploadedFile {
	uf := &UploadedFile{
		stream:          stream,
		size:            size,
		hasSize:         size >= 0,
		errCode:         errCode,
		clientFilename:  clientFilename,
		clientMediaType: clientMediaType,
	}
	return uf
}

// NewUploadedFileFromPath creates an UploadedFile backed by a file path.
func NewUploadedFileFromPath(filePath string, size int64, errCode int, clientFilename, clientMediaType string) *UploadedFile {
	return &UploadedFile{
		filePath:        filePath,
		size:            size,
		hasSize:         size >= 0,
		errCode:         errCode,
		clientFilename:  clientFilename,
		clientMediaType: clientMediaType,
	}
}

// Stream returns the file's Stream.
func (u *UploadedFile) Stream() (*Stream, error) {
	if u.moved {
		return nil, errors.New("cannot retrieve stream after it has already been moved")
	}
	if u.errCode != UploadErrOK {
		return nil, fmt.Errorf("cannot retrieve stream due to upload error (%d)", u.errCode)
	}
	if u.stream != nil {
		return u.stream, nil
	}
	if u.filePath != "" {
		return NewStreamFromFile(u.filePath)
	}
	return NewStream(""), nil
}

// Size returns the file size in bytes (or -1 if unknown).
func (u *UploadedFile) Size() int64 {
	if u.hasSize {
		return u.size
	}
	if u.stream != nil {
		return int64(len(u.stream.buf))
	}
	return -1
}

// Error returns the upload error status code (UploadErrOK == 0).
func (u *UploadedFile) Error() int { return u.errCode }

// ClientFilename returns the filename sent by the client.
func (u *UploadedFile) ClientFilename() string { return u.clientFilename }

// ClientMediaType returns the media type sent by the client.
func (u *UploadedFile) ClientMediaType() string { return u.clientMediaType }

// FilePath returns the backing temporary path if constructed from a path.
func (u *UploadedFile) FilePath() string { return u.filePath }

// MoveTo writes the uploaded file to targetPath.
func (u *UploadedFile) MoveTo(targetPath string) error {
	if u.moved {
		return errors.New("uploaded file has already been moved")
	}
	if u.errCode != UploadErrOK {
		return fmt.Errorf("cannot move file due to upload error (%d)", u.errCode)
	}
	if targetPath == "" {
		return errors.New("invalid path provided for move operation")
	}
	s, err := u.Stream()
	if err != nil {
		return err
	}
	data, err := io.ReadAll(bytes.NewReader(s.Bytes()))
	if err != nil {
		return err
	}
	if err := os.WriteFile(targetPath, data, 0o600); err != nil {
		return err
	}
	u.moved = true
	return nil
}

// NormalizeUploadedFiles normalizes a PHP-style $_FILES map (flat or nested)
// into a nested map whose leaves are *UploadedFile instances, porting
// Laminas\Diactoros\normalizeUploadedFiles used by ServerRequestFactory.
func NormalizeUploadedFiles(files map[string]any) (map[string]any, error) {
	if len(files) == 0 {
		return map[string]any{}, nil
	}
	out := make(map[string]any, len(files))
	for key, value := range files {
		norm, err := normalizeUploadedFileValue(value)
		if err != nil {
			return nil, err
		}
		out[key] = norm
	}
	return out, nil
}

func normalizeUploadedFileValue(value any) (any, error) {
	switch v := value.(type) {
	case *UploadedFile:
		return v, nil
	case map[string]any:
		if _, hasTmp := v["tmp_name"]; hasTmp {
			return createUploadedFileFromSpec(v)
		}
		out := make(map[string]any, len(v))
		for k, sub := range v {
			n, err := normalizeUploadedFileValue(sub)
			if err != nil {
				return nil, err
			}
			out[k] = n
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, sub := range v {
			n, err := normalizeUploadedFileValue(sub)
			if err != nil {
				return nil, err
			}
			out[i] = n
		}
		return out, nil
	default:
		return nil, ErrInvalidUploadedFile
	}
}

func createUploadedFileFromSpec(spec map[string]any) (any, error) {
	tmp := spec["tmp_name"]
	switch tmp.(type) {
	case map[string]any, []any:
		return normalizeNestedFileSpec(spec)
	}
	tmpPath, _ := tmp.(string)
	size := toInt64(spec["size"])
	errCode := int(toInt64(spec["error"]))
	name, _ := spec["name"].(string)
	mediaType, _ := spec["type"].(string)
	return NewUploadedFileFromPath(tmpPath, size, errCode, name, mediaType), nil
}

func normalizeNestedFileSpec(spec map[string]any) (any, error) {
	switch tmp := spec["tmp_name"].(type) {
	case map[string]any:
		out := make(map[string]any, len(tmp))
		for k := range tmp {
			sub := map[string]any{
				"tmp_name": lookupNested(spec["tmp_name"], k),
				"size":     lookupNested(spec["size"], k),
				"error":    lookupNested(spec["error"], k),
				"name":     lookupNested(spec["name"], k),
				"type":     lookupNested(spec["type"], k),
			}
			v, err := createUploadedFileFromSpec(sub)
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
		return out, nil
	case []any:
		out := make([]any, len(tmp))
		for i := range tmp {
			key := strconv.Itoa(i)
			sub := map[string]any{
				"tmp_name": lookupNestedIdx(spec["tmp_name"], i, key),
				"size":     lookupNestedIdx(spec["size"], i, key),
				"error":    lookupNestedIdx(spec["error"], i, key),
				"name":     lookupNestedIdx(spec["name"], i, key),
				"type":     lookupNestedIdx(spec["type"], i, key),
			}
			v, err := createUploadedFileFromSpec(sub)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	default:
		return nil, ErrInvalidUploadedFile
	}
}

func lookupNested(v any, key string) any {
	if m, ok := v.(map[string]any); ok {
		return m[key]
	}
	return nil
}

func lookupNestedIdx(v any, idx int, key string) any {
	switch x := v.(type) {
	case []any:
		if idx >= 0 && idx < len(x) {
			return x[idx]
		}
	case map[string]any:
		return x[key]
	}
	return nil
}

func toInt64(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	case string:
		i, _ := strconv.ParseInt(n, 10, 64)
		return i
	default:
		return 0
	}
}

func validateUploadedFilesMap(files map[string]any, prefix string) error {
	for k, v := range files {
		if err := validateUploadedFileEntry(v, prefix, k); err != nil {
			return err
		}
	}
	return nil
}

func validateUploadedFileEntry(v any, prefix, key string) error {
	switch x := v.(type) {
	case *UploadedFile:
		if x == nil {
			return fmt.Errorf("%w: invalid file at `%s%s`", ErrInvalidUploadedFile, prefix, key)
		}
		return nil
	case map[string]any:
		return validateUploadedFilesMap(x, prefix+key+".")
	case []any:
		for i, item := range x {
			if err := validateUploadedFileEntry(item, prefix+key+".", strconv.Itoa(i)); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("%w: invalid file at `%s%s`", ErrInvalidUploadedFile, prefix, key)
	}
}

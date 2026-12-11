package cakelog

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FileOptions controls file naming, rotation, permissions and formatting.
type FileOptions struct {
	Path       string      // Directory, defaulting to the system temporary directory.
	File       string      // Optional filename shared by all levels; .log is appended if absent.
	Size       int64       // Rotation threshold in bytes; zero defaults to 10 MiB and negative disables rotation.
	Rotate     *int        // Archives to keep; nil defaults to ten and zero removes all archives.
	Mask       fs.FileMode // Exact permissions for new log files; zero uses the process umask.
	DirMask    fs.FileMode // Permissions for new directories, subject to the process umask.
	DateFormat string      // Go time layout for the default formatter.
	Formatter  Formatter   // Overrides the default formatter.
}

// FileLog appends formatted records to files and rotates them before the next write.
type FileLog struct {
	path, file    string
	size          int64
	rotate        int
	mask, dirMask fs.FileMode
	formatter     Formatter
}

// NewFileLog validates options; directories and files are created on the first write.
func NewFileLog(o FileOptions) (*FileLog, error) {
	if o.Path == "" {
		o.Path = os.TempDir()
	}
	path, err := filepath.Abs(o.Path)
	if err != nil {
		return nil, err
	}
	if o.File != "" {
		if filepath.Base(o.File) != o.File || o.File == "." || o.File == ".." {
			return nil, fmt.Errorf("invalid log filename %q", o.File)
		}
		if !strings.HasSuffix(o.File, ".log") {
			o.File += ".log"
		}
	}
	if o.Size == 0 {
		o.Size = 10 << 20
	}
	rotate := 10
	if o.Rotate != nil {
		rotate = *o.Rotate
	}
	if rotate < 0 {
		return nil, fmt.Errorf("negative archive count %d", rotate)
	}
	if o.DirMask == 0 {
		o.DirMask = 0777
	}
	if o.Formatter == nil {
		o.Formatter = DefaultFormatter{DateFormat: o.DateFormat}
	}
	return &FileLog{path: path, file: o.File, size: o.Size, rotate: rotate, mask: o.Mask, dirMask: o.DirMask, formatter: o.Formatter}, nil
}

// Enabled accepts every severity; configuration on the facade can narrow it.
func (*FileLog) Enabled(context.Context, slog.Level) bool { return true }

func (f *FileLog) filename(level slog.Level) string {
	name := f.file
	if name == "" {
		switch level {
		case LevelError, LevelWarning:
			name = "error.log"
		case LevelNotice, LevelInfo, LevelDebug:
			name = "debug.log"
		default:
			name = LevelName(level) + ".log"
		}
	}
	return filepath.Join(f.path, name)
}

// A bounded set of locks synchronizes two engines targeting the same file.
var fileLocks [64]sync.Mutex
var fileHashSeed = maphash.MakeSeed()

// Handle formats and appends one line, reporting rotation, permission and write errors.
func (f *FileLog) Handle(ctx context.Context, r slog.Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	msg, err := formatRecord(ctx, f.formatter, r)
	if err != nil {
		return err
	}
	path := f.filename(r.Level)
	lock := &fileLocks[maphash.String(fileHashSeed, path)%uint64(len(fileLocks))]
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(f.path, f.dirMask); err != nil {
		return err
	}
	if f.size > 0 {
		if err := f.rotateFile(path); err != nil {
			return err
		}
	}
	file, err := f.open(path)
	if err != nil {
		return err
	}
	_, err = file.WriteString(msg + "\n")
	return errors.Join(err, file.Close())
}

func (f *FileLog) open(path string) (*os.File, error) {
	const appendOnly = os.O_APPEND | os.O_WRONLY
	if f.mask == 0 {
		return os.OpenFile(path, appendOnly|os.O_CREATE, 0666) //nolint:gosec // Use the process umask when no file mask is configured.
	}
	file, err := os.OpenFile(path, appendOnly|os.O_CREATE|os.O_EXCL, f.mask)
	if errors.Is(err, fs.ErrExist) {
		return os.OpenFile(path, appendOnly, 0)
	}
	if err != nil {
		return nil, err
	}
	if err = file.Chmod(f.mask); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func (f *FileLog) rotateFile(path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() < f.size {
		return nil
	}
	if f.rotate == 0 {
		err = os.Remove(path)
	} else {
		// Subsecond suffixes preserve multiple rotations during the same second.
		stamp := time.Now().UnixNano()
		for {
			archive := path + "." + strconv.FormatInt(stamp, 10)
			_, err = os.Lstat(archive)
			if errors.Is(err, fs.ErrNotExist) {
				err = os.Rename(path, archive)
				break
			}
			if err != nil {
				return err
			}
			stamp++
		}
	}
	if err != nil {
		return err
	}
	return f.prune(path)
}

func (f *FileLog) prune(path string) error {
	dir, filename := filepath.Split(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var archives []string
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), filename+".")
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		if _, err := strconv.ParseUint(suffix, 10, 64); err == nil {
			archives = append(archives, entry.Name())
		}
	}
	// ReadDir returns lexical order, as does Cake's glob of timestamped files.
	for i := 0; i < len(archives)-f.rotate; i++ {
		if err := os.Remove(filepath.Join(dir, archives[i])); err != nil {
			return err
		}
	}
	return nil
}

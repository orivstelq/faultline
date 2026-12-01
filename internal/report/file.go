package report

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var errDestination = errors.New("report destination must be a new file in a safe existing directory")
var errPublish = errors.New("could not publish report")

// Output stages a private file in the destination directory. The final name
// is created atomically with a hard link, which cannot replace any entry.
type Output struct {
	dir  *os.Root
	file *os.File
	name string
	temp string
}

func Prepare(path string) (*Output, error) {
	if runtime.GOOS == "windows" {
		return nil, errors.New("secure report-file publication is unsupported on Windows; use JSON stdout")
	}
	leaf := filepath.Base(path)
	if path == "" || leaf == "." || leaf == ".." || strings.HasSuffix(path, string(filepath.Separator)) {
		return nil, errDestination
	}
	for component := range strings.SplitSeq(path, string(filepath.Separator)) {
		if component == ".." {
			return nil, errDestination
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errDestination
	}
	dir, err := openDirectory(filepath.Dir(abs))
	if err != nil {
		return nil, errDestination
	}
	if _, err := dir.Lstat(leaf); !errors.Is(err, fs.ErrNotExist) {
		dir.Close()
		return nil, errDestination
	}
	var token [16]byte
	rand.Read(token[:])
	temp := ".faultline-report-" + hex.EncodeToString(token[:])
	file, err := dir.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		dir.Close()
		return nil, errDestination
	}
	return &Output{dir: dir, file: file, name: leaf, temp: temp}, nil
}

func openDirectory(path string) (*os.Root, error) {
	volume := filepath.VolumeName(path)
	base := volume + string(filepath.Separator)
	dir, err := os.OpenRoot(base)
	if err != nil {
		return nil, errDestination
	}
	for part := range strings.SplitSeq(strings.TrimPrefix(path, base), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		before, err := dir.Lstat(part)
		if err != nil || !before.IsDir() {
			dir.Close()
			return nil, errDestination
		}
		next, err := dir.OpenRoot(part)
		dir.Close()
		if err != nil {
			return nil, errDestination
		}
		after, err := next.Stat(".")
		if err != nil || !os.SameFile(before, after) {
			next.Close()
			return nil, errDestination
		}
		dir = next
	}
	info, err := dir.Stat(".")
	if err != nil || (info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0) {
		dir.Close()
		return nil, errDestination
	}
	return dir, nil
}

func (o *Output) Publish(data []byte) error {
	if _, err := o.file.Write(data); err != nil {
		return errPublish
	}
	if err := o.file.Sync(); err != nil {
		return errPublish
	}
	opened, err := o.file.Stat()
	if err != nil || o.file.Close() != nil {
		return errPublish
	}
	current, err := o.dir.Lstat(o.temp)
	if err != nil || !os.SameFile(opened, current) || o.dir.Link(o.temp, o.name) != nil {
		return errPublish
	}
	return nil
}

func (o *Output) Close() {
	o.file.Close()
	o.dir.Remove(o.temp)
	o.dir.Close()
}

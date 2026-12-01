//go:build unix

package localfile

import (
	"os"
	"syscall"
)

// Open opens a regular file without blocking on a FIFO substituted after Stat.
func Open(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, errOpen
	}
	if !info.Mode().IsRegular() {
		return nil, ErrNonregular
	}

	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, errOpen
	}
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		file.Close()
		return nil, ErrNonregular
	}
	return file, nil
}

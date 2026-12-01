//go:build unix

package scenario

import (
	"errors"
	"os"
	"syscall"
)

var errNonregular = errors.New("scenario must be a regular file")

// Load opens a regular file without blocking on a FIFO substituted after Stat.
func Load(path string) (Scenario, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Scenario{}, errors.New("could not open scenario file")
	}
	if !info.Mode().IsRegular() {
		return Scenario{}, errNonregular
	}

	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		return Scenario{}, errors.New("could not open scenario file")
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return Scenario{}, errNonregular
	}
	return Parse(file)
}

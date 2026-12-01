// Package localfile opens regular files without blocking on substituted FIFOs.
package localfile

import "errors"

var ErrNonregular = errors.New("input must be a regular file")

var ErrUnsupported = errors.New("safe regular file loading is unsupported on this platform")

var errOpen = errors.New("could not open input file")

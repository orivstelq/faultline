//go:build !unix

package localfile

import "os"

func Open(string) (*os.File, error) {
	return nil, ErrUnsupported
}

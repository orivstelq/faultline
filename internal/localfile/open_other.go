//go:build !unix && (!windows || !amd64)

package localfile

import "os"

func Open(string) (*os.File, error) {
	return nil, ErrUnsupported
}

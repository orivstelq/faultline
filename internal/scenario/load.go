package scenario

import (
	"errors"

	"github.com/orivstelq/faultline/internal/localfile"
)

// Load opens a bounded scenario from a regular file.
func Load(path string) (Scenario, error) {
	f, err := localfile.Open(path)
	if err != nil {
		switch {
		case errors.Is(err, localfile.ErrUnsupported):
			return Scenario{}, errors.New("nonblocking scenario file loading requires a Unix platform")
		case errors.Is(err, localfile.ErrNonregular):
			return Scenario{}, errors.New("scenario must be a regular file")
		default:
			return Scenario{}, errors.New("could not open scenario file")
		}
	}
	defer f.Close()
	return Parse(f)
}

//go:build !unix

package scenario

import "errors"

func Load(string) (Scenario, error) {
	return Scenario{}, errors.New("nonblocking scenario file loading requires a Unix platform")
}

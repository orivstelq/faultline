// Package buildinfo holds the application version shared by the CLI and reports.
package buildinfo

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var version string

func Version() string { return strings.TrimSpace(version) }

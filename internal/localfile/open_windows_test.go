//go:build windows && amd64

package localfile

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsRegularAndReparsePaths(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(target, "report.json")
	if err := os.WriteFile(filename, []byte("readable"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	file.Close()
	if err != nil || string(data) != "readable" {
		t.Fatalf("regular file read: %v", err)
	}

	// Junctions are reparse points available without symlink privileges.
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/j", "junction", "target")
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("could not create required junction: %v: %s", err, output)
	}
	// Add a final-component symlink when the runner permits its creation.
	link := filepath.Join(dir, "link.json")
	paths := []string{dir, filepath.Join(dir, "junction", "report.json"), filepath.Join(dir, "junction"),
		filename + ":stream", target + `\..\target\report.json`, `\\.\pipe\faultline-test`, `\\?\C:\Windows\win.ini`, `\\example.invalid\share\anything`,
		"C:report.json", "NUL", "COM1.txt", filename + ".", filename + " "}
	if err := os.Symlink(filename, link); err == nil {
		paths = append(paths, link)
	} else {
		t.Log("file symlink creation unavailable; junction coverage still required")
	}
	for _, path := range paths {
		if file, err := Open(path); err == nil {
			file.Close()
			t.Fatalf("unsafe path opened: %s", path)
		} else if strings.Contains(err.Error(), path) {
			t.Fatal("raw file path leaked in diagnostic")
		}
	}
}

//go:build darwin || linux

package scenario

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLoadRejectsNonregularFiles(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	for _, tt := range []struct{ name, path string }{
		{"directory", dir},
		{"fifo without writer", fifo},
		{"character device", os.DevNull},
		{"socket", socket},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := make(chan error, 1)
			go func() {
				_, err := Load(tt.path)
				result <- err
			}()
			select {
			case err := <-result:
				if err == nil || !strings.Contains(err.Error(), "regular file") {
					t.Fatalf("expected a regular-file error, got %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("scenario loading blocked on a nonregular file")
			}
		})
	}
}

func TestLoadRegularFiles(t *testing.T) {
	dir := t.TempDir()
	path, link := filepath.Join(dir, "scenario.yaml"), filepath.Join(dir, "link.yaml")
	if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(link); err != nil {
		t.Fatalf("loading a symlink to a regular file failed: %v", err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat(" ", MaxBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected size error, got %v", err)
	}
}

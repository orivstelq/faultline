//go:build darwin || linux

package report

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestAtomicReportPublication(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "final.json")
	out, err := Prepare(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("publication before commit")
	}
	if err := out.Publish([]byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected reported file info: %v, %v", info, err)
	}

	raced := filepath.Join(dir, "raced.json")
	second, err := Prepare(raced)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(raced, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := second.Publish([]byte("replacement")); err == nil {
		t.Fatal("overwrote competing output")
	}
	second.Close()
	if _, err := os.Lstat(filepath.Join(dir, second.temp)); !os.IsNotExist(err) {
		t.Fatal("temporary file remained")
	}
	if data, err := os.ReadFile(raced); err != nil || string(data) != "original" {
		t.Fatalf("competing output changed: %v", err)
	}
}

func TestRejectUnsafeReportDestinations(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "symlink")
	parentLink := filepath.Join(dir, "parent-link")
	fifo := filepath.Join(dir, "fifo")
	if err := os.Symlink(filepath.Join(dir, "absent"), link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, parentLink); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, link, fifo, os.DevNull, filepath.Join(parentLink, "new")} {
		if out, err := Prepare(path); err == nil {
			out.Close()
			t.Fatalf("allowed unsafe destination %s", path)
		}
	}
}

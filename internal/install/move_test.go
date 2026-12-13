package install

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCopyFileWithMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("setuid modes are not supported on Windows")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("payload"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o4755); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := copyFileWithMode(src, dst, info.Mode()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "payload" {
		t.Fatalf("content = %q", got)
	}
	di, err := os.Lstat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode()&(os.ModePerm|os.ModeSetuid) != 0o4755 {
		t.Fatalf("mode = %v", di.Mode())
	}
}

func TestMoveFileRegularAndSymlink(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a")
	dst := filepath.Join(dir, "b")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := moveFile(src, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("source still exists: %v", err)
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "x" {
		t.Fatalf("dst = %q, %v", data, err)
	}

	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	link := filepath.Join(dir, "l")
	if err := os.Symlink("target", link); err != nil {
		t.Fatal(err)
	}
	linkDst := filepath.Join(dir, "l2")
	if err := moveFile(link, linkDst); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(linkDst); err != nil || target != "target" {
		t.Fatalf("symlink = %q, %v", target, err)
	}
}

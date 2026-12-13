package install

import (
	"fmt"
	"io"
	"os"
)

// moveFile renames src to dst. When the two paths are on different
// filesystems (EXDEV), as with a separate /boot and the package database on
// /, it falls back to copy-then-remove. The fallback preserves the full mode,
// including setuid/setgid/sticky bits, and handles regular files and symlinks.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := os.Symlink(target, dst); err != nil {
			return err
		}
	case info.Mode().IsRegular():
		if err := copyFileWithMode(src, dst, info.Mode()); err != nil {
			return err
		}
	default:
		return fmt.Errorf("move: unsupported file type: %s", src)
	}
	return os.Remove(src)
}

func copyFileWithMode(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		os.Remove(dst)
		return closeErr
	}
	full := mode & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	if err := os.Chmod(dst, full); err != nil {
		os.Remove(dst)
		return err
	}
	return nil
}

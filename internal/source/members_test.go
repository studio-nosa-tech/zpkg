package source

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeTarGz(t *testing.T, dst string, files map[string]string, extra func(*tar.Writer) error) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if extra != nil {
		if err := extra(tw); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestReadMembers(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "pkg-1.0.tar.gz")
	writeTarGz(t, archive, map[string]string{
		"pkg-1.0/configure.ac":       "LIBXML_REQUIRED_VERSION=2.15.1\n",
		"pkg-1.0/sub/CMakeLists.txt": "find_package(LibXml2 2.15.1 REQUIRED)\n",
		"pkg-1.0/README":             "not a build file\n",
	}, func(tw *tar.Writer) error {
		if err := tw.WriteHeader(&tar.Header{
			Name: "pkg-1.0/link", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "configure.ac",
		}); err != nil {
			return err
		}
		return nil
	})

	got, err := ReadMembers(archive, map[string]bool{
		"configure.ac": true, "CMakeLists.txt": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d members: %v", len(got), got)
	}
	if string(got["pkg-1.0/configure.ac"]) != "LIBXML_REQUIRED_VERSION=2.15.1\n" {
		t.Errorf("configure.ac = %q", got["pkg-1.0/configure.ac"])
	}
	if string(got["pkg-1.0/sub/CMakeLists.txt"]) != "find_package(LibXml2 2.15.1 REQUIRED)\n" {
		t.Errorf("CMakeLists.txt = %q", got["pkg-1.0/sub/CMakeLists.txt"])
	}
}

func TestReadMembersRejectsTraversal(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "bad.tar.gz")
	writeTarGz(t, archive, map[string]string{
		"../configure.ac":       "evil\n",
		"/etc/configure.ac":     "evil\n",
		"pkg/../configure.ac":   "also evil\n",
		"pkg/./configure.ac":    "ok\n",
		"pkg\\..\\configure.ac": "evil\n",
	}, nil)
	got, err := ReadMembers(archive, map[string]bool{"configure.ac": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || string(got["pkg/configure.ac"]) != "ok\n" {
		t.Fatalf("got %v", got)
	}
}

func TestReadMembersUnsupported(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "pkg.zip")
	if err := os.WriteFile(archive, []byte("not a tar"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := ReadMembers(archive, map[string]bool{"configure.ac": true})
	if !errors.Is(err, ErrUnsupportedArchive) {
		t.Fatalf("err = %v, want ErrUnsupportedArchive", err)
	}
}

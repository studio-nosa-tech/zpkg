package source

import (
	"archive/tar"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
)

// ErrUnsupportedArchive means ReadMembers does not know how to decompress
// the file. Callers that treat build-file inspection as best-effort should
// ignore it.
var ErrUnsupportedArchive = errors.New("unsupported archive format")

const (
	maxMemberSize = 4 << 20  // 4 MiB per build file
	maxTotalSize  = 64 << 20 // 64 MiB across all matched files
)

// ReadMembers returns the contents of regular-file members of archive whose
// base name is in names. It never extracts the archive to disk. Only plain
// tar and the common tar compressors are supported; .zip and other formats
// return ErrUnsupportedArchive.
//
// The keys of the result are the full member names (for example
// "foo-1.0/configure.ac"), so callers can report where a requirement was
// found. Duplicate base names in different directories are all returned.
func ReadMembers(archive string, names map[string]bool) (map[string][]byte, error) {
	if len(names) == 0 {
		return nil, nil
	}
	rc, err := openArchive(archive)
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	out := map[string][]byte{}
	total := int64(0)
	tr := tar.NewReader(rc)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, err
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		name, ok := cleanMemberName(hdr.Name)
		if !ok || !names[path.Base(name)] {
			continue
		}
		if hdr.Size < 0 || hdr.Size > maxMemberSize {
			continue
		}
		if total+int64(hdr.Size) > maxTotalSize {
			break
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxMemberSize+1))
		if err != nil {
			return out, err
		}
		if int64(len(data)) > maxMemberSize {
			continue
		}
		out[name] = data
		total += int64(len(data))
	}
	return out, nil
}

// cleanMemberName normalises an archive member name and rejects the shapes
// that could confuse a later consumer. Archive names use path separators,
// never filepath separators.
func cleanMemberName(name string) (string, bool) {
	if name == "" || strings.ContainsRune(name, 0) || strings.Contains(name, "\\") {
		return "", false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", false
		}
	}
	name = path.Clean(name)
	if name == "." || strings.HasPrefix(name, "/") ||
		strings.HasPrefix(name, "-") {
		return "", false
	}
	return name, true
}

type archiveReader struct {
	io.Reader
	closers []io.Closer
	wait    func() error
}

func (r *archiveReader) Close() error {
	for _, c := range r.closers {
		if err := c.Close(); err != nil {
			return err
		}
	}
	if r.wait != nil {
		// A compressor killed early by tar's EOF is not an error for the
		// best-effort build-file reader.
		_ = r.wait()
	}
	return nil
}

// IsArchive reports whether name has a tar or tar-compressed suffix that
// ReadMembers understands.
func IsArchive(name string) bool {
	lower := strings.ToLower(name)
	for _, suffix := range []string{
		".tar", ".tar.gz", ".tgz", ".tar.bz2", ".tbz2",
		".tar.xz", ".txz", ".tar.zst", ".tzst",
	} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func openArchive(archive string) (*archiveReader, error) {
	lower := strings.ToLower(archive)
	switch {
	case strings.HasSuffix(lower, ".tar"):
		f, err := os.Open(archive)
		if err != nil {
			return nil, err
		}
		return &archiveReader{Reader: f, closers: []io.Closer{f}}, nil
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		f, err := os.Open(archive)
		if err != nil {
			return nil, err
		}
		gz, err := gzip.NewReader(f)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		return &archiveReader{Reader: gz, closers: []io.Closer{gz, f}}, nil
	case strings.HasSuffix(lower, ".tar.bz2"), strings.HasSuffix(lower, ".tbz2"):
		f, err := os.Open(archive)
		if err != nil {
			return nil, err
		}
		return &archiveReader{Reader: bzip2.NewReader(f), closers: []io.Closer{f}}, nil
	case strings.HasSuffix(lower, ".tar.xz"), strings.HasSuffix(lower, ".txz"):
		return openCompressor("xz", []string{"-dc", archive}, archive)
	case strings.HasSuffix(lower, ".tar.zst"), strings.HasSuffix(lower, ".tzst"):
		return openCompressor("zstd", []string{"-dc", "--long=30", "--memory=1024MB", archive}, archive)
	default:
		return nil, ErrUnsupportedArchive
	}
}

func openCompressor(program string, args []string, archive string) (*archiveReader, error) {
	if _, err := exec.LookPath(program); err != nil {
		return nil, fmt.Errorf("%s is required to read %s: %w", program, archive, ErrUnsupportedArchive)
	}
	cmd := exec.Command(program, args...)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s: %w", program, err)
	}
	return &archiveReader{Reader: stdout, wait: cmd.Wait}, nil
}

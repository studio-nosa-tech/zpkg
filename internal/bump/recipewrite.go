package bump

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Change is one file the bump will write (or delete).
type Change struct {
	Path   string
	Rel    string
	Data   []byte
	Mode   os.FileMode
	Delete bool
	Kind   string
}

func readText(path string) (string, os.FileMode, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", 0o644, false, nil
		}
		return "", 0, false, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", 0, false, err
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n"), info.Mode().Perm(), true, nil
}

// writeFileAtomic writes data via a sibling temporary file and rename.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return nil
}

func writeTextAtomic(path, text string, mode os.FileMode) error {
	return writeFileAtomic(path, []byte(text), mode)
}

// rewriteVersion replaces the single value line of a version file while
// preserving comments and blank lines.
func rewriteVersion(text, newVersion string) (string, error) {
	lines := strings.Split(text, "\n")
	replaced := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if replaced {
			return "", fmt.Errorf("version file has more than one value line")
		}
		lines[i] = newVersion
		replaced = true
	}
	if !replaced {
		return newVersion + "\n", nil
	}
	out := strings.Join(lines, "\n")
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out, nil
}

// rewriteURLs replaces source URL lines. When newURLs is non-empty it must
// have one entry per existing URL; otherwise every URL line must contain
// oldVersion and it is replaced by newVersion.
func rewriteURLs(text, oldVersion, newVersion string, newURLs []string) (string, error) {
	lines := strings.Split(text, "\n")
	urlCount := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		urlCount++
	}
	if urlCount > 0 && len(newURLs) > 0 && len(newURLs) != urlCount {
		return "", fmt.Errorf("%d source templates for %d source URLs", len(newURLs), urlCount)
	}
	idx := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if len(newURLs) > 0 {
			lines[i] = newURLs[idx]
		} else {
			if oldVersion == "" || !strings.Contains(line, oldVersion) {
				return "", fmt.Errorf("cannot derive a new URL from %q; add SOURCE_TEMPLATE or --source", line)
			}
			lines[i] = strings.ReplaceAll(line, oldVersion, newVersion)
		}
		idx++
	}
	out := strings.Join(lines, "\n")
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out, nil
}

// rewriteChecksums replaces hash lines by index and preserves comments.
func rewriteChecksums(text string, sums []string) (string, error) {
	lines := strings.Split(text, "\n")
	count := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		count++
	}
	if count != len(sums) {
		return "", fmt.Errorf("%d checksums for %d sources", len(sums), count)
	}
	idx := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		lines[i] = sums[idx]
		idx++
	}
	out := strings.Join(lines, "\n")
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out, nil
}

var isoDate = regexp.MustCompile(`\b20[0-9]{2}-[0-9]{2}-[0-9]{2}\b`)

// refreshChecksumDate rewrites the first ISO date in the leading comment block
// so a note such as "# sha256 verified 2026-11-19" stays truthful after a bump.
func refreshChecksumDate(text, today string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, "#") {
			break
		}
		if loc := isoDate.FindStringIndex(line); loc != nil {
			lines[i] = line[:loc[0]] + today + line[loc[1]:]
			break
		}
	}
	return strings.Join(lines, "\n")
}

// rewriteVersionText replaces oldVersion in a shell script. The boundaries
// avoid partial matches such as "1.0" inside "1.0.1" or "15.3".
func rewriteVersionText(text, oldVersion, newVersion string) (string, int) {
	if oldVersion == "" || oldVersion == newVersion {
		return text, 0
	}
	re := regexp.MustCompile(`(^|[^0-9A-Za-z.])(v?)` + regexp.QuoteMeta(oldVersion) + `([^0-9A-Za-z.]|$)`)
	n := len(re.FindAllStringIndex(text, -1))
	if n == 0 {
		return text, 0
	}
	return re.ReplaceAllString(text, "${1}${2}"+newVersion+"${3}"), n
}

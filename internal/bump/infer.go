package bump

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/studio-nosa-tech/zpkg/internal/recipe"
	"github.com/studio-nosa-tech/zpkg/internal/version"
)

// InferMetadata derives upstream update metadata from a recipe's current
// version and its single source URL. It is the fallback for recipes without
// update.conf: most recipes fetch a versioned tarball from a GitHub tag or a
// directory listing, which is enough to build a detector.
//
// Multi-source recipes, commit pins, and packages without sources stay
// manual. A recipe can always override the inference with update.conf.
func InferMetadata(r *recipe.Recipe) (Metadata, bool) {
	if r == nil || r.Version == "" || len(r.Sources) != 1 {
		return Metadata{}, false
	}
	line := strings.TrimSpace(r.Sources[0])
	if line == "" || strings.HasPrefix(line, "#") {
		return Metadata{}, false
	}
	body, fragment := line, ""
	if i := strings.IndexByte(line, '#'); i >= 0 {
		body, fragment = line[:i], line[i:]
	}
	u, err := url.Parse(body)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" ||
		(u.Scheme != "http" && u.Scheme != "https") {
		return Metadata{}, false
	}

	m := Metadata{Path: r.Dir + "/" + MetadataFile, BuildRewrite: true, Inferred: true}
	if version.IsPrerelease(r.Version) {
		m.Prerelease = true
	}
	var ok bool
	if strings.EqualFold(u.Host, "github.com") {
		ok = inferGitHub(&m, u, body, fragment, r.Version, r.Name)
	} else {
		ok = inferURL(&m, u, body, fragment, r.Version, r.Name)
	}
	if !ok {
		return Metadata{}, false
	}
	if err := m.validate(); err != nil {
		return Metadata{}, false
	}
	return m, true
}

func inferGitHub(m *Metadata, u *url.URL, body, fragment, current, name string) bool {
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 3 {
		return false
	}
	owner, repo := parts[0], parts[1]
	if owner == "" || repo == "" {
		return false
	}

	var tag, filename string
	switch {
	case parts[2] == "archive" && len(parts) >= 4:
		ref := parts[3:]
		if ref[0] == "refs" {
			if len(ref) < 3 || ref[1] != "tags" {
				return false
			}
			ref = ref[2:]
		}
		tag = strings.Join(ref, "/")
		if tag == "" || strings.Contains(tag, "/") {
			return false
		}
		tag = trimArchiveExt(tag)
		if tag == "" {
			return false
		}
	case parts[2] == "releases" && len(parts) >= 6 && parts[3] == "download":
		tag = parts[4]
		filename = strings.Join(parts[5:], "/")
		if tag == "" || filename == "" {
			return false
		}
		// A release asset that embeds a different version (for example
		// 7z2606 for 26.06) cannot be rewritten safely.
		if strings.ContainsAny(filename, "0123456789") && !hasVersionAtBoundary(filename, current) {
			return false
		}
	default:
		return false
	}

	tagRegex, ok := tagCaptureRegex(tag, current)
	if !ok {
		return false
	}
	re, err := regexp.Compile(tagRegex)
	if err != nil || !matchCapture(re, tag, current) {
		return false
	}
	tmpl, ok := githubSourceTemplate(body, tag, current, fragment)
	if !ok {
		return false
	}
	m.Type = TypeGitHub
	m.Repo = owner + "/" + repo
	m.TagRegex = tagRegex
	m.SourceTemplates = []string{tmpl}
	m.CurrentTag = tag
	// The template must reproduce today's source exactly. This catches
	// URL-encoded tags and accidental substitutions outside the filename.
	if got := expandTemplate(tmpl, *m, current, tag, name); got != body+fragment {
		return false
	}
	return true
}

func githubSourceTemplate(body, tag, current, fragment string) (string, bool) {
	if !strings.Contains(body, tag) {
		return "", false
	}
	// Replace the whole tag (including a prefix such as release-) first,
	// then the version inside the asset filename.
	tmpl := strings.Replace(body, tag, "${TAG}", 1)
	if i := strings.LastIndex(tmpl, "/"); i >= 0 {
		tmpl = tmpl[:i+1] + strings.ReplaceAll(tmpl[i+1:], current, "${VERSION}")
	}
	frag := strings.ReplaceAll(fragment, current, "${VERSION}")
	frag = strings.ReplaceAll(frag, tag, "${TAG}")
	return tmpl + frag, true
}

func inferURL(m *Metadata, u *url.URL, body, fragment, current, name string) bool {
	trimmed := strings.TrimSuffix(body, "/")
	schemeEnd := strings.Index(trimmed, "://")
	if schemeEnd < 0 {
		return false
	}
	rest := trimmed[schemeEnd+3:]
	hostEnd := strings.IndexByte(rest, '/')
	if hostEnd < 0 {
		return false
	}
	origin := trimmed[:schemeEnd+3] + rest[:hostEnd]
	rawPath := rest[hostEnd:]
	segments := strings.Split(strings.TrimPrefix(rawPath, "/"), "/")
	if len(segments) == 0 || segments[len(segments)-1] == "" {
		return false
	}
	base := segments[len(segments)-1]
	dirSegments := segments[:len(segments)-1]

	// Prefer a directory that names the version, for example
	// download.kde.org/stable/plasma/6.8.3/ or .../v1.47.4/. The parent
	// listing is what advertises newer versions, so match the version
	// directory itself instead of its (current-only) contents.
	regexSource := base
	versionedDir := false
	for i := len(dirSegments) - 1; i >= 0; i-- {
		seg := dirSegments[i]
		idx := strings.Index(seg, current)
		if idx >= 0 && versionBoundary(seg, idx, idx+len(current)) {
			regexSource = seg
			dirSegments = dirSegments[:i]
			versionedDir = true
			break
		}
	}
	expr, ok := fileCaptureRegex(regexSource, current)
	if !ok {
		return false
	}
	// When the version is in a directory, the asset name must either name
	// the same version or be static. boost_1_87_0 for 1.87.0 is a different
	// format and cannot be rewritten from ${VERSION}.
	if regexSource != base && !strings.Contains(base, current) && strings.ContainsAny(base, "0123456789") {
		return false
	}
	dir := origin + "/"
	if len(dirSegments) > 0 {
		dir = origin + "/" + strings.Join(dirSegments, "/") + "/"
	}
	tmpl := strings.ReplaceAll(trimmed, current, "${VERSION}")
	if fragment != "" {
		tmpl += strings.ReplaceAll(fragment, current, "${VERSION}")
	}
	m.Type = TypeURL
	m.URL = dir
	m.Regex = expr
	m.SourceTemplates = []string{tmpl}
	// Keep a recipe on its upstream branch when the listing path names it.
	// A version directory is a release branch (KDE 6.4.6, e2fsprogs v1.47.4);
	// .../sources/gtk+/3.24/ is the same idea for a filename-only listing.
	if series := version.Series(current); series != "" {
		if versionedDir {
			m.Series = series
		} else {
			for _, seg := range strings.Split(strings.Trim(u.Path, "/"), "/") {
				if seg == series {
					m.Series = series
					break
				}
			}
		}
	}
	if got := expandTemplate(tmpl, *m, current, "", name); got != body+fragment {
		return false
	}
	return true
}

func trimArchiveExt(s string) string {
	for _, ext := range []string{".tar.gz", ".tar.xz", ".tar.bz2", ".tgz", ".tbz2", ".zip"} {
		if strings.HasSuffix(strings.ToLower(s), ext) {
			return s[:len(s)-len(ext)]
		}
	}
	return s
}

// tagCaptureRegex turns a tag such as v1.2.3 or release-2.1.13-stable into
// one capturing expression. The capture returns a version in the recipe's
// current format so it can be compared and written directly.
func tagCaptureRegex(tag, current string) (string, bool) {
	idx := strings.Index(tag, current)
	if idx < 0 || !versionBoundary(tag, idx, idx+len(current)) {
		return "", false
	}
	if strings.Contains(tag[idx+len(current):], current) {
		return "", false
	}
	return "^" + regexp.QuoteMeta(tag[:idx]) + "(" + versionPattern(current) + ")" +
		regexp.QuoteMeta(tag[idx+len(current):]) + "$", true
}

func fileCaptureRegex(base, current string) (string, bool) {
	expr, ok := versionRegex(base, current)
	if !ok {
		return "", false
	}
	re, err := regexp.Compile(expr)
	if err != nil || !matchCapture(re, base, current) {
		return "", false
	}
	return expr, true
}

// versionRegex replaces the version in a filename with a capture. Only the
// first valid occurrence is captured; later occurrences are non-capturing so
// TAG_REGEX/REGEX keep at most one group.
func versionRegex(s, current string) (string, bool) {
	var b strings.Builder
	rest := s
	pos := 0
	captured := false
	for {
		i := strings.Index(rest, current)
		if i < 0 {
			b.WriteString(regexp.QuoteMeta(rest))
			break
		}
		abs := pos + i
		b.WriteString(regexp.QuoteMeta(rest[:i]))
		if !captured && versionBoundary(s, abs, abs+len(current)) {
			b.WriteString("(" + versionPattern(current) + ")")
			captured = true
		} else {
			b.WriteString("(?:" + versionPattern(current) + ")")
		}
		rest = rest[i+len(current):]
		pos = abs + len(current)
	}
	if !captured {
		return "", false
	}
	return b.String(), true
}

// versionBoundary rejects a version that is only part of a longer version:
// 1.0 inside 1.0.0, or 3.6.2 inside V3-6-2. A tag prefix such as v or
// release- is allowed, and a filename extension after the version is fine.
func versionBoundary(s string, start, end int) bool {
	if start > 0 {
		c := s[start-1]
		if isDigit(c) || c == '.' {
			return false
		}
	}
	if end >= len(s) {
		return true
	}
	c := s[end]
	if isDigit(c) || isLetter(c) {
		return false
	}
	if c == '.' && end+1 < len(s) && isDigit(s[end+1]) {
		return false
	}
	return true
}

func versionPattern(v string) string {
	var b strings.Builder
	inDigits := false
	for _, r := range v {
		if r >= '0' && r <= '9' {
			if !inDigits {
				b.WriteString("[0-9]+")
				inDigits = true
			}
			continue
		}
		inDigits = false
		b.WriteString(regexp.QuoteMeta(string(r)))
	}
	return b.String()
}

func matchCapture(re *regexp.Regexp, s, want string) bool {
	m := re.FindStringSubmatch(s)
	return len(m) > 1 && m[1] == want
}

func hasVersionAtBoundary(s, current string) bool {
	if current == "" {
		return false
	}
	for pos := 0; pos <= len(s); {
		i := strings.Index(s[pos:], current)
		if i < 0 {
			return false
		}
		i += pos
		if versionBoundary(s, i, i+len(current)) {
			return true
		}
		pos = i + len(current)
	}
	return false
}

func isDigit(c byte) bool  { return c >= '0' && c <= '9' }
func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

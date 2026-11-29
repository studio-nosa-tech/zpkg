// Package bump updates recipe versions from explicit versions or upstream
// release metadata. A recipe can describe its upstream in update.conf; when
// that file is absent, a versioned single-source recipe is inferred from its
// version and sources. Applying a change is separated from detection and
// must be validated.
package bump

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Type is the upstream detection method of a recipe.
type Type string

const (
	TypeGitHub Type = "github"
	TypeKernel Type = "kernel"
	TypeURL    Type = "url"
	TypeSelf   Type = "self"
	TypeManual Type = "manual"
)

// MetadataFile is the per-recipe upstream metadata file.
const MetadataFile = "update.conf"

// Metadata is one recipe's update.conf.
type Metadata struct {
	Type            Type
	Repo            string
	TagRegex        string
	Series          string
	Prerelease      bool
	URL             string
	Regex           string
	SourceTemplates []string // per source index; one entry for SOURCE_TEMPLATE
	BuildRewrite    bool
	Companion       string
	Archive         string
	Path            string
	Present         bool
	Inferred        bool   // derived from version/sources, not update.conf
	CurrentTag      string // tag the current source came from (inferred github only)
}

// ReadMetadata reads dir/update.conf. A missing file is a valid manual
// recipe; a present file must be syntactically valid.
func ReadMetadata(dir string) (Metadata, error) {
	m := Metadata{Type: TypeManual, BuildRewrite: true, Path: filepath.Join(dir, MetadataFile)}
	data, err := os.ReadFile(m.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return m, nil
		}
		return m, err
	}
	m.Present = true
	// A present metadata file must say what it is.
	m.Type = ""
	seen := map[string]bool{}
	sourceIndex := map[int]string{}
	singleSource := ""
	for lineNo, raw := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return m, fmt.Errorf("%s:%d: expected KEY=VALUE", m.Path, lineNo+1)
		}
		key = strings.TrimSpace(key)
		value = unquote(strings.TrimSpace(value))
		if seen[key] {
			return m, fmt.Errorf("%s:%d: duplicate key %s", m.Path, lineNo+1, key)
		}
		seen[key] = true
		switch key {
		case "TYPE":
			m.Type = Type(strings.ToLower(value))
		case "REPO":
			m.Repo = value
		case "TAG_REGEX":
			m.TagRegex = value
		case "SERIES":
			m.Series = value
		case "PRERELEASE":
			m.Prerelease, err = parseBool(value)
		case "URL":
			m.URL = value
		case "REGEX":
			m.Regex = value
		case "SOURCE_TEMPLATE":
			singleSource = value
		case "BUILD_REWRITE":
			m.BuildRewrite, err = parseBool(value)
		case "COMPANION":
			m.Companion = value
		case "ARCHIVE":
			m.Archive = value
		default:
			if n, ok := sourceKey(key); ok {
				sourceIndex[n] = value
			} else {
				return m, fmt.Errorf("%s:%d: unknown key %s", m.Path, lineNo+1, key)
			}
		}
		if err != nil {
			return m, fmt.Errorf("%s:%d: %s: %w", m.Path, lineNo+1, key, err)
		}
	}
	if singleSource != "" && len(sourceIndex) > 0 {
		return m, fmt.Errorf("%s: SOURCE_TEMPLATE cannot be combined with SOURCE<n>", m.Path)
	}
	if singleSource != "" {
		m.SourceTemplates = []string{singleSource}
	} else if len(sourceIndex) > 0 {
		max := 0
		for n := range sourceIndex {
			if n > max {
				max = n
			}
		}
		m.SourceTemplates = make([]string, max)
		for n, tmpl := range sourceIndex {
			if n == 0 {
				return m, fmt.Errorf("%s: source indexes start at 1", m.Path)
			}
			if strings.TrimSpace(tmpl) == "" {
				return m, fmt.Errorf("%s: SOURCE%d is empty", m.Path, n)
			}
			m.SourceTemplates[n-1] = tmpl
		}
		for i, tmpl := range m.SourceTemplates {
			if tmpl == "" {
				return m, fmt.Errorf("%s: SOURCE%d is missing", m.Path, i+1)
			}
		}
	}
	if m.Type == "" {
		return m, fmt.Errorf("%s: TYPE is required", m.Path)
	}
	if m.Archive == "" && m.Type == TypeSelf {
		m.Archive = "zignos-zpkg-${VERSION}.tar.xz"
	}
	if err := m.validate(); err != nil {
		return m, err
	}
	return m, nil
}

func (m Metadata) validate() error {
	switch m.Type {
	case TypeGitHub:
		if m.Repo == "" {
			return fmt.Errorf("%s: REPO is required for TYPE=github", m.Path)
		}
		if m.TagRegex == "" {
			return fmt.Errorf("%s: TAG_REGEX is required for TYPE=github", m.Path)
		}
		if err := validateCaptureRegex(m.TagRegex); err != nil {
			return fmt.Errorf("%s: TAG_REGEX: %w", m.Path, err)
		}
	case TypeKernel:
		if m.Series == "" {
			return fmt.Errorf("%s: SERIES is required for TYPE=kernel", m.Path)
		}
	case TypeURL:
		if m.URL == "" || m.Regex == "" {
			return fmt.Errorf("%s: URL and REGEX are required for TYPE=url", m.Path)
		}
		if err := validateCaptureRegex(m.Regex); err != nil {
			return fmt.Errorf("%s: REGEX: %w", m.Path, err)
		}
	case TypeSelf, TypeManual:
	case "":
		return fmt.Errorf("%s: TYPE is required", m.Path)
	default:
		return fmt.Errorf("%s: unknown TYPE %q", m.Path, m.Type)
	}
	return nil
}

func validateCaptureRegex(expr string) error {
	re, err := regexp.Compile(expr)
	if err != nil {
		return err
	}
	if re.NumSubexp() > 1 {
		return fmt.Errorf("must have at most one capture group")
	}
	return nil
}

func sourceKey(key string) (int, bool) {
	if !strings.HasPrefix(key, "SOURCE") || key == "SOURCE_TEMPLATE" {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(key, "SOURCE"))
	if err != nil || n < 0 {
		return 0, false
	}
	if n > 16 {
		return 0, false
	}
	return n, true
}

func parseBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	}
	return false, fmt.Errorf("must be 0 or 1, not %q", s)
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

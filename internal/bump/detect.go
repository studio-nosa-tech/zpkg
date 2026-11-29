package bump

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/studio-nosa-tech/zpkg/internal/version"
)

// ErrManual means the recipe has no automatic upstream (TYPE=manual/self)
// or needs an explicit version/source.
var ErrManual = errors.New("manual update required")

// ErrNoUpdate means the upstream has no candidate matching the policy.
var ErrNoUpdate = errors.New("no matching upstream version")

// Candidate is one upstream version selected from a detector.
type Candidate struct {
	Version string
	Tag     string
	Source  []string
	Note    string
}

// Detector performs upstream release detection. It is intentionally
// read-only: it never writes a recipe.
type Detector struct {
	HTTP      *httpFetcher
	GitHubAPI string
	KernelURL string
}

// NewDetector creates a detector with the standard endpoints.
func NewDetector(cacheDir string) *Detector {
	return &Detector{
		HTTP:      newHTTPFetcher(cacheDir),
		GitHubAPI: "https://api.github.com",
		KernelURL: "https://www.kernel.org/releases.json",
	}
}

// Detect returns the newest upstream candidate for m. name is used for
// ${NAME} in source templates.
func (d *Detector) Detect(ctx context.Context, m Metadata, oldVersion, name string) (*Candidate, error) {
	switch m.Type {
	case TypeGitHub:
		return d.detectGitHub(ctx, m, oldVersion, name)
	case TypeKernel:
		return d.detectKernel(ctx, m, name)
	case TypeURL:
		return d.detectURL(ctx, m, name)
	case TypeManual, TypeSelf:
		return nil, ErrManual
	default:
		return nil, fmt.Errorf("unknown update type %q", m.Type)
	}
}

type candidateVersion struct {
	version string
	tag     string
	note    string
}

func selectCandidate(list []candidateVersion, m Metadata, oldVersion string) (*Candidate, error) {
	var kept []candidateVersion
	seen := map[string]bool{}
	for _, c := range list {
		c.version = strings.TrimSpace(c.version)
		if c.version == "" || seen[c.version] {
			continue
		}
		if !m.Prerelease && version.IsPrerelease(c.version) {
			continue
		}
		if m.Series != "" && m.Series != "mainline" && !version.HasSeriesPrefix(c.version, m.Series) {
			continue
		}
		seen[c.version] = true
		kept = append(kept, c)
	}
	if len(kept) == 0 {
		return nil, ErrNoUpdate
	}
	sort.Slice(kept, func(i, j int) bool {
		if c := version.Compare(kept[i].version, kept[j].version); c != 0 {
			return c > 0
		}
		return kept[i].tag > kept[j].tag
	})
	best := kept[0]
	_ = oldVersion // the caller compares with the recipe's current version
	c := &Candidate{Version: best.version, Tag: best.tag, Note: best.note}
	if len(m.SourceTemplates) > 0 {
		c.Source = make([]string, len(m.SourceTemplates))
		for i, tmpl := range m.SourceTemplates {
			c.Source[i] = expandTemplate(tmpl, m, best.version, best.tag, "")
		}
	}
	return c, nil
}

func expandTemplate(tmpl string, m Metadata, ver, tag, name string) string {
	series := m.Series
	if series == "" {
		series = version.Series(ver)
	}
	minor := ""
	if parts := strings.SplitN(series, ".", 2); len(parts) == 2 {
		minor = parts[1]
	}
	replacements := []string{
		"${VERSION}", ver,
		"${TAG}", tag,
		"${MAJOR}", version.Major(ver),
		"${MINOR}", minor,
		"${SERIES}", series,
		"${NAME}", name,
	}
	return strings.NewReplacer(replacements...).Replace(tmpl)
}

func captureVersion(re *regexp.Regexp, s string) (string, bool) {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	if len(m) > 1 {
		return strings.TrimSpace(m[1]), true
	}
	return strings.TrimSpace(m[0]), true
}

// --- GitHub ----------------------------------------------------------------

type githubRelease struct {
	TagName    string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

type githubTag struct {
	Name string `json:"name"`
}

func (d *Detector) detectGitHub(ctx context.Context, m Metadata, oldVersion, name string) (*Candidate, error) {
	parts := strings.SplitN(m.Repo, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, fmt.Errorf("%s: REPO must be owner/repo", m.Path)
	}
	base := d.GitHubAPI
	if m.URL != "" {
		base = strings.TrimRight(m.URL, "/")
	}
	repo := url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1])
	accept := "application/vnd.github+json"
	re, err := regexp.Compile(m.TagRegex)
	if err != nil {
		return nil, err
	}

	var list []candidateVersion
	// Releases first: they exclude drafts and carry the prerelease flag.
	for page := 1; page <= 5; page++ {
		var rels []githubRelease
		u := fmt.Sprintf("%s/repos/%s/releases?per_page=100&page=%d", base, repo, page)
		if err := d.HTTP.getJSON(ctx, u, accept, &rels); err != nil {
			break
		}
		if len(rels) == 0 {
			break
		}
		for _, rel := range rels {
			if rel.Draft || (!m.Prerelease && rel.Prerelease) {
				continue
			}
			if v, ok := captureVersion(re, rel.TagName); ok {
				list = append(list, candidateVersion{version: v, tag: rel.TagName})
			}
		}
		if len(rels) < 100 {
			break
		}
	}
	// Tags are merged with releases rather than used only as a fallback:
	// some projects keep old GitHub Releases while publishing newer tags.
	// A tag fetch failure is fatal only when there is no release candidate.
	for page := 1; page <= 5; page++ {
		var tags []githubTag
		u := fmt.Sprintf("%s/repos/%s/tags?per_page=100&page=%d", base, repo, page)
		if err := d.HTTP.getJSON(ctx, u, accept, &tags); err != nil {
			if len(list) == 0 {
				return nil, err
			}
			break
		}
		if len(tags) == 0 {
			break
		}
		for _, tag := range tags {
			if v, ok := captureVersion(re, tag.Name); ok {
				list = append(list, candidateVersion{version: v, tag: tag.Name})
			}
		}
		if len(tags) < 100 {
			break
		}
	}
	c, err := selectCandidate(list, m, oldVersion)
	if err != nil {
		return nil, err
	}
	if len(c.Source) == 0 {
		tmpl := fmt.Sprintf("https://github.com/%s/%s/archive/refs/tags/%s.tar.gz", parts[0], parts[1], c.Tag)
		c.Source = []string{expandTemplate(tmpl, m, c.Version, c.Tag, name)}
	}
	return c, nil
}

// --- kernel.org ------------------------------------------------------------

type kernelRelease struct {
	Moniker string `json:"moniker"`
	Version string `json:"version"`
	Source  string `json:"source"`
	EOL     bool   `json:"iseol"`
}

// kernelReleases mirrors releases.json. latest_stable is an object such as
// {"version":"7.3.6"}, not a bare string.
type kernelReleases struct {
	LatestStable *kernelRelease  `json:"latest_stable"`
	Releases     []kernelRelease `json:"releases"`
}

func (d *Detector) detectKernel(ctx context.Context, m Metadata, name string) (*Candidate, error) {
	u := d.KernelURL
	if m.URL != "" {
		u = m.URL
	}
	var rel kernelReleases
	if err := d.HTTP.getJSON(ctx, u, "application/json", &rel); err != nil {
		return nil, err
	}
	var list []candidateVersion
	for _, r := range rel.Releases {
		v := strings.TrimSpace(r.Version)
		if v == "" || r.EOL {
			continue
		}
		if m.Series == "mainline" && r.Moniker != "mainline" {
			continue
		}
		list = append(list, candidateVersion{version: v, note: r.Source})
	}
	if len(list) == 0 && rel.LatestStable != nil {
		list = append(list, candidateVersion{
			version: strings.TrimSpace(rel.LatestStable.Version),
			note:    rel.LatestStable.Source,
		})
	}
	c, err := selectCandidate(list, m, "")
	if err != nil {
		return nil, err
	}
	if len(c.Source) == 0 {
		if c.Note != "" {
			c.Source = []string{c.Note}
		} else if m.Series == "mainline" || strings.Contains(c.Version, "-rc") {
			c.Source = []string{fmt.Sprintf("https://git.kernel.org/torvalds/t/linux-%s.tar.gz", c.Version)}
		} else {
			c.Source = []string{fmt.Sprintf("https://cdn.kernel.org/pub/linux/kernel/v%s.x/linux-%s.tar.xz", version.Major(c.Version), c.Version)}
		}
	}
	return c, nil
}

// --- generic URL listing ---------------------------------------------------

func (d *Detector) detectURL(ctx context.Context, m Metadata, name string) (*Candidate, error) {
	re, err := regexp.Compile(m.Regex)
	if err != nil {
		return nil, err
	}
	body, err := d.HTTP.get(ctx, m.URL, "text/html,application/xhtml+xml")
	if err != nil {
		return nil, err
	}
	var list []candidateVersion
	for _, match := range re.FindAllStringSubmatch(string(body), -1) {
		v := match[0]
		if len(match) > 1 {
			v = match[1]
		}
		v = strings.TrimSpace(v)
		if v != "" {
			list = append(list, candidateVersion{version: v})
		}
	}
	c, err := selectCandidate(list, m, "")
	if err != nil {
		return nil, err
	}
	return c, nil
}

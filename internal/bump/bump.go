package bump

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/studio-nosa-tech/zpkg/internal/config"
	"github.com/studio-nosa-tech/zpkg/internal/recipe"
	"github.com/studio-nosa-tech/zpkg/internal/version"
)

// Status is the result of planning one recipe.
type Status string

const (
	StatusUpdate    Status = "update"
	StatusBlocked   Status = "blocked"
	StatusManual    Status = "manual"
	StatusNoUpdate  Status = "no-update"
	StatusDowngrade Status = "downgrade"
	StatusError     Status = "error"
)

// Options controls a bump invocation.
type Options struct {
	Tree    string
	Channel string
	All     bool
	// AllPackages scans every recipe in the selected channel(s). With Apply
	// it applies every detected update, skipping recipes that cannot be
	// planned or that fail validation.
	AllPackages bool
	Packages    []string

	Version  string            // explicit version for one channel
	Versions map[string]string // per-channel explicit versions
	Source   string            // archive path/URL for TYPE=self
	Cache    string

	Apply             bool
	Build             bool
	NoSandbox         bool
	Force             bool
	AllowDowngrade    bool
	AcceptRetag       bool
	AllowSeriesChange bool
	KeepRevision      bool
	NoBuildRewrite    bool

	// CheckDeps inspects the new source archive even for --check. Only
	// explicit packages are supported because it downloads each source.
	CheckDeps bool
	// CheckBuildDeps verifies that depends and makedepends are installed
	// before --apply --build. Explicit packages fail when anything is
	// missing; --all-packages marks those plans blocked and continues.
	CheckBuildDeps bool
	// IgnoreRequirements skips the upstream minimum-version gate on --apply.
	IgnoreRequirements bool

	// Progress receives coarse progress events while scanning, preparing and
	// building. It must not write to stdout when JSON output is requested.
	Progress func(Progress)

	Commit bool
	PR     bool
	Yes    bool
	JSON   bool
}

// Progress is one coarse progress event. Stage is one of scan-start, scan,
// scanned, scan-done, prepare, prepared, write, build, built, build-failed,
// commit or committed.
type Progress struct {
	Stage   string
	Channel string
	Package string
	Index   int
	Total   int
	Status  Status
	Elapsed time.Duration
	Note    string
}

func reportProgress(opts Options, p Progress) {
	if opts.Progress != nil {
		opts.Progress(p)
	}
}

// Plan is one recipe update (per channel).
type Plan struct {
	Tree      string
	Channel   string
	Package   string
	Slot      string
	Dir       string
	Current   string
	Candidate string
	Type      Type
	Status    Status
	Note      string
	Metadata  Metadata
	Recipe    *recipe.Recipe

	NewSources  []string
	Changes     []Change
	Companion   *Plan
	ArchivePath string
	OldArchives []string
	ArchiveData []byte

	Requirements        []Requirement
	RequirementsChecked bool
	RequirementWarnings []string

	Applied bool
	Built   bool
	Commit  string
	Branch  string
	PRURL   string
}

// Run plans and optionally applies version bumps.
func Run(ctx context.Context, opts Options) ([]*Plan, error) {
	if opts.Commit && !opts.Apply {
		return nil, fmt.Errorf("--commit/--pr needs --apply")
	}
	if opts.PR {
		if !opts.Build {
			return nil, fmt.Errorf("--pr requires --build so the PR has a verified recipe")
		}
		if !opts.Yes {
			return nil, fmt.Errorf("--pr pushes a branch and opens a PR; pass --yes to confirm")
		}
	}
	if opts.AllPackages {
		if len(opts.Packages) > 0 {
			return nil, fmt.Errorf("--all-packages cannot be combined with package names")
		}
		if opts.Version != "" || len(opts.Versions) > 0 {
			return nil, fmt.Errorf("--all-packages cannot be combined with an explicit version")
		}
		if opts.Source != "" {
			return nil, fmt.Errorf("--all-packages cannot be combined with --source")
		}
		if opts.CheckDeps {
			return nil, fmt.Errorf("--all-packages cannot be combined with --check-deps")
		}
	}
	if opts.Apply && len(opts.Packages) == 0 && !opts.AllPackages {
		return nil, fmt.Errorf("bump --apply needs a package name or --all-packages")
	}
	tree, err := resolveTree(opts.Tree)
	if err != nil {
		return nil, err
	}
	channels, err := selectChannels(tree, opts)
	if err != nil {
		return nil, err
	}
	type channelWork struct {
		channel string
		repos   []string
		pkgs    []string
	}
	var work []channelWork
	total := 0
	for _, ch := range channels {
		repos := channelRepos(tree, ch)
		if len(repos) == 0 {
			if opts.All {
				continue
			}
			return nil, fmt.Errorf("%s: channel %s has no core/main/desktop repos", tree, ch)
		}
		pkgs := opts.Packages
		if len(pkgs) == 0 {
			if opts.Apply && !opts.AllPackages {
				return nil, fmt.Errorf("bump --apply needs a package name")
			}
			pkgs, err = scanPackages(repos)
			if err != nil {
				return nil, err
			}
		}
		work = append(work, channelWork{channel: ch, repos: repos, pkgs: pkgs})
		total += len(pkgs)
	}
	reportProgress(opts, Progress{Stage: "scan-start", Total: total})
	checked := 0
	var plans []*Plan
	for _, w := range work {
		for _, pkg := range w.pkgs {
			checked++
			reportProgress(opts, Progress{
				Stage: "scan", Channel: w.channel, Package: pkg, Index: checked, Total: total,
			})
			p, err := planOne(ctx, tree, w.channel, w.repos, pkg, opts)
			if err != nil {
				if !opts.AllPackages {
					reportProgress(opts, Progress{Stage: "scan-done", Total: total})
					return nil, err
				}
				// A bulk run must not stop at one recipe with an
				// unreachable or malformed upstream. Record it and
				// continue; the summary shows what was skipped.
				p = &Plan{
					Tree: tree, Channel: w.channel, Package: pkg,
					Status: StatusError, Note: err.Error(),
				}
			}
			plans = append(plans, p)
			reportProgress(opts, Progress{
				Stage: "scanned", Channel: w.channel, Package: pkg, Index: checked, Total: total,
				Status: p.Status,
			})
		}
	}
	reportProgress(opts, Progress{Stage: "scan-done", Total: total})
	if opts.CheckDeps && !opts.Apply {
		for _, p := range plans {
			if p.Status != StatusUpdate {
				continue
			}
			if err := checkPlanSources(ctx, p, opts); err != nil {
				p.RequirementWarnings = append(p.RequirementWarnings, err.Error())
			}
		}
	}
	if opts.Apply && opts.Build && opts.CheckBuildDeps {
		if err := checkBuildDependencies(plans, opts.AllPackages); err != nil {
			return plans, err
		}
	}
	if opts.Apply {
		var prepareTargets []*Plan
		for _, p := range plans {
			if p.Status == StatusUpdate {
				prepareTargets = append(prepareTargets, p)
			}
		}
		var prepared []*Plan
		for i, p := range prepareTargets {
			reportProgress(opts, Progress{
				Stage: "prepare", Channel: p.Channel, Package: p.Package,
				Index: i + 1, Total: len(prepareTargets),
			})
			if err := preparePlan(ctx, p, opts); err != nil {
				if opts.AllPackages {
					// Nothing has been written yet. Leave this recipe
					// untouched and keep preparing the rest; a blocked
					// requirement is already recorded as StatusBlocked.
					if p.Status == StatusUpdate {
						p.Status = StatusError
					}
					p.Note = err.Error()
					reportProgress(opts, Progress{
						Stage: "prepared", Channel: p.Channel, Package: p.Package,
						Index: i + 1, Total: len(prepareTargets), Status: p.Status, Note: p.Note,
					})
					continue
				}
				reportProgress(opts, Progress{
					Stage: "prepared", Channel: p.Channel, Package: p.Package,
					Index: i + 1, Total: len(prepareTargets), Status: p.Status, Note: err.Error(),
				})
				return plans, err
			}
			prepared = append(prepared, p)
			reportProgress(opts, Progress{
				Stage: "prepared", Channel: p.Channel, Package: p.Package,
				Index: i + 1, Total: len(prepareTargets), Status: p.Status,
			})
		}
		var backups []backup
		for i, p := range prepared {
			reportProgress(opts, Progress{
				Stage: "write", Channel: p.Channel, Package: p.Package,
				Index: i + 1, Total: len(prepared),
			})
			bs, err := writePlan(p)
			if err != nil {
				restoreBackups(backups)
				return plans, err
			}
			backups = append(backups, bs...)
			if p.Companion != nil {
				bs, err := writePlan(p.Companion)
				if err != nil {
					restoreBackups(backups)
					return plans, err
				}
				backups = append(backups, bs...)
			}
		}
		for i, p := range prepared {
			if opts.Build {
				start := time.Now()
				reportProgress(opts, Progress{
					Stage: "build", Channel: p.Channel, Package: p.Package,
					Index: i + 1, Total: len(prepared),
				})
				if err := buildPlan(p, opts); err != nil {
					reportProgress(opts, Progress{
						Stage: "build-failed", Channel: p.Channel, Package: p.Package,
						Index: i + 1, Total: len(prepared), Note: err.Error(),
					})
					restoreBackups(backups)
					return plans, err
				}
				if p.Companion != nil {
					if err := buildPlan(p.Companion, opts); err != nil {
						reportProgress(opts, Progress{
							Stage: "build-failed", Channel: p.Channel, Package: p.Companion.Package,
							Index: i + 1, Total: len(prepared), Note: err.Error(),
						})
						restoreBackups(backups)
						return plans, err
					}
					p.Companion.Built = true
				}
				p.Built = true
				reportProgress(opts, Progress{
					Stage: "built", Channel: p.Channel, Package: p.Package,
					Index: i + 1, Total: len(prepared), Elapsed: time.Since(start),
				})
			}
		}
		for _, p := range prepared {
			p.Applied = true
			if p.Companion != nil {
				p.Companion.Applied = true
			}
		}
	}
	if opts.Commit || opts.PR {
		reportProgress(opts, Progress{Stage: "commit"})
		if err := commitPlans(tree, plans, opts); err != nil {
			return plans, err
		}
		note := ""
		for _, p := range plans {
			if p.Applied {
				note = p.Branch
				if p.PRURL != "" {
					note = p.PRURL
				}
				break
			}
		}
		reportProgress(opts, Progress{Stage: "committed", Note: note})
	}
	return plans, nil
}

func resolveTree(explicit string) (string, error) {
	var candidates []string
	if explicit != "" {
		candidates = append(candidates, explicit)
	} else {
		if cfg, err := config.Load(); err == nil {
			if cfg.RecipeRoot != "" {
				candidates = append(candidates, cfg.RecipeRoot)
			}
			for _, repo := range cfg.BaseRepos {
				if t := treeFromRepo(repo); t != "" {
					candidates = append(candidates, t)
				}
			}
		}
		if wd, err := os.Getwd(); err == nil {
			candidates = append(candidates, wd)
		}
	}
	for _, c := range candidates {
		abs, err := filepath.Abs(c)
		if err != nil {
			continue
		}
		if isRecipeTree(abs) {
			return abs, nil
		}
	}
	if explicit != "" {
		return "", fmt.Errorf("%s: not a recipe tree root (expected <tree>/<channel>/core)", explicit)
	}
	return "", fmt.Errorf("cannot find the recipe tree; use --tree <dir>")
}

func isRecipeTree(dir string) bool {
	for _, ch := range config.Channels {
		if isDir(filepath.Join(dir, ch, "core")) {
			return true
		}
	}
	return false
}

func treeFromRepo(repo string) string {
	// <tree>/<channel>/<category>
	cat := filepath.Dir(repo)
	ch := filepath.Base(cat)
	if !config.ValidChannel(ch) {
		return ""
	}
	return filepath.Dir(cat)
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func selectChannels(tree string, opts Options) ([]string, error) {
	if opts.All {
		var out []string
		for _, ch := range config.Channels {
			if isDir(filepath.Join(tree, ch, "core")) {
				out = append(out, ch)
			}
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("%s: no stable/testing/unstable channels", tree)
		}
		return out, nil
	}
	ch := opts.Channel
	if ch == "" {
		cfg, err := config.Load()
		if err != nil {
			return nil, err
		}
		ch = cfg.Channel
	}
	if !config.ValidChannel(ch) {
		return nil, fmt.Errorf("invalid channel %q", ch)
	}
	if !isDir(filepath.Join(tree, ch, "core")) {
		return nil, fmt.Errorf("%s: channel %s is missing", tree, ch)
	}
	return []string{ch}, nil
}

func channelRepos(tree, ch string) []string {
	var out []string
	for _, cat := range []string{"core", "main", "desktop"} {
		p := filepath.Join(tree, ch, cat)
		if isDir(p) {
			out = append(out, p)
		}
	}
	return out
}

func scanPackages(repos []string) ([]string, error) {
	rs, err := recipe.ScanRepos(repos)
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for _, r := range rs {
		// Every recipe is considered. planOne uses update.conf when present
		// and otherwise infers a detector from version/sources; recipes that
		// cannot be inferred are reported as manual.
		keys[r.Key()] = true
	}
	var out []string
	for k := range keys {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

func loadRecipe(repos []string, pkg string) (*recipe.Recipe, error) {
	if strings.ContainsRune(pkg, '@') {
		return recipe.LoadCandidate(repos, pkg)
	}
	return recipe.Load(repos, pkg)
}

func planOne(ctx context.Context, tree, ch string, repos []string, pkg string, opts Options) (*Plan, error) {
	r, err := loadRecipe(repos, pkg)
	if err != nil {
		return nil, err
	}
	m, err := ReadMetadata(r.Dir)
	if err != nil {
		return nil, err
	}
	if !m.Present {
		if inferred, ok := InferMetadata(r); ok {
			m = inferred
		}
	}
	p := &Plan{
		Tree: tree, Channel: ch, Package: r.Name, Slot: r.Slot, Dir: r.Dir,
		Current: r.Version, Type: m.Type, Metadata: m, Recipe: r,
	}
	if m.Inferred {
		p.Note = "inferred from version and sources"
	}
	explicit := opts.Version
	if opts.Versions != nil {
		if v := opts.Versions[ch]; v != "" {
			explicit = v
		}
	}
	var cand *Candidate
	switch {
	case explicit != "":
		cand = &Candidate{Version: explicit}
		if len(m.SourceTemplates) > 0 {
			tag := ""
			if m.CurrentTag != "" {
				tag = strings.Replace(m.CurrentTag, r.Version, explicit, 1)
			}
			cand.Source = make([]string, len(m.SourceTemplates))
			for i, tmpl := range m.SourceTemplates {
				cand.Source[i] = expandTemplate(tmpl, m, explicit, tag, r.Name)
			}
		}
	case m.Type == TypeManual:
		p.Status = StatusManual
		p.Note = "no inferable upstream; add update.conf"
		if m.Present {
			p.Note = "TYPE=manual"
		}
		return p, nil
	case m.Type == TypeSelf:
		p.Status = StatusManual
		p.Note = "TYPE=self needs --source and a version"
		return p, nil
	default:
		d := NewDetector(opts.Cache)
		c, err := d.Detect(ctx, m, r.Version, r.Name)
		if errors.Is(err, ErrManual) {
			p.Status = StatusManual
			return p, nil
		}
		if errors.Is(err, ErrNoUpdate) {
			p.Status = StatusNoUpdate
			p.Note = "no matching upstream candidate"
			return p, nil
		}
		if err != nil {
			// A full scan (check or --all-packages) covers every recipe,
			// including upstreams that are temporarily unreachable. Report
			// those in the plan and keep going; an explicit package still
			// fails.
			if opts.AllPackages || (!opts.Apply && len(opts.Packages) == 0) {
				p.Status = StatusError
				p.Note = err.Error()
				return p, nil
			}
			return nil, fmt.Errorf("%s/%s: %w", ch, r.Key(), err)
		}
		cand = c
	}
	p.Candidate = cand.Version
	if cand.Version == "" {
		return nil, fmt.Errorf("%s/%s: empty candidate version", ch, r.Key())
	}
	if !m.Prerelease && version.IsPrerelease(cand.Version) {
		return nil, fmt.Errorf("%s/%s: %s is a prerelease; set PRERELEASE=1 to allow it", ch, r.Key(), cand.Version)
	}
	if m.Series != "" && m.Series != "mainline" && !version.HasSeriesPrefix(cand.Version, m.Series) {
		if !opts.AllowSeriesChange {
			return nil, fmt.Errorf("%s/%s: %s is outside SERIES=%s (use --allow-series-change)", ch, r.Key(), cand.Version, m.Series)
		}
		p.Note = "series changed from " + m.Series
	}
	if c := version.Compare(cand.Version, r.Version); c == 0 {
		if !opts.AcceptRetag {
			p.Status = StatusNoUpdate
			p.Note = "already at " + r.Version
			return p, nil
		}
		p.Note = "retag accepted; checksums will be recomputed"
	} else if c < 0 {
		if !opts.AllowDowngrade {
			p.Status = StatusDowngrade
			p.Note = fmt.Sprintf("candidate %s is older than %s", cand.Version, r.Version)
			return p, nil
		}
		p.Note = "downgrade allowed"
	}
	if m.Type == TypeSelf && opts.Source == "" {
		return nil, fmt.Errorf("%s/%s: TYPE=self needs --source <archive>", ch, r.Key())
	}
	if err := buildChanges(p, cand, opts); err != nil {
		return nil, fmt.Errorf("%s/%s: %w", ch, r.Key(), err)
	}
	p.Status = StatusUpdate
	return p, nil
}

var hardcodedSourceDir = regexp.MustCompile(`\$ZPKG_SRC/[A-Za-z0-9._+-]+-[0-9]`)

func buildChanges(p *Plan, cand *Candidate, opts Options) error {
	r := p.Recipe
	m := p.Metadata
	old := r.Version
	newVer := cand.Version

	// version
	vt, mode, exists, err := readText(filepath.Join(r.Dir, "version"))
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("missing version file")
	}
	nv, err := rewriteVersion(vt, newVer)
	if err != nil {
		return err
	}
	p.Changes = append(p.Changes, Change{
		Path: filepath.Join(r.Dir, "version"), Rel: "version", Data: []byte(nv), Mode: mode, Kind: "version",
	})

	// sources
	if len(r.Sources) > 0 {
		st, smode, sexists, err := readText(filepath.Join(r.Dir, "sources"))
		if err != nil {
			return err
		}
		if !sexists {
			return fmt.Errorf("recipe has sources but no sources file")
		}
		newURLs := cand.Source
		if len(newURLs) == 0 && len(m.SourceTemplates) > 0 {
			newURLs = make([]string, len(m.SourceTemplates))
			for i, tmpl := range m.SourceTemplates {
				newURLs[i] = expandTemplate(tmpl, m, newVer, cand.Tag, r.Name)
			}
		}
		ns, err := rewriteURLs(st, old, newVer, newURLs)
		if err != nil {
			return err
		}
		p.NewSources = sourceLines(ns)
		if len(p.NewSources) != len(r.Sources) {
			return fmt.Errorf("%d source URLs after rewrite for %d sources", len(p.NewSources), len(r.Sources))
		}
		if ns != st {
			p.Changes = append(p.Changes, Change{
				Path: filepath.Join(r.Dir, "sources"), Rel: "sources", Data: []byte(ns), Mode: smode, Kind: "sources",
			})
		}
	} else if len(cand.Source) > 0 {
		return fmt.Errorf("upstream candidate has %d sources but the recipe has none", len(cand.Source))
	}

	// build and hooks
	if m.BuildRewrite && !opts.NoBuildRewrite {
		for _, name := range []string{"build", "post_install", "post_remove"} {
			path := filepath.Join(r.Dir, name)
			text, mode, exists, err := readText(path)
			if err != nil {
				return err
			}
			if !exists {
				continue
			}
			nt, n := rewriteVersionText(text, old, newVer)
			if name == "build" && n == 0 && hardcodedSourceDir.MatchString(text) &&
				!strings.Contains(text, "$ZPKG_VERSION") {
				return fmt.Errorf("build has a hardcoded source directory; set BUILD_REWRITE=0 and update it manually")
			}
			if n > 0 {
				p.Changes = append(p.Changes, Change{
					Path: path, Rel: name, Data: []byte(nt), Mode: mode, Kind: name,
				})
			}
		}
	}

	// revision is channel-local and reset for a new upstream version.
	revPath := filepath.Join(r.Dir, "revision")
	if _, mode, exists, err := readText(revPath); err != nil {
		return err
	} else if exists && !opts.KeepRevision {
		p.Changes = append(p.Changes, Change{Path: revPath, Rel: "revision", Mode: mode, Delete: true, Kind: "revision"})
	}

	// TYPE=self ships an archive in the recipe directory.
	if m.Type == TypeSelf {
		target := expandTemplate(m.Archive, m, newVer, "", r.Name)
		p.ArchivePath = filepath.Join(r.Dir, target)
		matches, _ := filepath.Glob(filepath.Join(r.Dir, "zignos-zpkg-*.tar.xz"))
		for _, oldArchive := range matches {
			if oldArchive != p.ArchivePath {
				p.OldArchives = append(p.OldArchives, oldArchive)
			}
		}
	}

	// Companion (linux -> linux-headers) is planned with the same version
	// and source list.
	if m.Companion != "" {
		cp, err := planCompanion(p, cand, opts)
		if err != nil {
			return err
		}
		p.Companion = cp
	}
	return nil
}

func planCompanion(parent *Plan, cand *Candidate, opts Options) (*Plan, error) {
	repos := channelRepos(parent.Tree, parent.Channel)
	cr, err := loadRecipe(repos, parent.Metadata.Companion)
	if err != nil {
		return nil, fmt.Errorf("companion %s: %w", parent.Metadata.Companion, err)
	}
	cm, err := ReadMetadata(cr.Dir)
	if err != nil {
		return nil, err
	}
	cp := &Plan{
		Tree: parent.Tree, Channel: parent.Channel, Package: cr.Name, Slot: cr.Slot,
		Dir: cr.Dir, Current: cr.Version, Candidate: cand.Version, Type: cm.Type,
		Status: StatusUpdate, Metadata: cm, Recipe: cr, NewSources: parent.NewSources,
	}
	old := cr.Version
	newVer := cand.Version
	vt, mode, exists, err := readText(filepath.Join(cr.Dir, "version"))
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("companion %s: missing version file", cr.Name)
	}
	nv, err := rewriteVersion(vt, newVer)
	if err != nil {
		return nil, err
	}
	cp.Changes = append(cp.Changes, Change{Path: filepath.Join(cr.Dir, "version"), Rel: "version", Data: []byte(nv), Mode: mode, Kind: "version"})

	if len(parent.NewSources) > 0 && len(cr.Sources) > 0 {
		st, smode, _, err := readText(filepath.Join(cr.Dir, "sources"))
		if err != nil {
			return nil, err
		}
		ns, err := rewriteURLs(st, old, newVer, parent.NewSources)
		if err != nil {
			return nil, fmt.Errorf("companion %s: %w", cr.Name, err)
		}
		cp.Changes = append(cp.Changes, Change{Path: filepath.Join(cr.Dir, "sources"), Rel: "sources", Data: []byte(ns), Mode: smode, Kind: "sources"})
	}
	if cm.BuildRewrite && !opts.NoBuildRewrite {
		text, bmode, exists, err := readText(cr.Build)
		if err != nil {
			return nil, err
		}
		if exists {
			nt, n := rewriteVersionText(text, old, newVer)
			if n > 0 {
				cp.Changes = append(cp.Changes, Change{Path: cr.Build, Rel: "build", Data: []byte(nt), Mode: bmode, Kind: "build"})
			}
		}
	}
	revPath := filepath.Join(cr.Dir, "revision")
	if _, rmode, exists, err := readText(revPath); err != nil {
		return nil, err
	} else if exists && !opts.KeepRevision {
		cp.Changes = append(cp.Changes, Change{Path: revPath, Rel: "revision", Mode: rmode, Delete: true, Kind: "revision"})
	}
	return cp, nil
}

func sourceLines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out
}

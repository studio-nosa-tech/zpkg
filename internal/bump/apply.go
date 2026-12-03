package bump

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/studio-nosa-tech/zpkg/internal/build"
	"github.com/studio-nosa-tech/zpkg/internal/config"
	"github.com/studio-nosa-tech/zpkg/internal/hash"
	"github.com/studio-nosa-tech/zpkg/internal/recipe"
	"github.com/studio-nosa-tech/zpkg/internal/source"
)

type backup struct {
	path   string
	data   []byte
	mode   os.FileMode
	exists bool
}

func preparePlan(ctx context.Context, p *Plan, opts Options) error {
	if p.Status != StatusUpdate {
		return nil
	}
	if err := ensureClean(p.Tree, opts.Force); err != nil {
		return err
	}
	if p.Type == TypeSelf {
		if err := addSelfArchive(p, opts); err != nil {
			return err
		}
	}
	var parentSums []string
	var parentFetched []fetchedSource
	if len(p.Recipe.Sources) > 0 {
		sums, fetched, err := checksumSources(ctx, p, opts)
		if err != nil {
			return err
		}
		parentSums = sums
		parentFetched = fetched
		if err := addChecksumChange(p, sums); err != nil {
			return err
		}
	}
	if p.Companion != nil {
		// The companion shares the parent's source list and digests.
		if parentSums == nil {
			sums, fetched, err := checksumSources(ctx, p, opts)
			if err != nil {
				return err
			}
			parentSums = sums
			parentFetched = fetched
		}
		if err := addChecksumChange(p.Companion, parentSums); err != nil {
			return err
		}
	}
	if !opts.IgnoreRequirements {
		archives := archivePaths(parentFetched)
		if err := checkPlanRequirements(p, archives); err != nil {
			return err
		}
		if p.Companion != nil {
			if err := checkPlanRequirements(p.Companion, archives); err != nil {
				return err
			}
		}
	} else {
		p.Note = "requirements ignored"
	}
	return validatePlanTree(p)
}

func ensureClean(tree string, force bool) error {
	if force {
		return nil
	}
	if !isDir(filepath.Join(tree, ".git")) {
		return nil
	}
	out, err := gitOutput(tree, "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("check git status: %w", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		return fmt.Errorf("%s has uncommitted changes; commit/stash them or use --force", tree)
	}
	return nil
}

func cacheDir(opts Options) string {
	if opts.Cache != "" {
		return opts.Cache
	}
	if cfg, err := config.Load(); err == nil && cfg.Cache != "" {
		return cfg.Cache
	}
	return filepath.Join(os.TempDir(), "zpkg-bump-cache")
}

type fetchedSource struct {
	URL  string
	Name string // cache file name (URL basename or fragment)
	Path string
	Sum  string
}

func checksumSources(ctx context.Context, p *Plan, opts Options) ([]string, []fetchedSource, error) {
	fetched, err := fetchSources(ctx, p, opts)
	if err != nil {
		return nil, nil, err
	}
	sums := make([]string, len(fetched))
	for i := range fetched {
		sums[i] = fetched[i].Sum
	}
	return sums, fetched, nil
}

func fetchSources(ctx context.Context, p *Plan, opts Options) ([]fetchedSource, error) {
	urls := p.NewSources
	if len(urls) == 0 {
		text := ""
		for _, c := range p.Changes {
			if c.Kind == "sources" {
				text = string(c.Data)
			}
		}
		if text == "" {
			// Unchanged sources: read them from the recipe directory.
			if data, err := os.ReadFile(filepath.Join(p.Dir, "sources")); err == nil {
				text = string(data)
			}
		}
		urls = sourceLines(text)
	}
	if len(urls) == 0 {
		return nil, nil
	}
	cache := cacheDir(opts)
	srcDir := filepath.Join(cache, "sources")
	fetcher := newHTTPFetcher(cache)
	out := make([]fetchedSource, 0, len(urls))
	byName := map[string]int{}
	for _, u := range urls {
		name, err := source.CacheName(u)
		if err != nil {
			return nil, err
		}
		// Two sources with the same cache name would overwrite each other.
		// Preserve the earlier file before the new download replaces it.
		if j, ok := byName[name]; ok {
			old := filepath.Join(srcDir, name)
			copyPath, err := copyCachedFile(old, srcDir, name)
			if err != nil {
				return nil, err
			}
			out[j].Path = copyPath
		}
		path, err := source.FetchFreshWithClient(u, srcDir, fetcher.client)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", u, err)
		}
		sum, err := hash.File(path)
		if err != nil {
			return nil, err
		}
		byName[name] = len(out)
		out = append(out, fetchedSource{URL: u, Name: name, Path: path, Sum: sum})
	}
	_ = ctx
	return out, nil
}

func copyCachedFile(src, dir, name string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	safe := strings.NewReplacer("/", "_", "\\", "_").Replace(name)
	tmp, err := os.CreateTemp(dir, "."+safe+".copy-*")
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

func archivePaths(fetched []fetchedSource) []string {
	var out []string
	for _, f := range fetched {
		if source.IsArchive(f.Name) {
			out = append(out, f.Path)
		}
	}
	return out
}

func addChecksumChange(p *Plan, sums []string) error {
	path := filepath.Join(p.Dir, "checksums")
	text, mode, exists, err := readText(path)
	if err != nil {
		return err
	}
	if !exists {
		if len(sums) == 0 {
			return nil
		}
		return fmt.Errorf("%s: checksums file is missing", p.Package)
	}
	n, err := rewriteChecksums(text, sums)
	if err != nil {
		return fmt.Errorf("%s: %w", p.Package, err)
	}
	if n != text {
		n = refreshChecksumDate(n, time.Now().Format("2006-01-02"))
		for i := range p.Changes {
			if p.Changes[i].Kind == "checksums" {
				p.Changes[i].Data = []byte(n)
				return nil
			}
		}
		p.Changes = append(p.Changes, Change{Path: path, Rel: "checksums", Data: []byte(n), Mode: mode, Kind: "checksums"})
	}
	return nil
}

func addSelfArchive(p *Plan, opts Options) error {
	var data []byte
	switch {
	case strings.HasPrefix(opts.Source, "http://") || strings.HasPrefix(opts.Source, "https://"):
		fetcher := newHTTPFetcher(cacheDir(opts))
		path, err := source.FetchFreshWithClient(opts.Source, filepath.Join(cacheDir(opts), "sources"), fetcher.client)
		if err != nil {
			return err
		}
		data, err = os.ReadFile(path)
		if err != nil {
			return err
		}
	default:
		var err error
		data, err = os.ReadFile(opts.Source)
		if err != nil {
			return err
		}
	}
	if len(data) == 0 {
		return fmt.Errorf("%s: archive is empty", opts.Source)
	}
	p.ArchiveData = data
	for _, old := range p.OldArchives {
		p.Changes = append(p.Changes, Change{Path: old, Rel: filepath.Base(old), Delete: true, Kind: "old-archive"})
	}
	p.Changes = append(p.Changes, Change{
		Path: p.ArchivePath, Rel: filepath.Base(p.ArchivePath), Data: data, Mode: 0o644, Kind: "archive",
	})
	return nil
}

func validatePlanTree(p *Plan) error {
	if err := validateOne(p); err != nil {
		return err
	}
	if p.Companion != nil {
		if err := validateOne(p.Companion); err != nil {
			return err
		}
	}
	return nil
}

func validateOne(p *Plan) error {
	tmp, err := os.MkdirTemp("", "zpkg-bump-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	changed := map[string]Change{}
	for _, c := range p.Changes {
		changed[c.Rel] = c
	}
	for _, name := range []string{"version", "sources", "checksums", "build", "revision", "slot"} {
		if c, ok := changed[name]; ok {
			if c.Delete {
				continue
			}
			if err := os.WriteFile(filepath.Join(tmp, name), c.Data, c.Mode); err != nil {
				return err
			}
			continue
		}
		data, mode, exists, err := readText(filepath.Join(p.Dir, name))
		if err != nil {
			return err
		}
		if exists {
			if err := os.WriteFile(filepath.Join(tmp, name), []byte(data), mode); err != nil {
				return err
			}
		}
	}
	if _, err := recipe.LoadDir(tmp, p.Package); err != nil {
		return fmt.Errorf("%s: rewritten recipe is invalid: %w", p.Package, err)
	}
	return nil
}

func writePlan(p *Plan) ([]backup, error) {
	var backups []backup
	restore := func() {
		restoreBackups(backups)
	}
	for _, c := range p.Changes {
		b := backup{path: c.Path}
		raw, err := os.ReadFile(c.Path)
		if err != nil && !os.IsNotExist(err) {
			restore()
			return nil, err
		}
		if err == nil {
			b.data = raw
			b.exists = true
			if info, statErr := os.Stat(c.Path); statErr == nil {
				b.mode = info.Mode().Perm()
			}
		}
		backups = append(backups, b)
		if c.Delete {
			if b.exists {
				if err := os.Remove(c.Path); err != nil {
					restore()
					return nil, err
				}
			}
			continue
		}
		if err := writeFileAtomic(c.Path, c.Data, c.Mode); err != nil {
			restore()
			return nil, err
		}
	}
	return backups, nil
}

func restoreBackups(backups []backup) {
	for i := len(backups) - 1; i >= 0; i-- {
		b := backups[i]
		if b.exists {
			_ = writeFileAtomic(b.path, b.data, b.mode)
		} else {
			_ = os.Remove(b.path)
		}
	}
}

func buildPlan(p *Plan, opts Options) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	repos := channelRepos(p.Tree, p.Channel)
	cfg.Channel = p.Channel
	cfg.BaseRepos = repos
	cfg.Repos = repos
	cfg.ReposExplicit = true
	cfg.TreeRoot = p.Tree
	cfg.Cache = cacheDir(opts)
	if opts.NoSandbox {
		cfg.SandboxMode = "off"
	}
	if err := os.MkdirAll(cfg.Cache, 0o755); err != nil {
		return err
	}
	r, err := loadRecipe(repos, p.Package)
	if err != nil {
		return err
	}
	if _, err := build.Run(r, cfg); err != nil {
		return fmt.Errorf("%s: build failed: %w", p.Package, err)
	}
	p.Built = true
	return nil
}

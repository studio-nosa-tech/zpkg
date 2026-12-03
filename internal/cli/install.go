package cli

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/studio-nosa-tech/zpkg/internal/build"
	"github.com/studio-nosa-tech/zpkg/internal/config"
	"github.com/studio-nosa-tech/zpkg/internal/depspec"
	"github.com/studio-nosa-tech/zpkg/internal/install"
	"github.com/studio-nosa-tech/zpkg/internal/options"
	"github.com/studio-nosa-tech/zpkg/internal/pkgdb"
	"github.com/studio-nosa-tech/zpkg/internal/provenance"
	"github.com/studio-nosa-tech/zpkg/internal/recipe"
	"github.com/studio-nosa-tech/zpkg/internal/recipesig"
	"github.com/studio-nosa-tech/zpkg/internal/resolve"
	"github.com/studio-nosa-tech/zpkg/internal/world"
)

// metaFromRecipe captures the provenance of an install so later upgrades
// and queries do not need to re-read the recipe tree.
func videoCardsFor(r *recipe.Recipe, opts options.Options) []string {
	if !r.UsesVideoCards() {
		return nil
	}
	return append([]string{}, opts.VideoCards...)
}

func metaFromRecipe(r *recipe.Recipe, use, videoCards []string, channel string) *pkgdb.Meta {
	digest := ""
	if r.Dir != "" {
		digest, _ = provenance.RecipeDigest(r.Dir)
	}
	return &pkgdb.Meta{
		Schema:       pkgdb.Schema,
		Name:         r.Name,
		Version:      r.Version,
		Revision:     r.Revision,
		Slot:         r.Slot,
		Repo:         r.Repo,
		Channel:      channel,
		Arch:         runtime.GOARCH,
		Installed:    time.Now().UTC().Format(time.RFC3339),
		UseFlags:     append([]string{}, use...),
		VideoCards:   videoCards,
		Depends:      append([]string{}, r.Depends...),
		BuildDeps:    append([]string{}, r.MakeDepends...),
		PostDepends:  append([]string{}, r.PostDepends...),
		RebuildAfter: append([]string{}, r.RebuildAfter...),
		Provides:     append([]string{}, r.Provides...),
		Conflicts:    append([]string{}, r.Conflicts...),
		RecipeDigest: digest,
	}
}

// recipeTreeOrigin finds the recipe tree root (official channel tree or the
// overlay that owns the recipe) and returns its signed manifest provenance.
func recipeTreeOrigin(r *recipe.Recipe, cfg config.Config) (root, keyID string, generation int64) {
	root = cfg.TreeRoot
	if ov := cfg.OverlayForRepo(r.Repo); ov != nil {
		root = ov.Dir
	}
	if root == "" {
		root = filepath.Dir(filepath.Dir(r.Dir))
	}
	m, err := recipesig.ReadManifest(root)
	if err != nil {
		return root, "", 0
	}
	return root, m.KeyID, m.Generation
}

// installJob is one package in the resolved install order. target marks a
// package named on the command line (dependencies are pulled in by resolve).
type installJob struct {
	key       string
	r         *recipe.Recipe
	target    bool
	bootstrap bool // first build runs without rebuild_after deps
}

// cmdBuildInstall builds each package in dependency order, skipping already
// installed ones (unless force), optionally installing as it goes.
func cmdBuildInstall(targets []string, doInstall bool, o installOptions) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if o.channel != "" {
		if err := config.ApplyChannel(&cfg, o.channel); err != nil {
			return err
		}
	}
	if o.noSandbox {
		cfg.SandboxMode = "off"
	}
	if err := requireRepos(cfg); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.Cache, 0o755); err != nil {
		return err
	}
	res, err := resolvePlan(cfg, targets)
	if err != nil {
		return err
	}
	targetSet := map[string]bool{}
	for _, key := range res.Targets {
		if key != "" {
			targetSet[key] = true
		}
	}
	o.applied = map[string]bool{}
	o.bootstrapPending = map[string]bool{}
	if err := installResolved(cfg, res, nil, targetSet, doInstall, o); err != nil {
		return err
	}
	if doInstall {
		return bootstrapRebuild(cfg, res, o)
	}
	return nil
}

// installResolved builds and installs a pre-resolved plan. handleKeys limits
// the job list to a subset of res.Order (nil means every selected package);
// targetKeys marks the packages that are explicit targets for force/world
// handling. upgrade uses handleKeys to install new dependencies first and
// changed packages later without re-resolving (which could pick different
// candidates).
func installResolved(cfg config.Config, res *resolve.Result, handleKeys, targetKeys map[string]bool, doInstall bool, o installOptions) error {
	db := pkgdb.DB{Dir: cfg.DB}
	recs, err := installedRecs(cfg)
	if err != nil {
		return err
	}
	installed := map[string]string{}
	recByKey := map[string]*pkgdb.Rec{}
	for _, rec := range recs {
		k := pkgdb.SlotKey(rec.Name, rec.Slot)
		installed[k] = rec.VersionString()
		recByKey[k] = rec
	}
	if o.applied == nil {
		o.applied = map[string]bool{}
	}
	if o.bootstrapPending == nil {
		o.bootstrapPending = map[string]bool{}
	}

	// Collect every recipe first: the pre-build plan and the "(i of n)" in
	// the progress markers need the list of packages that will actually be
	// handled (skipped ones do not count).
	var jobs []installJob
	for _, key := range res.Order {
		if handleKeys != nil && !handleKeys[key] {
			continue
		}
		c := res.Selected[key]
		if c == nil {
			continue
		}
		r := c.Recipe
		if r == nil {
			// Installed outside the recipe tree: it satisfies dependencies
			// but there is nothing to rebuild.
			if o.force || o.clean || o.reproCheck {
				return fmt.Errorf("%s: installed but no recipe is available; cannot rebuild", key)
			}
			phase("Skipping %s (installed, no recipe)", key)
			continue
		}
		// A record exists for this package key: it is an upgrade. Other
		// slots of the same name stay installed (that is the point of
		// slots). With force every selected package is rebuilt and
		// reinstalled.
		// --clean/--repro-check are explicit "build it now" requests even if
		// the package is installed, because a cached binpkg would hide the
		// source build they are meant to exercise.
		explicitBuild := (o.clean || o.reproCheck) && targetKeys[key]
		have, installedHere := installed[key]
		metaChanged := false
		if installedHere {
			if rec := recByKey[key]; rec != nil {
				metaChanged = resolve.MetadataChanged(c, rec, cfg.Options)
			}
		}
		// rebuild_after is a trigger, not a build dependency. If any trigger
		// is not installed yet, the first build runs without it and the final
		// rebuild happens after the whole transaction.
		pending := len(c.RebuildAfter) > 0 &&
			!installedSatisfies(installed, c.RebuildAfter) &&
			selectedSatisfies(res, c.RebuildAfter)
		if pending {
			o.bootstrapPending[key] = true
		}
		// Dependencies are skipped only when the selected version and its
		// metadata are already installed. A dependency that must change to
		// satisfy a version constraint is rebuilt like a target.
		skip := installedHere && have == c.Version && !metaChanged &&
			!(o.force && targetKeys[key]) && !explicitBuild
		if skip {
			phase("Skipping %s (already installed)", pkgLabel(r))
			continue
		}
		jobs = append(jobs, installJob{key: key, r: r, target: targetKeys[key], bootstrap: pending})
	}

	if len(jobs) > 0 && !o.skipPlan {
		entries := make([]planEntry, len(jobs))
		for i, jb := range jobs {
			opts := cfg.Options.ForPackage(jb.r.Name)
			entry := planEntry{
				label:  pkgLabel(jb.r),
				use:    useString(jb.r, opts.Use),
				target: jb.target,
			}
			if jb.r.UsesVideoCards() {
				entry.usesVideoCards = true
				entry.videoCards = strings.Join(opts.VideoCards, " ")
			}
			entries[i] = entry
		}
		switch {
		case o.pretend && doInstall:
			printPlan(entries, "would be installed")
		case o.pretend:
			printPlan(entries, "would be built")
		case doInstall:
			printPlan(entries, "will be installed")
		default:
			printPlan(entries, "will be built")
		}
	}
	if o.pretend {
		return nil
	}

	var staged []preparedInstall
	var sourceResults []*build.Result
	for i, jb := range jobs {
		r := jb.r
		label := pkgLabel(r)
		start := time.Now()
		opts := cfg.Options.ForPackage(r.Name)

		var res *build.Result
		// --clean and --repro-check require a fresh source build. A first
		// bootstrap build must also come from source so it cannot pick up a
		// cached artifact that was built with the rebuild_after packages.
		if !o.clean && !o.reproCheck && !jb.bootstrap {
			res = build.LoadBinpkg(r, cfg)
			if res == nil {
				// No local cache hit: try a configured binary package
				// repository before falling back to a source build. Signature,
				// rollback and digest failures are hard errors.
				var repoErr error
				res, repoErr = build.LoadRepoBinpkg(r, cfg)
				if repoErr != nil {
					return repoErr
				}
			}
		}
		fromBinpkg := res != nil
		reproChecked := false
		if res == nil {
			if o.clean || o.reproCheck {
				if err := build.CleanWork(r, cfg); err != nil {
					return err
				}
			}
			phase("Building %s", label)
			res, err = build.Run(r, cfg)
			if err != nil {
				return err
			}
			phase("Built %s (%d files) in %s", label, len(res.Entries), elapsed(time.Since(start)))
			if _, envHash, envCount := provenance.InstalledEnvironment(db); envCount > 0 {
				res.BuildEnvHash, res.BuildEnvCount = envHash, envCount
			}
			sourceResults = append(sourceResults, res)
			// Old work dirs of the same package are always stale once a new
			// build succeeds; KEEP_WORKDIR only preserves the current one.
			if err := build.CleanOldWork(r, cfg); err != nil {
				fmt.Fprintln(os.Stderr, "zpkg: warning: clean old workdir:", err)
			}
			if !jb.bootstrap && (cfg.BuildBinpkg || o.reproCheck) {
				if _, err := build.PackBinpkg(r, res, cfg.Cache, opts.HashFor(r.UsesVideoCards()), cfg.Channel); err != nil {
					fmt.Fprintln(os.Stderr, "zpkg: binpkg pack failed:", err)
				} else {
					phase("Packed binpkg %s", res.ArtifactPath)
				}
			}
			if err := build.CleanOldBinpkgs(r, cfg); err != nil {
				fmt.Fprintln(os.Stderr, "zpkg: warning: clean old binpkgs:", err)
			}
			if o.reproCheck {
				firstHash := res.ArtifactSHA256
				if err := build.CleanWork(r, cfg); err != nil {
					return err
				}
				phase("Rebuilding %s for reproducibility check", label)
				second, err := build.Run(r, cfg)
				if err != nil {
					return err
				}
				if _, envHash, envCount := provenance.InstalledEnvironment(db); envCount > 0 {
					second.BuildEnvHash, second.BuildEnvCount = envHash, envCount
				}
				if _, err := build.PackBinpkg(r, second, cfg.Cache, opts.HashFor(r.UsesVideoCards()), cfg.Channel); err != nil {
					return err
				}
				diffs := diffEntries(res.Entries, second.Entries)
				if len(diffs) > 0 {
					limit := len(diffs)
					if limit > 20 {
						limit = 20
					}
					return fmt.Errorf("%s: build is not reproducible (%d differences):\n  %s",
						label, len(diffs), strings.Join(diffs[:limit], "\n  "))
				}
				phase("Reproducible: %s (manifest matches, artifact %s)", label, second.ArtifactSHA256)
				if firstHash != second.ArtifactSHA256 {
					fmt.Fprintf(os.Stderr, "zpkg: note: manifest matches but binpkg bytes differ (first %s, second %s)\n", firstHash, second.ArtifactSHA256)
				}
				res = second
				reproChecked = true
				if !cfg.BuildBinpkg {
					if err := build.RemoveCurrentBinpkg(r, cfg); err != nil {
						fmt.Fprintln(os.Stderr, "zpkg: warning: remove repro-check binpkg:", err)
					} else {
						res.ArtifactPath = ""
					}
				}
			}
		}
		meta := metaFromRecipe(r, opts.Use, videoCardsFor(r, opts), cfg.Channel)
		meta.Overlay = cfg.OverlayName(r.Repo)
		meta.Origin = res.OriginKind
		meta.OriginRepo = res.OriginRepo
		meta.OriginKeyID = res.OriginKeyID
		meta.OriginGeneration = res.OriginGeneration
		meta.OriginIndexSHA256 = res.OriginIndexSHA256
		meta.OriginPkgSHA256 = res.OriginPkgSHA256
		meta.BuildSandbox = res.Sandbox
		if res.Sandbox != "" {
			if res.Network {
				meta.BuildNetwork = "on"
			} else {
				meta.BuildNetwork = "off"
			}
		}
		meta.BuildEnvHash = res.BuildEnvHash
		meta.BuildEnvCount = res.BuildEnvCount
		if meta.Origin == "source" {
			// The recipe tree itself may have been synced from a signed
			// manifest; record that signer as the source provenance.
			if root, keyID, generation := recipeTreeOrigin(r, cfg); keyID != "" {
				meta.OriginRepo = root
				meta.OriginKeyID = keyID
				meta.OriginGeneration = generation
			}
		}
		info := provenanceForBuild(db, cfg, r, res, meta)
		info.Build.ReproducibleCheck = reproChecked
		if info.Build.Origin == "source" {
			// Provenance and SBOM sidecars live next to the binary package
			// for consumers that never install it.
			if err := writeArtifactProvenance(cfg, res, info); err != nil {
				fmt.Fprintln(os.Stderr, "zpkg: provenance write failed:", err)
			}
		}
		if !doInstall {
			phase("Destroot %s", res.Destroot)
			continue
		}
		p := preparedInstall{
			key: jb.key, r: r, res: res, meta: meta, info: info, label: label,
			fromBinpkg: fromBinpkg, index: i, total: len(jobs),
		}
		if o.deferInstall {
			// Upgrade mode: build everything first so a build failure
			// leaves the installed system untouched.
			staged = append(staged, p)
			continue
		}
		if err := applyPrepared(p, cfg, db, targetKeys, o); err != nil {
			return err
		}
		o.applied[jb.key] = true
	}
	for _, p := range staged {
		if err := applyPrepared(p, cfg, db, targetKeys, o); err != nil {
			return err
		}
		o.applied[p.key] = true
	}
	if !cfg.KeepSources {
		for _, res := range sourceResults {
			if err := build.RemoveSourceArchives(res, cfg.Cache); err != nil {
				fmt.Fprintln(os.Stderr, "zpkg: warning: remove source archive:", err)
			}
		}
	}
	return nil
}

// bootstrapRebuild performs the final build for packages that had a
// rebuild_after package installed in this transaction. It runs after all
// normal installs so the trigger packages are present in the build root.
func bootstrapRebuild(cfg config.Config, res *resolve.Result, o installOptions) error {
	if o.pretend || o.reproCheck {
		return nil
	}
	owners := map[string]bool{}
	for key := range o.bootstrapPending {
		owners[key] = true
	}
	for key, c := range res.Selected {
		if c == nil || c.Recipe == nil || len(c.RebuildAfter) == 0 {
			continue
		}
		// A package built with its trigger already present is final.
		if o.applied[key] && !o.bootstrapPending[key] {
			continue
		}
		if appliedSatisfies(o.applied, res, c.RebuildAfter) {
			owners[key] = true
		}
	}
	if len(owners) == 0 {
		return nil
	}
	keys := make([]string, 0, len(owners))
	for key := range owners {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	phase("Rebuilding %d package(s) after postdepends", len(keys))
	err := installResolved(cfg, res, owners, owners, true, installOptions{
		force: true, clean: true, asdeps: true, skipPlan: true,
		noSandbox: o.noSandbox, channel: o.channel,
		applied: map[string]bool{}, bootstrapPending: map[string]bool{},
	})
	if err != nil {
		return fmt.Errorf("postdepends rebuild failed: %w", err)
	}
	return nil
}

// preparedInstall is one built package waiting to be applied. It exists so
// "zpkg upgrade" can finish every build before touching the live system.
type preparedInstall struct {
	key        string
	r          *recipe.Recipe
	res        *build.Result
	meta       *pkgdb.Meta
	info       *provenance.Info
	label      string
	fromBinpkg bool
	index      int
	total      int
}

func applyPrepared(p preparedInstall, cfg config.Config, db pkgdb.DB, targetSet map[string]bool, o installOptions) error {
	if p.fromBinpkg {
		phase("Installing (%d of %d) %s (binpkg)", p.index+1, p.total, p.label)
	} else {
		phase("Installing (%d of %d) %s", p.index+1, p.total, p.label)
	}
	rec := &pkgdb.Rec{
		Name:     p.r.Name,
		Slot:     p.r.Slot,
		Version:  p.r.Version,
		Revision: p.r.Revision,
		Entries:  p.res.Entries,
		Meta:     p.meta,
	}
	if err := install.Apply(rec, p.res.Destroot, cfg.Root, db); err != nil {
		return err
	}
	if err := writeInstalledProvenance(cfg, db, p.r, p.info); err != nil {
		fmt.Fprintln(os.Stderr, "zpkg: provenance write failed:", err)
	}
	// Only packages named on the command line (or the providers chosen
	// for virtual targets) become world members; dependencies are
	// tracked but not part of the world set.
	if targetSet[pkgdb.SlotKey(p.r.Name, p.r.Slot)] && !o.asdeps {
		if err := world.Add(cfg.DB, pkgdb.SlotKey(p.r.Name, p.r.Slot)); err != nil {
			return err
		}
	}
	if err := runHook(cfg, p.r, "post_install"); err != nil {
		return err
	}
	refreshLdconfig(cfg)
	phase("Installed %s", p.label)
	if !cfg.KeepWorkdir {
		if err := build.CleanWork(p.r, cfg); err != nil {
			fmt.Fprintln(os.Stderr, "zpkg: warning: clean workdir:", err)
		}
	}
	return nil
}

func cmdRemove(args []string) error {
	force := false
	var names []string
	for _, a := range args {
		switch a {
		case "-f", "--force":
			force = true
		default:
			if strings.HasPrefix(a, "-") {
				return fmt.Errorf("unknown option %q", a)
			}
			names = append(names, a)
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("usage: zpkg remove [-f] <pkg[@slot]>...")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	db := pkgdb.DB{Dir: cfg.DB}
	if !force {
		dependents, err := reverseDependents(cfg, db, names)
		if err != nil {
			return err
		}
		if len(dependents) > 0 {
			return fmt.Errorf("cannot remove %s: required by %s (use -f to override)",
				strings.Join(names, " "), strings.Join(dependents, ", "))
		}
	}
	for i, arg := range names {
		name, slot := pkgdb.SplitKey(arg)
		explicitSlot := strings.ContainsRune(arg, '@')
		phase("Removing (%d of %d) %s", i+1, len(names), arg)
		// The recipe may be gone from the tree; hooks are best-effort.
		var r *recipe.Recipe
		if explicitSlot {
			r, _ = recipe.LoadCandidate(cfg.Repos, pkgdb.SlotKey(name, slot))
			if err := install.RemoveSlot(name, slot, cfg.Root, db); err != nil {
				return err
			}
		} else {
			r, _ = recipe.Load(cfg.Repos, name)
			if err := install.Remove(name, cfg.Root, db); err != nil {
				return err
			}
		}
		if err := removeWorldEntry(cfg, name, arg, explicitSlot); err != nil {
			return err
		}
		if r != nil {
			if err := runHook(cfg, r, "post_remove"); err != nil {
				return err
			}
		}
		refreshLdconfig(cfg)
		phase("Removed %s", arg)
	}
	return nil
}

// removeWorldEntry drops the exact key for an explicit slot removal, or
// every world entry of the package when all slots are removed.
func removeWorldEntry(cfg config.Config, name, arg string, explicitSlot bool) error {
	if explicitSlot {
		return world.Remove(cfg.DB, arg)
	}
	entries, err := world.Read(cfg.DB)
	if err != nil {
		return err
	}
	for _, w := range entries {
		wn, _ := pkgdb.SplitKey(w)
		if wn == name {
			if err := world.Remove(cfg.DB, w); err != nil {
				return err
			}
		}
	}
	return nil
}

// runHook executes a recipe hook (<recipe>/post_install, post_remove) with
// the package environment. When the target root is runnable we chroot into
// it (so /etc paths mean the target); a live root runs the hook directly,
// and a bare test/seed root runs it on the host with ZPKG_ROOT set.
func runHook(cfg config.Config, r *recipe.Recipe, hook string) error {
	scriptPath := filepath.Join(r.Dir, hook)
	script, err := os.ReadFile(scriptPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	slot := r.Slot
	if slot == "" {
		slot = "0"
	}
	env := []string{
		"ZPKG_NAME=" + r.Name,
		"ZPKG_SLOT=" + slot,
		"ZPKG_VERSION=" + r.FullVersion(),
		"ZPKG_ROOT=" + cfg.Root,
		"ZPKG_USE=" + strings.Join(cfg.Options.ForPackage(r.Name).Use, " "),
		"ZPKG_VIDEO_CARDS=" + strings.Join(cfg.Options.ForPackage(r.Name).VideoCards, " "),
	}

	var cmd *exec.Cmd
	switch {
	case cfg.Root == "/":
		args := append([]string{"/usr/bin/env"}, env...)
		args = append(args, "/usr/bin/bash", "-s")
		cmd = exec.Command(args[0], args[1:]...)
	case fileExists(filepath.Join(cfg.Root, "usr", "bin", "bash")):
		args := append([]string{cfg.Root, "/usr/bin/env"}, env...)
		args = append(args, "/usr/bin/bash", "-s")
		cmd = exec.Command("chroot", args...)
	default:
		args := append([]string{"env"}, env...)
		args = append(args, "bash", "-s")
		cmd = exec.Command(args[0], args[1:]...)
	}
	cmd.Stdin = bytes.NewReader(script)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %s hook failed: %w (the package is already installed)", r.Name, hook, err)
	}
	return nil
}

// refreshLdconfig updates the shared library cache after install/remove.
// It is best-effort: a cross-build root without a runnable loader is skipped.
func refreshLdconfig(cfg config.Config) {
	lc := filepath.Join(cfg.Root, "usr", "sbin", "ldconfig")
	if !fileExists(lc) {
		return
	}
	var cmd *exec.Cmd
	switch {
	case cfg.Root == "/":
		cmd = exec.Command("/usr/sbin/ldconfig")
	case fileExists(filepath.Join(cfg.Root, "usr", "bin", "bash")):
		cmd = exec.Command("chroot", cfg.Root, "/usr/sbin/ldconfig")
	default:
		return
	}
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "zpkg: ldconfig failed: %v\n", err)
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// installedSatisfies reports whether every atom is satisfied by an installed
// package version.
func installedSatisfies(installed map[string]string, atoms []depspec.Atom) bool {
	for _, a := range atoms {
		ok := false
		for key, ver := range installed {
			name, slot := pkgdb.SplitKey(key)
			if a.Name != name {
				continue
			}
			if a.Slot != "" && a.Slot != slot {
				continue
			}
			if a.Matches(ver) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// appliedSatisfies reports whether every atom is satisfied by a package
// installed during this transaction.
func appliedSatisfies(applied map[string]bool, res *resolve.Result, atoms []depspec.Atom) bool {
	for _, a := range atoms {
		ok := false
		for key := range applied {
			c := res.Selected[key]
			if c == nil {
				continue
			}
			if a.Name != c.Name && !candidateProvides(c, a.Name) {
				continue
			}
			if a.Slot != "" && a.Slot != c.Slot {
				continue
			}
			if a.Matches(c.Version) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// selectedSatisfies reports whether every atom has a selected candidate.
// rebuild_after must not trigger a rebuild when the trigger package is not
// part of this plan at all.
func selectedSatisfies(res *resolve.Result, atoms []depspec.Atom) bool {
	for _, a := range atoms {
		ok := false
		for _, c := range res.Selected {
			if c == nil {
				continue
			}
			if a.Name != c.Name && !candidateProvides(c, a.Name) {
				continue
			}
			if a.Slot != "" && a.Slot != c.Slot {
				continue
			}
			if a.Matches(c.Version) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func candidateProvides(c *resolve.Candidate, name string) bool {
	for _, p := range c.Provides {
		if p.Name == name {
			return true
		}
	}
	return false
}

// cmdRecover repairs the state left by an interrupted install or removal.
func cmdRecover() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	db := pkgdb.DB{Dir: cfg.DB}
	msg, err := install.Recover(cfg.Root, db)
	if err != nil {
		return err
	}
	if msg == "" {
		fmt.Println("no interrupted transaction")
		return nil
	}
	fmt.Println(msg)
	return nil
}

// cmdMkIndex writes index.json for a binary package repository directory.
// With no argument the local binpkg cache is indexed, so the same command
// both seeds a private repository and prepares the cache for copying.
func cmdMkIndex(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	defaultDir := filepath.Join(cfg.Cache, "binpkgs")
	dir, opts, err := parseIndexArgs(args, defaultDir)
	if err != nil {
		return err
	}
	n, err := build.MakeIndexWithOptions(dir, opts)
	if err != nil {
		return err
	}
	fmt.Printf("indexed %d packages in %s\n", n, dir)
	printIndexSummary(dir)
	return nil
}

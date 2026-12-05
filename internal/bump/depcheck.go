package bump

import (
	"fmt"
	"sort"
	"strings"

	"github.com/studio-nosa-tech/zpkg/internal/config"
	"github.com/studio-nosa-tech/zpkg/internal/depspec"
	"github.com/studio-nosa-tech/zpkg/internal/options"
	"github.com/studio-nosa-tech/zpkg/internal/pkgdb"
	"github.com/studio-nosa-tech/zpkg/internal/recipe"
)

// installedPackage is the subset of an installed package record needed to
// check recipe dependencies without loading the full resolver.
type installedPackage struct {
	name     string
	slot     string
	version  string
	use      []string
	provides []depspec.Atom
}

// checkBuildDependencies verifies that every updated recipe's depends and
// makedepends are present before --apply --build starts. A bulk run marks
// affected recipes blocked and keeps going; an explicit package fails with
// the missing atoms and an install hint.
func checkBuildDependencies(plans []*Plan, allPackages bool) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("check build dependencies: %w", err)
	}
	installed, err := loadInstalledPackages(pkgdb.DB{Dir: cfg.DB})
	if err != nil {
		return fmt.Errorf("check build dependencies: %w", err)
	}

	var failures []string
	var allNames []string
	for _, p := range plans {
		if p.Status != StatusUpdate || p.Recipe == nil {
			continue
		}
		missing, err := missingDependencies(p.Recipe, cfg.Options.ForPackage(p.Package), installed)
		if err != nil {
			if allPackages {
				p.Status = StatusBlocked
				p.Note = err.Error()
				continue
			}
			return fmt.Errorf("%s/%s: %w", p.Channel, p.Package, err)
		}
		if len(missing) == 0 {
			continue
		}
		atoms := joinAtoms(missing)
		names := atomNames(missing)
		if allPackages {
			p.Status = StatusBlocked
			p.Note = "missing build dependencies: " + atoms
			if len(names) > 0 {
				p.Note += " (install: zpkg install " + strings.Join(names, " ") + ")"
			}
			continue
		}
		failures = append(failures, fmt.Sprintf("%s/%s: %s", p.Channel, p.Package, atoms))
		allNames = append(allNames, names...)
	}
	if len(failures) == 0 {
		return nil
	}
	hint := ""
	if names := uniqueSorted(allNames); len(names) > 0 {
		hint = "; install with: zpkg install " + strings.Join(names, " ")
	}
	return fmt.Errorf("missing build dependencies: %s%s", strings.Join(failures, "; "), hint)
}

func loadInstalledPackages(db pkgdb.DB) ([]installedPackage, error) {
	refs, err := db.List()
	if err != nil {
		return nil, err
	}
	out := make([]installedPackage, 0, len(refs))
	for _, ref := range refs {
		rec, err := db.Get(ref.Name, ref.Slot)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ref.String(), err)
		}
		p := installedPackage{
			name: rec.Name, slot: rec.Slot, version: rec.VersionString(),
		}
		if p.slot == "" {
			p.slot = "0"
		}
		if rec.Meta != nil {
			p.use = append([]string{}, rec.Meta.UseFlags...)
			for _, raw := range rec.Meta.Provides {
				a, err := depspec.ParseProvided(raw)
				if err == nil {
					p.provides = append(p.provides, a)
				}
			}
		}
		out = append(out, p)
	}
	return out, nil
}

func missingDependencies(r *recipe.Recipe, o options.Options, installed []installedPackage) ([]depspec.Atom, error) {
	raws := make([]string, 0, len(r.Depends)+len(r.MakeDepends))
	raws = append(raws, r.Depends...)
	raws = append(raws, r.MakeDepends...)
	var missing []depspec.Atom
	for _, raw := range raws {
		a, err := depspec.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: dependency %q: %w", r.Name, raw, err)
		}
		if !atomActive(a, o) {
			continue
		}
		if installedSatisfiesAtom(a, installed) {
			continue
		}
		missing = append(missing, a)
	}
	return missing, nil
}

func atomActive(a depspec.Atom, o options.Options) bool {
	if a.Condition == "" {
		return true
	}
	enabled := false
	if card, ok := strings.CutPrefix(a.Condition, "video_cards_"); ok {
		enabled = o.VideoCardEnabled(card)
	} else {
		enabled = o.Enabled(a.Condition)
	}
	return enabled != a.Negated
}

func installedSatisfiesAtom(a depspec.Atom, installed []installedPackage) bool {
	for _, p := range installed {
		if a.Slot != "" && a.Slot != p.slot {
			continue
		}
		if p.name == a.Name && a.Matches(p.version) && useSatisfied(p, a) {
			return true
		}
		if a.Slot != "" {
			// provides entries have no slot, so they cannot satisfy a
			// slot-qualified atom.
			continue
		}
		for _, provided := range p.provides {
			if provided.Name != a.Name {
				continue
			}
			v := provided.Version
			if v == "" {
				v = p.version
			}
			if a.Matches(v) && useSatisfied(p, a) {
				return true
			}
		}
	}
	return false
}

func useSatisfied(p installedPackage, a depspec.Atom) bool {
	for _, u := range a.Use {
		enabled := hasInstalledFlag(p.use, u.Flag)
		if !enabled && u.Enabled {
			if u.Optional {
				continue
			}
			return false
		}
		if enabled && !u.Enabled {
			return false
		}
	}
	return true
}

func hasInstalledFlag(flags []string, flag string) bool {
	for _, f := range flags {
		if f == flag {
			return true
		}
	}
	return false
}

func joinAtoms(atoms []depspec.Atom) string {
	out := make([]string, 0, len(atoms))
	for _, a := range atoms {
		out = append(out, a.String())
	}
	return strings.Join(out, ", ")
}

func atomNames(atoms []depspec.Atom) []string {
	var names []string
	for _, a := range atoms {
		if a.Name != "" {
			names = append(names, a.Name)
		}
	}
	return uniqueSorted(names)
}

func uniqueSorted(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

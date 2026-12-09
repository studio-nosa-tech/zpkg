package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"

	"github.com/studio-nosa-tech/zpkg/internal/config"
	"github.com/studio-nosa-tech/zpkg/internal/depspec"
	"github.com/studio-nosa-tech/zpkg/internal/install"
	"github.com/studio-nosa-tech/zpkg/internal/pkgdb"
	"github.com/studio-nosa-tech/zpkg/internal/world"
)

const orphansUsage = `Usage:
  zpkg orphans [--json]
  zpkg orphans --prune [-y] [--json]

List installed packages that are not reachable from the world set. The
world closure follows the runtime dependencies (depends and postdepends)
recorded in each installed package's metadata, including provides. The
scan covers every installed slot, not only packages that appeared in a
previous upgrade closure.

  --prune  remove orphaned packages; dependents are removed before their
           dependencies. Packages with a dependent outside the orphan set
           are never removed.
  -y       actually prune (without it --prune prints the plan only)
  --json   machine-readable output
`

type orphanEntry struct {
	Key        string   `json:"key"`
	Version    string   `json:"version"`
	RequiredBy []string `json:"required_by,omitempty"`
	Pruned     bool     `json:"pruned,omitempty"`
}

// scanOrphans computes the world closure from the installed database and
// returns every installed package outside it. worldEntries are SlotKey
// strings as stored in the world file.
func scanOrphans(db pkgdb.DB, worldEntries []string) ([]orphanEntry, error) {
	refs, err := db.List()
	if err != nil {
		return nil, err
	}
	recs := make(map[string]*pkgdb.Rec, len(refs))
	order := make([]string, 0, len(refs))
	for _, ref := range refs {
		rec, err := db.Get(ref.Name, ref.Slot)
		if err != nil {
			return nil, err
		}
		key := pkgdb.SlotKey(ref.Name, ref.Slot)
		recs[key] = rec
		order = append(order, key)
	}

	byName := map[string][]string{}
	byProvide := map[string][]string{}
	for key, rec := range recs {
		byName[rec.Name] = append(byName[rec.Name], key)
		if rec.Meta == nil {
			continue
		}
		for _, raw := range rec.Meta.Provides {
			a, err := depspec.ParseProvided(raw)
			if err != nil {
				continue
			}
			byProvide[a.Name] = append(byProvide[a.Name], key)
		}
	}
	resolve := func(raw string) []string {
		a, err := depspec.Parse(raw)
		if err != nil {
			return nil
		}
		var out []string
		add := func(keys []string) {
			for _, key := range keys {
				if a.Slot != "" && recs[key].Slot != a.Slot {
					continue
				}
				out = append(out, key)
			}
		}
		add(byName[a.Name])
		add(byProvide[a.Name])
		sort.Strings(out)
		return dedupe(out)
	}
	runtimeDeps := func(rec *pkgdb.Rec) []string {
		if rec.Meta == nil {
			return nil
		}
		deps := make([]string, 0, len(rec.Meta.Depends)+len(rec.Meta.PostDepends))
		deps = append(deps, rec.Meta.Depends...)
		deps = append(deps, rec.Meta.PostDepends...)
		return deps
	}

	closure := map[string]bool{}
	var queue []string
	for _, w := range worldEntries {
		name, slot := pkgdb.SplitKey(w)
		if slot != "" {
			key := pkgdb.SlotKey(name, slot)
			if _, ok := recs[key]; ok {
				queue = append(queue, key)
			}
			continue
		}
		queue = append(queue, byName[name]...)
	}
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		if closure[key] {
			continue
		}
		closure[key] = true
		for _, dep := range runtimeDeps(recs[key]) {
			queue = append(queue, resolve(dep)...)
		}
	}

	requiredBy := map[string][]string{}
	for key, rec := range recs {
		for _, dep := range runtimeDeps(rec) {
			for _, depKey := range resolve(dep) {
				if depKey != key {
					requiredBy[depKey] = append(requiredBy[depKey], key)
				}
			}
		}
	}

	var out []orphanEntry
	for _, key := range order {
		if closure[key] {
			continue
		}
		rb := dedupe(requiredBy[key])
		sort.Strings(rb)
		out = append(out, orphanEntry{Key: key, Version: recs[key].VersionString(), RequiredBy: rb})
	}
	return out, nil
}

// pruneOrder returns the keys that can be removed and the ones that must
// stay. A package is removable once every dependent is either outside the
// orphan set (never removable) or already scheduled. A remaining cycle is
// reported instead of guessing.
func pruneOrder(orphans []orphanEntry) (order, blocked []string) {
	remaining := make(map[string]bool, len(orphans))
	for _, o := range orphans {
		remaining[o.Key] = true
	}
	byKey := make(map[string]orphanEntry, len(orphans))
	for _, o := range orphans {
		byKey[o.Key] = o
	}
	keys := make([]string, 0, len(orphans))
	for k := range remaining {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for len(remaining) > 0 {
		progress := false
		for _, key := range keys {
			if !remaining[key] {
				continue
			}
			ok := true
			for _, dep := range byKey[key].RequiredBy {
				if _, isOrphan := byKey[dep]; !isOrphan {
					// A dependent outside the orphan set keeps this package.
					ok = false
					break
				}
				if remaining[dep] {
					// The dependent must be removed first.
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			order = append(order, key)
			delete(remaining, key)
			progress = true
		}
		if !progress {
			for k := range remaining {
				blocked = append(blocked, k)
			}
			sort.Strings(blocked)
			return order, blocked
		}
	}
	return order, nil
}

func dedupe(in []string) []string {
	if len(in) < 2 {
		return in
	}
	sort.Strings(in)
	out := in[:1]
	for _, s := range in[1:] {
		if s != out[len(out)-1] {
			out = append(out, s)
		}
	}
	return out
}

func cmdOrphans(args []string) error {
	prune := false
	yes := false
	jsonOut := false
	for _, a := range args {
		switch a {
		case "--prune":
			prune = true
		case "-y", "--yes":
			yes = true
		case "--json":
			jsonOut = true
		default:
			return fmt.Errorf("unknown option %q", a)
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	db := pkgdb.DB{Dir: cfg.DB}
	entries, err := world.Read(cfg.DB)
	if err != nil {
		return err
	}
	orphans, err := scanOrphans(db, entries)
	if err != nil {
		return err
	}
	if len(orphans) == 0 {
		if jsonOut {
			return json.NewEncoder(os.Stdout).Encode([]orphanEntry{})
		}
		fmt.Println("No orphaned packages.")
		return nil
	}

	if len(entries) == 0 {
		// An empty world would make every installed package an orphan.
		// Listing is harmless, but never prune from that state.
		if prune && yes {
			return fmt.Errorf("world is empty; refusing to prune (add packages with zpkg install first)")
		}
	}
	order, blocked := pruneOrder(orphans)
	removed := map[string]bool{}
	if prune && yes {
		for _, key := range order {
			name, slot := pkgdb.SplitKey(key)
			fmt.Printf("Pruning %s\n", key)
			if err := install.RemoveSlot(name, slot, cfg.Root, db); err != nil {
				return fmt.Errorf("prune %s: %w", key, err)
			}
			if err := world.Remove(cfg.DB, key); err != nil {
				return err
			}
			removed[key] = true
		}
	}
	for i := range orphans {
		orphans[i].Pruned = removed[orphans[i].Key]
	}
	if len(blocked) > 0 {
		fmt.Fprintf(os.Stderr, "zpkg: keeping %s: dependent outside the orphan set or a dependency cycle\n", joinSorted(blocked))
	}
	if jsonOut {
		return json.NewEncoder(os.Stdout).Encode(orphans)
	}
	if prune {
		for _, o := range orphans {
			if o.Pruned {
				continue
			}
			line := fmt.Sprintf("keep   %s-%s", o.Key, o.Version)
			if len(o.RequiredBy) > 0 {
				line += fmt.Sprintf(" (required by %s)", joinSorted(o.RequiredBy))
			}
			fmt.Println(line)
		}
		if !yes {
			fmt.Printf("Would prune %d package(s). Use -y to remove them.\n", len(order))
		} else {
			fmt.Printf("Pruned %d package(s).\n", len(order))
		}
		return nil
	}
	for _, o := range orphans {
		line := fmt.Sprintf("%s-%s", o.Key, o.Version)
		if len(o.RequiredBy) > 0 {
			line += fmt.Sprintf(" (required by %s)", joinSorted(o.RequiredBy))
		}
		fmt.Println(line)
	}
	fmt.Printf("%d orphaned package(s). Use --prune to remove them.\n", len(orphans))
	return nil
}

func joinSorted(in []string) string {
	s := append([]string(nil), in...)
	sort.Strings(s)
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ", "
		}
		out += v
	}
	return out
}

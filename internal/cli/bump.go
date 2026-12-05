package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/studio-nosa-tech/zpkg/internal/bump"
)

const bumpUsage = `zpkg bump — update recipe versions from explicit versions or upstream metadata

Usage:
  zpkg bump --check [pkg [version]] [--tree DIR] [--channel CH|--all-channels]
            [--json] [--check-deps]
  zpkg bump <pkg> [version] [--tree DIR] [--channel CH|--all-channels]
            [--apply] [--source URL|PATH] [--build] [--no-sandbox]
            [--ignore-requirements]
            [--allow-downgrade] [--accept-retag] [--allow-series-change]
            [--keep-revision] [--no-build-rewrite] [--commit] [--pr] [--yes]
            [--stable V] [--testing V] [--unstable V] [--cache DIR] [--json]
  zpkg bump --all-packages [--tree DIR] [--channel CH|--all-channels]
            [--apply] [--build] [--commit] [--pr] [--yes]
            [--ignore-requirements] [--force] [--cache DIR] [--json]

Automatic detection uses update.conf when present. Without it, a recipe with
one versioned source is inferred as github (archive/release URLs) or url
(a versioned filename on a listing page); other recipes are reported manual
and can opt in with update.conf. --check is read-only. --apply writes
version/sources/checksums/build/revision changes only after validation;
--build verifies the result and rolls back on failure. --pr requires --build
and --yes. It pushes the bump branch and opens a PR with gh when available;
without gh it prints a GitHub compare URL instead.

--apply checks the new source's configure.ac/CMakeLists.txt/meson.build for
minimum dependency versions and refuses to apply when a declared dependency
in the recipe tree is too old (--ignore-requirements overrides this).
--check-deps performs the same inspection for an explicit package without
writing; --check --all-channels stays fast and does not download sources.

--build first checks that the recipe's depends and makedepends are installed.
An explicit package fails with an install hint; --all-packages marks recipes
with missing build dependencies as blocked and continues with the rest.

--all-packages scans every recipe in the selected channel(s) and, with --apply,
applies every detected update that passes validation. Recipes that are manual,
blocked, have no update, or fail upstream detection are reported and skipped.
A build failure rolls back the whole batch. Use --pr --yes to push one branch
and open one PR for the applied updates.
`

func cmdBump(args []string) error {
	var o bump.Options
	var check bool
	var packages []string
	var version string
	var exitCode bool
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			fmt.Print(bumpUsage)
			return nil
		case a == "--check":
			check = true
		case a == "--check-deps":
			o.CheckDeps = true
		case a == "--ignore-requirements":
			o.IgnoreRequirements = true
		case a == "--apply":
			o.Apply = true
		case a == "--all-channels":
			o.All = true
		case a == "--all-packages":
			o.AllPackages = true
		case a == "--build":
			o.Build = true
		case a == "--no-sandbox":
			o.NoSandbox = true
		case a == "--force":
			o.Force = true
		case a == "--allow-downgrade":
			o.AllowDowngrade = true
		case a == "--accept-retag":
			o.AcceptRetag = true
		case a == "--allow-series-change":
			o.AllowSeriesChange = true
		case a == "--keep-revision":
			o.KeepRevision = true
		case a == "--no-build-rewrite":
			o.NoBuildRewrite = true
		case a == "--commit":
			o.Commit = true
		case a == "--pr":
			o.PR = true
		case a == "--yes" || a == "-y":
			o.Yes = true
		case a == "--json":
			o.JSON = true
		case a == "--exit-code":
			exitCode = true
		case a == "--tree" || a == "--cache" || a == "--source" || a == "--channel" ||
			a == "--stable" || a == "--testing" || a == "--unstable":
			if i+1 >= len(args) {
				return fmt.Errorf("%s needs an argument", a)
			}
			i++
			if err := setBumpValue(&o, a, args[i]); err != nil {
				return err
			}
		case strings.HasPrefix(a, "--tree="):
			o.Tree = strings.TrimPrefix(a, "--tree=")
		case strings.HasPrefix(a, "--cache="):
			o.Cache = strings.TrimPrefix(a, "--cache=")
		case strings.HasPrefix(a, "--source="):
			o.Source = strings.TrimPrefix(a, "--source=")
		case strings.HasPrefix(a, "--channel="):
			o.Channel = strings.TrimPrefix(a, "--channel=")
		case strings.HasPrefix(a, "--stable="):
			setBumpVersion(&o, "stable", strings.TrimPrefix(a, "--stable="))
		case strings.HasPrefix(a, "--testing="):
			setBumpVersion(&o, "testing", strings.TrimPrefix(a, "--testing="))
		case strings.HasPrefix(a, "--unstable="):
			setBumpVersion(&o, "unstable", strings.TrimPrefix(a, "--unstable="))
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("unknown option %q", a)
		default:
			packages = append(packages, a)
		}
	}
	if !check && len(packages) > 1 {
		if len(packages) > 2 {
			return fmt.Errorf("unexpected argument %q", packages[2])
		}
		version = packages[1]
		packages = packages[:1]
	} else if check && o.CheckDeps && len(packages) > 1 {
		// --check-deps also accepts an explicit version, which is useful for
		// TYPE=manual recipes that have no automatic candidate.
		if len(packages) > 2 {
			return fmt.Errorf("unexpected argument %q", packages[2])
		}
		version = packages[1]
		packages = packages[:1]
	}
	o.Packages = packages
	o.Version = version
	if check {
		o.Apply = false
	}
	if o.PR {
		o.Commit = true
	}
	o.CheckBuildDeps = o.Build
	if o.AllPackages {
		if len(packages) > 0 {
			return fmt.Errorf("--all-packages cannot be combined with package names")
		}
		if o.Version != "" || len(o.Versions) > 0 {
			return fmt.Errorf("--all-packages cannot be combined with an explicit version")
		}
		if o.Source != "" {
			return fmt.Errorf("--all-packages cannot be combined with --source")
		}
		if o.CheckDeps {
			return fmt.Errorf("--all-packages cannot be combined with --check-deps")
		}
		if !check && !o.Apply {
			return fmt.Errorf("--all-packages needs --check or --apply")
		}
	}
	if o.Commit && !o.Apply {
		return fmt.Errorf("--commit/--pr needs --apply")
	}
	if o.Apply && len(packages) == 0 && !o.AllPackages {
		return fmt.Errorf("bump --apply needs a package name or --all-packages")
	}
	if o.CheckDeps {
		if !check {
			return fmt.Errorf("--check-deps needs --check")
		}
		if len(packages) == 0 {
			return fmt.Errorf("--check-deps needs an explicit package")
		}
		if o.All {
			return fmt.Errorf("--check-deps downloads sources; use one channel or --check --all-channels without it")
		}
	}
	if o.IgnoreRequirements && !o.Apply {
		return fmt.Errorf("--ignore-requirements needs --apply")
	}
	if !check && !o.Apply && len(packages) == 0 {
		return fmt.Errorf("usage: zpkg bump --check [pkg...] or zpkg bump <pkg> [version] --apply")
	}
	o.Progress = newBumpProgress(os.Stderr).Event
	plans, err := bump.Run(context.Background(), o)
	if err != nil {
		return err
	}
	if o.Apply && !o.AllPackages {
		for _, p := range plans {
			switch p.Status {
			case bump.StatusManual:
				return fmt.Errorf("%s/%s: %s; pass a version or add update.conf", p.Channel, p.Package, p.Note)
			case bump.StatusDowngrade:
				return fmt.Errorf("%s/%s: %s; use --allow-downgrade", p.Channel, p.Package, p.Note)
			}
		}
	}
	printBumpPlans(plans, o, check)
	if check && exitCode {
		for _, p := range plans {
			if p.Status == bump.StatusUpdate || p.Status == bump.StatusBlocked {
				os.Exit(2)
			}
		}
	}
	return nil
}

func setBumpValue(o *bump.Options, key, value string) error {
	switch key {
	case "--tree":
		o.Tree = value
	case "--cache":
		o.Cache = value
	case "--source":
		o.Source = value
	case "--channel":
		o.Channel = value
	case "--stable":
		setBumpVersion(o, "stable", value)
	case "--testing":
		setBumpVersion(o, "testing", value)
	case "--unstable":
		setBumpVersion(o, "unstable", value)
	}
	return nil
}

func setBumpVersion(o *bump.Options, channel, version string) {
	if o.Versions == nil {
		o.Versions = map[string]string{}
	}
	o.Versions[channel] = version
}

type bumpJSON struct {
	Schema int             `json:"schema"`
	Tree   string          `json:"tree"`
	Items  []bumpJSONEntry `json:"items"`
}

type bumpJSONEntry struct {
	Channel   string         `json:"channel"`
	Package   string         `json:"package"`
	Slot      string         `json:"slot,omitempty"`
	Current   string         `json:"current"`
	Candidate string         `json:"candidate,omitempty"`
	Type      string         `json:"type"`
	Status    string         `json:"status"`
	Note      string         `json:"note,omitempty"`
	Inferred  bool           `json:"inferred,omitempty"`
	Sources   []string       `json:"sources,omitempty"`
	Changes   []string       `json:"changes,omitempty"`
	Applied   bool           `json:"applied,omitempty"`
	Built     bool           `json:"built,omitempty"`
	Commit    string         `json:"commit,omitempty"`
	Branch    string         `json:"branch,omitempty"`
	PRURL     string         `json:"pr_url,omitempty"`
	Companion *bumpJSONEntry `json:"companion,omitempty"`

	RequirementsChecked bool               `json:"requirements_checked"`
	Requirements        []bump.Requirement `json:"requirements,omitempty"`
	RequirementWarnings []string           `json:"requirement_warnings,omitempty"`
}

func printBumpPlans(plans []*bump.Plan, o bump.Options, check bool) {
	if o.JSON {
		out := bumpJSON{Schema: 1}
		for _, p := range plans {
			if out.Tree == "" {
				out.Tree = p.Tree
			}
			e := bumpJSONEntry{
				Channel: p.Channel, Package: p.Package, Slot: p.Slot,
				Current: p.Current, Candidate: p.Candidate, Type: string(p.Type),
				Status: string(p.Status), Note: p.Note, Inferred: p.Metadata.Inferred,
				Sources: p.NewSources,
				Applied: p.Applied, Built: p.Built, Commit: p.Commit, Branch: p.Branch, PRURL: p.PRURL,
				RequirementsChecked: p.RequirementsChecked,
				Requirements:        p.Requirements,
				RequirementWarnings: p.RequirementWarnings,
			}
			for _, c := range p.Changes {
				if c.Delete {
					e.Changes = append(e.Changes, "- "+c.Rel)
				} else {
					e.Changes = append(e.Changes, "~ "+c.Rel)
				}
			}
			if p.Companion != nil {
				c := p.Companion
				e.Companion = &bumpJSONEntry{
					Channel: c.Channel, Package: c.Package, Slot: c.Slot,
					Current: c.Current, Candidate: c.Candidate, Type: string(c.Type),
					Status: string(c.Status), Applied: c.Applied, Built: c.Built,
					RequirementsChecked: c.RequirementsChecked,
					Requirements:        c.Requirements,
					RequirementWarnings: c.RequirementWarnings,
				}
				for _, ch := range c.Changes {
					if ch.Delete {
						e.Companion.Changes = append(e.Companion.Changes, "- "+ch.Rel)
					} else {
						e.Companion.Changes = append(e.Companion.Changes, "~ "+ch.Rel)
					}
				}
			}
			out.Items = append(out.Items, e)
		}
		data, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "zpkg: %v\n", err)
			return
		}
		os.Stdout.Write(append(data, '\n'))
		return
	}
	phase("Bump plan")
	fmt.Printf("%-10s %-20s %-16s %-16s %-8s %-12s %s\n",
		"CHANNEL", "PACKAGE", "CURRENT", "CANDIDATE", "TYPE", "STATUS", "NOTE")
	for _, p := range plans {
		fmt.Printf("%-10s %-20s %-16s %-16s %-8s %-12s %s\n",
			p.Channel, p.Package, p.Current, p.Candidate, p.Type, p.Status, p.Note)
		for _, r := range p.Requirements {
			if !r.Mapped || !r.Declared {
				continue
			}
			state := "ok"
			if !r.Satisfied {
				state = "blocked"
			}
			avail := r.Available
			if avail == "" {
				avail = "not in tree"
			}
			fmt.Printf("  requires %s %s %s (tree: %s) [%s]\n",
				r.Package, r.Op, r.Version, avail, state)
		}
		for _, w := range p.RequirementWarnings {
			fmt.Printf("  warning: %s\n", w)
		}
		if len(p.Changes) > 0 && (o.Apply || !check) {
			for _, c := range p.Changes {
				if c.Delete {
					fmt.Printf("  - %s\n", c.Rel)
				} else {
					fmt.Printf("  ~ %s\n", c.Rel)
				}
			}
		}
		if p.Companion != nil && (o.Apply || !check) {
			fmt.Printf("  + %s: %s -> %s (companion)\n",
				p.Companion.Package, p.Companion.Current, p.Companion.Candidate)
			for _, c := range p.Companion.Changes {
				if c.Delete {
					fmt.Printf("    - %s/%s\n", p.Companion.Package, c.Rel)
				} else {
					fmt.Printf("    ~ %s/%s\n", p.Companion.Package, c.Rel)
				}
			}
		}
	}
	if o.AllPackages {
		count := map[bump.Status]int{}
		for _, p := range plans {
			count[p.Status]++
		}
		fmt.Printf("Summary: %d update, %d no-update, %d manual, %d blocked, %d downgrade, %d error\n",
			count[bump.StatusUpdate], count[bump.StatusNoUpdate], count[bump.StatusManual],
			count[bump.StatusBlocked], count[bump.StatusDowngrade], count[bump.StatusError])
	}
	if o.Apply {
		for _, p := range plans {
			if p.Applied {
				state := "applied"
				if p.Built {
					state += ", built"
				}
				phase("%s/%s: %s -> %s (%s)", p.Channel, p.Package, p.Current, p.Candidate, state)
			}
		}
	}
	if o.Commit {
		if p := firstApplied(plans); p != nil {
			phase("Committed %s on %s", p.Commit, p.Branch)
		}
	}
}

func firstApplied(plans []*bump.Plan) *bump.Plan {
	for _, p := range plans {
		if p.Applied {
			return p
		}
	}
	return nil
}

// bumpProgress writes coarse bump progress to stderr. Scan updates reuse one
// terminal line; prepare/build stages are kept as permanent lines so the
// user can see how far a long batch has progressed.
type bumpProgress struct {
	out       io.Writer
	tty       bool
	color     bool
	transient bool
}

func newBumpProgress(w io.Writer) *bumpProgress {
	p := &bumpProgress{out: w}
	if f, ok := w.(*os.File); ok {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			p.tty = true
			p.color = os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
		}
	}
	return p
}

func (p *bumpProgress) Event(e bump.Progress) {
	if e.Stage == "scan-done" {
		p.finishTransient()
		return
	}
	msg := bumpProgressMessage(e)
	if e.Stage == "scan" || e.Stage == "scanned" {
		p.transientLine(msg)
		return
	}
	p.line(msg)
}

func (p *bumpProgress) transientLine(msg string) {
	if !p.tty {
		p.line(msg)
		return
	}
	fmt.Fprintf(p.out, "\r\033[K>>> %s", p.paint(msg))
	p.transient = true
}

func (p *bumpProgress) line(msg string) {
	p.finishTransient()
	fmt.Fprintf(p.out, ">>> %s\n", p.paint(msg))
}

func (p *bumpProgress) finishTransient() {
	if !p.transient {
		return
	}
	fmt.Fprintln(p.out)
	p.transient = false
}

func (p *bumpProgress) paint(msg string) string {
	if !p.color {
		return msg
	}
	return "\x1b[1;32m" + msg + "\x1b[0m"
}

func bumpProgressMessage(e bump.Progress) string {
	switch e.Stage {
	case "scan-start":
		return fmt.Sprintf("Checking recipes (%d)", e.Total)
	case "scan":
		return fmt.Sprintf("Checking [%d/%d] %s/%s", e.Index, e.Total, e.Channel, e.Package)
	case "scanned":
		msg := fmt.Sprintf("Checking [%d/%d] %s/%s", e.Index, e.Total, e.Channel, e.Package)
		if e.Status != "" {
			msg += ": " + string(e.Status)
		}
		return msg
	case "prepare":
		return fmt.Sprintf("Preparing [%d/%d] %s/%s", e.Index, e.Total, e.Channel, e.Package)
	case "prepared":
		if e.Status == bump.StatusUpdate {
			return fmt.Sprintf("Prepared [%d/%d] %s/%s", e.Index, e.Total, e.Channel, e.Package)
		}
		return fmt.Sprintf("Skipped [%d/%d] %s/%s (%s)", e.Index, e.Total, e.Channel, e.Package, e.Status)
	case "write":
		return fmt.Sprintf("Writing [%d/%d] %s/%s", e.Index, e.Total, e.Channel, e.Package)
	case "build":
		return fmt.Sprintf("Building [%d/%d] %s/%s", e.Index, e.Total, e.Channel, e.Package)
	case "built":
		return fmt.Sprintf("Built [%d/%d] %s/%s in %.1fs", e.Index, e.Total, e.Channel, e.Package, e.Elapsed.Seconds())
	case "build-failed":
		return fmt.Sprintf("Build failed: %s/%s", e.Channel, e.Package)
	case "commit":
		return "Creating commit / pull request"
	case "committed":
		if e.Note != "" {
			return "Committed: " + e.Note
		}
		return "Committed"
	default:
		return e.Stage
	}
}

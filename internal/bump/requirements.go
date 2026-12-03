package bump

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/studio-nosa-tech/zpkg/internal/depspec"
	"github.com/studio-nosa-tech/zpkg/internal/recipe"
	"github.com/studio-nosa-tech/zpkg/internal/source"
	"github.com/studio-nosa-tech/zpkg/internal/version"
)

// Requirement is one minimum dependency version found in an upstream build
// file, resolved against the recipe tree where possible.
type Requirement struct {
	Module    string `json:"module"`
	Package   string `json:"package,omitempty"`
	Op        string `json:"op,omitempty"`
	Version   string `json:"version,omitempty"`
	Available string `json:"available,omitempty"`
	Source    string `json:"source,omitempty"`
	Satisfied bool   `json:"satisfied"`
	Mapped    bool   `json:"mapped"`
	Declared  bool   `json:"declared"`
	Note      string `json:"note,omitempty"`
}

var buildFileBaseNames = map[string]bool{
	"configure.ac":      true,
	"configure.in":      true,
	"CMakeLists.txt":    true,
	"meson.build":       true,
	"meson_options.txt": true,
}

type macroCall struct {
	args []string
	line int
}

var (
	varAssignRe   = regexp.MustCompile(`(?m)^[ \t]*([A-Za-z_][A-Za-z0-9_]*)[ \t]*=[ \t]*["']?([^"'\s#]+)`)
	m4DefineRe    = regexp.MustCompile(`(?s)m4_define\(\s*\[\s*([A-Za-z0-9_]+)\s*\]\s*,\s*\[\s*([^\]]+?)\s*\]\s*\)`)
	cmakeSetRe    = regexp.MustCompile(`(?s)\bset\(\s*([A-Za-z0-9_]+)\s+["']?([^)"'\s]+)`)
	mesonAssignRe = regexp.MustCompile(`(?m)^[ \t]*([A-Za-z_][A-Za-z0-9_]*)[ \t]*=[ \t]*['"]([^'"]+)['"]`)
	variableRefRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)
	specAtomRe    = regexp.MustCompile(`^([A-Za-z0-9_.+\-/]+)(>=|>|=|==)([0-9][A-Za-z0-9_.+\-]*)$`)
	mesonDepRe    = regexp.MustCompile(`(?s)dependency\s*\(\s*['"]([^'"]+)['"]\s*(.*?)\)`)
	mesonVerRe    = regexp.MustCompile(`version\s*:\s*['"]([^'"]*)['"]`)
	mesonVerVarRe = regexp.MustCompile(`version\s*:\s*([A-Za-z_][A-Za-z0-9_]*)`)
	findPackageRe = regexp.MustCompile(`(?s)find_package\s*\(\s*([A-Za-z0-9_:+-]+)\s*([^)]*)\)`)
)

// analyzePlanRequirements inspects the given source archives and compares
// the minimum versions they declare with the packages available in the
// plan's channel.
func analyzePlanRequirements(p *Plan, archives []string) ([]Requirement, []string, bool) {
	repos := channelRepos(p.Tree, p.Channel)
	rs, err := recipe.ScanRepos(repos)
	var warnings []string
	if err != nil {
		return nil, []string{fmt.Sprintf("cannot index the recipe tree: %v", err)}, false
	}
	best := map[string]*recipe.Recipe{}
	for _, r := range rs {
		if old, ok := best[r.Name]; !ok || version.Compare(r.Version, old.Version) > 0 {
			best[r.Name] = r
		}
	}
	names := make([]string, 0, len(best))
	for name := range best {
		names = append(names, name)
	}
	sort.Strings(names)
	modules := newModuleMap(p.Tree, names)

	declared := map[string]bool{}
	for _, line := range append(append([]string{}, p.Recipe.Depends...), p.Recipe.MakeDepends...) {
		a, err := depspec.Parse(line)
		if err != nil {
			continue
		}
		declared[a.Name] = true
		if a.Slot != "" {
			declared[a.Name+"@"+a.Slot] = true
		}
	}

	var all []Requirement
	checked := false
	for _, archive := range archives {
		if !source.IsArchive(archive) {
			continue
		}
		files, err := source.ReadMembers(archive, buildFileBaseNames)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", path.Base(archive), err))
			continue
		}
		checked = true
		names := make([]string, 0, len(files))
		for name := range files {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if skipInspectedFile(name) {
				continue
			}
			reqs, warns := parseRequirementFile(name, files[name])
			all = append(all, reqs...)
			warnings = append(warnings, warns...)
		}
	}
	all = mergeRequirements(all)

	out := make([]Requirement, 0, len(all))
	for _, r := range all {
		pkg, mapped := modules.resolve(r.Module)
		r.Mapped = mapped
		if !mapped {
			r.Note = "unknown module; skipped"
			out = append(out, r)
			continue
		}
		r.Package = pkg
		r.Declared = declared[pkg]
		if !r.Declared {
			r.Note = "not a declared dependency; skipped"
			out = append(out, r)
			continue
		}
		if pkg == p.Package {
			r.Available = p.Candidate
		} else if dep := best[pkg]; dep != nil {
			r.Available = dep.Version
		}
		if r.Available == "" {
			r.Note = "not in the recipe tree"
			out = append(out, r)
			continue
		}
		r.Satisfied = satisfies(r.Op, r.Version, r.Available)
		if !r.Satisfied {
			r.Note = "tree has " + r.Available
		}
		out = append(out, r)
	}
	return out, warnings, checked
}

func satisfies(op, required, available string) bool {
	switch op {
	case ">=":
		return version.Compare(available, required) >= 0
	case ">":
		return version.Compare(available, required) > 0
	default:
		return true
	}
}

// skipInspectedFile ignores test/example trees, whose build files often
// require newer toolkits than the shipped build uses.
func skipInspectedFile(name string) bool {
	for _, part := range strings.Split(strings.ToLower(name), "/") {
		switch part {
		case "test", "tests", "testing", "autotests", "examples", "example",
			"benchmarks", "docs", "doc":
			return true
		}
	}
	return false
}

// requirementError formats the unsatisfied, declared requirements of a plan.
// checkPlanRequirements runs the gate in the apply path. It stores the
// result on the plan and returns an error when a declared dependency is too
// old. No recipe files have been written at this point.
func checkPlanRequirements(p *Plan, archives []string) error {
	reqs, warnings, checked := analyzePlanRequirements(p, archives)
	p.Requirements = reqs
	p.RequirementWarnings = warnings
	p.RequirementsChecked = checked
	if err := requirementError(p); err != nil {
		p.Status = StatusBlocked
		p.Note = err.Error()
		return err
	}
	return nil
}

// checkPlanSources is the --check --check-deps path: it downloads the new
// sources, records the result, and marks the plan blocked without failing
// the whole scan.
func checkPlanSources(ctx context.Context, p *Plan, opts Options) error {
	fetched, err := fetchSources(ctx, p, opts)
	if err != nil {
		return err
	}
	reqs, warnings, checked := analyzePlanRequirements(p, archivePaths(fetched))
	p.Requirements = reqs
	p.RequirementWarnings = warnings
	p.RequirementsChecked = checked
	if err := requirementError(p); err != nil {
		p.Status = StatusBlocked
		p.Note = err.Error()
	}
	return nil
}

func requirementError(p *Plan) error {
	var bad []string
	for _, r := range p.Requirements {
		if !r.Mapped || !r.Declared || r.Satisfied {
			continue
		}
		avail := r.Available
		if avail == "" {
			avail = "not in tree"
		}
		bad = append(bad, fmt.Sprintf("%s %s %s (%s; tree: %s)", r.Package, r.Op, r.Version, r.Source, avail))
	}
	if len(bad) == 0 {
		return nil
	}
	return fmt.Errorf("%s: upstream requires %s; update the dependencies first or use --ignore-requirements",
		p.Package, strings.Join(bad, ", "))
}

func mergeRequirements(in []Requirement) []Requirement {
	byModule := map[string]int{}
	var out []Requirement
	for _, r := range in {
		key := strings.ToLower(r.Module)
		if i, ok := byModule[key]; ok {
			old := out[i]
			c := version.Compare(r.Version, old.Version)
			if c > 0 || (c == 0 && r.Op == ">" && old.Op != ">") {
				out[i] = r
			}
			continue
		}
		byModule[key] = len(out)
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Module < out[j].Module })
	return out
}

func parseRequirementFile(name string, data []byte) ([]Requirement, []string) {
	text := stripCommentLines(strings.ReplaceAll(string(data), "\r\n", "\n"))
	vars := collectVars(text)
	var reqs []Requirement
	var warnings []string
	base := path.Base(name)

	appendReqs := func(found []Requirement, warns []string) {
		reqs = append(reqs, found...)
		warnings = append(warnings, warns...)
	}
	appendReqs(parseAutoconf(text, vars, base))
	appendReqs(parseMeson(text, vars, base))
	appendReqs(parseCMake(text, vars, base))
	return reqs, warnings
}

func stripCommentLines(text string) string {
	var b strings.Builder
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "dnl") {
			b.WriteByte('\n')
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

func collectVars(text string) map[string]string {
	vars := map[string]string{}
	for _, re := range []*regexp.Regexp{varAssignRe, m4DefineRe, cmakeSetRe, mesonAssignRe} {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			if len(m) >= 3 {
				vars[m[1]] = strings.TrimSpace(m[2])
			}
		}
	}
	return vars
}

func parseAutoconf(text string, vars map[string]string, sourceName string) ([]Requirement, []string) {
	var reqs []Requirement
	var warnings []string
	for _, macro := range []string{"PKG_CHECK_MODULES", "PKG_CHECK_MODULES_STATIC", "PKG_CHECK_EXISTS"} {
		for _, call := range findCalls(text, macro) {
			idx := 1
			if macro == "PKG_CHECK_EXISTS" {
				idx = 0
			}
			if idx >= len(call.args) {
				continue
			}
			spec := stripBrackets(call.args[idx])
			spec, ok := expandVars(spec, vars)
			if !ok {
				warnings = append(warnings, fmt.Sprintf("%s:%d: unresolved variable in %s", sourceName, call.line, macro))
				continue
			}
			reqs = append(reqs, parseSpec(spec, fmt.Sprintf("%s:%d", sourceName, call.line))...)
		}
	}
	return reqs, warnings
}

func parseMeson(text string, vars map[string]string, sourceName string) ([]Requirement, []string) {
	var reqs []Requirement
	var warnings []string
	for _, m := range mesonDepRe.FindAllStringSubmatchIndex(text, -1) {
		module := text[m[2]:m[3]]
		rest := text[m[4]:m[5]]
		line := 1 + strings.Count(text[:m[0]], "\n")
		source := fmt.Sprintf("%s:%d", sourceName, line)
		var constraint string
		if vm := mesonVerRe.FindStringSubmatch(rest); vm != nil {
			constraint = vm[1]
		} else if vm := mesonVerVarRe.FindStringSubmatch(rest); vm != nil {
			constraint = vars[vm[1]]
			if constraint == "" {
				warnings = append(warnings, fmt.Sprintf("%s: unresolved variable %s", source, vm[1]))
				continue
			}
		}
		if constraint == "" {
			continue
		}
		reqs = append(reqs, parseConstraint(module, constraint, source)...)
	}
	return reqs, warnings
}

// parseConstraint extracts the minimum bound from a Meson version value.
// The module is separate from the constraint there, unlike autoconf.
func parseConstraint(module, constraint, source string) []Requirement {
	re := regexp.MustCompile(`(>=|>)\s*([0-9][A-Za-z0-9_.+\-]*)`)
	var out []Requirement
	for _, m := range re.FindAllStringSubmatch(constraint, -1) {
		if r := makeRequirement(module, m[1], m[2], source); r != nil {
			out = append(out, *r)
		}
	}
	return out
}

func parseCMake(text string, vars map[string]string, sourceName string) ([]Requirement, []string) {
	var reqs []Requirement
	var warnings []string
	for _, macro := range []string{"pkg_check_modules", "pkg_search_module"} {
		for _, call := range findCalls(text, macro) {
			parts := append([]string{}, call.args...)
			fields := strings.Fields(strings.Join(parts, " "))
			if len(fields) < 2 {
				continue
			}
			spec := strings.Join(fields[1:], " ")
			for _, kw := range []string{
				"REQUIRED", "QUIET", "IMPORTED_TARGET", "GLOBAL",
				"NO_CMAKE_PATH", "NO_CMAKE_ENVIRONMENT_PATH",
				"NO_SYSTEM_ENVIRONMENT_PATH", "NO_CMAKE_SYSTEM_PATH",
				"NO_CMAKE_PACKAGE_REGISTRY", "NO_CMAKE_BUILDS_PATH",
				"NO_CMAKE_SYSTEM_PACKAGE_REGISTRY",
			} {
				spec = regexp.MustCompile(`\b`+kw+`\b`).ReplaceAllString(spec, " ")
			}
			spec, ok := expandVars(spec, vars)
			if !ok {
				warnings = append(warnings, fmt.Sprintf("%s:%d: unresolved variable in %s", sourceName, call.line, macro))
				continue
			}
			reqs = append(reqs, parseSpec(spec, fmt.Sprintf("%s:%d", sourceName, call.line))...)
		}
	}
	for _, m := range findPackageRe.FindAllStringSubmatchIndex(text, -1) {
		pkg := text[m[2]:m[3]]
		if i := strings.Index(pkg, "::"); i >= 0 {
			pkg = pkg[:i]
		}
		rest := text[m[4]:m[5]]
		line := 1 + strings.Count(text[:m[0]], "\n")
		source := fmt.Sprintf("%s:%d", sourceName, line)
		fields := strings.Fields(rest)
		required := ""
		for _, f := range fields {
			if strings.HasPrefix(f, "${") {
				if v, ok := expandVars(f, vars); ok && looksVersion(v) {
					required = v
					break
				}
				continue
			}
			if looksVersion(f) {
				required = f
				break
			}
		}
		if required == "" {
			continue
		}
		reqs = append(reqs, Requirement{
			Module: pkg, Op: ">=", Version: required, Source: source,
		})
	}
	return reqs, warnings
}

func parseSpec(spec, sourceName string) []Requirement {
	spec = strings.ReplaceAll(spec, ",", " ")
	spec = strings.ReplaceAll(spec, "\n", " ")
	fields := strings.Fields(spec)
	var out []Requirement
	for i := 0; i < len(fields); i++ {
		if isOperator(fields[i]) {
			continue
		}
		if m := specAtomRe.FindStringSubmatch(fields[i]); m != nil {
			if add := makeRequirement(m[1], m[2], m[3], sourceName); add != nil {
				out = append(out, *add)
			}
			continue
		}
		if i+2 < len(fields) && isOperator(fields[i+1]) && looksVersion(fields[i+2]) {
			if add := makeRequirement(fields[i], fields[i+1], fields[i+2], sourceName); add != nil {
				out = append(out, *add)
			}
			i += 2
		}
	}
	return out
}

func makeRequirement(module, op, ver, source string) *Requirement {
	if op != ">=" && op != ">" {
		return nil
	}
	if !looksVersion(ver) || strings.ContainsAny(module, "$[]()") {
		return nil
	}
	return &Requirement{Module: module, Op: op, Version: ver, Source: source}
}

func isOperator(s string) bool {
	switch s {
	case ">=", ">", "=", "==", "<", "<=", "!=":
		return true
	}
	return false
}

func looksVersion(s string) bool {
	if s == "" || s[0] < '0' || s[0] > '9' {
		return false
	}
	for _, r := range s {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') || r == '.' || r == '_' || r == '-' || r == '+' {
			continue
		}
		return false
	}
	return true
}

func expandVars(s string, vars map[string]string) (string, bool) {
	missing := false
	out := variableRefRe.ReplaceAllStringFunc(s, func(ref string) string {
		name := strings.TrimPrefix(ref, "$")
		name = strings.TrimPrefix(name, "{")
		name = strings.TrimSuffix(name, "}")
		if v, ok := vars[name]; ok {
			return v
		}
		missing = true
		return ref
	})
	return out, !missing
}

func stripBrackets(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

// findCalls returns the top-level comma-separated arguments of every
// invocation of macro in text.
func findCalls(text, macro string) []macroCall {
	var out []macroCall
	for off := 0; ; {
		i := strings.Index(text[off:], macro)
		if i < 0 {
			break
		}
		i += off
		if i > 0 && isIdentByte(text[i-1]) {
			off = i + len(macro)
			continue
		}
		j := i + len(macro)
		for j < len(text) && (text[j] == ' ' || text[j] == '\t' || text[j] == '\n' || text[j] == '\r') {
			j++
		}
		if j >= len(text) || text[j] != '(' {
			off = i + len(macro)
			continue
		}
		args, end, ok := macroArgs(text, j+1)
		if !ok {
			break
		}
		out = append(out, macroCall{args: args, line: 1 + strings.Count(text[:i], "\n")})
		off = end
	}
	return out
}

func macroArgs(s string, start int) ([]string, int, bool) {
	var args []string
	var b strings.Builder
	paren, bracket := 0, 0
	var quote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
			b.WriteByte(c)
		case '[':
			bracket++
			b.WriteByte(c)
		case ']':
			if bracket > 0 {
				bracket--
			}
			b.WriteByte(c)
		case '(':
			paren++
			b.WriteByte(c)
		case ')':
			if paren == 0 && bracket == 0 {
				args = append(args, strings.TrimSpace(b.String()))
				return args, i + 1, true
			}
			if paren > 0 {
				paren--
			}
			b.WriteByte(c)
		case ',':
			if paren == 0 && bracket == 0 {
				args = append(args, strings.TrimSpace(b.String()))
				b.Reset()
			} else {
				b.WriteByte(c)
			}
		default:
			b.WriteByte(c)
		}
	}
	return nil, 0, false
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

package bump

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func gitOutput(dir string, args ...string) ([]byte, error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("git is not installed")
	}
	cmd := exec.Command(git, append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return out, nil
}

func commitPlans(tree string, plans []*Plan, opts Options) error {
	var applied []*Plan
	for _, p := range plans {
		if p.Applied {
			applied = append(applied, p)
		}
	}
	if len(applied) == 0 {
		return fmt.Errorf("nothing was applied; --commit/--pr needs --apply")
	}
	if opts.PR {
		if !opts.Build {
			return fmt.Errorf("--pr requires --build so the PR has a verified recipe")
		}
		if !opts.Yes {
			return fmt.Errorf("--pr pushes a branch and opens a PR; pass --yes to confirm")
		}
	}
	if !isDir(filepath.Join(tree, ".git")) {
		return fmt.Errorf("%s is not a git repository", tree)
	}
	if out, err := gitOutput(tree, "status", "--porcelain"); err != nil {
		return err
	} else if strings.TrimSpace(string(out)) == "" {
		return fmt.Errorf("no changes to commit")
	}
	branch := bumpBranch(applied)
	if out, err := gitOutput(tree, "rev-parse", "--verify", "refs/heads/"+branch); err == nil && strings.TrimSpace(string(out)) != "" {
		return fmt.Errorf("branch %s already exists", branch)
	}
	if _, err := gitOutput(tree, "switch", "-c", branch); err != nil {
		if _, err2 := gitOutput(tree, "checkout", "-b", branch); err2 != nil {
			return err
		}
	}
	var paths []string
	seen := map[string]bool{}
	for _, q := range withCompanions(applied) {
		for _, c := range q.Changes {
			rel, err := filepath.Rel(tree, c.Path)
			if err != nil {
				continue
			}
			rel = filepath.ToSlash(rel)
			if seen[rel] {
				continue
			}
			seen[rel] = true
			paths = append(paths, rel)
		}
	}
	args := append([]string{"add", "-A", "--"}, paths...)
	if _, err := gitOutput(tree, args...); err != nil {
		return err
	}
	msg := commitMessage(applied, opts)
	if _, err := gitOutput(tree, "commit", "-m", msg); err != nil {
		return err
	}
	commit, _ := gitOutput(tree, "rev-parse", "HEAD")
	commitID := strings.TrimSpace(string(commit))
	for _, p := range applied {
		p.Branch = branch
		p.Commit = commitID
	}
	if !opts.PR {
		return nil
	}
	if _, err := gitOutput(tree, "push", "-u", "origin", branch); err != nil {
		return fmt.Errorf("%w\npush it manually with:\n  git push -u origin %s", err, branch)
	}
	base := defaultBranch(tree)
	if gh, err := exec.LookPath("gh"); err == nil {
		body := prBody(applied, opts)
		cmd := exec.Command(gh, "pr", "create", "--base", base, "--head", branch,
			"--title", "bump "+prTitlePackages(applied), "--body", body)
		cmd.Dir = tree
		out, err := cmd.CombinedOutput()
		if err != nil {
			// The push succeeded, so a compare URL is still useful when gh
			// cannot create the PR (auth, host detection, ...).
			if u := compareURL(tree, base, branch); u != "" {
				fmt.Fprintf(os.Stderr, "zpkg: gh pr create failed: %s\n", strings.TrimSpace(string(out)))
				fmt.Fprintln(os.Stderr, "zpkg: open this URL to create the PR:")
				fmt.Fprintln(os.Stderr, "  "+u)
				for _, p := range applied {
					p.PRURL = u
				}
				return nil
			}
			return fmt.Errorf("gh pr create: %s\nbranch %s was pushed; open the PR from the web UI",
				strings.TrimSpace(string(out)), branch)
		}
		url := strings.TrimSpace(string(out))
		for _, p := range applied {
			p.PRURL = url
		}
		fmt.Fprintln(os.Stderr, "zpkg: opened "+url)
		return nil
	}
	// GitHub CLI is optional (ZIGNOS does not ship gh). The branch is already
	// pushed, so point at the compare page that opens the PR form.
	if u := compareURL(tree, base, branch); u != "" {
		fmt.Fprintln(os.Stderr, "zpkg: gh is not installed; open this URL to create the PR:")
		fmt.Fprintln(os.Stderr, "  "+u)
		for _, p := range applied {
			p.PRURL = u
		}
		return nil
	}
	fmt.Fprintf(os.Stderr, "zpkg: gh is not installed; branch %s was pushed; open a PR from the repository web UI\n", branch)
	return nil
}

// compareURL returns the GitHub compare page for base...branch, or "" when
// origin is not a GitHub remote.
func compareURL(tree, base, branch string) string {
	out, err := gitOutput(tree, "remote", "get-url", "origin")
	if err != nil {
		return ""
	}
	remote := strings.TrimSpace(string(out))
	var root string
	switch {
	case strings.HasPrefix(remote, "git@github.com:"):
		root = "https://github.com/" + strings.TrimPrefix(remote, "git@github.com:")
	case strings.HasPrefix(remote, "ssh://git@github.com/"):
		root = "https://github.com/" + strings.TrimPrefix(remote, "ssh://git@github.com/")
	case strings.HasPrefix(remote, "https://github.com/"):
		root = remote
	default:
		return ""
	}
	root = strings.TrimSuffix(strings.TrimSuffix(root, ".git"), "/")
	if !strings.Contains(root, "/") {
		return ""
	}
	return fmt.Sprintf("%s/compare/%s...%s?expand=1", root, base, branch)
}

// withCompanions flattens plans so a kernel bump also covers linux-headers.
func withCompanions(plans []*Plan) []*Plan {
	var out []*Plan
	seen := map[string]bool{}
	for _, p := range plans {
		for _, q := range []*Plan{p, p.Companion} {
			if q == nil || seen[q.Dir] {
				continue
			}
			seen[q.Dir] = true
			out = append(out, q)
		}
	}
	return out
}

func bumpBranch(plans []*Plan) string {
	if len(plans) == 1 {
		return "bump/" + branchPart(plans[0].Package) + "-" + branchPart(plans[0].Candidate)
	}
	return "bump/recipes-" + time.Now().Format("20060102-150405")
}

func branchPart(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "update"
	}
	return b.String()
}

func commitMessage(plans []*Plan, opts Options) string {
	all := withCompanions(plans)
	var b strings.Builder
	if len(plans) == 1 && plans[0].Companion == nil {
		fmt.Fprintf(&b, "bump %s to %s\n\n", plans[0].Package, plans[0].Candidate)
	} else {
		b.WriteString("bump recipe versions\n\n")
	}
	for _, p := range all {
		fmt.Fprintf(&b, "- %s/%s: %s -> %s\n", p.Channel, p.Package, p.Current, p.Candidate)
	}
	if opts.Build {
		b.WriteString("\nVerified with zpkg build.\n")
	}
	return b.String()
}

func prTitlePackages(plans []*Plan) string {
	var names []string
	for _, p := range plans {
		names = append(names, p.Package)
	}
	if len(names) == 1 {
		return names[0] + " " + plans[0].Candidate
	}
	return fmt.Sprintf("%d recipes", len(names))
}

func prBody(plans []*Plan, opts Options) string {
	var b strings.Builder
	b.WriteString("Generated by `zpkg bump`.\n\n")
	b.WriteString("| channel | package | from | to | build |\n|---|---|---|---|---|\n")
	for _, p := range withCompanions(plans) {
		built := "not run"
		if p.Built {
			built = "ok"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", p.Channel, p.Package, p.Current, p.Candidate, built)
	}
	if opts.Build {
		b.WriteString("\nEach recipe was built with `zpkg bump --build` before this PR was opened.\n")
	}
	b.WriteString("\nReview the source URL and build-script diff before merging.\n")
	return b.String()
}

func defaultBranch(tree string) string {
	if out, err := gitOutput(tree, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		name := strings.TrimSpace(string(out))
		if i := strings.LastIndex(name, "/"); i >= 0 {
			return name[i+1:]
		}
	}
	return "main"
}

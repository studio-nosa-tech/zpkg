package bump

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitTestTree(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	tree := t.TempDir()
	writeTestRecipe(t, tree, "stable", "core", "foo", "1.0", nil)
	gitInit(t, tree)
	return tree
}

func gitInit(t *testing.T, tree string) {
	t.Helper()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "test@example.invalid"},
		{"config", "user.name", "Test"},
		{"add", "-A"},
		{"commit", "-q", "-m", "initial"},
	} {
		cmd := exec.Command("git", append([]string{"-C", tree}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
}

func TestCommitIncludesCompanion(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	tree := t.TempDir()
	writeTestRecipe(t, tree, "stable", "core", "linux", "1.0", map[string]string{
		"update.conf": "TYPE=kernel\nSERIES=1\nCOMPANION=linux-headers\n",
		"revision":    "2\n",
	})
	writeTestRecipe(t, tree, "stable", "core", "linux-headers", "1.0", map[string]string{
		"update.conf": "TYPE=manual\n",
		"revision":    "1\n",
	})
	gitInit(t, tree)
	if _, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"linux"}, Version: "1.1",
		Apply: true, Commit: true, Cache: t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}
	if status, _ := exec.Command("git", "-C", tree, "status", "--porcelain").Output(); strings.TrimSpace(string(status)) != "" {
		t.Fatalf("work tree dirty after commit: %q", status)
	}
	files, _ := exec.Command("git", "-C", tree, "show", "--name-only", "--pretty=format:", "HEAD").Output()
	if !strings.Contains(string(files), "stable/core/linux/version") ||
		!strings.Contains(string(files), "stable/core/linux-headers/version") {
		t.Fatalf("commit files = %q", files)
	}
}

func TestCompareURL(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	tree := t.TempDir()
	gitInitBare(t, tree)
	want := "https://github.com/owner/repo/compare/main...bump/foo-2.0?expand=1"
	cases := map[string]string{
		"https://github.com/owner/repo.git":      want,
		"git@github.com:owner/repo.git":          want,
		"ssh://git@github.com/owner/repo.git":    want,
		"https://example.invalid/owner/repo.git": "",
	}
	for remote, expected := range cases {
		_ = exec.Command("git", "-C", tree, "remote", "remove", "origin").Run()
		if out, err := exec.Command("git", "-C", tree, "remote", "add", "origin", remote).CombinedOutput(); err != nil {
			t.Fatalf("add remote %s: %s", remote, out)
		}
		if got := compareURL(tree, "main", "bump/foo-2.0"); got != expected {
			t.Fatalf("compareURL(%s) = %q, want %q", remote, got, expected)
		}
	}
}

func gitInitBare(t *testing.T, dir string) {
	t.Helper()
	if out, err := exec.Command("git", "-C", dir, "init", "-q", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("git init: %s", out)
	}
}

func TestCommitAfterApply(t *testing.T) {
	tree := gitTestTree(t)
	_, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"foo"}, Version: "2.0",
		Apply: true, Commit: true, Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("git", "-C", tree, "log", "-1", "--pretty=%s").Output()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "bump foo to 2.0") {
		t.Fatalf("commit subject = %q", out)
	}
	status, _ := exec.Command("git", "-C", tree, "status", "--porcelain").Output()
	if strings.TrimSpace(string(status)) != "" {
		t.Fatalf("work tree dirty after commit: %q", status)
	}
	if branch, _ := exec.Command("git", "-C", tree, "branch", "--show-current").Output(); strings.TrimSpace(string(branch)) != "bump/foo-2.0" {
		t.Fatalf("branch = %q", branch)
	}
}

func TestCommitRequiresApply(t *testing.T) {
	tree := gitTestTree(t)
	if _, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"foo"}, Version: "2.0",
		Commit: true, Cache: t.TempDir(),
	}); err == nil || !strings.Contains(err.Error(), "needs --apply") {
		t.Fatalf("err = %v", err)
	}
}

func TestPRRequiresBuild(t *testing.T) {
	tree := gitTestTree(t)
	_, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"foo"}, Version: "2.0",
		Apply: true, Commit: true, PR: true, Yes: true, Cache: t.TempDir(),
	})
	if err == nil || !strings.Contains(err.Error(), "--pr requires --build") {
		t.Fatalf("err = %v", err)
	}
	// The pre-commit check must not leave a bump branch behind.
	if out, _ := exec.Command("git", "-C", tree, "branch", "--list", "bump/*").Output(); strings.TrimSpace(string(out)) != "" {
		t.Fatalf("branch created despite the error: %q", out)
	}
}

func TestDirtyTreeIsRejected(t *testing.T) {
	tree := gitTestTree(t)
	if err := os.WriteFile(filepath.Join(tree, "stable", "core", "foo", "untracked"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"foo"}, Version: "2.0",
		Apply: true, Cache: t.TempDir(),
	}); err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("err = %v", err)
	}
}

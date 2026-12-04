package bump

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// newBulkServer serves a directory listing and the matching tarballs for two
// recipes. The payloads are not real archives; the bump code only needs to
// download them to compute checksums.
func newBulkServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/listing/":
			fmt.Fprint(w, `<a href="foo-1.0.tar.gz">foo</a><a href="foo-2.0.tar.gz">foo</a>`+
				`<a href="bar-1.0.tar.gz">bar</a><a href="bar-2.0.tar.gz">bar</a>`)
		case strings.HasPrefix(r.URL.Path, "/foo-"), strings.HasPrefix(r.URL.Path, "/bar-"):
			fmt.Fprint(w, "payload"+strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".tar.gz"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeBulkRecipe(t *testing.T, tree, name string, srv *httptest.Server) string {
	t.Helper()
	old := []byte("payload" + name + "-1.0")
	sum := sha256.Sum256(old)
	return writeTestRecipe(t, tree, "stable", "core", name, "1.0", map[string]string{
		"update.conf": "TYPE=url\nURL=" + srv.URL + "/listing/\n" +
			"REGEX=" + name + `-([0-9.]+)\.tar\.gz` + "\n" +
			"SOURCE_TEMPLATE=" + srv.URL + "/" + name + "-${VERSION}.tar.gz\n",
		"sources":   srv.URL + "/" + name + "-1.0.tar.gz\n",
		"checksums": hex.EncodeToString(sum[:]) + "\n",
	})
}

func TestApplyAllPackages(t *testing.T) {
	srv := newBulkServer(t)
	tree := t.TempDir()
	fooDir := writeBulkRecipe(t, tree, "foo", srv)
	barDir := writeBulkRecipe(t, tree, "bar", srv)
	manualDir := writeTestRecipe(t, tree, "stable", "core", "manual", "1.0", nil)

	plans, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", AllPackages: true, Apply: true, Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 3 {
		t.Fatalf("plans = %d", len(plans))
	}
	status := map[string]Status{}
	applied := map[string]bool{}
	for _, p := range plans {
		status[p.Package] = p.Status
		applied[p.Package] = p.Applied
	}
	if status["foo"] != StatusUpdate || status["bar"] != StatusUpdate || !applied["foo"] || !applied["bar"] {
		t.Fatalf("plans = %+v", plans)
	}
	if status["manual"] != StatusManual || applied["manual"] {
		t.Fatalf("manual plan = %+v", plans)
	}
	for _, dir := range []string{fooDir, barDir} {
		if got := readFile(t, filepath.Join(dir, "version")); got != "2.0\n" {
			t.Fatalf("%s version = %q", dir, got)
		}
	}
	if got := readFile(t, filepath.Join(manualDir, "version")); got != "1.0\n" {
		t.Fatalf("manual version = %q", got)
	}
}

func TestApplyAllPackagesContinuesAfterPlanError(t *testing.T) {
	srv := newBulkServer(t)
	tree := t.TempDir()
	fooDir := writeBulkRecipe(t, tree, "foo", srv)
	badDir := writeTestRecipe(t, tree, "stable", "core", "bad", "1.0", map[string]string{
		"update.conf": "TYPE=url\nURL=" + srv.URL + "/missing/\nREGEX=bad-([0-9.]+)\\.tar\\.gz\n",
		"sources":     srv.URL + "/bad-1.0.tar.gz\n",
		"checksums":   strings.Repeat("0", 64) + "\n",
	})

	plans, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", AllPackages: true, Apply: true, Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]Status{}
	for _, p := range plans {
		status[p.Package] = p.Status
	}
	if status["foo"] != StatusUpdate || status["bad"] != StatusError {
		t.Fatalf("status = %v", status)
	}
	if got := readFile(t, filepath.Join(fooDir, "version")); got != "2.0\n" {
		t.Fatalf("foo version = %q", got)
	}
	if got := readFile(t, filepath.Join(badDir, "version")); got != "1.0\n" {
		t.Fatalf("bad version = %q", got)
	}
}

func TestApplyAllPackagesRejectsExplicitArguments(t *testing.T) {
	tree := t.TempDir()
	cases := []Options{
		{Tree: tree, AllPackages: true, Packages: []string{"foo"}, Apply: true},
		{Tree: tree, AllPackages: true, Version: "2.0", Apply: true},
		{Tree: tree, AllPackages: true, Source: "archive.tar.xz", Apply: true},
		{Tree: tree, AllPackages: true, CheckDeps: true, Apply: true},
	}
	for _, o := range cases {
		if _, err := Run(context.Background(), o); err == nil {
			t.Errorf("options %+v were accepted", o)
		}
	}
}

func TestApplyAllPackagesRequiresExplicitSelection(t *testing.T) {
	tree := t.TempDir()
	if _, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Apply: true, Cache: t.TempDir(),
	}); err == nil || !strings.Contains(err.Error(), "--all-packages") {
		t.Fatalf("err = %v", err)
	}
}

func TestApplyAllPackagesCommitsOneBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	srv := newBulkServer(t)
	tree := t.TempDir()
	writeBulkRecipe(t, tree, "foo", srv)
	writeBulkRecipe(t, tree, "bar", srv)
	gitInit(t, tree)

	if _, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", AllPackages: true,
		Apply: true, Commit: true, Cache: t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}
	branch, _ := exec.Command("git", "-C", tree, "branch", "--show-current").Output()
	if !strings.HasPrefix(strings.TrimSpace(string(branch)), "bump/recipes-") {
		t.Fatalf("branch = %q", branch)
	}
	files, _ := exec.Command("git", "-C", tree, "show", "--name-only", "--pretty=format:", "HEAD").Output()
	for _, want := range []string{"stable/core/foo/version", "stable/core/bar/version"} {
		if !strings.Contains(string(files), want) {
			t.Fatalf("commit files = %q", files)
		}
	}
	if status, _ := exec.Command("git", "-C", tree, "status", "--porcelain").Output(); strings.TrimSpace(string(status)) != "" {
		t.Fatalf("work tree dirty after commit: %q", status)
	}
}

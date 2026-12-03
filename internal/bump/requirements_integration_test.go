package bump

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func upstreamTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// setupRequirementTree creates libxml2 2.13.9 and libxslt 1.1.43, and serves
// a libxslt 1.1.45 archive whose configure.ac requires libxml2 >= 2.15.1.
func setupRequirementTree(t *testing.T) (tree, libxsltDir string, srv *httptest.Server) {
	t.Helper()
	tree = t.TempDir()
	writeTestRecipe(t, tree, "stable", "core", "libxml2", "2.13.9", nil)
	archive := upstreamTarGz(t, map[string]string{
		"libxslt-1.1.45/configure.ac": "LIBXML_REQUIRED_VERSION=2.15.1\n" +
			"PKG_CHECK_MODULES([LIBXML], [libxml-2.0 >= $LIBXML_REQUIRED_VERSION])\n",
	})
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/libxslt-1.1.45.tar.gz" {
			_, _ = w.Write(archive)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	libxsltDir = writeTestRecipe(t, tree, "stable", "core", "libxslt", "1.1.43", map[string]string{
		"sources":   srv.URL + "/libxslt-1.1.43.tar.gz\n",
		"checksums": strings.Repeat("0", 64) + "\n",
		"depends":   "libxml2\n",
	})
	return tree, libxsltDir, srv
}

func TestApplyBlocksTooOldDependency(t *testing.T) {
	tree, dir, _ := setupRequirementTree(t)
	plans, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"libxslt"}, Version: "1.1.45",
		Apply: true, Cache: t.TempDir(),
	})
	if err == nil || !strings.Contains(err.Error(), "libxml2 >= 2.15.1") {
		t.Fatalf("err = %v", err)
	}
	if len(plans) != 1 || plans[0].Status != StatusBlocked {
		t.Fatalf("plans = %+v", plans)
	}
	if got := readFile(t, filepath.Join(dir, "version")); got != "1.1.43\n" {
		t.Fatalf("version was written despite the gate: %q", got)
	}
}

func TestApplyAllowsSatisfiedDependency(t *testing.T) {
	tree, dir, _ := setupRequirementTree(t)
	if err := os.WriteFile(filepath.Join(tree, "stable", "core", "libxml2", "version"), []byte("2.15.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plans, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"libxslt"}, Version: "1.1.45",
		Apply: true, Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 || !plans[0].Applied {
		t.Fatalf("plans = %+v", plans)
	}
	if got := readFile(t, filepath.Join(dir, "version")); got != "1.1.45\n" {
		t.Fatalf("version = %q", got)
	}
}

func TestCheckDepsBlocksWithoutWriting(t *testing.T) {
	tree, dir, _ := setupRequirementTree(t)
	plans, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"libxslt"}, Version: "1.1.45",
		CheckDeps: true, Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 || plans[0].Status != StatusBlocked {
		t.Fatalf("plans = %+v", plans)
	}
	if !plans[0].RequirementsChecked || len(plans[0].Requirements) == 0 {
		t.Fatalf("requirements not recorded: %+v", plans[0])
	}
	if got := readFile(t, filepath.Join(dir, "version")); got != "1.1.43\n" {
		t.Fatalf("check wrote version %q", got)
	}
}

func TestIgnoreRequirements(t *testing.T) {
	tree, dir, _ := setupRequirementTree(t)
	plans, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"libxslt"}, Version: "1.1.45",
		Apply: true, IgnoreRequirements: true, Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 || !plans[0].Applied {
		t.Fatalf("plans = %+v", plans)
	}
	if got := readFile(t, filepath.Join(dir, "version")); got != "1.1.45\n" {
		t.Fatalf("version = %q", got)
	}
}

func TestRequirementErrorMentionsSource(t *testing.T) {
	p := &Plan{Package: "libxslt", Requirements: []Requirement{{
		Module: "libxml-2.0", Package: "libxml2", Op: ">=", Version: "2.15.1",
		Available: "2.13.9", Source: "configure.ac:2", Mapped: true, Declared: true,
	}}}
	err := requirementError(p)
	if err == nil || !strings.Contains(err.Error(), "configure.ac:2") {
		t.Fatalf("err = %v", err)
	}
}

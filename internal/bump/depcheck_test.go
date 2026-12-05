package bump

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/studio-nosa-tech/zpkg/internal/depspec"
	"github.com/studio-nosa-tech/zpkg/internal/options"
	"github.com/studio-nosa-tech/zpkg/internal/recipe"
)

func testOptions(t *testing.T, body string) options.Options {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc", "zpkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc", "zpkg", "use.conf"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	o, err := options.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestMissingDependencies(t *testing.T) {
	o := testOptions(t, "ssl\n")
	r := &recipe.Recipe{
		Name: "app",
		Depends: []string{
			"foo", ">=bar-2.0", "ssl?openssl", "!debug?gdb", "virtual/thing",
		},
		MakeDepends: []string{"rust"},
	}
	installed := []installedPackage{
		{name: "foo", slot: "0", version: "1.0"},
		{name: "bar", slot: "0", version: "1.5"},
		{name: "openssl", slot: "0", version: "1.0"},
		{name: "provider", slot: "0", version: "1.0", provides: []depspec.Atom{
			{Name: "virtual/thing", Version: "1.0"},
		}},
	}
	missing, err := missingDependencies(r, o, installed)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := atomNames(missing), []string{"bar", "gdb", "rust"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("missing names = %v, want %v (atoms: %s)", got, want, joinAtoms(missing))
	}
	if !strings.Contains(joinAtoms(missing), ">=bar-2.0") {
		t.Fatalf("version constraint missing from %q", joinAtoms(missing))
	}
}

func TestMissingDependenciesUseConstraints(t *testing.T) {
	o := testOptions(t, "")
	r := &recipe.Recipe{Name: "app", Depends: []string{"foo[ssl]", "foo[-nls]", "foo[ssl?]"}}
	installed := []installedPackage{{name: "foo", slot: "0", version: "1.0", use: []string{"nls"}}}
	missing, err := missingDependencies(r, o, installed)
	if err != nil {
		t.Fatal(err)
	}
	// foo[ssl] and foo[-nls] fail; foo[ssl?] is optional and passes.
	if len(missing) != 2 {
		t.Fatalf("missing = %s", joinAtoms(missing))
	}
	if !strings.Contains(joinAtoms(missing), "foo[ssl]") || !strings.Contains(joinAtoms(missing), "foo[-nls]") {
		t.Fatalf("missing = %s", joinAtoms(missing))
	}
}

func TestCheckBuildDependenciesExplicit(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc", "zpkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZPKG_ROOT", root)
	t.Setenv("ZPKG_DB", filepath.Join(root, "db"))

	tree := t.TempDir()
	dir := writeTestRecipe(t, tree, "stable", "core", "app", "1.0", map[string]string{
		"depends": "rust\n",
	})
	_, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"app"}, Version: "1.1",
		Apply: true, Build: true, CheckBuildDeps: true, Cache: t.TempDir(),
	})
	if err == nil || !strings.Contains(err.Error(), "rust") || !strings.Contains(err.Error(), "zpkg install") {
		t.Fatalf("err = %v", err)
	}
	if got := readFile(t, filepath.Join(dir, "version")); got != "1.0\n" {
		t.Fatalf("version was written before the dependency check: %q", got)
	}
}

func TestCheckBuildDependenciesAllPackagesBlocks(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc", "zpkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZPKG_ROOT", root)
	t.Setenv("ZPKG_DB", filepath.Join(root, "db"))

	newPlan := func() *Plan {
		return &Plan{
			Channel: "stable", Package: "cargo-c", Status: StatusUpdate,
			Recipe: &recipe.Recipe{Name: "cargo-c", Depends: []string{"rust"}},
		}
	}
	p := newPlan()
	if err := checkBuildDependencies([]*Plan{p}, true); err != nil {
		t.Fatal(err)
	}
	if p.Status != StatusBlocked || !strings.Contains(p.Note, "rust") || !strings.Contains(p.Note, "zpkg install rust") {
		t.Fatalf("plan = %+v", p)
	}

	if err := checkBuildDependencies([]*Plan{newPlan()}, false); err == nil ||
		!strings.Contains(err.Error(), "zpkg install rust") {
		t.Fatalf("err = %v", err)
	}
}

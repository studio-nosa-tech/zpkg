package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/studio-nosa-tech/zpkg/internal/config"
	"github.com/studio-nosa-tech/zpkg/internal/pkgdb"
)

const phaseOwnerBuild = `#!/bin/sh
set -e
mkdir -p "$ZPKG_DESTROOT/usr/bin"
if [ -e "$ZPKG_ROOT/usr/bin/bdep" ]; then
  echo owner-two > "$ZPKG_DESTROOT/usr/bin/owner"
  echo owner:2 >> "$ZPKG_ROOT/phase.log"
else
  echo owner-one > "$ZPKG_DESTROOT/usr/bin/owner"
  echo owner:1 >> "$ZPKG_ROOT/phase.log"
fi
`

const phaseBDepBuild = `#!/bin/sh
set -e
mkdir -p "$ZPKG_DESTROOT/usr/bin"
echo bdep > "$ZPKG_DESTROOT/usr/bin/bdep"
echo bdep:1 >> "$ZPKG_ROOT/phase.log"
`

func TestRebuildAfterTwoPhaseInstall(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	root, repo := t.TempDir(), t.TempDir()
	testSlotRecipe(t, repo, "owner", "1.0", "owner", map[string]string{
		"build":         phaseOwnerBuild,
		"rebuild_after": "bdep\n",
	})
	testSlotRecipe(t, repo, "bdep", "1.0", "bdep", map[string]string{
		"build":   phaseBDepBuild,
		"depends": "owner\n",
	})
	slotTestEnv(t, root, repo)

	if err := cmdBuildInstall([]string{"bdep"}, true, installOptions{noSandbox: true}); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(root, "usr/bin/owner")); got != "owner-two\n" {
		t.Fatalf("owner = %q; want the post-rebuild build", got)
	}
	log := readTestFile(t, filepath.Join(root, "phase.log"))
	if log != "owner:1\nbdep:1\nowner:2\n" {
		t.Fatalf("phase log = %q", log)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	db := pkgdb.DB{Dir: cfg.DB}
	rec, err := db.Get("owner", "0")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Meta == nil || len(rec.Meta.RebuildAfter) != 1 || rec.Meta.RebuildAfter[0] != "bdep" {
		t.Fatalf("owner metadata = %+v", rec.Meta)
	}
}

func TestRebuildAfterLaterDependency(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	root, repo := t.TempDir(), t.TempDir()
	testSlotRecipe(t, repo, "owner", "1.0", "owner", map[string]string{
		"build":         phaseOwnerBuild,
		"rebuild_after": "bdep\n",
	})
	testSlotRecipe(t, repo, "bdep", "1.0", "bdep", map[string]string{
		"build":   phaseBDepBuild,
		"depends": "owner\n",
	})
	slotTestEnv(t, root, repo)

	// Install owner alone: bdep is not in the plan, so no rebuild is due.
	if err := cmdBuildInstall([]string{"owner"}, true, installOptions{noSandbox: true}); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(root, "usr/bin/owner")); got != "owner-one\n" {
		t.Fatalf("owner after first install = %q", got)
	}
	// Installing bdep later must rebuild owner.
	if err := cmdBuildInstall([]string{"bdep"}, true, installOptions{noSandbox: true}); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(root, "usr/bin/owner")); got != "owner-two\n" {
		t.Fatalf("owner after bdep install = %q", got)
	}
	log := readTestFile(t, filepath.Join(root, "phase.log"))
	if !strings.Contains(log, "owner:1\n") || !strings.Contains(log, "owner:2\n") {
		t.Fatalf("phase log = %q", log)
	}
}

func TestPostDependsSelectedAndRebuilt(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	root, repo := t.TempDir(), t.TempDir()
	testSlotRecipe(t, repo, "owner", "1.0", "owner", map[string]string{
		"build":         phaseOwnerBuild,
		"postdepends":   "bdep\n",
		"rebuild_after": "bdep\n",
	})
	testSlotRecipe(t, repo, "bdep", "1.0", "bdep", map[string]string{
		"build":   phaseBDepBuild,
		"depends": "owner\n",
	})
	slotTestEnv(t, root, repo)

	// bdep is selected through owner's postdepends even though it is not a
	// normal dependency of owner.
	if err := cmdBuildInstall([]string{"owner"}, true, installOptions{noSandbox: true}); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(root, "usr/bin/owner")); got != "owner-two\n" {
		t.Fatalf("owner = %q", got)
	}
	log := readTestFile(t, filepath.Join(root, "phase.log"))
	if log != "owner:1\nbdep:1\nowner:2\n" {
		t.Fatalf("phase log = %q", log)
	}
}

const phaseOwnerFailRebuild = `#!/bin/sh
set -e
mkdir -p "$ZPKG_DESTROOT/usr/bin"
if [ -e "$ZPKG_ROOT/usr/bin/bdep" ]; then
  echo "rebuild failed on purpose" >&2
  exit 1
fi
echo owner-one > "$ZPKG_DESTROOT/usr/bin/owner"
echo owner:1 >> "$ZPKG_ROOT/phase.log"
`

func TestRebuildAfterFailureKeepsFirstBuild(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	root, repo := t.TempDir(), t.TempDir()
	testSlotRecipe(t, repo, "owner", "1.0", "owner", map[string]string{
		"build":         phaseOwnerFailRebuild,
		"rebuild_after": "bdep\n",
	})
	testSlotRecipe(t, repo, "bdep", "1.0", "bdep", map[string]string{
		"build":   phaseBDepBuild,
		"depends": "owner\n",
	})
	slotTestEnv(t, root, repo)

	err := cmdBuildInstall([]string{"bdep"}, true, installOptions{noSandbox: true})
	if err == nil || !strings.Contains(err.Error(), "postdepends rebuild failed") {
		t.Fatalf("err = %v", err)
	}
	if got := readTestFile(t, filepath.Join(root, "usr/bin/owner")); got != "owner-one\n" {
		t.Fatalf("first owner build was not preserved: %q", got)
	}
	if got := readTestFile(t, filepath.Join(root, "usr/bin/bdep")); got != "bdep\n" {
		t.Fatalf("bdep = %q", got)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (pkgdb.DB{Dir: cfg.DB}).Get("owner", "0"); err != nil {
		t.Fatalf("owner record missing after failed rebuild: %v", err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

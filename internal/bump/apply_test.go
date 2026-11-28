package bump

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestRecipe(t *testing.T, tree, channel, category, name, ver string, extra map[string]string) string {
	t.Helper()
	dir := filepath.Join(tree, channel, category, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"version": ver + "\n",
		"build": "#!/bin/sh\nset -e\nmkdir -p \"$ZPKG_DESTROOT/usr/bin\"\n" +
			"printf '%s\\n' \"$ZPKG_VERSION\" > \"$ZPKG_DESTROOT/usr/bin/" + name + "\"\n",
	}
	for k, v := range extra {
		files[k] = v
	}
	for k, v := range files {
		if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestApplyExplicitVersion(t *testing.T) {
	tree := t.TempDir()
	dir := writeTestRecipe(t, tree, "stable", "core", "foo", "1.0", map[string]string{
		"revision": "3\n",
		"build":    "#!/bin/sh\nset -e\necho 1.0 > \"$ZPKG_DESTROOT/foo\"\n",
	})
	plans, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"foo"}, Version: "2.0",
		Apply: true, Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 || !plans[0].Applied {
		t.Fatalf("plans = %+v", plans)
	}
	if got := readFile(t, filepath.Join(dir, "version")); got != "2.0\n" {
		t.Fatalf("version = %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "build")); !strings.Contains(got, "2.0") || strings.Contains(got, "1.0") {
		t.Fatalf("build = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "revision")); !os.IsNotExist(err) {
		t.Fatalf("revision survived: %v", err)
	}
}

func TestCheckDoesNotWrite(t *testing.T) {
	tree := t.TempDir()
	dir := writeTestRecipe(t, tree, "stable", "core", "foo", "1.0", nil)
	plans, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"foo"}, Version: "2.0",
		Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 || plans[0].Status != StatusUpdate {
		t.Fatalf("plans = %+v", plans)
	}
	if got := readFile(t, filepath.Join(dir, "version")); got != "1.0\n" {
		t.Fatalf("check wrote version %q", got)
	}
}

func TestDowngradeAndManual(t *testing.T) {
	tree := t.TempDir()
	writeTestRecipe(t, tree, "stable", "core", "foo", "2.0", nil)
	plans, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"foo"}, Version: "1.0",
		Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if plans[0].Status != StatusDowngrade {
		t.Fatalf("status = %s", plans[0].Status)
	}
	writeTestRecipe(t, tree, "stable", "core", "bar", "1.0", nil)
	plans, err = Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"bar"}, Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if plans[0].Status != StatusManual {
		t.Fatalf("status = %s", plans[0].Status)
	}
}

func TestApplySourcesAndChecksums(t *testing.T) {
	body := map[string]string{
		"/foo-1.0.tar.gz": "payload-1.0",
		"/foo-2.0.tar.gz": "payload-2.0",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, ok := body[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, v)
	}))
	defer srv.Close()
	tree := t.TempDir()
	oldSum := sha256.Sum256([]byte("payload-1.0"))
	dir := writeTestRecipe(t, tree, "stable", "core", "foo", "1.0", map[string]string{
		"sources":   srv.URL + "/foo-1.0.tar.gz\n",
		"checksums": "# sha256 verified 2026-11-29\n" + hex.EncodeToString(oldSum[:]) + "\n",
		"build":     "#!/bin/sh\nset -e\ncd \"$ZPKG_SRC/foo-1.0\"\n",
	})
	plans, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"foo"}, Version: "2.0",
		Apply: true, Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !plans[0].Applied {
		t.Fatalf("not applied: %+v", plans[0])
	}
	if got := readFile(t, filepath.Join(dir, "sources")); !strings.Contains(got, "foo-2.0.tar.gz") {
		t.Fatalf("sources = %q", got)
	}
	newSum := sha256.Sum256([]byte("payload-2.0"))
	if got := readFile(t, filepath.Join(dir, "checksums")); !strings.Contains(got, hex.EncodeToString(newSum[:])) ||
		!strings.Contains(got, "# sha256 verified") {
		t.Fatalf("checksums = %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "build")); !strings.Contains(got, "foo-2.0") {
		t.Fatalf("build = %q", got)
	}
}

func TestApplyCompanion(t *testing.T) {
	tree := t.TempDir()
	parent := writeTestRecipe(t, tree, "stable", "core", "linux", "1.0", map[string]string{
		"update.conf": "TYPE=kernel\nSERIES=1\nCOMPANION=linux-headers\n",
		"revision":    "2\n",
	})
	comp := writeTestRecipe(t, tree, "stable", "core", "linux-headers", "1.0", map[string]string{
		"update.conf": "TYPE=manual\n",
		"revision":    "1\n",
	})
	plans, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"linux"}, Version: "1.1",
		Apply: true, Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 || !plans[0].Applied || plans[0].Companion == nil || !plans[0].Companion.Applied {
		t.Fatalf("plans = %+v", plans)
	}
	if got := readFile(t, filepath.Join(parent, "version")); got != "1.1\n" {
		t.Fatalf("parent version = %q", got)
	}
	if got := readFile(t, filepath.Join(comp, "version")); got != "1.1\n" {
		t.Fatalf("companion version = %q", got)
	}
	if _, err := os.Stat(filepath.Join(comp, "revision")); !os.IsNotExist(err) {
		t.Fatalf("companion revision survived: %v", err)
	}
}

func TestBuildFailureRollsBack(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	tree := t.TempDir()
	dir := writeTestRecipe(t, tree, "stable", "core", "foo", "1.0", map[string]string{
		"revision": "4\n",
		"build":    "#!/bin/sh\nset -e\nexit 1\n",
	})
	if _, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"foo"}, Version: "2.0",
		Apply: true, Build: true, NoSandbox: true, Cache: t.TempDir(),
	}); err == nil {
		t.Fatal("build failure was accepted")
	}
	if got := readFile(t, filepath.Join(dir, "version")); got != "1.0\n" {
		t.Fatalf("version was not rolled back: %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "revision")); got != "4\n" {
		t.Fatalf("revision was not restored: %q", got)
	}
}

func TestApplyBuildGate(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	tree := t.TempDir()
	dir := writeTestRecipe(t, tree, "stable", "core", "foo", "1.0", nil)
	plans, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable", Packages: []string{"foo"}, Version: "2.0",
		Apply: true, Build: true, NoSandbox: true, Cache: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !plans[0].Built {
		t.Fatalf("not built: %+v", plans[0])
	}
	if got := readFile(t, filepath.Join(dir, "version")); got != "2.0\n" {
		t.Fatalf("version = %q", got)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

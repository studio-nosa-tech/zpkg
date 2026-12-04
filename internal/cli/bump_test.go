package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeBumpRecipe(t *testing.T, tree, channel, name, version string, extra map[string]string) string {
	t.Helper()
	dir := filepath.Join(tree, channel, "core", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"version": version + "\n",
		"build":   "#!/bin/sh\nset -e\nmkdir -p \"$ZPKG_DESTROOT/usr/bin\"\nprintf '%s\\n' \"$ZPKG_VERSION\" > \"$ZPKG_DESTROOT/usr/bin/" + name + "\"\n",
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

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	callErr := fn()
	_ = w.Close()
	os.Stdout = old
	data, _ := io.ReadAll(r)
	return string(data), callErr
}

func TestBumpCLIApplyExplicit(t *testing.T) {
	tree := t.TempDir()
	dir := writeBumpRecipe(t, tree, "stable", "foo", "1.0", nil)
	out, err := captureStdout(t, func() error {
		return cmdBump([]string{"--tree", tree, "--channel", "stable", "foo", "2.0", "--apply"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "applied") {
		t.Fatalf("output = %q", out)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "version")); err != nil || string(data) != "2.0\n" {
		t.Fatalf("version = %q, %v", data, err)
	}
}

func TestBumpCLIJSONCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"tag_name":"v1.2.4","draft":false,"prerelease":false}]`)
	}))
	defer srv.Close()
	tree := t.TempDir()
	dir := writeBumpRecipe(t, tree, "stable", "foo", "1.2.3", map[string]string{
		"update.conf": "TYPE=github\nREPO=owner/repo\nTAG_REGEX=^v?([0-9.]+)$\n" +
			"URL=" + srv.URL + "\nSOURCE_TEMPLATE=https://example.invalid/foo-${VERSION}.tar.gz\n",
		"sources":   "https://example.invalid/foo-1.2.3.tar.gz\n",
		"checksums": strings.Repeat("a", 64) + "\n",
	})
	out, err := captureStdout(t, func() error {
		return cmdBump([]string{"--check", "--tree", tree, "--channel", "stable", "foo", "--json"})
	})
	if err != nil {
		t.Fatal(err)
	}
	var doc bumpJSON
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("JSON %q: %v", out, err)
	}
	if len(doc.Items) != 1 || doc.Items[0].Candidate != "1.2.4" || doc.Items[0].Status != "update" {
		t.Fatalf("doc = %+v", doc)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "version")); string(data) != "1.2.3\n" {
		t.Fatalf("check wrote version %q", data)
	}
}

func TestBumpCLIRejectsCommitWithoutApply(t *testing.T) {
	if err := cmdBump([]string{"--commit", "foo"}); err == nil {
		t.Fatal("--commit without --apply was accepted")
	}
}

func TestBumpCLIRequirementFlagsValidation(t *testing.T) {
	cases := [][]string{
		{"--check-deps"},
		{"--check", "--check-deps"},
		{"--check", "--check-deps", "foo", "--all-channels"},
		{"--ignore-requirements"},
	}
	for _, args := range cases {
		if err := cmdBump(args); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

func TestBumpCLIAllPackagesCheck(t *testing.T) {
	tree := t.TempDir()
	writeBumpRecipe(t, tree, "stable", "manual", "1.0", nil)
	out, err := captureStdout(t, func() error {
		return cmdBump([]string{"--all-packages", "--check", "--tree", tree, "--channel", "stable"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Summary:") || !strings.Contains(out, "manual") {
		t.Fatalf("output = %q", out)
	}
}

func TestBumpCLIAllPackagesValidation(t *testing.T) {
	cases := [][]string{
		{"--all-packages"},
		{"--all-packages", "--apply", "foo"},
		{"--all-packages", "--apply", "--stable", "1.0"},
		{"--all-packages", "--apply", "--source", "archive.tar.xz"},
		{"--all-packages", "--check", "--check-deps", "foo"},
	}
	for _, args := range cases {
		if err := cmdBump(args); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

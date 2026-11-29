package bump

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func writeScanRecipe(t *testing.T, dir, version string, sources []string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("version", version+"\n")
	var src, sums string
	for _, s := range sources {
		src += s + "\n"
		sums += "0000000000000000000000000000000000000000000000000000000000000000\n"
	}
	write("sources", src)
	write("checksums", sums)
	write("build", "#!/bin/sh\n")
}

func TestCheckAllToleratesUpstreamErrors(t *testing.T) {
	tree := t.TempDir()
	writeScanRecipe(t, filepath.Join(tree, "stable", "core", "foo"), "1.0.0",
		[]string{"http://127.0.0.1:1/foo-1.0.0.tar.gz"})
	writeScanRecipe(t, filepath.Join(tree, "stable", "core", "bar"), "1.0.0", nil)

	plans, err := Run(context.Background(), Options{Tree: tree, Channel: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 2 {
		t.Fatalf("plans = %d", len(plans))
	}
	status := map[string]Status{}
	for _, p := range plans {
		status[p.Package] = p.Status
	}
	if status["foo"] != StatusError {
		t.Fatalf("foo status = %s (%s)", status["foo"], plans[0].Note)
	}
	if status["bar"] != StatusManual {
		t.Fatalf("bar status = %s", status["bar"])
	}
}

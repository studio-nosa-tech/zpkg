package recipe

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadPostDependsAndRebuildAfter(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"version":       "1.0\n",
		"build":         "#!/bin/sh\n",
		"postdepends":   "polkit\n>=libfoo-2.0\n",
		"rebuild_after": "polkit\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r, err := LoadDir(dir, "elogind")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"polkit", ">=libfoo-2.0"}; !reflect.DeepEqual(r.PostDepends, want) {
		t.Errorf("PostDepends = %v, want %v", r.PostDepends, want)
	}
	if want := []string{"polkit"}; !reflect.DeepEqual(r.RebuildAfter, want) {
		t.Errorf("RebuildAfter = %v, want %v", r.RebuildAfter, want)
	}
}

package bump

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeMeta(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, MetadataFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadMetadataMissingIsManual(t *testing.T) {
	m, err := ReadMetadata(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if m.Present || m.Type != TypeManual || !m.BuildRewrite {
		t.Fatalf("metadata = %+v", m)
	}
}

func TestReadMetadataGitHubAndFragment(t *testing.T) {
	dir := t.TempDir()
	writeMeta(t, dir, "# upstream\nTYPE=github\nREPO=owner/repo\nTAG_REGEX=^v?([0-9.]+)$\n"+
		"SOURCE_TEMPLATE=https://example.invalid/v${VERSION}.tar.gz#asset-${VERSION}.tar.gz\n")
	m, err := ReadMetadata(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Type != TypeGitHub || m.Repo != "owner/repo" || !m.BuildRewrite {
		t.Fatalf("metadata = %+v", m)
	}
	if len(m.SourceTemplates) != 1 || !strings.Contains(m.SourceTemplates[0], "#asset-") {
		t.Fatalf("fragment was stripped: %+v", m.SourceTemplates)
	}
}

func TestReadMetadataIndexedSources(t *testing.T) {
	dir := t.TempDir()
	writeMeta(t, dir, "TYPE=url\nURL=https://example.invalid/\nREGEX=foo-([0-9.]+).tar.xz\n"+
		"SOURCE1=https://example.invalid/foo-${VERSION}.tar.xz\nSOURCE2=https://example.invalid/foo-${VERSION}.sig\n")
	m, err := ReadMetadata(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.SourceTemplates) != 2 || m.SourceTemplates[1] == "" {
		t.Fatalf("templates = %+v", m.SourceTemplates)
	}
}

func TestReadMetadataErrors(t *testing.T) {
	cases := []string{
		"TYPE=github\nREPO=owner/repo\n",                      // no TAG_REGEX
		"TYPE=url\nURL=https://example.invalid/\n",            // no REGEX
		"TYPE=github\nTYPE=github\n",                          // duplicate
		"TYPE=wat\n",                                          // unknown type
		"TYPE=url\nURL=x\nREGEX=x\nNOPE=1\n",                  // unknown key
		"TYPE=github\nREPO=o/r\nTAG_REGEX=([0-9]+)([0-9]+)\n", // two captures
	}
	for _, body := range cases {
		dir := t.TempDir()
		writeMeta(t, dir, body)
		if _, err := ReadMetadata(dir); err == nil {
			t.Errorf("metadata %q was accepted", body)
		}
	}
}

func TestReadMetadataSelfDefaultArchive(t *testing.T) {
	dir := t.TempDir()
	writeMeta(t, dir, "TYPE=self\n")
	m, err := ReadMetadata(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Archive != "zignos-zpkg-${VERSION}.tar.xz" {
		t.Fatalf("archive = %q", m.Archive)
	}
}

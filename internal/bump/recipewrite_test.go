package bump

import (
	"strings"
	"testing"
)

func TestRewriteVersion(t *testing.T) {
	got, err := rewriteVersion("# comment\n1.2.3\n", "1.2.4")
	if err != nil || got != "# comment\n1.2.4\n" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := rewriteVersion("1.0\n2.0\n", "3.0"); err == nil {
		t.Fatal("multiple version lines accepted")
	}
}

func TestRewriteURLsReplacement(t *testing.T) {
	in := "# sources\nhttps://example.invalid/foo-1.2.3.tar.xz\n"
	got, err := rewriteURLs(in, "1.2.3", "1.2.4", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "# sources\nhttps://example.invalid/foo-1.2.4.tar.xz\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if _, err := rewriteURLs("https://x/foo-1.0.tar.xz\n", "1.2.3", "1.2.4", nil); err == nil {
		t.Fatal("URL without the old version was accepted")
	}
}

func TestRewriteURLsTemplates(t *testing.T) {
	in := "https://x/one.tar.xz\nhttps://x/two.tar.xz\n"
	got, err := rewriteURLs(in, "1", "2", []string{"https://x/v2/one.tar.xz", "https://x/v2/two.tar.xz"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "/v2/one.tar.xz") || !strings.Contains(got, "/v2/two.tar.xz") {
		t.Fatalf("got %q", got)
	}
	if _, err := rewriteURLs(in, "1", "2", []string{"only-one"}); err == nil {
		t.Fatal("template count mismatch accepted")
	}
}

func TestRewriteChecksums(t *testing.T) {
	in := "# sha256 verified 2026-11-23\n" + strings.Repeat("a", 64) + "\n"
	sum := strings.Repeat("b", 64)
	got, err := rewriteChecksums(in, []string{sum})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, sum) || !strings.Contains(got, "# sha256 verified") {
		t.Fatalf("got %q", got)
	}
	if _, err := rewriteChecksums(in, nil); err == nil {
		t.Fatal("checksum count mismatch accepted")
	}
}

func TestRefreshChecksumDate(t *testing.T) {
	in := "# sha256 verified 2026-11-23\n# LFS 13.1-systemd sources\n" + strings.Repeat("a", 64) + "\n"
	got := refreshChecksumDate(in, "2026-11-29")
	if !strings.Contains(got, "# sha256 verified 2026-11-29") || !strings.Contains(got, "LFS 13.1-systemd") {
		t.Fatalf("got %q", got)
	}
	// A date below the hash block is not a verification note.
	in = strings.Repeat("a", 64) + "\n# built 2026-11-23\n"
	if got := refreshChecksumDate(in, "2026-11-29"); got != in {
		t.Fatalf("trailing comment was rewritten: %q", got)
	}
}

func TestRewriteVersionText(t *testing.T) {
	text := "cd \"$ZPKG_SRC/bash-5.3\"\n--docdir=/usr/share/doc/bash-5.3\n"
	got, n := rewriteVersionText(text, "5.3", "5.4")
	if n != 2 || strings.Contains(got, "5.3") {
		t.Fatalf("got %q (n=%d)", got, n)
	}
	// A partial match inside 1.0.1 or 15.3 must not be replaced.
	got, n = rewriteVersionText("foo-1.0.1 bar-15.3", "1.0", "2.0")
	if n != 0 || got != "foo-1.0.1 bar-15.3" {
		t.Fatalf("partial replacement: %q (n=%d)", got, n)
	}
	// Prefixes such as v1.2.3 are handled by the boundary before the version.
	got, n = rewriteVersionText("tag=v1.2.3", "1.2.3", "1.2.4")
	if n != 1 || got != "tag=v1.2.4" {
		t.Fatalf("v-prefix: %q (n=%d)", got, n)
	}
}

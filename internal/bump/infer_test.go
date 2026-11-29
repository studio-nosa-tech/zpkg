package bump

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/studio-nosa-tech/zpkg/internal/recipe"
)

func inferFor(name, ver string, sources ...string) (Metadata, bool) {
	return InferMetadata(&recipe.Recipe{Name: name, Version: ver, Sources: sources})
}

func TestInferGitHubArchive(t *testing.T) {
	m, ok := inferFor("ninja", "1.13.2",
		"https://github.com/ninja-build/ninja/archive/refs/tags/v1.13.2.tar.gz")
	if !ok {
		t.Fatal("inference failed")
	}
	if m.Type != TypeGitHub || m.Repo != "ninja-build/ninja" || !m.Inferred {
		t.Fatalf("metadata = %+v", m)
	}
	if m.TagRegex != `^v([0-9]+\.[0-9]+\.[0-9]+)$` {
		t.Fatalf("tag regex = %q", m.TagRegex)
	}
	want := "https://github.com/ninja-build/ninja/archive/refs/tags/${TAG}.tar.gz"
	if len(m.SourceTemplates) != 1 || m.SourceTemplates[0] != want {
		t.Fatalf("template = %+v", m.SourceTemplates)
	}
	if got := expandTemplate(m.SourceTemplates[0], m, "1.13.2", "v1.13.2", "ninja"); got !=
		"https://github.com/ninja-build/ninja/archive/refs/tags/v1.13.2.tar.gz" {
		t.Fatalf("expanded = %q", got)
	}
}

func TestInferGitHubArchiveWithFragmentAndTagPrefix(t *testing.T) {
	m, ok := inferFor("openrc", "0.64.1",
		"https://github.com/OpenRC/openrc/archive/refs/tags/0.64.1.tar.gz#openrc-0.64.1.tar.gz")
	if !ok {
		t.Fatal("inference failed")
	}
	if m.TagRegex != `^([0-9]+\.[0-9]+\.[0-9]+)$` {
		t.Fatalf("tag regex = %q", m.TagRegex)
	}
	want := "https://github.com/OpenRC/openrc/archive/refs/tags/${TAG}.tar.gz#openrc-${VERSION}.tar.gz"
	if m.SourceTemplates[0] != want {
		t.Fatalf("template = %q", m.SourceTemplates[0])
	}

	m, ok = inferFor("fonts-noto", "2026.11.01",
		"https://github.com/notofonts/notofonts.github.io/archive/refs/tags/noto-monthly-release-2026.11.01.tar.gz")
	if !ok {
		t.Fatal("prefixed tag inference failed")
	}
	if m.TagRegex != `^noto-monthly-release-([0-9]+\.[0-9]+\.[0-9]+)$` {
		t.Fatalf("tag regex = %q", m.TagRegex)
	}
	if !strings.HasSuffix(m.SourceTemplates[0], "/${TAG}.tar.gz") {
		t.Fatalf("template = %q", m.SourceTemplates[0])
	}
}

func TestInferGitHubRelease(t *testing.T) {
	m, ok := inferFor("cmake", "4.5.1",
		"https://github.com/Kitware/CMake/releases/download/v4.5.1/cmake-4.5.1.tar.gz")
	if !ok {
		t.Fatal("inference failed")
	}
	if m.TagRegex != `^v([0-9]+\.[0-9]+\.[0-9]+)$` {
		t.Fatalf("tag regex = %q", m.TagRegex)
	}
	want := "https://github.com/Kitware/CMake/releases/download/${TAG}/cmake-${VERSION}.tar.gz"
	if m.SourceTemplates[0] != want {
		t.Fatalf("template = %q", m.SourceTemplates[0])
	}

	m, ok = inferFor("libevent", "2.1.13-stable",
		"https://github.com/libevent/libevent/releases/download/release-2.1.13-stable/libevent-2.1.13-stable.tar.gz")
	if !ok {
		t.Fatal("suffixed version inference failed")
	}
	if m.TagRegex != `^release-([0-9]+\.[0-9]+\.[0-9]+-stable)$` {
		t.Fatalf("tag regex = %q", m.TagRegex)
	}
}

func TestInferGitHubReleaseStaticAsset(t *testing.T) {
	m, ok := inferFor("app", "1.2.3",
		"https://github.com/owner/repo/releases/download/v1.2.3/assets.tar.gz")
	if !ok {
		t.Fatal("static asset inference failed")
	}
	want := "https://github.com/owner/repo/releases/download/${TAG}/assets.tar.gz"
	if m.SourceTemplates[0] != want {
		t.Fatalf("template = %q", m.SourceTemplates[0])
	}
}

func TestInferURL(t *testing.T) {
	m, ok := inferFor("autoconf", "2.73",
		"https://ftpmirror.gnu.org/autoconf/autoconf-2.73.tar.xz")
	if !ok {
		t.Fatal("inference failed")
	}
	if m.Type != TypeURL || m.URL != "https://ftpmirror.gnu.org/autoconf/" {
		t.Fatalf("metadata = %+v", m)
	}
	if m.Regex != `autoconf-([0-9]+\.[0-9]+)\.tar\.xz` {
		t.Fatalf("regex = %q", m.Regex)
	}
	if m.SourceTemplates[0] != "https://ftpmirror.gnu.org/autoconf/autoconf-${VERSION}.tar.xz" {
		t.Fatalf("template = %q", m.SourceTemplates[0])
	}
}

func TestInferURLSeriesAndFragment(t *testing.T) {
	m, ok := inferFor("gtk3", "3.24.43",
		"https://download.gnome.org/sources/gtk+/3.24/gtk+-3.24.43.tar.xz")
	if !ok {
		t.Fatal("inference failed")
	}
	if m.Series != "3.24" {
		t.Fatalf("series = %q", m.Series)
	}
	if m.Regex != `gtk\+-([0-9]+\.[0-9]+\.[0-9]+)\.tar\.xz` {
		t.Fatalf("regex = %q", m.Regex)
	}

	m, ok = inferFor("ca-certificates", "2026-11-16",
		"https://curl.se/ca/cacert-2026-11-16.pem#cacert.pem")
	if !ok {
		t.Fatal("fragment inference failed")
	}
	if m.URL != "https://curl.se/ca/" {
		t.Fatalf("url = %q", m.URL)
	}
	if m.Regex != `cacert-([0-9]+-[0-9]+-[0-9]+)\.pem` {
		t.Fatalf("regex = %q", m.Regex)
	}
	if m.SourceTemplates[0] != "https://curl.se/ca/cacert-${VERSION}.pem#cacert.pem" {
		t.Fatalf("template = %q", m.SourceTemplates[0])
	}
}

func TestInferURLVersionedDirectory(t *testing.T) {
	m, ok := inferFor("e2fsprogs", "1.47.4",
		"https://downloads.sourceforge.net/project/e2fsprogs/e2fsprogs/v1.47.4/e2fsprogs-1.47.4.tar.gz")
	if !ok {
		t.Fatal("versioned-directory inference failed")
	}
	if m.URL != "https://downloads.sourceforge.net/project/e2fsprogs/e2fsprogs/" || m.Series != "1.47" {
		t.Fatalf("metadata = %+v", m)
	}
	if m.Regex != `v([0-9]+\.[0-9]+\.[0-9]+)` {
		t.Fatalf("regex = %q", m.Regex)
	}
	want := "https://downloads.sourceforge.net/project/e2fsprogs/e2fsprogs/v${VERSION}/e2fsprogs-${VERSION}.tar.gz"
	if m.SourceTemplates[0] != want {
		t.Fatalf("template = %q", m.SourceTemplates[0])
	}

	m, ok = inferFor("breeze", "6.8.3",
		"https://download.kde.org/stable/plasma/6.8.3/breeze-6.8.3.tar.xz")
	if !ok {
		t.Fatal("KDE versioned-directory inference failed")
	}
	if m.URL != "https://download.kde.org/stable/plasma/" || m.Regex != `([0-9]+\.[0-9]+\.[0-9]+)` || m.Series != "6.8" {
		t.Fatalf("metadata = %+v", m)
	}
}

func TestInferRejectsManualShapes(t *testing.T) {
	cases := []struct {
		name, version string
		sources       []string
	}{
		{"meta", "1.0", nil},
		{"patched", "2.44", []string{
			"https://ftpmirror.gnu.org/glibc/glibc-2.44.tar.xz",
			"https://www.linuxfromscratch.org/patches/lfs/13.1/glibc-fhs-1.patch",
		}},
		{"commit", "0.3.1", []string{
			"https://github.com/ksnip/kColorPicker/archive/2781a262b6ae76ec2e9a2d86b3ab8892a90f06aa.tar.gz",
		}},
		{"7zip", "26.06", []string{
			"https://github.com/ip7z/7zip/releases/download/26.06/7z2606-src.tar.xz",
		}},
		{"release-asset-mismatch", "1.0.0", []string{
			"https://github.com/owner/repo/releases/download/v1.0.0/foo-1.0.1.tar.gz",
		}},
		{"lm-sensors", "3.6.2", []string{
			"https://github.com/lm-sensors/lm-sensors/archive/refs/tags/V3-6-2.tar.gz",
		}},
		{"boost", "1.87.0", []string{
			"https://archives.boost.io/release/1.87.0/source/boost_1_87_0.tar.bz2",
		}},
	}
	for _, tc := range cases {
		if _, ok := inferFor(tc.name, tc.version, tc.sources...); ok {
			t.Errorf("%s was inferred but should be manual", tc.name)
		}
	}
}

func TestInferTagRegexOnlyCapturesOneVersion(t *testing.T) {
	m, ok := inferFor("libevent", "2.1.13-stable",
		"https://github.com/libevent/libevent/releases/download/release-2.1.13-stable/libevent-2.1.13-stable.tar.gz")
	if !ok {
		t.Fatal("inference failed")
	}
	re := regexp.MustCompile(m.TagRegex)
	if got := re.FindStringSubmatch("release-2.1.14-stable"); len(got) != 2 || got[1] != "2.1.14-stable" {
		t.Fatalf("match = %v", got)
	}
	if re.MatchString("release-2.1.14-stable-extra") {
		t.Fatal("tag regex matched a longer tag")
	}
}

func TestInferredGitHubDetection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[
			{"tag_name":"v1.3.0","draft":false,"prerelease":false},
			{"tag_name":"v1.2.3","draft":false,"prerelease":false}
		]`)
	}))
	defer srv.Close()

	m, ok := inferFor("ninja", "1.2.3",
		"https://github.com/ninja-build/ninja/archive/refs/tags/v1.2.3.tar.gz")
	if !ok {
		t.Fatal("inference failed")
	}
	m.URL = srv.URL
	c, err := NewDetector(t.TempDir()).Detect(context.Background(), m, "1.2.3", "ninja")
	if err != nil {
		t.Fatal(err)
	}
	if c.Version != "1.3.0" || c.Tag != "v1.3.0" {
		t.Fatalf("candidate = %+v", c)
	}
	want := "https://github.com/ninja-build/ninja/archive/refs/tags/v1.3.0.tar.gz"
	if len(c.Source) != 1 || c.Source[0] != want {
		t.Fatalf("source = %v", c.Source)
	}
}

func TestInferredURLDetection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<a href="foo-1.1.0.tar.xz">foo-1.1.0.tar.xz</a>`)
	}))
	defer srv.Close()

	m, ok := inferFor("foo", "1.0.0", srv.URL+"/foo-1.0.0.tar.xz")
	if !ok {
		t.Fatal("inference failed")
	}
	if m.URL != srv.URL+"/" {
		t.Fatalf("url = %q", m.URL)
	}
	c, err := NewDetector(t.TempDir()).Detect(context.Background(), m, "1.0.0", "foo")
	if err != nil {
		t.Fatal(err)
	}
	if c.Version != "1.1.0" {
		t.Fatalf("candidate = %+v", c)
	}
	if len(c.Source) != 1 || c.Source[0] != srv.URL+"/foo-1.1.0.tar.xz" {
		t.Fatalf("source = %v", c.Source)
	}
}

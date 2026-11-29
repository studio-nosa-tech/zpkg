package bump

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDetectGitHubFiltersPrerelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[
			{"tag_name":"v1.2.3","draft":false,"prerelease":false},
			{"tag_name":"v1.2.4-rc1","draft":false,"prerelease":true},
			{"tag_name":"v1.3.0","draft":true,"prerelease":false}
		]`)
	}))
	defer srv.Close()
	d := NewDetector(t.TempDir())
	m := Metadata{
		Type: TypeGitHub, Repo: "owner/repo", TagRegex: `^v?([0-9]+\.[0-9]+\.[0-9]+.*)$`,
		Series: "1.2", BuildRewrite: true, URL: srv.URL, Path: "update.conf",
	}
	c, err := d.Detect(context.Background(), m, "1.2.2", "foo")
	if err != nil {
		t.Fatal(err)
	}
	if c.Version != "1.2.3" || c.Tag != "v1.2.3" {
		t.Fatalf("candidate = %+v", c)
	}
	if len(c.Source) != 1 {
		t.Fatalf("source = %v", c.Source)
	}
}

func TestDetectGitHubTagsFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/owner/repo/releases" {
			fmt.Fprint(w, `[]`)
			return
		}
		fmt.Fprint(w, `[{"name":"v2.0.0"},{"name":"v1.9.0"}]`)
	}))
	defer srv.Close()
	d := NewDetector(t.TempDir())
	m := Metadata{Type: TypeGitHub, Repo: "owner/repo", TagRegex: `^v([0-9.]+)$`, URL: srv.URL, Path: "update.conf"}
	c, err := d.Detect(context.Background(), m, "1.9.0", "foo")
	if err != nil {
		t.Fatal(err)
	}
	if c.Version != "2.0.0" {
		t.Fatalf("candidate = %+v", c)
	}
}

func TestDetectKernelSeries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{
			"latest_stable":{"version":"6.18.66"},
			"releases":[
				{"moniker":"mainline","version":"7.4-rc3","source":"https://git.example/linux-7.4-rc3.tar.gz"},
				{"moniker":"stable","version":"6.18.66","source":"https://cdn.example/linux-6.18.66.tar.xz"},
				{"moniker":"stable","version":"7.3.7","source":"https://cdn.example/linux-7.3.7.tar.xz"}
			]
		}`)
	}))
	defer srv.Close()
	d := NewDetector(t.TempDir())
	m := Metadata{Type: TypeKernel, Series: "6.18", URL: srv.URL, Path: "update.conf"}
	c, err := d.Detect(context.Background(), m, "6.18.65", "linux")
	if err != nil {
		t.Fatal(err)
	}
	if c.Version != "6.18.66" || len(c.Source) != 1 || c.Source[0] != "https://cdn.example/linux-6.18.66.tar.xz" {
		t.Fatalf("candidate = %+v", c)
	}
}

func TestDetectKernelMainline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{
			"latest_stable":{"version":"7.3.7"},
			"releases":[
				{"moniker":"mainline","version":"7.4-rc3","source":"https://git.example/linux-7.4-rc3.tar.gz"},
				{"moniker":"mainline","version":"7.5-rc1"},
				{"moniker":"stable","version":"7.3.7","source":"https://cdn.example/linux-7.3.7.tar.xz"}
			]
		}`)
	}))
	defer srv.Close()
	d := NewDetector(t.TempDir())
	m := Metadata{Type: TypeKernel, Series: "mainline", Prerelease: true, URL: srv.URL, Path: "update.conf"}
	c, err := d.Detect(context.Background(), m, "7.4-rc2", "linux")
	if err != nil {
		t.Fatal(err)
	}
	if c.Version != "7.5-rc1" || c.Source[0] != "https://git.kernel.org/torvalds/t/linux-7.5-rc1.tar.gz" {
		t.Fatalf("candidate = %+v", c)
	}
}

func TestDetectURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<a href="foo-1.2.3.tar.xz">x</a><a href="foo-1.10.0.tar.xz">y</a>`)
	}))
	defer srv.Close()
	d := NewDetector(t.TempDir())
	m := Metadata{
		Type: TypeURL, URL: srv.URL, Regex: `foo-([0-9.]+)\.tar\.xz`,
		SourceTemplates: []string{"https://cdn.example/foo-${VERSION}.tar.xz"}, Path: "update.conf",
	}
	c, err := d.Detect(context.Background(), m, "1.2.3", "foo")
	if err != nil {
		t.Fatal(err)
	}
	if c.Version != "1.10.0" {
		t.Fatalf("candidate = %+v", c)
	}
	if len(c.Source) != 1 || c.Source[0] != "https://cdn.example/foo-1.10.0.tar.xz" {
		t.Fatalf("source = %v", c.Source)
	}
}

func TestDetectRespectsSeriesAndPrerelease(t *testing.T) {
	m := Metadata{Series: "6.18"}
	c, err := selectCandidate([]candidateVersion{
		{version: "6.18.66"}, {version: "6.19.0"}, {version: "6.18.67-rc1"},
	}, m, "6.18.65")
	if err != nil {
		t.Fatal(err)
	}
	if c.Version != "6.18.66" {
		t.Fatalf("candidate = %+v", c)
	}
	m.Prerelease = true
	c, err = selectCandidate([]candidateVersion{{version: "6.18.67-rc1"}}, m, "6.18.65")
	if err != nil || c.Version != "6.18.67-rc1" {
		t.Fatalf("prerelease candidate = %+v, %v", c, err)
	}
}

func TestDetectGitHubTagsBeatStaleReleases(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/tags") {
			fmt.Fprint(w, `[{"name":"v1.7.0"},{"name":"v1.6.0"}]`)
			return
		}
		fmt.Fprint(w, `[{"tag_name":"v1.2.0","draft":false,"prerelease":false}]`)
	}))
	defer srv.Close()
	d := NewDetector(t.TempDir())
	m := Metadata{Type: TypeGitHub, Repo: "owner/repo", TagRegex: `^v([0-9.]+)$`, URL: srv.URL, Path: "update.conf"}
	c, err := d.Detect(context.Background(), m, "1.6.0", "foo")
	if err != nil {
		t.Fatal(err)
	}
	if c.Version != "1.7.0" {
		t.Fatalf("candidate = %+v", c)
	}
}

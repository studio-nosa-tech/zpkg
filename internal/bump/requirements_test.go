package bump

import (
	"strings"
	"testing"
)

func TestParseLibxsltConfigureAc(t *testing.T) {
	text := `LIBXML_REQUIRED_VERSION=2.15.1

PKG_CHECK_MODULES([LIBXML], [libxml-2.0 >= $LIBXML_REQUIRED_VERSION], [
  AC_MSG_ERROR([libxml2 is required])
])
`
	reqs, warnings := parseRequirementFile("configure.ac", []byte(text))
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(reqs) != 1 {
		t.Fatalf("requirements = %+v", reqs)
	}
	got := reqs[0]
	if got.Module != "libxml-2.0" || got.Op != ">=" || got.Version != "2.15.1" {
		t.Fatalf("requirement = %+v", got)
	}
}

func TestParseMesonDependency(t *testing.T) {
	text := `xrandr_dep = dependency('xrandr', version : '>= 1.3', required : false)
libxml_dep = dependency('libxml-2.0', version : '>= 2.15.1')
`
	reqs, _ := parseRequirementFile("meson.build", []byte(text))
	if len(reqs) != 2 {
		t.Fatalf("requirements = %+v", reqs)
	}
	byModule := map[string]Requirement{}
	for _, r := range reqs {
		byModule[r.Module] = r
	}
	if r := byModule["xrandr"]; r.Version != "1.3" || r.Op != ">=" {
		t.Errorf("xrandr = %+v", r)
	}
	if r := byModule["libxml-2.0"]; r.Version != "2.15.1" || r.Op != ">=" {
		t.Errorf("libxml = %+v", r)
	}
}

func TestParseCMake(t *testing.T) {
	text := `pkg_check_modules(LIBXML2 REQUIRED libxml2>=2.15.1)
find_package(Qt6 6.8 REQUIRED COMPONENTS Core)
find_package(Threads REQUIRED)
set(LIBFOO_MIN_VERSION 1.4.2)
find_package(LibFoo ${LIBFOO_MIN_VERSION} REQUIRED)
`
	reqs, warnings := parseRequirementFile("CMakeLists.txt", []byte(text))
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	byModule := map[string]Requirement{}
	for _, r := range reqs {
		byModule[r.Module] = r
	}
	if r, ok := byModule["libxml2"]; !ok || r.Version != "2.15.1" {
		t.Errorf("libxml2 = %+v", r)
	}
	if r, ok := byModule["Qt6"]; !ok || r.Version != "6.8" {
		t.Errorf("Qt6 = %+v", r)
	}
	if r, ok := byModule["LibFoo"]; !ok || r.Version != "1.4.2" {
		t.Errorf("LibFoo = %+v", r)
	}
	if _, ok := byModule["Threads"]; ok {
		t.Errorf("Threads has no version and should be skipped")
	}
}

func TestResolveModule(t *testing.T) {
	mm := newModuleMap(t.TempDir(), []string{
		"libxml2", "libX11", "libXrandr", "libblockdev", "glib", "zlib", "qtbase",
	})
	cases := map[string]string{
		"libxml-2.0":        "libxml2",
		"x11":               "libX11",
		"xrandr":            "libXrandr",
		"libblockdev-smart": "libblockdev",
		"glib-2.0":          "glib",
		"zlib":              "zlib",
		"Qt6":               "qtbase",
	}
	for module, want := range cases {
		got, ok := mm.resolve(module)
		if !ok || got != want {
			t.Errorf("resolve(%q) = %q, %v; want %q", module, got, ok, want)
		}
	}
	for _, module := range []string{"Threads", "OpenGL", "PkgConfig"} {
		if got, ok := mm.resolve(module); ok {
			t.Errorf("resolve(%q) = %q, want unmapped", module, got)
		}
	}
}

func TestRequirementError(t *testing.T) {
	p := &Plan{
		Package: "libxslt",
		Requirements: []Requirement{
			{Module: "libxml-2.0", Package: "libxml2", Op: ">=", Version: "2.15.1",
				Available: "2.13.9", Source: "configure.ac:1", Mapped: true, Declared: true},
			{Module: "xrandr", Package: "libXrandr", Op: ">=", Version: "1.3",
				Available: "1.5.5", Source: "meson.build:1", Mapped: true, Declared: true, Satisfied: true},
		},
	}
	err := requirementError(p)
	if err == nil || !strings.Contains(err.Error(), "libxml2 >= 2.15.1") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "libXrandr") {
		t.Fatalf("satisfied requirement leaked into error: %v", err)
	}
}

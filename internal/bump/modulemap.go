package bump

import (
	"os"
	"path/filepath"
	"strings"
)

// builtinModuleMap covers the modules that appear most often in upstream
// build files. A recipe tree can extend or override it with pkgconfig.map
// at the tree root.
var builtinModuleMap = map[string]string{
	"libxml-2.0":     "libxml2",
	"libxml2":        "libxml2",
	"libxslt":        "libxslt",
	"libxslt.so":     "libxslt",
	"x11":            "libX11",
	"xext":           "libXext",
	"xfixes":         "libXfixes",
	"xrandr":         "libXrandr",
	"xdamage":        "libXdamage",
	"xxf86vm":        "libXxf86vm",
	"xshmfence":      "libxshmfence",
	"xcb":            "libxcb",
	"xkbcommon":      "libxkbcommon",
	"wayland-client": "wayland",
	"wayland-server": "wayland",
	"wayland-egl":    "wayland",
	"glib-2.0":       "glib",
	"gobject-2.0":    "glib",
	"gio-2.0":        "glib",
	"gmodule-2.0":    "glib",
	"zlib":           "zlib",
	"libdrm":         "libdrm",
	"libpng":         "libpng",
	"libpng16":       "libpng",
	"libjpeg":        "libjpeg-turbo",
	"freetype2":      "freetype",
	"fontconfig":     "fontconfig",
	"harfbuzz":       "harfbuzz",
	"expat":          "expat",
	"openssl":        "openssl",
	"sqlite3":        "sqlite",
	"libcurl":        "curl",
	"libffi":         "libffi",
	"pixman-1":       "pixman",
	"cairo":          "cairo",
	"pango":          "pango",
	"gdk-pixbuf-2.0": "gdk-pixbuf",
	"gtk+-3.0":       "gtk3",
	"qt6":            "qtbase",
	"qt6core":        "qtbase",
	"qt6gui":         "qtbase",
	"qt6widgets":     "qtbase",
	"qt6qml":         "qtdeclarative",
	"qt6quick":       "qtdeclarative",
	"libblockdev":    "libblockdev",
	"ecm":            "extra-cmake-modules",
	"libudev":        "eudev",
	"libsystemd":     "elogind",
	"dbus-1":         "dbus",
	"libpcre2-8":     "pcre2",
	"ncursesw":       "ncurses",
	"readline":       "readline",
	"libarchive":     "libarchive",
	"libcap":         "libcap",
	"libelf":         "elfutils",
	"mount":          "util-linux",
	"blkid":          "util-linux",
	"uuid":           "util-linux",
	"xproto":         "xorgproto",
	"kbproto":        "xorgproto",
	"python3":        "python3",
	"python":         "python3",
	"perl":           "perl",
	"gettext":        "gettext",
}

// moduleMap is the effective module -> recipe table for one tree.
type moduleMap struct {
	explicit  map[string]string
	byNorm    map[string]string
	ambiguous map[string]bool
}

// loadModuleMap reads the built-in defaults plus <tree>/pkgconfig.map.
// Recipe names are indexed separately so callers can add the actual tree.
func loadModuleMap(tree string) map[string]string {
	out := make(map[string]string, len(builtinModuleMap))
	for k, v := range builtinModuleMap {
		out[k] = v
	}
	data, err := os.ReadFile(filepath.Join(tree, "pkgconfig.map"))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		out[strings.ToLower(fields[0])] = fields[1]
	}
	return out
}

func newModuleMap(tree string, recipeNames []string) *moduleMap {
	m := &moduleMap{
		explicit:  loadModuleMap(tree),
		byNorm:    map[string]string{},
		ambiguous: map[string]bool{},
	}
	for _, name := range recipeNames {
		n := normalizeModuleName(name)
		if n == "" {
			continue
		}
		if old, ok := m.byNorm[n]; ok && old != name {
			m.ambiguous[n] = true
			continue
		}
		m.byNorm[n] = name
	}
	return m
}

// resolve returns the recipe name for an upstream module or CMake package
// name. Ambiguous or unknown names return false.
func (m *moduleMap) resolve(module string) (string, bool) {
	raw := strings.ToLower(strings.TrimSpace(module))
	if p, ok := m.explicit[raw]; ok {
		return p, true
	}
	if p, ok := m.explicit[strings.TrimSuffix(raw, ".pc")]; ok {
		return p, true
	}
	n := normalizeModuleName(module)
	if n == "" {
		return "", false
	}
	if p, ok := m.byNorm[n]; ok {
		return p, !m.ambiguous[n]
	}
	best := ""
	for name := range m.byNorm {
		if m.ambiguous[name] || len(name) < 3 {
			continue
		}
		if strings.HasPrefix(n, name) || strings.HasSuffix(n, name) || strings.HasPrefix(name, n) {
			if len(name) > len(best) {
				best = name
			}
		}
	}
	if best != "" {
		return m.byNorm[best], true
	}
	return "", false
}

// normalizeModuleName makes pkg-config and CMake spellings comparable:
// libfoo-2.0, libfoo2, and Foo all collapse to "foo". It deliberately
// removes a leading "lib" and a trailing ABI suffix.
func normalizeModuleName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimSuffix(s, ".pc")
	for _, suffix := range []string{"-2.0", "-1.0", "-0.1"} {
		s = strings.TrimSuffix(s, suffix)
	}
	s = strings.TrimPrefix(s, "lib")
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

package version

import "testing"

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0", 0},
		{"1.0", "1.1", -1},
		{"1.9", "1.10", -1},
		{"1.0", "1.0.1", -1},
		{"1.0.0", "1.0", 0},
		{"1.0-r1", "1.0", 1},
		{"1.0-r10", "1.0-r9", 1},
		{"1.0_rc1", "1.0", -1},
		{"1.0", "1.0_p1", -1},
		{"6.8.2", "6.9.0", -1},
		{"9.2.1355", "9.2.999", 1},
		{"1.9.17p2", "1.9.17", 1},
	}
	for _, c := range cases {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestPrereleaseAndSeries(t *testing.T) {
	for _, v := range []string{"1.0_rc1", "7.4-rc3", "2.0-beta", "1.0-alpha"} {
		if !IsPrerelease(v) {
			t.Errorf("IsPrerelease(%q) = false", v)
		}
	}
	for _, v := range []string{"6.18.65", "7.4", "1.0_p1", "2026f"} {
		if IsPrerelease(v) {
			t.Errorf("IsPrerelease(%q) = true", v)
		}
	}
	cases := []struct {
		v, series string
		want      bool
	}{
		{"6.18.65", "6.18", true},
		{"7.3.6", "7.3", true},
		{"7.30.0", "7.3", false},
		{"2.1.13-stable", "2.1", true},
		{"B.02.20", "B.02", true},
		{"r63", "r63", true},
	}
	for _, c := range cases {
		if got := HasSeriesPrefix(c.v, c.series); got != c.want {
			t.Errorf("HasSeriesPrefix(%q, %q) = %v", c.v, c.series, got)
		}
	}
	if got := Series("6.18.65"); got != "6.18" {
		t.Errorf("Series = %q", got)
	}
	if got := Series("7.4-rc3"); got != "7.4" {
		t.Errorf("Series = %q", got)
	}
	if got := Major("6.18.65"); got != "6" {
		t.Errorf("Major = %q", got)
	}
}

func TestParse(t *testing.T) {
	pkgver, rev := Parse("1.2.3-r4")
	if pkgver != "1.2.3" || rev != 4 {
		t.Fatalf("Parse = (%q, %d), want (1.2.3, 4)", pkgver, rev)
	}
	pkgver, rev = Parse("1.2.3")
	if pkgver != "1.2.3" || rev != 0 {
		t.Fatalf("Parse = (%q, %d), want (1.2.3, 0)", pkgver, rev)
	}
	if got := String("1.2.3", 4); got != "1.2.3-r4" {
		t.Fatalf("String = %q", got)
	}
	if got := String("1.2.3", 0); got != "1.2.3" {
		t.Fatalf("String = %q", got)
	}
}

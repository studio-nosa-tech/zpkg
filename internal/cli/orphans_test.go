package cli

import (
	"reflect"
	"testing"

	"github.com/studio-nosa-tech/zpkg/internal/pkgdb"
)

func saveOrphanRec(t *testing.T, db pkgdb.DB, name, slot, version string, deps, provides []string) {
	t.Helper()
	rec := &pkgdb.Rec{
		Name: name, Slot: slot, Version: version,
		Meta: &pkgdb.Meta{Depends: deps, Provides: provides},
	}
	if err := db.Save(rec); err != nil {
		t.Fatal(err)
	}
}

func orphanKeys(entries []orphanEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Key)
	}
	return out
}

func TestScanOrphansWorldClosure(t *testing.T) {
	db := pkgdb.DB{Dir: t.TempDir()}
	saveOrphanRec(t, db, "app", "0", "1.0", []string{"liba"}, nil)
	saveOrphanRec(t, db, "liba", "0", "1.0", []string{"libb@1"}, nil)
	saveOrphanRec(t, db, "libb", "1", "2.0", nil, nil)
	saveOrphanRec(t, db, "libc", "0", "3.0", nil, nil)
	saveOrphanRec(t, db, "libd", "0", "1.0", []string{"libe"}, nil)
	saveOrphanRec(t, db, "libe", "0", "1.0", nil, nil)

	orphans, err := scanOrphans(db, []string{"app@0"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := orphanKeys(orphans), []string{"libc", "libd", "libe"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("orphans = %v, want %v", got, want)
	}
	for _, o := range orphans {
		if o.Key == "libe" && !reflect.DeepEqual(o.RequiredBy, []string{"libd"}) {
			t.Fatalf("libe required_by = %v", o.RequiredBy)
		}
	}
}

func TestScanOrphansFollowsProvides(t *testing.T) {
	db := pkgdb.DB{Dir: t.TempDir()}
	saveOrphanRec(t, db, "app", "0", "1.0", []string{"virtual/gui"}, nil)
	saveOrphanRec(t, db, "toolkit", "0", "2.0", nil, []string{"virtual/gui-1.0"})
	saveOrphanRec(t, db, "unused", "0", "1.0", nil, nil)

	orphans, err := scanOrphans(db, []string{"app@0"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := orphanKeys(orphans), []string{"unused"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("orphans = %v, want %v", got, want)
	}
}

func TestScanOrphansKeepsAllSlotsOfWorldPackage(t *testing.T) {
	db := pkgdb.DB{Dir: t.TempDir()}
	saveOrphanRec(t, db, "tool", "0", "1.0", nil, nil)
	saveOrphanRec(t, db, "tool", "1", "2.0", nil, nil)
	saveOrphanRec(t, db, "unused", "0", "1.0", nil, nil)

	orphans, err := scanOrphans(db, []string{"tool@0", "tool@1"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := orphanKeys(orphans), []string{"unused"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("orphans = %v, want %v", got, want)
	}
}

func TestPruneOrderRemovesDependentsFirst(t *testing.T) {
	orphans := []orphanEntry{
		{Key: "libd", RequiredBy: nil},
		{Key: "libe", RequiredBy: []string{"libd"}},
		{Key: "libc"},
	}
	order, blocked := pruneOrder(orphans)
	if len(blocked) != 0 {
		t.Fatalf("blocked = %v", blocked)
	}
	pos := map[string]int{}
	for i, key := range order {
		pos[key] = i
	}
	if len(order) != 3 {
		t.Fatalf("order = %v", order)
	}
	if !(pos["libd"] < pos["libe"]) {
		t.Fatalf("libd must be removed before libe: %v", order)
	}
}

func TestPruneOrderLeavesCycles(t *testing.T) {
	orphans := []orphanEntry{
		{Key: "a@0", RequiredBy: []string{"b@0"}},
		{Key: "b@0", RequiredBy: []string{"a@0"}},
	}
	order, blocked := pruneOrder(orphans)
	if len(order) != 0 {
		t.Fatalf("order = %v", order)
	}
	if !reflect.DeepEqual(blocked, []string{"a@0", "b@0"}) {
		t.Fatalf("blocked = %v", blocked)
	}
}

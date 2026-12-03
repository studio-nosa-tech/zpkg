package resolve

import "testing"

func TestResolvePostDependsBreaksCycle(t *testing.T) {
	repo := t.TempDir()
	writeMulti(t, repo, "owner", "1.0", "", map[string]string{
		"postdepends": "bdep\n",
	})
	writeMulti(t, repo, "bdep", "1.0", "", map[string]string{
		"depends": "owner\n",
	})

	res := resolveOnce(t, repo, nil, PreferNewest, "owner")
	if res.Selected["owner"] == nil || res.Selected["bdep"] == nil {
		t.Fatalf("selected = %+v", res.Selected)
	}
	ownerAt, bdepAt := -1, -1
	for i, key := range res.Order {
		switch key {
		case "owner":
			ownerAt = i
		case "bdep":
			bdepAt = i
		}
	}
	if ownerAt < 0 || bdepAt < 0 || ownerAt > bdepAt {
		t.Fatalf("order = %v; want owner before bdep", res.Order)
	}
	post := res.PostAfter["owner"]
	if len(post) != 1 || post[0] != "bdep" {
		t.Fatalf("PostAfter[owner] = %v", post)
	}
}

func TestResolveRebuildAfterIsNotAnOrderingEdge(t *testing.T) {
	repo := t.TempDir()
	writeMulti(t, repo, "owner", "1.0", "", map[string]string{
		"rebuild_after": "bdep\n",
	})
	writeMulti(t, repo, "bdep", "1.0", "", map[string]string{
		"depends": "owner\n",
	})

	// rebuild_after does not select bdep by itself; targeting both must not
	// create a cycle and must keep the normal dependency order.
	res := resolveOnce(t, repo, nil, PreferNewest, "owner", "bdep")
	if res.Selected["owner"] == nil || res.Selected["bdep"] == nil {
		t.Fatalf("selected = %+v", res.Selected)
	}
	ownerAt, bdepAt := -1, -1
	for i, key := range res.Order {
		switch key {
		case "owner":
			ownerAt = i
		case "bdep":
			bdepAt = i
		}
	}
	if ownerAt < 0 || bdepAt < 0 || ownerAt > bdepAt {
		t.Fatalf("order = %v; want owner before bdep", res.Order)
	}
}

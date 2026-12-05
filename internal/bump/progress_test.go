package bump

import (
	"context"
	"reflect"
	"testing"
)

func TestProgressScanEvents(t *testing.T) {
	tree := t.TempDir()
	writeTestRecipe(t, tree, "stable", "core", "manual", "1.0", nil)

	var events []Progress
	_, err := Run(context.Background(), Options{
		Tree: tree, Channel: "stable",
		Progress: func(p Progress) { events = append(events, p) },
	})
	if err != nil {
		t.Fatal(err)
	}
	var stages []string
	for _, e := range events {
		stages = append(stages, e.Stage)
	}
	want := []string{"scan-start", "scan", "scanned", "scan-done"}
	if !reflect.DeepEqual(stages, want) {
		t.Fatalf("stages = %v, want %v", stages, want)
	}
	if events[0].Total != 1 || events[1].Index != 1 || events[1].Total != 1 {
		t.Fatalf("scan counters = %+v", events)
	}
	if events[2].Status != StatusManual {
		t.Fatalf("scanned status = %s", events[2].Status)
	}
}

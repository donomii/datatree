package main

import (
	"testing"

	rootdriver "datahumper/drivers_go/root_driver"
)

func TestMatchesSearchTokens(t *testing.T) {
	if !matchesSearchTokens("hidden-treasure.json", "json", []string{"treasure", "json"}) {
		t.Fatalf("expected multi-token match across name and kind")
	} else if matchesSearchTokens("hidden-treasure.json", "json", []string{"treasure", "csv"}) {
		t.Fatalf("unexpected match when second token is absent")
	} else if matchesSearchTokens("anything", "text", nil) {
		t.Fatalf("unexpected match for empty token list")
	} else {
		// Token matching verified.
	}
}

func TestSearchableContainerKindsExcludeExternalNetworkDrivers(t *testing.T) {
	for _, excluded := range []string{"aws", "github", "kubernetes", "hardware", "usb", "url", "raw"} {
		if isSearchableContainerKind(excluded) {
			t.Fatalf("kind %q must not be expanded automatically by search", excluded)
		} else {
			// External/raw kind excluded.
		}
	}
	for _, included := range []string{"archive", "zip", "json", "yaml", "csv", "tsv", "xml"} {
		if !isSearchableContainerKind(included) {
			t.Fatalf("kind %q should be searchable by speedsearch", included)
		} else {
			// Safe container kind included.
		}
	}
}

func TestSearchMayExpandOnlyLocalPins(t *testing.T) {
	cases := []struct {
		target string
		kind   string
		local  bool
	}{
		{"s3://bucket/report.json", "json", false},
		{"k8s://dev/default/pods/api", "k8s-pod", false},
		{"https://example.org/report", "url", false},
		{"file://" + t.TempDir(), "directory", true},
	}
	for _, tc := range cases {
		store := NewStore()
		store.setOrigin("root_driver", routeOrigin{Route: handleRoute{Version: 1}, Driver: "root_driver"})
		id := store.addHandle(ChildHandle{Name: tc.target, Kind: tc.kind, ChildName: rootdriver.PinnedEntryKey, DriverName: "root_driver"})
		pin, _ := store.getHandle(id)
		store.setOrigin("filter", routeOrigin{Route: *pin.Route, Driver: "json_driver"})
		child := store.addHandle(ChildHandle{Name: "report.json", Kind: "json", ChildName: "report", DriverName: "filter"})
		restarted := NewStore()
		restarted.recoveryKey = store.recoveryKey
		for _, session := range []*Store{store, restarted} {
			if session.searchMayExpand(id) != tc.local || session.searchMayExpand(child) != tc.local {
				t.Errorf("pin %q and its children should have searchMayExpand=%t", tc.target, tc.local)
			}
		}
	}
}

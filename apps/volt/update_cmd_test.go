package main

import "testing"

// The dev-build guard must catch BOTH dev shapes — "v0.0.0-dev.<sha>" from
// task install AND the bare ldflags default "dev" from `go build` — or
// update clobbers a working-tree binary (live incident, 2026-08-22).
func TestIsDevBuild(t *testing.T) {
	cases := map[string]bool{
		"dev":                    true,
		"v0.0.0-dev.d317986":     true,
		"v0.0.0-dev.abc.dirty":   true,
		"v0.5.0":                 false,
		"v0.5.0-rc.1":            false,
		"v0.0.0-snapshot-abc123": false, // snapshots are named artifacts, not working trees
		// build-info fallback shapes (version.go): a go install of a tag is a
		// release; a pseudo-version or a dirty checkout is a working tree.
		"v0.3.6":                               false,
		"v0.3.6-0.20261212120000-abcdef123456": true,
		"v0.3.6-0.20261212120000-abcdef123456+dirty": true,
		"v0.3.5+dirty": true,
	}
	for v, want := range cases {
		if got := isDevBuild(v); got != want {
			t.Errorf("isDevBuild(%q) = %v, want %v", v, got, want)
		}
	}
}

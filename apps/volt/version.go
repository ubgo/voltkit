package main

import (
	"regexp"
	"runtime/debug"
)

// A release build stamps voltVersion and voltCommit through ldflags (see
// .volt.yml). `go install github.com/ubgo/voltkit/apps/volt@vX` stamps
// nothing, so without a fallback it printed "dev (unknown)" although the Go
// toolchain recorded exactly which module version it built. init reads that
// record for whatever the ldflags left at its default.
func init() {
	if bi, ok := debug.ReadBuildInfo(); ok {
		voltVersion, voltCommit = fromBuildInfo(voltVersion, voltCommit, bi)
	}
}

// develVersion is what the toolchain records for a main module it did not
// fetch as a module version (a test binary, `go build` outside a checkout).
const develVersion = "(devel)"

// fromBuildInfo fills the version and commit the ldflags did not stamp
// ("dev", "unknown") from the build info: the main module's version, which
// is the tag for `go install …@vX` and a pseudo-version for a build from a
// checkout, and the vcs.revision setting when the build saw one. A stamped
// value always wins.
func fromBuildInfo(version, commit string, bi *debug.BuildInfo) (string, string) {
	if version == "dev" && bi.Main.Version != "" && bi.Main.Version != develVersion {
		version = bi.Main.Version
	}
	if commit == "unknown" {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && s.Value != "" {
				commit = s.Value
				if len(commit) > 7 {
					commit = commit[:7]
				}
			}
		}
	}
	return version, commit
}

// pseudoVersionRE matches the timestamp-and-hash tail of a Go
// pseudo-version (v0.3.6-0.20261212120000-abcdef123456, possibly +dirty):
// what the toolchain records for a build of an untagged commit.
var pseudoVersionRE = regexp.MustCompile(`\d{14}-[0-9a-f]{12}`)

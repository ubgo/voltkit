package release

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ubgo/voltkit/apps/volt/detect"
	"github.com/ubgo/voltkit/apps/volt/gitx"
	"github.com/ubgo/voltkit/apps/volt/publish"
	"github.com/ubgo/voltkit/apps/volt/relname"
	"github.com/ubgo/voltkit/apps/volt/voltcfg"
)

// A CLI tag (`<binary>/vX.Y.Z`) names a release for people; Go never reads
// it. When the CLI's directory is a Go module of its own below the repo
// root, `go install <module>@latest` resolves the newest tag named by that
// directory (`<dir>/vX.Y.Z`), so without that second tag the go-install
// channel stays on whatever module tag someone once made by hand, however
// many CLI releases follow (hit live: a CLI at tools/cmd/acme released four
// times under acme/vX while @latest kept installing a hand-made
// tools/cmd/acme/v0.1.2). The module tag is pushed right after the CLI tag,
// at the same commit, and checked before anything permanent.

// moduleTagPlan is the module tag one release needs.
type moduleTagPlan struct {
	Tag    string // <dir>/vX.Y.Z; "" when the release needs none
	Module string // the module path, for the proxy warm-up
	Same   bool   // the CLI tag already is the module tag (a one-segment dir named like its binary)
}

// planModuleTag decides whether releasing a CLI in dir also needs the
// directory's Go module tag. A warning (non-empty second result) explains a
// nested module that gets none because Go could not use it anyway.
func planModuleTag(o Options, cfg voltcfg.Config, kind detect.Kind, cliTag string) (moduleTagPlan, string, error) {
	var p moduleTagPlan
	if kind != detect.KindCLI || o.Dir == "." || !cfg.ModuleTagEnabled() {
		return p, "", nil
	}
	absDir := filepath.Join(o.Root, o.Dir)
	if _, err := os.Stat(filepath.Join(absDir, "go.mod")); err != nil {
		return p, "", nil // part of an enclosing module: its tags are that module's
	}
	mod, err := publish.ModulePath(absDir)
	if err != nil {
		return p, "", fmt.Errorf("module tag for %s: %w", o.Dir, err)
	}
	prefix, warn := moduleTagPrefix(mod, o.Dir, o.Version)
	if warn != "" {
		return p, warn, nil
	}
	tag, err := relname.Compose(detect.KindLibrary, prefix, "", o.Version)
	if err != nil {
		return p, "", err
	}
	p.Tag, p.Module, p.Same = tag, mod, tag == cliTag
	return p, "", nil
}

// majorSuffixRE matches a module path's major-version suffix (/v2 and up).
var majorSuffixRE = regexp.MustCompile(`/v([2-9]|[1-9][0-9]+)$`)

// moduleTagPrefix returns the tag prefix Go reads for the module at dir:
// the directory, less a trailing major-version directory (a module
// example.com/r/cmd/x/v2 kept in cmd/x/v2 is tagged cmd/x/v2.0.0). It
// returns a warning instead when Go could not resolve the tag: the module
// path does not end with the directory (a vanity or moved path), or the
// version's major does not match the path's suffix (v2+ needs /v2).
func moduleTagPrefix(mod, dir, version string) (string, string) {
	suffix := majorSuffixRE.FindString(mod)
	base := strings.TrimSuffix(mod, suffix)
	prefix := dir
	if suffix != "" && strings.HasSuffix(dir, suffix) {
		prefix = strings.TrimSuffix(dir, suffix)
	}
	if !strings.HasSuffix(base, "/"+prefix) {
		return "", fmt.Sprintf("no module tag: module path %s does not end with its directory %s, so Go cannot find a tag for it; `go install %s@latest` will not see this release", mod, prefix, mod)
	}
	major := majorOf(version)
	if suffix == "" && major > 1 || suffix != "" && suffix != fmt.Sprintf("/v%d", major) {
		return "", fmt.Sprintf("no module tag: version %s does not match module path %s (Go takes v0 and v1 for a path with no /vN suffix, and only vN for a path ending in /vN), so `go install %s@latest` cannot use it", version, mod, mod)
	}
	return prefix, ""
}

// majorOf returns the major number of vX.Y.Z, -1 when it has none.
func majorOf(version string) int {
	n, err := strconv.Atoi(strings.SplitN(strings.TrimPrefix(version, "v"), ".", 2)[0])
	if err != nil {
		return -1
	}
	return n
}

// checkModuleTag refuses, before anything permanent, a module tag that
// would be wrong: the same version already tagged at another commit, or a
// newer module version already tagged, which `@latest` would keep
// installing instead of this release. commit is the commit the tag would
// name. A recovery run (--from-tag) re-adds an older version's missing
// tag, so the newer-version check applies to new releases only.
func checkModuleTag(root string, p moduleTagPlan, version, commit string, newRelease bool) error {
	if p.Tag == "" || p.Same {
		return nil
	}
	if gitx.TagExists(root, p.Tag) {
		at, err := gitx.TagCommit(root, p.Tag)
		if err != nil {
			return err
		}
		if at != commit {
			return fmt.Errorf("module tag %s already exists at commit %.12s, not %.12s — nothing was tagged; a published tag is permanent, so release another version or set `module_tag: false` in %s", p.Tag, at, commit, voltcfg.FileName)
		}
		return nil
	}
	if !newRelease {
		return nil
	}
	prefix := strings.TrimSuffix(p.Tag, version)
	tags, err := gitx.TagsWithPrefix(root, prefix)
	if err != nil {
		return err
	}
	for _, t := range tags { // newest version first
		v := strings.TrimPrefix(t, prefix)
		if !bareVersionRE.MatchString(v) {
			continue
		}
		if compareVersions(v, version) > 0 {
			return fmt.Errorf("module tag %s already exists and is newer than %s — nothing was tagged; `go install %s@latest` would keep installing %s. Release a version above it, or set `module_tag: false` in %s", t, version, p.Module, v, voltcfg.FileName)
		}
		break
	}
	return nil
}

// bareVersionRE matches a release version with no pre-release part, the
// only kind `@latest` prefers.
var bareVersionRE = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

// compareVersions orders two vX.Y.Z versions (a pre-release part of b is
// ignored, which is enough to decide whether a is newer).
func compareVersions(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	for i := range pa {
		if pa[i] != pb[i] {
			if pa[i] > pb[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

func versionParts(v string) [3]int {
	var out [3]int
	core := strings.SplitN(strings.SplitN(strings.TrimPrefix(v, "v"), "-", 2)[0], "+", 2)[0]
	for i, f := range strings.SplitN(core, ".", 3) {
		out[i], _ = strconv.Atoi(f)
	}
	return out
}

// reserveModuleTag creates the module tag at the CLI tag's commit, unless
// it exists (checkModuleTag made sure it names that commit), and pushes it.
// Pushing an existing tag is a no-op when the remote has the same one, and
// finishes a run that created the tag but was interrupted before the push.
func reserveModuleTag(root string, p moduleTagPlan, commit string) error {
	if p.Tag == "" || p.Same {
		return nil
	}
	if !gitx.TagExists(root, p.Tag) {
		if err := gitx.CreateTagAt(root, p.Tag, commit); err != nil {
			return err
		}
	}
	if err := gitx.PushTag(root, Remote, p.Tag); err != nil {
		if _, rejected := err.(gitx.ErrTagRejected); rejected {
			return fmt.Errorf("module tag %s already exists on %s at another commit — fetch the tags and check which commit it names (a published tag is permanent)", p.Tag, Remote)
		}
		return err
	}
	return nil
}

package release

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// nestedCLIRepo scaffolds the layout that broke `go install …@latest`: a
// repo-root library module and, below it, a CLI that is a Go module of its
// own (tools/cmd/acme, binary "acme"), with a local bare origin. extraYML is
// appended to the CLI's .volt.yml.
func nestedCLIRepo(t *testing.T, extraYML string) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.test/repo\n\ngo 1.22\n")
	write("lib.go", "package repo\n\nfunc V() int { return 1 }\n")
	write("tools/cmd/acme/go.mod", "module example.test/repo/tools/cmd/acme\n\ngo 1.22\n")
	write("tools/cmd/acme/main.go", "package main\n\nvar version = \"dev\"\n\nfunc main() { println(version) }\n")
	write("tools/cmd/acme/.volt.yml", hostPlatformYML()+"ldflags:\n  vars:\n    main.version: \"{{.Version}}\"\n"+extraYML)
	mustGit(t, root, "init", "-q")
	mustGit(t, root, "config", "user.email", "t@t")
	mustGit(t, root, "config", "user.name", "t")
	mustGit(t, root, "add", ".")
	mustGit(t, root, "commit", "-q", "-m", "init")
	bare := t.TempDir()
	mustGit(t, bare, "init", "-q", "--bare")
	mustGit(t, root, "remote", "add", "origin", bare)
	return root
}

// commit adds an empty commit, so later tags name a different commit.
func commit(t *testing.T, root, msg string) {
	t.Helper()
	mustGit(t, root, "commit", "-q", "--allow-empty", "-m", msg)
}

// tagAndPush makes a tag at HEAD and pushes it, the way a hand-made or an
// earlier release's tag got there.
func tagAndPush(t *testing.T, root, tag string) {
	t.Helper()
	mustGit(t, root, "tag", "-a", tag, "-m", tag)
	mustGit(t, root, "push", "-q", "origin", "refs/tags/"+tag)
}

// remoteCommit returns the commit a tag names on the remote, "" when absent.
func remoteCommit(t *testing.T, root, tag string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", root, "ls-remote", "origin", "refs/tags/"+tag+"^{}").Output()
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// latestOnRemote is what `go install <module>@latest` picks for a module
// whose tags carry prefix: the highest vX.Y.Z tag with that prefix.
func latestOnRemote(t *testing.T, root, prefix string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", root, "ls-remote", "--tags", "--refs", "--sort=-v:refname", "origin", "refs/tags/"+prefix+"*").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 {
			v := strings.TrimPrefix(f[1], "refs/tags/"+prefix)
			if bareVersionRE.MatchString(v) {
				return v
			}
		}
	}
	return ""
}

func head(t *testing.T, root string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// The reported case, replayed: a hand-made module tag v0.1.2, then CLI
// releases v0.1.3 and v0.1.4 under acme/vX that Go never saw. The next
// release must give the module its own tag at the release commit, so
// @latest installs it.
func TestNestedCLIModuleGetsItsModuleTag(t *testing.T) {
	root := nestedCLIRepo(t, "")
	tagAndPush(t, root, "tools/cmd/acme/v0.1.2") // the hand-made one
	commit(t, root, "work")
	tagAndPush(t, root, "acme/v0.1.3")
	commit(t, root, "work")
	tagAndPush(t, root, "acme/v0.1.4")
	if got := latestOnRemote(t, root, "tools/cmd/acme/"); got != "v0.1.2" {
		t.Fatalf("setup: @latest = %q, want the stale v0.1.2", got)
	}
	commit(t, root, "the change being released")

	var warmed []string
	var log bytes.Buffer
	pub := newFakePub()
	res, err := Run(Options{
		Root: root, Dir: "tools/cmd/acme", Version: "v0.1.5",
		Publisher: pub, DistDir: filepath.Join(t.TempDir(), "dist"), Log: &log,
		WarmProxy: func(module, version string) error { warmed = append(warmed, module+"@"+version); return nil },
	})
	if err != nil {
		t.Fatalf("%v\nlog:\n%s", err, log.String())
	}
	if res.Tag != "acme/v0.1.5" || res.ModuleTag != "tools/cmd/acme/v0.1.5" {
		t.Fatalf("tags = %q, %q", res.Tag, res.ModuleTag)
	}
	h := head(t, root)
	if remoteCommit(t, root, "acme/v0.1.5") != h || remoteCommit(t, root, "tools/cmd/acme/v0.1.5") != h {
		t.Fatalf("both tags must name the release commit %s", h)
	}
	if got := latestOnRemote(t, root, "tools/cmd/acme/"); got != "v0.1.5" {
		t.Fatalf("@latest = %q, want v0.1.5", got)
	}
	if len(warmed) != 1 || warmed[0] != "example.test/repo/tools/cmd/acme@v0.1.5" {
		t.Fatalf("the proxy must be asked for the module: %v", warmed)
	}
	if !strings.Contains(log.String(), "module tag tools/cmd/acme/v0.1.5") {
		t.Fatalf("the log must name the module tag:\n%s", log.String())
	}
	// Only the module's own tag is added: no GitHub release under its name.
	if _, ok := pub.bodies["tools/cmd/acme/v0.1.5"]; ok || len(pub.bodies) != 1 {
		t.Fatalf("one GitHub release, under the CLI tag: %v", pub.bodies)
	}
}

func TestModuleTagFalseKeepsTheCLITagOnly(t *testing.T) {
	root := nestedCLIRepo(t, "module_tag: false\n")
	res, err := Run(Options{Root: root, Dir: "tools/cmd/acme", Version: "v0.2.0",
		Publisher: newFakePub(), DistDir: filepath.Join(t.TempDir(), "dist")})
	if err != nil {
		t.Fatal(err)
	}
	if res.ModuleTag != "" || remoteCommit(t, root, "tools/cmd/acme/v0.2.0") != "" {
		t.Fatalf("module_tag: false must push no module tag (%q)", res.ModuleTag)
	}
	if remoteCommit(t, root, "acme/v0.2.0") == "" {
		t.Fatal("the CLI tag is still pushed")
	}
}

// A CLI that is a package of an enclosing module has no tag of its own to
// get: the existing monorepo fixture's cmd/notes.
func TestCLIInsideAModuleGetsNoModuleTag(t *testing.T) {
	root := repo(t)
	res, err := Run(Options{Root: root, Dir: "cmd/notes", Version: "v1.4.0",
		Publisher: newFakePub(), DistDir: filepath.Join(t.TempDir(), "dist")})
	if err != nil {
		t.Fatal(err)
	}
	if res.ModuleTag != "" {
		t.Fatalf("module tag = %q", res.ModuleTag)
	}
	if remoteCommit(t, root, "cmd/notes/v1.4.0") != "" {
		t.Fatal("no module tag for a package of the root module")
	}
}

// A newer module tag would keep winning @latest: refused before anything
// is tagged.
func TestNewerModuleTagRefusesBeforeTagging(t *testing.T) {
	root := nestedCLIRepo(t, "")
	tagAndPush(t, root, "tools/cmd/acme/v0.3.0")
	commit(t, root, "work")
	_, err := Run(Options{Root: root, Dir: "tools/cmd/acme", Version: "v0.2.0",
		Publisher: newFakePub(), DistDir: filepath.Join(t.TempDir(), "dist")})
	if err == nil || !strings.Contains(err.Error(), "newer than v0.2.0") {
		t.Fatalf("want the newer-module-tag refusal, got %v", err)
	}
	if remoteCommit(t, root, "acme/v0.2.0") != "" {
		t.Fatal("a refused release must push no CLI tag")
	}
}

// The same version already tagged at another commit cannot be the release.
func TestModuleTagAtAnotherCommitRefuses(t *testing.T) {
	root := nestedCLIRepo(t, "")
	tagAndPush(t, root, "tools/cmd/acme/v0.2.0")
	commit(t, root, "work")
	_, err := Run(Options{Root: root, Dir: "tools/cmd/acme", Version: "v0.2.0",
		Publisher: newFakePub(), DistDir: filepath.Join(t.TempDir(), "dist")})
	if err == nil || !strings.Contains(err.Error(), "already exists at commit") {
		t.Fatalf("want the other-commit refusal, got %v", err)
	}
	if remoteCommit(t, root, "acme/v0.2.0") != "" {
		t.Fatal("a refused release must push no CLI tag")
	}
}

// A recovery run adds a missing module tag at the CLI tag's commit, not at
// whatever is checked out — and an older version may still get its tag.
func TestFromTagAddsTheModuleTagAtTheCLITagsCommit(t *testing.T) {
	root := nestedCLIRepo(t, "")
	tagAndPush(t, root, "acme/v0.1.4")
	at := head(t, root)
	commit(t, root, "later work")
	tagAndPush(t, root, "tools/cmd/acme/v0.1.9") // newer module version exists
	commit(t, root, "more work")
	res, err := Run(Options{Root: root, FromTag: "acme/v0.1.4", SkipTests: true,
		Publisher: newFakePub(), DistDir: filepath.Join(t.TempDir(), "dist")})
	if err != nil {
		t.Fatal(err)
	}
	if res.ModuleTag != "tools/cmd/acme/v0.1.4" || remoteCommit(t, root, "tools/cmd/acme/v0.1.4") != at {
		t.Fatalf("module tag %q must name the CLI tag's commit %s", res.ModuleTag, at)
	}
}

// Re-running a release whose module tag is already there changes nothing.
func TestFromTagWithBothTagsIsIdempotent(t *testing.T) {
	root := nestedCLIRepo(t, "")
	dist := filepath.Join(t.TempDir(), "dist")
	if _, err := Run(Options{Root: root, Dir: "tools/cmd/acme", Version: "v0.2.0", Publisher: newFakePub(), DistDir: dist}); err != nil {
		t.Fatal(err)
	}
	h := head(t, root)
	if _, err := Run(Options{Root: root, FromTag: "acme/v0.2.0", SkipTests: true, Publisher: newFakePub(), DistDir: dist}); err != nil {
		t.Fatal(err)
	}
	if remoteCommit(t, root, "tools/cmd/acme/v0.2.0") != h {
		t.Fatal("the module tag must stay where it was")
	}
}

// --from-tag with the module tag would publish a second GitHub release for
// the same version under the module tag's name: refused with the fix.
func TestFromTagOfTheModuleTagIsRefused(t *testing.T) {
	root := nestedCLIRepo(t, "")
	if _, err := Run(Options{Root: root, Dir: "tools/cmd/acme", Version: "v0.2.0", Publisher: newFakePub(), DistDir: filepath.Join(t.TempDir(), "dist")}); err != nil {
		t.Fatal(err)
	}
	pub := newFakePub()
	_, err := Run(Options{Root: root, FromTag: "tools/cmd/acme/v0.2.0", SkipTests: true, Publisher: pub, DistDir: filepath.Join(t.TempDir(), "dist")})
	if err == nil || !strings.Contains(err.Error(), "--from-tag acme/v0.2.0") {
		t.Fatalf("want the refusal naming the CLI tag, got %v", err)
	}
	if len(pub.bodies) != 0 {
		t.Fatal("nothing may be published")
	}
}

// A one-segment CLI directory named like its binary: the CLI tag already is
// the module tag, so there is one tag, and the proxy is still warmed.
func TestCLITagThatIsTheModuleTagIsNotDoubled(t *testing.T) {
	root := nestedCLIRepo(t, "")
	mustGit(t, root, "mv", "tools/cmd/acme", "acme")
	if err := os.WriteFile(filepath.Join(root, "acme/go.mod"), []byte("module example.test/repo/acme\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, root, "commit", "-q", "-am", "move")
	var warmed []string
	res, err := Run(Options{Root: root, Dir: "acme", Version: "v0.2.0", Publisher: newFakePub(),
		DistDir:   filepath.Join(t.TempDir(), "dist"),
		WarmProxy: func(m, v string) error { warmed = append(warmed, m+"@"+v); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if res.Tag != "acme/v0.2.0" || res.ModuleTag != "acme/v0.2.0" {
		t.Fatalf("tags = %q, %q", res.Tag, res.ModuleTag)
	}
	if len(warmed) != 1 || warmed[0] != "example.test/repo/acme@v0.2.0" {
		t.Fatalf("warmed %v", warmed)
	}
}

// Go cannot resolve a tag for a module whose path does not end with its
// directory, or for a version whose major does not match the path: no
// module tag, and a warning that says why.
func TestModuleTagPrefix(t *testing.T) {
	cases := []struct {
		mod, dir, version, prefix string
		warn                      bool
	}{
		{"example.test/r/tools/cmd/acme", "tools/cmd/acme", "v0.1.5", "tools/cmd/acme", false},
		{"example.test/r/tools/cmd/acme", "tools/cmd/acme", "v1.0.0", "tools/cmd/acme", false},
		{"example.test/r/tools/cmd/acme/v2", "tools/cmd/acme", "v2.1.0", "tools/cmd/acme", false},
		{"example.test/r/tools/cmd/acme/v2", "tools/cmd/acme/v2", "v2.1.0", "tools/cmd/acme", false},
		{"example.test/r/tools/cmd/acme", "tools/cmd/acme", "v2.0.0", "", true},    // v2 needs /v2
		{"example.test/r/tools/cmd/acme/v2", "tools/cmd/acme", "v1.0.0", "", true}, // /v2 takes v2 only
		{"vanity.test/acme", "tools/cmd/acme", "v0.1.0", "", true},                 // path is not the directory
	}
	for _, c := range cases {
		prefix, warn := moduleTagPrefix(c.mod, c.dir, c.version)
		if prefix != c.prefix || (warn != "") != c.warn {
			t.Errorf("moduleTagPrefix(%s, %s, %s) = %q, %q", c.mod, c.dir, c.version, prefix, warn)
		}
	}
}

func TestVanityModulePathWarnsAndTagsCLIOnly(t *testing.T) {
	root := nestedCLIRepo(t, "")
	if err := os.WriteFile(filepath.Join(root, "tools/cmd/acme/go.mod"), []byte("module vanity.test/acme\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, root, "commit", "-q", "-am", "vanity")
	res, err := Run(Options{Root: root, Dir: "tools/cmd/acme", Version: "v0.2.0", Publisher: newFakePub(), DistDir: filepath.Join(t.TempDir(), "dist")})
	if err != nil {
		t.Fatal(err)
	}
	if res.ModuleTag != "" || !strings.Contains(strings.Join(res.Warnings, "\n"), "no module tag") {
		t.Fatalf("want no module tag and a warning: %q %v", res.ModuleTag, res.Warnings)
	}
}

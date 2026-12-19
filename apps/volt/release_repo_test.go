package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ubgo/voltkit/apps/volt/forge"
	"github.com/ubgo/voltkit/apps/volt/forge/ghcli/ghclitest"
	"github.com/ubgo/voltkit/apps/volt/publish"
	"github.com/ubgo/voltkit/apps/volt/streams"
)

// A CLI with release_repo gets install scripts that download from, list
// tags in, and print their curl | sh line for the release repository, never
// the (private) source repository; the command says where to commit them.
func TestGenInstallUsesReleaseRepo(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	for p, body := range map[string]string{
		"go.mod":                "module example.com/m\n\ngo 1.22\n",
		"cmd/widgets/main.go":   "package main\n\nfunc main() {}\n",
		"cmd/widgets/.volt.yml": "release_repo: acme/widgets-cli\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	cmd := newGenCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	if err := genInstall(cmd, forge.GitHub{}, "acme/widgets-src", "cmd/widgets", false); err != nil {
		t.Fatalf("gen install: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "commit install.sh and install.ps1 to acme/widgets-cli") {
		t.Errorf("gen must say where the scripts belong:\n%s", out.String())
	}
	for _, name := range []string{"install.sh", "install.ps1"} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		s := string(raw)
		if strings.Contains(s, "widgets-src") {
			t.Errorf("%s names the source repository", name)
		}
		for _, want := range []string{
			"https://github.com/acme/widgets-cli/releases/download/",
			"https://raw.githubusercontent.com/acme/widgets-cli/main/" + name,
		} {
			if !strings.Contains(s, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}
	sh, _ := os.ReadFile(filepath.Join(root, "install.sh"))
	if !strings.Contains(string(sh), "https://github.com/acme/widgets-cli.git") {
		t.Error("install.sh must list tags in the release repository")
	}
}

// The publish target: the release repository when set (no CHANGELOG link
// into the source repository), the source repository otherwise, and a
// release_repo equal to the source is the plain case.
func TestPublishTarget(t *testing.T) {
	f := forge.GitHub{}
	split := publishTarget(f, "acme/widgets-src", "acme/widgets-cli", false)
	if split.Repo != "acme/widgets-cli" || split.ChangelogURL != "" || split.Preflight == nil {
		t.Fatalf("split target = %+v", split)
	}
	if gh := split.Publisher.(publish.GH); gh.Repo != "acme/widgets-cli" {
		t.Fatalf("split publisher = %#v", gh)
	}
	for _, rr := range []forge.Repo{"", "acme/widgets-src"} {
		plain := publishTarget(f, "acme/widgets-src", rr, false)
		if plain.Repo != "acme/widgets-src" || plain.ChangelogURL == "" || plain.Publisher.(publish.GH).Repo != "" {
			t.Fatalf("plain target (%q) = %+v", rr, plain)
		}
	}
	if snap := publishTarget(f, "acme/widgets-src", "acme/widgets-cli", true); snap.Preflight != nil {
		t.Fatal("a snapshot publishes nothing and needs no check")
	}
}

// The split target's preflight checks the release repository, not the
// source: an account that can push the source but not the release
// repository is refused before anything is tagged.
func TestPublishTargetPreflightChecksReleaseRepo(t *testing.T) {
	fake := ghclitest.Install(t, "bob", ghclitest.Account{Login: "bob", Token: "fake-token-bob", Push: ghclitest.No})
	err := publishTarget(forge.GitHub{}, "acme/widgets-src", "acme/widgets-cli", false).Preflight(&bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "acme/widgets-cli") {
		t.Fatalf("want a refusal naming the release repository, got %v", err)
	}
	for _, c := range fake.Calls(t) {
		if strings.Contains(c.Args, "widgets-src") {
			t.Fatalf("the check must not ask about the source repository: %+v", c)
		}
	}
}

// doctor probes each release repository once and each stream's newest
// release in it; a missing release names the --from-tag fix.
func TestReleaseRepoDoctorChecks(t *testing.T) {
	ghclitest.Install(t, "alice", ghclitest.Account{Login: "alice", Token: "fake-token-alice", Push: ghclitest.Yes})
	list := []streams.Stream{
		{Dir: "cmd/widgets", Prefix: "widgets/", LastVersion: "v0.1.1", ReleaseRepo: "acme/widgets-cli"},
		{Dir: "cmd/gadgets", Prefix: "gadgets/", ReleaseRepo: "acme/widgets-cli"},
		{Dir: "lib", Prefix: "lib/", LastVersion: "v1.0.0"},
	}
	checks := releaseRepoChecks(forge.GitHub{}, list)
	if len(checks) != 3 {
		t.Fatalf("want repo-readiness, write and one release check, got %d: %+v", len(checks), checks)
	}
	last := checks[2]
	if last.OK || !strings.Contains(last.Bad, "volt release --from-tag widgets/v0.1.1") {
		t.Fatalf("the fake has no releases, so the newest must be reported missing with its fix: %+v", last)
	}
}

// status asks the release repository only for streams that have one, and
// marks a newest tag with no release there.
func TestStatusMarksReleaseMissingInReleaseRepo(t *testing.T) {
	fake := ghclitest.Install(t, "alice", ghclitest.Account{Login: "alice", Token: "fake-token-alice", Push: ghclitest.Yes})
	t.Setenv("GH_TOKEN", "fake-token-alice")
	list := []streams.Stream{
		{Dir: "cmd/widgets", Prefix: "widgets/", LastVersion: "v0.1.1", ReleaseRepo: "acme/widgets-cli"},
		{Dir: "lib", Prefix: "lib/", LastVersion: "v1.0.0"},
	}
	if err := checkReleaseRepos(list); err != nil {
		t.Fatal(err)
	}
	if !list[0].ReleaseMissing || list[1].ReleaseMissing {
		t.Fatalf("ReleaseMissing = %v, %v; want true, false", list[0].ReleaseMissing, list[1].ReleaseMissing)
	}
	for _, c := range fake.Calls(t) {
		if strings.HasPrefix(c.Args, "release view") && !strings.Contains(c.Args, "widgets/v0.1.1 --json tagName --repo acme/widgets-cli") {
			t.Fatalf("status asked about the wrong release: %+v", c)
		}
	}
}

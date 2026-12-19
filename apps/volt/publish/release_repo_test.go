package publish

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeGH puts a gh on PATH that records its arguments and answers the calls
// a cross-repository publish makes. tagExists and repoHasCommit set the
// release repository's state; release view always says "not found" so the
// create path runs.
func fakeGH(t *testing.T, tagExists, repoHasCommit bool) (log string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a POSIX shell script")
	}
	dir := t.TempDir()
	log = filepath.Join(dir, "calls.log")
	tagAnswer, commitAnswer := "exit 1", "exit 1"
	if tagExists {
		tagAnswer = "echo refs/tags/x; exit 0"
	}
	if repoHasCommit {
		commitAnswer = "echo 0123abcd; exit 0"
	}
	script := `#!/bin/sh
printf '%s\n' "$*" >> '` + log + `'
case "$*" in
"release view"*) echo "release not found" >&2; exit 1 ;;
"release "*) exit 0 ;;
"api repos/acme/widgets-cli/git/ref/tags/"*) ` + tagAnswer + ` ;;
"api repos/acme/widgets-cli --jq .default_branch") echo main; exit 0 ;;
"api repos/acme/widgets-cli/commits/main"*) ` + commitAnswer + ` ;;
"api -X POST repos/acme/widgets-cli/git/refs"*) echo refs/tags/x; exit 0 ;;
esac
echo "fake gh: unexpected call: $*" >&2
exit 2
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	// A fixed credential: the publish path must not depend on the
	// developer's own gh login or git config.
	t.Setenv("GH_TOKEN", "fake-token")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return log
}

func calls(t *testing.T, log string) []string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// With a release repository, the tag is made there at the head of its
// default branch, then the release is created with --verify-tag, and every
// `gh release` call names the release repository: none may fall back to the
// source repository gh would infer from the checkout.
func TestGH_ReleaseRepoCreatesTagThenRelease(t *testing.T) {
	log := fakeGH(t, false, true)
	notes, err := WriteNotesFile("notes\n")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(notes) }()
	g := GH{Repo: "acme/widgets-cli"}
	if err := g.CreateOrUpdate("widgets/v0.1.1", "widgets/v0.1.1", notes, []string{"dist/a.tar.gz"}); err != nil {
		t.Fatal(err)
	}
	got := calls(t, log)
	post, create := -1, -1
	for i, c := range got {
		if strings.HasPrefix(c, "release ") && !strings.Contains(c, "--repo acme/widgets-cli") {
			t.Errorf("gh release call without --repo: %q", c)
		}
		if strings.HasPrefix(c, "api -X POST repos/acme/widgets-cli/git/refs") {
			post = i
			if !strings.Contains(c, "ref=refs/tags/widgets/v0.1.1") || !strings.Contains(c, "sha=0123abcd") {
				t.Errorf("tag must name the default branch head: %q", c)
			}
		}
		if strings.HasPrefix(c, "release create") {
			create = i
			if !strings.Contains(c, "--verify-tag") {
				t.Errorf("create must keep --verify-tag: %q", c)
			}
		}
	}
	if post < 0 || create < 0 || post > create {
		t.Fatalf("want the tag created before the release; calls:\n%s", strings.Join(got, "\n"))
	}
}

// A re-run (--from-tag after a failed upload) finds the tag already in the
// release repository and does not try to create it again.
func TestGH_ReleaseRepoReusesExistingTag(t *testing.T) {
	log := fakeGH(t, true, true)
	notes, _ := WriteNotesFile("n\n")
	defer func() { _ = os.Remove(notes) }()
	if err := (GH{Repo: "acme/widgets-cli"}).CreateOrUpdate("widgets/v0.1.1", "t", notes, nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range calls(t, log) {
		if strings.Contains(c, "-X POST") {
			t.Fatalf("an existing tag must not be created again: %q", c)
		}
	}
}

// A release repository with no commit has nothing to tag: a clear error,
// and no release attempted.
func TestGH_ReleaseRepoWithoutCommitIsRefused(t *testing.T) {
	log := fakeGH(t, false, false)
	notes, _ := WriteNotesFile("n\n")
	defer func() { _ = os.Remove(notes) }()
	err := (GH{Repo: "acme/widgets-cli"}).CreateOrUpdate("widgets/v0.1.1", "t", notes, nil)
	if err == nil || !strings.Contains(err.Error(), "no commit") {
		t.Fatalf("want a no-commit refusal, got %v", err)
	}
	for _, c := range calls(t, log) {
		if strings.HasPrefix(c, "release create") {
			t.Fatalf("no release may be created: %q", c)
		}
	}
}

// Without a release repository nothing changes: no --repo, no tag API calls
// (the tag was pushed to the source repository by git).
func TestGH_NoReleaseRepoIsUnchanged(t *testing.T) {
	log := fakeGH(t, false, true)
	notes, _ := WriteNotesFile("n\n")
	defer func() { _ = os.Remove(notes) }()
	if err := (GH{}).CreateOrUpdate("v1.0.0", "v1.0.0", notes, nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range calls(t, log) {
		if strings.Contains(c, "--repo") || strings.HasPrefix(c, "api") {
			t.Fatalf("a same-repository publish must not name a repo or call the API: %q", c)
		}
	}
}

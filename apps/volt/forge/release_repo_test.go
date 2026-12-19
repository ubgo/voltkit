package forge

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ubgo/voltkit/apps/volt/publish"
)

// fakeCLI puts a POSIX script named name on PATH that logs its arguments and
// runs body (a shell case over "$*"). Returns the log path.
func fakeCLI(t *testing.T, name, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLI is a POSIX shell script")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + log + "'\ncase \"$*\" in\n" + body + "\nesac\necho \"fake " + name + ": unexpected call: $*\" >&2\nexit 2\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_TOKEN", "fake-token")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return log
}

// The release repository must exist and have a commit for the tag to name;
// both are checked before anything is tagged, each with its own fix.
func TestCheckReleaseRepo(t *testing.T) {
	fakeCLI(t, "gh", `"api repos/acme/ready --jq .default_branch") echo main; exit 0 ;;
"api repos/acme/ready/commits/main"*) echo 0123abcd; exit 0 ;;
"api repos/acme/empty --jq .default_branch") echo main; exit 0 ;;
"api repos/acme/empty/commits/main"*) echo "HTTP 409: Git Repository is empty." >&2; exit 1 ;;
"api repos/acme/missing"*) echo "HTTP 404: Not Found" >&2; exit 1 ;;`)
	if err := (GitHub{}).CheckReleaseRepo("", "acme/ready"); err != nil {
		t.Fatalf("a repository with a commit must pass: %v", err)
	}
	err := GitHub{}.CheckReleaseRepo("", "acme/empty")
	if err == nil || !strings.Contains(err.Error(), "no commit") || !strings.Contains(err.Error(), "nothing was tagged") {
		t.Fatalf("an empty repository must be refused with the fix: %v", err)
	}
	err = GitHub{}.CheckReleaseRepo("", "acme/missing")
	if err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("a missing repository must be refused: %v", err)
	}
}

// The forge hands the release repository to the GitHub driver.
func TestGitHubPublisherCarriesReleaseRepo(t *testing.T) {
	gh, ok := GitHub{}.Publisher(".", "acme/widgets-cli").(publish.GH)
	if !ok || gh.Repo != "acme/widgets-cli" || gh.Dir != "." {
		t.Fatalf("Publisher = %#v", GitHub{}.Publisher(".", "acme/widgets-cli"))
	}
	if gh := (GitHub{}).Publisher(".", "").(publish.GH); gh.Repo != "" {
		t.Fatalf("no release repo must stay empty: %#v", gh)
	}
}

// On GitLab every glab call names the release project, and a new release
// is created at that project's default branch (it holds no source to tag).
func TestGitLabPublisherUsesReleaseProject(t *testing.T) {
	log := fakeCLI(t, "glab", `"release view"*) echo "not found" >&2; exit 1 ;;
"repo view acme/widgets-cli --output json") echo '{"default_branch":"trunk"}'; exit 0 ;;
"release create"*) exit 0 ;;`)
	notes, err := publish.WriteNotesFile("n\n")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(notes) }()
	if err := (GitLab{}).Publisher(".", "acme/widgets-cli").CreateOrUpdate("widgets/v0.1.1", "t", notes, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(log)
	for _, c := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.HasPrefix(c, "release ") && !strings.Contains(c, "--repo acme/widgets-cli") {
			t.Errorf("glab release call without --repo: %q", c)
		}
		if strings.HasPrefix(c, "release create") && !strings.Contains(c, "--ref trunk") {
			t.Errorf("create must tag the default branch: %q", c)
		}
	}
}

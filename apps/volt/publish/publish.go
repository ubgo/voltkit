// Package publish owns the "make it public" half of a release: the GitHub
// Release and, later, other channels.
//
// GitHub sits behind the Publisher interface (spec, "Hard assumptions") so
// GitLab/Codeberg become drivers rather than rewrites — and so the release
// orchestrator is testable against a fake without network. Repo identity and
// URL shapes moved to the forge seam (apps/volt/forge) — this package is the
// GitHub publish DRIVER that forge.GitHub hands out; per the forge ADR, new
// forge-specific code goes there, not here.
package publish

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ubgo/voltkit/apps/volt/forge/ghcli"
)

// Publisher is the publish target. Exactly one real implementation exists
// (GitHub via the gh CLI); tests use a fake.
type Publisher interface {
	// ReleaseExists reports whether a release for tag already exists.
	ReleaseExists(tag string) bool
	// CreateOrUpdate publishes idempotently: edit when the release exists,
	// create otherwise — the only recovery route once a tag is public, since
	// tags cannot be deleted and re-pushed (the proxy caches them forever).
	CreateOrUpdate(tag, title, notesFile string, assets []string) error
	// FetchBody re-reads the published release body — the "verify the
	// artifact, not the exit code" half of publishing.
	FetchBody(tag string) (string, error)
	// FetchAssetNames lists the published release's asset names.
	FetchAssetNames(tag string) ([]string, error)
}

// GH publishes via the `gh` CLI in a repo directory. gh over go-github:
// auth, host resolution and retries are gh's problem, and gh is already a
// hard dependency of the workflows this replaces.
type GH struct {
	Dir string // repo directory gh runs in (it infers the GitHub repo from the remote)
	// Repo is the release repository ("owner/name") when it is not the
	// repository of Dir: .volt.yml's release_repo, for private source with
	// public releases. Every `gh release` call then names it with --repo,
	// and a release's tag is created in it first (see ensureTag). Empty:
	// gh publishes to the repository of Dir, as before.
	Repo string
}

// run executes gh in the repo directory as the chosen credential
// (ghcli.Resolve: GH_TOKEN, GH_ACCOUNT, git's github.com username, or gh's
// active account).
func (g GH) run(args ...string) (string, error) {
	return ghcli.Run(g.Dir, nil, args...)
}

// release runs one `gh release` subcommand against the release repository:
// --repo is added when one is set, so no call can reach the source
// repository by omission.
func (g GH) release(args ...string) (string, error) {
	full := append([]string{"release"}, args...)
	if g.Repo != "" {
		full = append(full, "--repo", g.Repo)
	}
	return g.run(full...)
}

// ensureTag creates tag in the release repository when it is not there yet,
// pointing at the head of that repository's default branch. The release
// repository holds no source code, so the commit a version was built from
// cannot be named there; that commit keeps its tag in the source repository.
// The tag must exist in the release repository all the same: `gh release
// create --verify-tag` refuses a release whose tag is missing (instead of
// silently making one), and the generated install scripts find a stream's
// newest version by listing the release repository's tags.
func (g GH) ensureTag(tag string) error {
	if _, err := g.run("api", "repos/"+g.Repo+"/git/ref/tags/"+tag, "--jq", ".ref"); err == nil {
		return nil
	}
	branch, err := g.run("api", "repos/"+g.Repo, "--jq", ".default_branch")
	if err != nil {
		return fmt.Errorf("read release repository %s: %w", g.Repo, err)
	}
	sha, err := g.run("api", "repos/"+g.Repo+"/commits/"+branch, "--jq", ".sha")
	if err != nil || sha == "" {
		return fmt.Errorf("release repository %s has no commit on %s to tag (push a README first): %v", g.Repo, branch, err)
	}
	if _, err := g.run("api", "-X", "POST", "repos/"+g.Repo+"/git/refs", "-f", "ref=refs/tags/"+tag, "-f", "sha="+sha, "--jq", ".ref"); err != nil {
		return fmt.Errorf("create tag %s in release repository %s: %w", tag, g.Repo, err)
	}
	return nil
}

func (g GH) ReleaseExists(tag string) bool {
	_, err := g.release("view", tag, "--json", "tagName")
	return err == nil
}

func (g GH) CreateOrUpdate(tag, title, notesFile string, assets []string) error {
	// Notes travel by FILE, never by argument interpolation: changelog prose
	// contains backticks, and a shell-interpolated body is how ubgo/buildinfo
	// published releases with executed-command output spliced in (2026-08-20).
	if g.ReleaseExists(tag) {
		if _, err := g.release("edit", tag, "--title", title, "--notes-file", notesFile); err != nil {
			return err
		}
		if len(assets) > 0 {
			args := append([]string{"upload", tag, "--clobber"}, assets...)
			if _, err := g.release(args...); err != nil {
				return err
			}
		}
		return nil
	}
	if g.Repo != "" {
		if err := g.ensureTag(tag); err != nil {
			return err
		}
	}
	args := []string{"create", tag, "--title", title, "--notes-file", notesFile, "--verify-tag"}
	args = append(args, assets...)
	_, err := g.release(args...)
	return err
}

func (g GH) FetchBody(tag string) (string, error) {
	return g.release("view", tag, "--json", "body", "--jq", ".body")
}

func (g GH) FetchAssetNames(tag string) ([]string, error) {
	out, err := g.release("view", tag, "--json", "assets", "--jq", ".assets[].name")
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

// Verify re-reads the published release and diffs it against what was meant
// to be published: the notes body and every asset name. Returns a list of
// discrepancies — empty means verified. A missing asset or mangled body is
// how both real incidents (spliced release bodies; partial uploads) would
// have been caught on the day.
func Verify(p Publisher, tag, wantNotes string, wantAssets []string) []string {
	var problems []string
	body, err := p.FetchBody(tag)
	if err != nil {
		return []string{fmt.Sprintf("could not re-fetch release %s: %v", tag, err)}
	}
	if normalize(body) != normalize(wantNotes) {
		problems = append(problems, fmt.Sprintf("release %s body differs from the notes that were uploaded", tag))
	}
	published, err := p.FetchAssetNames(tag)
	if err != nil {
		return append(problems, fmt.Sprintf("could not list release %s assets: %v", tag, err))
	}
	have := map[string]bool{}
	for _, a := range published {
		have[a] = true
	}
	for _, want := range wantAssets {
		if !have[filepath.Base(want)] {
			problems = append(problems, fmt.Sprintf("release %s is missing asset %s", tag, filepath.Base(want)))
		}
	}
	return problems
}

// normalize strips CR and trailing whitespace so a GitHub round-trip (which
// rewrites line endings) does not read as a discrepancy.
func normalize(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// WriteNotesFile writes notes to a temp file for --notes-file and returns its
// path; caller removes it.
func WriteNotesFile(notes string) (string, error) {
	f, err := os.CreateTemp("", "volt-notes-*.md")
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString(notes); err != nil {
		_ = f.Close() // the write error is the one worth reporting
		return "", err
	}
	return f.Name(), f.Close()
}

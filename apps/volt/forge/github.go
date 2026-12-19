// github.go — the GitHub implementation of Forge: the URL shapes, remote
// parsing, auth probes and publish driver that previously lived inline in
// command code. Behavior-identical to the pre-seam code by construction.
package forge

import (
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/ubgo/voltkit/apps/volt/forge/ghcli"
	"github.com/ubgo/voltkit/apps/volt/genfiles"
	"github.com/ubgo/voltkit/apps/volt/publish"
)

// GitHub is the github.com implementation. Zero-value usable: the host is
// fixed because GitHub Enterprise (custom hosts) is exactly the kind of
// variant that arrives with a real consumer, not speculatively.
type GitHub struct{}

// Name implements Forge.
func (GitHub) Name() string { return "github" }

// ParseRemote implements Forge for the two URL shapes git uses:
// https://github.com/owner/name(.git) and git@github.com:owner/name(.git).
func (GitHub) ParseRemote(url string) (Repo, bool) {
	var rest string
	switch {
	case strings.HasPrefix(url, "https://github.com/"):
		rest = strings.TrimPrefix(url, "https://github.com/")
	case strings.HasPrefix(url, "git@github.com:"):
		rest = strings.TrimPrefix(url, "git@github.com:")
	default:
		return "", false
	}
	rest = strings.TrimSuffix(rest, ".git")
	if strings.Count(rest, "/") != 1 {
		return "", false
	}
	return Repo(rest), true
}

// RepoOf implements Forge. Two rungs: gh (authoritative — resolves renames),
// then parsing the origin URL directly — so generation works on a repo whose
// remote is configured but not yet pushed to GitHub.
func (g GitHub) RepoOf(dir string) Repo {
	if out, err := ghcli.Run(dir, nil, "repo", "view", "--json", "nameWithOwner", "--jq", ".nameWithOwner"); err == nil && out != "" {
		return Repo(out)
	}
	raw, err := exec.Command("git", "-C", dir, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	repo, _ := g.ParseRemote(strings.TrimSpace(string(raw)))
	return repo
}

// Publisher implements Forge — the gh-CLI release driver. Returned as the
// neutral forge.Publisher; publish.GH also satisfies publish.Publisher, so
// release code keeps its own interface and fakes untouched.
func (GitHub) Publisher(dir string, repo Repo) Publisher {
	return publish.GH{Dir: dir, Repo: repo.String()}
}

// CheckReleaseRepo implements ReleaseRepoChecker. The release's tag is
// created in the release repository at the head of its default branch, so a
// repository with no commit (created without a README) cannot take one.
// Found here, before the tag is pushed to the source repository, rather
// than after it.
func (GitHub) CheckReleaseRepo(dir string, repo Repo) error {
	branch, err := ghcli.Run(dir, nil, "api", "repos/"+repo.String(), "--jq", ".default_branch")
	if err != nil {
		return fmt.Errorf("release_repo %s cannot be read on GitHub (%v) — create it, or fix release_repo in .volt.yml; nothing was tagged", repo, err)
	}
	if _, err := ghcli.Run(dir, nil, "api", "repos/"+repo.String()+"/commits/"+branch, "--jq", ".sha"); err != nil {
		return fmt.Errorf("release_repo %s has no commit on its default branch %q for the release tag to name — push one (a README) first; nothing was tagged", repo, branch)
	}
	return nil
}

// AssetURL implements Forge: the browser-download shape, which is an
// unauthenticated redirect with NO API rate limit — the reason install
// scripts and self-update use it instead of the JSON API (60 req/hr
// anonymous, shared per source IP: CI fleets hit it).
func (GitHub) AssetURL(repo Repo, tag, asset string) string {
	return fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", repo, tag, asset)
}

// LatestAssetURL implements Forge. Note "latest" is repo-global: in a
// monorepo it may point at ANY stream's newest release, which is why
// self-update resolves its exact tag instead of using this.
func (GitHub) LatestAssetURL(repo Repo, asset string) string {
	return fmt.Sprintf("https://github.com/%s/releases/latest/download/%s", repo, asset)
}

// Doctor implements Forge: publishing needs gh present AND authenticated —
// installed-but-logged-out fails at the worst moment (mid-release), which is
// exactly what doctor exists to pre-empt.
func (GitHub) Doctor() []Check {
	var checks []Check
	_, ghErr := exec.LookPath("gh")
	checks = append(checks, Check{
		OK:   ghErr == nil,
		Good: "gh on PATH (publishing)",
		Bad:  "gh not found — releases cannot publish; https://cli.github.com",
	})
	if ghErr == nil {
		_, authErr := ghcli.Run("", nil, "auth", "status")
		checks = append(checks, Check{
			OK:   authErr == nil,
			Good: "gh authenticated",
			Bad:  "gh is installed but not authenticated — run `gh auth login`",
		})
	}
	return checks
}

// FileURL implements Forge — the default-branch blob link used by generated
// release notes.
func (GitHub) FileURL(repo Repo, path string) string {
	return fmt.Sprintf("https://github.com/%s/blob/main/%s", repo, path)
}

// ArchiveTarballURL is the unauthenticated tarball-by-commit endpoint that
// `volt new` fetches templates through — codeload has no API rate limit,
// unlike api.github.com (60 req/hr anonymous, shared per source IP).
func (GitHub) ArchiveTarballURL(repo Repo, commit string) string {
	return fmt.Sprintf("https://codeload.github.com/%s/tar.gz/%s", repo, commit)
}

// UserLogin returns the authenticated user's login, "" when unavailable —
// `volt new` uses it to suggest a module path. Best-effort by design: the
// caller falls back to a placeholder that fails loudly at `go mod tidy`
// rather than silently claiming a namespace.
func (GitHub) UserLogin() string {
	out, err := ghcli.Run("", nil, "api", "user", "--jq", ".login")
	if err != nil {
		return ""
	}
	return out
}

// ReleaseTags lists the repo's release tag names, newest first, filtered by
// prefix. Self-update needs it because the repo-wide "latest" is useless in
// a monorepo — the newest release may belong to any stream.
func (GitHub) ReleaseTags(repo Repo, prefix string) ([]string, error) {
	out, err := ghcli.Run("", nil, "api", "repos/"+repo.String()+"/releases?per_page=100",
		"--jq", fmt.Sprintf(`[.[].tag_name | select(startswith(%q))]`, prefix))
	if err != nil {
		return nil, fmt.Errorf("listing releases (is gh installed and authenticated?): %w", err)
	}
	var tags []string
	if err := json.Unmarshal([]byte(out), &tags); err != nil {
		return nil, fmt.Errorf("parse release list: %w", err)
	}
	return tags, nil
}

// RawFileURL implements Forge — raw.githubusercontent serves file bytes
// (blob URLs serve an HTML page; curl-ing one into sh is a classic trap).
func (GitHub) RawFileURL(repo Repo, path string) string {
	return fmt.Sprintf("https://raw.githubusercontent.com/%s/main/%s", repo, path)
}

// CIFiles implements Forge — the Actions workflow pair.
func (GitHub) CIFiles() []genfiles.File { return genfiles.GitHubWorkflows }

// CloneURL is the anonymous https clone endpoint — scaffold resolves
// template refs through `git ls-remote` on it (no API, no rate limits).
func (GitHub) CloneURL(repo Repo) string {
	return fmt.Sprintf("https://github.com/%s.git", repo)
}

// CheckPublish implements PublishChecker: before anything permanent, it asks
// GitHub whether the credential volt will publish with (ghcli.Resolve) may
// push to repo. A release whose tag is pushed and whose GitHub release then
// fails is half done, and a pushed tag can never be taken back, so a
// permission problem must stop the release while nothing exists yet.
//
// Three answers, from `.permissions.push` on the repository:
//   - true: proceed, and log which identity publishes;
//   - false (or the repository is not visible): stop, naming the identity,
//     why it was chosen, any other logged-in gh account that CAN push, and
//     how to pick one — never switching to it unasked;
//   - absent: GitHub reports permissions for user credentials only, so an
//     app or Actions token gets no answer here. Proceed and say so; the
//     workflow's own `permissions:` block governs that token.
func (GitHub) CheckPublish(dir string, repo Repo, log io.Writer) error {
	cred, err := ghcli.Resolve(dir)
	if err != nil {
		return err
	}
	who := describe(dir, cred)
	push, err := cred.Run(dir, nil, "api", "repos/"+repo.String(), "--jq", ".permissions.push")
	if err != nil {
		return fmt.Errorf("%s cannot read %s on GitHub (%v) — nothing was tagged.\n%s", who, repo, err, accountHelp(dir, repo, cred))
	}
	switch push {
	case "true":
		_, _ = fmt.Fprintf(log, "publishing to %s as %s\n", repo, who)
		return nil
	case "false":
		return fmt.Errorf("%s can read %s but cannot push to it, so the GitHub release would fail after the tag is pushed — nothing was tagged.\n%s", who, repo, accountHelp(dir, repo, cred))
	default:
		_, _ = fmt.Fprintf(log, "publishing to %s as %s; GitHub reports no push permission for this credential (an app or Actions token), so it is not checked here\n", repo, who)
		return nil
	}
}

// describe names the identity for messages: the login and why it was
// chosen. For an environment token or gh's active account the login is not
// known locally, so GitHub is asked; an app token has none and is described
// by its source alone.
func describe(dir string, cred ghcli.Credential) string {
	login := cred.Account
	if login == "" {
		login, _ = cred.Run(dir, nil, "api", "user", "--jq", ".login")
	}
	if login == "" {
		return cred.Source
	}
	return fmt.Sprintf("the GitHub account %s (%s)", login, cred.Source)
}

// accountHelp is the fix half of a refused publish: the logged-in gh
// accounts that can push to repo, then the general ways to choose one. It
// only reads (gh's account list and each account's permission), and reports
// the candidates rather than using one: which identity publishes is the
// person's decision.
func accountHelp(dir string, repo Repo, cred ghcli.Credential) string {
	var b strings.Builder
	logins, _ := ghcli.Credential{}.Run(dir, nil, "auth", "status", "--hostname", ghcli.Host, "--json", "hosts", "--jq", `.hosts["`+ghcli.Host+`"][].login`)
	for _, login := range strings.Fields(logins) {
		if login == cred.Account {
			continue
		}
		other, err := ghcli.ForAccount(dir, login)
		if err != nil {
			continue
		}
		if push, err := other.Run(dir, nil, "api", "repos/"+repo.String(), "--jq", ".permissions.push"); err == nil && push == "true" {
			fmt.Fprintf(&b, "  %s is logged in to gh and can push to %s: re-run with %s=%s\n", login, repo, ghcli.AccountEnv, login)
		}
	}
	fmt.Fprintf(&b, "  To choose the account: %s=<login> for any login `gh auth status` lists, git config %s <login> in the repository, or GH_TOKEN set to a token with write access.", ghcli.AccountEnv, "credential.https://"+ghcli.Host+".username")
	return b.String()
}

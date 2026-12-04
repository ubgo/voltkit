// Package ghcli is the one place volt executes the GitHub CLI, `gh`.
//
// Why it exists: volt publishes by running `gh` as a subprocess, and a
// subprocess sees only gh's ACTIVE account. A person logged in to gh with
// several accounts (a personal one and a work one, say) had volt publish as
// whichever account happened to be active, not the one that owns the
// repository. A release then pushed its tag with git's credentials and failed
// at `gh release create` with a 404, leaving a tag with no GitHub release.
//
// So every gh invocation goes through Credential.Run, which applies one
// explicitly chosen credential. The choice, in order:
//
//  1. GH_TOKEN or GITHUB_TOKEN in the environment: gh already uses it, volt
//     changes nothing (CI, and anyone who wants to pass a token).
//  2. GH_ACCOUNT=<login>: volt asks gh for that login's stored token
//     (`gh auth token --user <login>`) and hands it to every gh call as
//     GH_TOKEN. A login gh does not know is an error, never a fallback.
//  3. git config credential.https://github.com.username in the repository:
//     the same account git itself is told to use for github.com there, so
//     the tag push and the GitHub release act as one identity. If gh has no
//     login for it, volt uses gh's active account and says so in Source.
//  4. gh's active account, as gh would on its own.
//
// There is deliberately no step 5 that tries every logged-in account until
// one can write: a release published under an account the person did not
// pick is a wrong answer that looks right. Instead the publish check
// (forge.GitHub.CheckPublish) stops before anything is tagged and NAMES the
// logged-in accounts that could write, so choosing one stays the person's
// decision.
//
// The token is never printed: Credential formats without it, and errors
// carry gh's stderr, never its stdout.
package ghcli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Host is the GitHub host volt's GitHub forge publishes to. Fixed, like the
// forge's URL shapes: GitHub Enterprise arrives with a real consumer.
const Host = "github.com"

// AccountEnv is the environment variable that names the gh login volt runs
// gh as. The same name a shell wrapper around gh commonly reads, so one
// setting serves both.
const AccountEnv = "GH_ACCOUNT"

// gitUsernameKey is git's own per-URL username setting, which is what makes
// rung 3 a choice the person already wrote down rather than a guess.
const gitUsernameKey = "credential.https://" + Host + ".username"

// token is a credential value, kept in its own type so it is never mistaken
// for an ordinary string. It is unexported, so fmt cannot call a method on
// it inside a struct; Credential's own String and GoString are what keep it
// out of printed output.
type token string

// Credential is the identity gh runs as for one volt command.
type Credential struct {
	// Account is the chosen gh login, "" when the identity is an
	// environment token or gh's active account (CheckPublish then asks
	// GitHub who it is).
	Account string
	// Source says, in words, why this identity was chosen; error messages
	// print it so a person can see which setting to change.
	Source string
	// token is passed to gh as GH_TOKEN; "" means leave gh's environment
	// alone (rungs 1 and 4).
	token token
}

// String describes the credential without its token. fmt prints unexported
// fields of a struct directly, so without this method %v of a Credential
// would print the token (pinned by TestCredential_NeverPrintsTheToken).
func (c Credential) String() string {
	if c.Account == "" {
		return c.Source
	}
	return c.Account + " (" + c.Source + ")"
}

// GoString is String for %#v, which would otherwise print every field.
func (c Credential) GoString() string { return "ghcli.Credential{" + c.String() + "}" }

// Resolve chooses the credential for gh calls made in dir, by the order in
// the package comment. dir is where the git setting is read; "" means the
// current directory.
func Resolve(dir string) (Credential, error) {
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if os.Getenv(name) != "" {
			return Credential{Source: name + " from the environment"}, nil
		}
	}
	if login := os.Getenv(AccountEnv); login != "" {
		c, err := ForAccount(dir, login)
		if err != nil {
			return Credential{}, fmt.Errorf("%s=%s, but gh has no login for %s on %s — run `gh auth login` for it, or unset %s: %w", AccountEnv, login, login, Host, AccountEnv, err)
		}
		c.Source = AccountEnv + "=" + login
		return c, nil
	}
	if login := gitUsername(dir); login != "" {
		if c, err := ForAccount(dir, login); err == nil {
			c.Source = "git config " + gitUsernameKey + "=" + login
			return c, nil
		}
		return Credential{Source: "gh's active account (git config " + gitUsernameKey + " names " + login + ", which has no gh login)"}, nil
	}
	return Credential{Source: "gh's active account"}, nil
}

// ForAccount returns the credential of one gh login, by asking gh for the
// token it stores for that login. Used by Resolve and by CheckPublish when it
// looks for another logged-in account that could publish.
func ForAccount(dir, login string) (Credential, error) {
	// Run with an empty Credential: this call reads the keyring, and must
	// not itself depend on a token. Its stdout is the token, so it never
	// reaches an error message (Run reports stderr only).
	out, err := Credential{}.Run(dir, nil, "auth", "token", "--hostname", Host, "--user", login)
	if err != nil {
		return Credential{}, err
	}
	if out == "" {
		return Credential{}, fmt.Errorf("gh returned an empty token for %s", login)
	}
	return Credential{Account: login, Source: "the gh login " + login, token: token(out)}, nil
}

// Run executes gh with args in dir as this credential, feeding stdin when
// non-nil, and returns trimmed stdout. On failure the error names the gh
// arguments and gh's stderr. Every gh invocation in volt ends here.
func (c Credential) Run(dir string, stdin io.Reader, args ...string) (string, error) {
	cmd := exec.Command("gh", args...)
	cmd.Dir = dir
	cmd.Stdin = stdin
	if c.token != "" {
		// Appended last: for a duplicated name, os/exec uses the last
		// value, so this wins over anything inherited.
		cmd.Env = append(os.Environ(), "GH_TOKEN="+string(c.token))
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("gh %s: %s", strings.Join(args, " "), msg)
	}
	return strings.TrimSpace(out.String()), nil
}

// Run resolves the credential for dir and executes gh as it — the call every
// package uses unless it needs the Credential itself.
func Run(dir string, stdin io.Reader, args ...string) (string, error) {
	c, err := Resolve(dir)
	if err != nil {
		return "", err
	}
	return c.Run(dir, stdin, args...)
}

// gitUsername reads git's github.com username for dir, "" when unset or when
// dir is not a repository.
func gitUsername(dir string) string {
	cmd := exec.Command("git", "config", "--get", gitUsernameKey)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

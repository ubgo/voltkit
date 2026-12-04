// Package ghclitest puts a fake `gh` on PATH for tests, so credential
// selection and the publish check can be tested without the network or a
// real gh login. Imported by tests only; it never reaches the volt binary.
//
// The fake knows a fixed set of accounts, each with a token and a push
// permission on every repository. It answers exactly the gh calls volt
// makes (auth token, auth status, api user, api repos/<r> .permissions.push,
// repo view, release *) and records every call with the GH_TOKEN it saw.
package ghclitest

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Account is one login the fake gh holds. Push is nil for a credential
// GitHub reports no permissions for (an app or Actions token).
type Account struct {
	Login string
	Token string
	Push  *bool
}

// Yes and No are Push values.
var (
	yes = true
	no  = false
	Yes = &yes
	No  = &no
)

// Repo is what the fake's `gh repo view` reports.
const Repo = "acme/widgets"

// Call is one recorded gh invocation.
type Call struct {
	Token string // the GH_TOKEN the process saw, "" when unset
	Args  string // the arguments, space-joined
}

// Fake is an installed fake gh.
type Fake struct{ log string }

// Install writes the fake gh, prepends it to PATH, and isolates the
// environment the credential choice reads: GH_TOKEN, GITHUB_TOKEN and
// GH_ACCOUNT are cleared and git's global and system config are ignored, so
// a developer's own settings cannot change a test's answer. active is the
// login gh uses when no GH_TOKEN is set; tokens not listed in accounts are
// app tokens (no login, no permissions).
func Install(t testing.TB, active string, accounts ...Account) *Fake {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a POSIX shell script")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")

	var whoami, tokens, perms, logins strings.Builder
	for _, a := range accounts {
		fmt.Fprintf(&whoami, "  %q) login=%q ;;\n", a.Token, a.Login)
		fmt.Fprintf(&tokens, "  %q) echo %q; exit 0 ;;\n", a.Login, a.Token)
		push := "null"
		if a.Push != nil {
			push = fmt.Sprint(*a.Push)
		}
		fmt.Fprintf(&perms, "  %q) echo %s ;;\n", a.Login, push)
		fmt.Fprintf(&logins, "%s\n", a.Login)
	}
	script := `#!/bin/sh
printf '%s\t%s\n' "${GH_TOKEN:-}" "$*" >> ` + quote(log) + `
login=` + quote(active) + `
if [ -n "${GH_TOKEN:-}" ]; then
  login=""
  case "$GH_TOKEN" in
` + whoami.String() + `  esac
fi
case "$1 $2" in
"auth token")
  user=""
  while [ $# -gt 0 ]; do [ "$1" = "--user" ] && user="$2"; shift; done
  case "$user" in
` + tokens.String() + `  esac
  echo "no oauth token found for $user" >&2; exit 1 ;;
"auth status")
  printf '%s' ` + quote(logins.String()) + `; exit 0 ;;
"api user")
  [ -z "$login" ] && { echo "HTTP 403: Resource not accessible by integration" >&2; exit 1; }
  echo "$login"; exit 0 ;;
"repo view")
  echo ` + Repo + `; exit 0 ;;
"release view")
  echo "release not found" >&2; exit 1 ;;
"release "*)
  exit 0 ;;
esac
case "$1" in
api)
  case "$login" in
` + perms.String() + `  *) echo null ;;
  esac
  exit 0 ;;
esac
echo "fake gh: unexpected call: $*" >&2
exit 2
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ACCOUNT"} {
		t.Setenv(name, "")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return &Fake{log: log}
}

// Calls returns every gh invocation so far, in order.
func (f *Fake) Calls(t testing.TB) []Call {
	t.Helper()
	b, err := os.ReadFile(f.log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var calls []Call
	for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		tok, args, _ := strings.Cut(line, "\t")
		calls = append(calls, Call{Token: tok, Args: args})
	}
	return calls
}

// quote single-quotes s for the shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

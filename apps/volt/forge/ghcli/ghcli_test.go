package ghcli_test

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/ubgo/voltkit/apps/volt/forge/ghcli"
	"github.com/ubgo/voltkit/apps/volt/forge/ghcli/ghclitest"
)

const (
	aliceToken = "fake-token-alice"
	bobToken   = "fake-token-bob"
)

func accounts() []ghclitest.Account {
	return []ghclitest.Account{
		{Login: "alice", Token: aliceToken, Push: ghclitest.Yes},
		{Login: "bob", Token: bobToken, Push: ghclitest.No},
	}
}

// With no choice made, gh runs with its own environment: the active account.
func TestResolve_NoChoiceUsesTheActiveAccount(t *testing.T) {
	fake := ghclitest.Install(t, "bob", accounts()...)
	c, err := ghcli.Resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if c.Account != "" || c.Source != "gh's active account" {
		t.Fatalf("got %v", c)
	}
	if _, err := c.Run("", nil, "api", "user"); err != nil {
		t.Fatal(err)
	}
	for _, call := range fake.Calls(t) {
		if call.Token != "" {
			t.Fatalf("no choice made, yet gh got a token: %+v", call)
		}
	}
}

// GH_TOKEN wins and is left exactly as it is: no keyring lookup, no
// replacement.
func TestResolve_EnvTokenIsUsedAsIs(t *testing.T) {
	fake := ghclitest.Install(t, "bob", accounts()...)
	t.Setenv("GH_TOKEN", "fake-token-from-env")
	t.Setenv("GH_ACCOUNT", "alice") // outranked
	if _, err := ghcli.Run("", nil, "repo", "view"); err != nil {
		t.Fatal(err)
	}
	calls := fake.Calls(t)
	if len(calls) != 1 || calls[0].Token != "fake-token-from-env" || calls[0].Args != "repo view" {
		t.Fatalf("want one call with the env token, got %+v", calls)
	}
}

// GH_ACCOUNT resolves to that login's token, and every gh call made through
// the package carries it — the property the half-finished releases lacked.
func TestResolve_GHAccountTokenReachesEveryCall(t *testing.T) {
	fake := ghclitest.Install(t, "bob", accounts()...)
	t.Setenv("GH_ACCOUNT", "alice")
	for _, args := range [][]string{
		{"repo", "view"},
		{"api", "repos/acme/widgets", "--jq", ".permissions.push"},
		{"release", "create", "v1.0.0"},
	} {
		if _, err := ghcli.Run("", nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	work := 0
	for _, call := range fake.Calls(t) {
		if strings.HasPrefix(call.Args, "auth token") {
			if call.Token != "" {
				t.Fatalf("the keyring lookup must not itself run with a token: %+v", call)
			}
			continue
		}
		work++
		if call.Token != aliceToken {
			t.Fatalf("call ran without the chosen account's token: %+v", call)
		}
	}
	if work != 3 {
		t.Fatalf("want 3 gh calls, got %d", work)
	}
}

// A GH_ACCOUNT gh does not know is an error, never a silent fallback to the
// active account.
func TestResolve_UnknownGHAccountIsAnError(t *testing.T) {
	ghclitest.Install(t, "bob", accounts()...)
	t.Setenv("GH_ACCOUNT", "carol")
	_, err := ghcli.Resolve("")
	if err == nil || !strings.Contains(err.Error(), "GH_ACCOUNT=carol") || !strings.Contains(err.Error(), "gh auth login") {
		t.Fatalf("want an error naming GH_ACCOUNT and the fix, got %v", err)
	}
}

// git's github.com username for the repository picks the gh login, so the
// tag push and the release act as one identity; a username gh does not know
// falls back to the active account and says so.
func TestResolve_GitUsernamePicksTheLogin(t *testing.T) {
	ghclitest.Install(t, "bob", accounts()...)
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("config", "credential.https://github.com.username", "alice")
	c, err := ghcli.Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Account != "alice" || !strings.Contains(c.Source, "credential.https://github.com.username=alice") {
		t.Fatalf("got %+v", c)
	}

	git("config", "credential.https://github.com.username", "carol")
	c, err = ghcli.Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Account != "" || !strings.Contains(c.Source, "active account") || !strings.Contains(c.Source, "carol") {
		t.Fatalf("an unknown git username must fall back loudly, got %+v", c)
	}
}

// The token never appears when a Credential is printed, nor in the error of
// a failing call made with it.
func TestCredential_NeverPrintsTheToken(t *testing.T) {
	ghclitest.Install(t, "bob", accounts()...)
	c, err := ghcli.ForAccount("", "alice")
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		if s := fmt.Sprintf(format, c); strings.Contains(s, aliceToken) {
			t.Fatalf("%s printed the token: %s", format, s)
		}
	}
	_, err = c.Run("", nil, "no-such-command")
	if err == nil {
		t.Fatal("want the fake's refusal")
	}
	if strings.Contains(err.Error(), aliceToken) {
		t.Fatalf("error leaked the token: %v", err)
	}
}

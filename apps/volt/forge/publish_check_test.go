package forge

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ubgo/voltkit/apps/volt/forge/ghcli/ghclitest"
)

// bob is gh's active account and can only read; alice can push.
func pushAccounts() []ghclitest.Account {
	return []ghclitest.Account{
		{Login: "alice", Token: "fake-token-alice", Push: ghclitest.Yes},
		{Login: "bob", Token: "fake-token-bob", Push: ghclitest.No},
	}
}

func assertNoToken(t *testing.T, s string) {
	t.Helper()
	for _, tok := range []string{"fake-token-alice", "fake-token-bob"} {
		if strings.Contains(s, tok) {
			t.Fatalf("output leaked a token: %s", s)
		}
	}
}

// The incident: the active account can read the repository but not push.
// The check refuses, names the account and why it was chosen, names the
// logged-in account that could publish, and does not switch to it.
func TestCheckPublish_ActiveAccountWithoutPushRefuses(t *testing.T) {
	fake := ghclitest.Install(t, "bob", pushAccounts()...)
	var log bytes.Buffer
	err := GitHub{}.CheckPublish("", ghclitest.Repo, &log)
	if err == nil {
		t.Fatal("an account without push must be refused")
	}
	msg := err.Error()
	for _, want := range []string{"bob", "gh's active account", "cannot push", "nothing was tagged", "GH_ACCOUNT=alice"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error lacks %q:\n%s", want, msg)
		}
	}
	assertNoToken(t, msg+log.String())
	for _, call := range fake.Calls(t) {
		if strings.HasPrefix(call.Args, "release") {
			t.Fatalf("the check must not publish: %+v", call)
		}
	}
}

// GH_ACCOUNT naming an account with push passes and logs who publishes.
func TestCheckPublish_ChosenAccountWithPushPasses(t *testing.T) {
	ghclitest.Install(t, "bob", pushAccounts()...)
	t.Setenv("GH_ACCOUNT", "alice")
	var log bytes.Buffer
	if err := (GitHub{}).CheckPublish("", ghclitest.Repo, &log); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "as the GitHub account alice (GH_ACCOUNT=alice)") {
		t.Fatalf("log must name the publishing identity: %q", log.String())
	}
	assertNoToken(t, log.String())
}

// An app or Actions token has no permissions field; the check cannot answer
// and proceeds, saying so, rather than blocking every CI release.
func TestCheckPublish_AppTokenIsNotBlocked(t *testing.T) {
	ghclitest.Install(t, "bob", pushAccounts()...)
	t.Setenv("GH_TOKEN", "fake-app-token")
	var log bytes.Buffer
	if err := (GitHub{}).CheckPublish("", ghclitest.Repo, &log); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "not checked") || !strings.Contains(log.String(), "GH_TOKEN") {
		t.Fatalf("an unchecked credential must be reported: %q", log.String())
	}
}

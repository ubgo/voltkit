#!/usr/bin/env bash
# e2e-release-repo.sh — live end-to-end test of `release_repo`: a CLI whose
# source lives in a PRIVATE repository releases to a PUBLIC one, and people
# with no access to the source install it with the generated install.sh and
# through Homebrew.
#
# What it does, against real GitHub:
#   1. creates three throwaway repositories under the chosen account, with
#      random names: a private source repo, a public release repo and a
#      public Homebrew tap;
#   2. builds volt from this checkout, scaffolds a nested CLI module
#      (cmd/hello, its own go.mod) with `release_repo` and `brew.tap`, and
#      releases it twice (`--bump patch`), plus a `--from-tag` republish;
#   3. writes install.sh/install.ps1 with `volt gen install` and commits
#      them to the release repo;
#   4. logged out (no token, no git credentials, a fresh HOME): installs with
#      `curl <raw install.sh> | sh` and runs the binary, checks every URL in
#      the Homebrew formula downloads and matches its sha256, and checks the
#      source repo and its release are invisible;
#   5. checks `volt status` and `volt doctor` report the release repo;
#   6. deletes all three repositories and the work folder on exit, pass or
#      fail.
#
# Needs: go, git, gh, curl, shasum or sha256sum. The account must be logged
# in to gh with the `repo` and `delete_repo` scopes.
#
#   E2E_GH_ACCOUNT=<gh login> scripts/e2e-release-repo.sh
#
# Takes about two minutes. Creates public repositories for that time only,
# holding nothing but a generated hello-world.
set -euo pipefail

: "${E2E_GH_ACCOUNT:?set E2E_GH_ACCOUNT to the gh login that owns the throwaway repos}"
ROOT=$(cd "$(dirname "$0")/.." && pwd)
SUFFIX=$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')
OWNER=$E2E_GH_ACCOUNT
SRC="$OWNER/volt-e2e-src-$SUFFIX"
PUB="$OWNER/volt-e2e-pub-$SUFFIX"
TAP="$OWNER/homebrew-e2e-$SUFFIX"
WORK=$(mktemp -d "${TMPDIR:-/tmp}/volt-e2e-release-repo.XXXXXX")

# The token comes from gh's own store and reaches gh and git through the
# environment only; it is never printed.
GH_TOKEN=$(gh auth token --user "$E2E_GH_ACCOUNT")
export GH_TOKEN
unset GITHUB_TOKEN GH_ACCOUNT || true

created=()
cleanup() {
  local rc=$?
  for r in "${created[@]:-}"; do
    [ -n "$r" ] || continue
    gh repo delete "$r" --yes >/dev/null 2>&1 && echo "deleted $r" || echo "WARN: could not delete $r — delete it by hand" >&2
  done
  rm -rf "$WORK"
  if [ $rc -eq 0 ]; then echo "PASS"; else echo "FAIL (exit $rc)" >&2; fi
  exit $rc
}
trap cleanup EXIT

step() { printf '\n== %s\n' "$*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }
sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }

# loggedout runs a command as someone with no GitHub access at all: a fresh
# HOME, no token, no git config or credential helper.
loggedout() {
  env -i PATH="/usr/bin:/bin:/usr/sbin:/sbin" HOME="$WORK/anon" \
    GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_TERMINAL_PROMPT=0 "$@"
}
mkdir -p "$WORK/anon"

# retry waits out raw.githubusercontent.com's short cache after a push.
retry() { local i; for i in 1 2 3 4 5 6 7 8 9 10 11 12; do "$@" && return 0; sleep 5; done; return 1; }

step "repositories"
gh repo create "$SRC" --private >/dev/null && created+=("$SRC")
gh repo create "$PUB" --public --add-readme --description "volt release_repo e2e (temporary)" >/dev/null && created+=("$PUB")
gh repo create "$TAP" --public --add-readme --description "volt release_repo e2e tap (temporary)" >/dev/null && created+=("$TAP")
echo "source $SRC (private), releases $PUB, tap $TAP"

step "volt from this checkout"
(cd "$ROOT/apps/volt" && go build -o "$WORK/bin/volt" .)
VOLT="$WORK/bin/volt"

step "source repository"
S="$WORK/src"
mkdir -p "$S/cmd/hello"
cd "$S"
cat > go.mod <<EOF
module github.com/$SRC

go 1.22
EOF
cat > cmd/hello/go.mod <<EOF
module github.com/$SRC/cmd/hello

go 1.22
EOF
cat > cmd/hello/main.go <<'EOF'
package main

import "fmt"

var version = "dev"

func main() { fmt.Println("hello", version) }
EOF
cat > cmd/hello/.volt.yml <<EOF
binary: hello
release_repo: $PUB
ldflags:
  vars:
    main.version: "{{.Version}}"
brew:
  tap: $TAP
  description: "volt release_repo e2e"
  license: MIT
EOF
cat > .gitignore <<'EOF'
dist/
EOF
git init -q -b main
git config user.name "volt e2e"
git config user.email "e2e@example.com"
git config credential.helper ""
git config --add credential.helper '!gh auth git-credential'
git add -A && git commit -q -m "hello"
git remote add origin "https://github.com/$SRC.git"
git push -q -u origin main

step "release 1 (bump patch)"
"$VOLT" release cmd/hello --bump patch 2>&1 | tee "$WORK/release1.log"
grep -q "release_repo: publishing to $PUB" "$WORK/release1.log" || fail "release did not report the release repo"
T1=hello/v0.1.0

step "republish with --from-tag (idempotent)"
"$VOLT" release --from-tag "$T1" >/dev/null 2>&1 || fail "--from-tag republish"

step "release 2 (bump patch)"
echo "// two" >> cmd/hello/main.go
git commit -qam "two" && git push -q
"$VOLT" release cmd/hello --bump patch >/dev/null 2>&1 || fail "second release"
T2=hello/v0.1.1

step "where things landed"
gh release view "$T2" --repo "$PUB" --json tagName >/dev/null || fail "no $T2 release in $PUB"
gh release view "$T2" --repo "$SRC" >/dev/null 2>&1 && fail "$T2 release must not be in the source repo"
git ls-remote --tags origin | grep -q "refs/tags/$T2$" || fail "$T2 not pushed to the source repo"
git ls-remote --tags origin | grep -q "refs/tags/cmd/hello/v0.1.1$" || fail "module tag missing in the source repo"

step "install scripts into the release repo"
"$VOLT" gen install cmd/hello | tee "$WORK/gen.log"
grep -q "commit install.sh and install.ps1 to $PUB" "$WORK/gen.log" || fail "gen did not name the release repo"
grep -q "$SRC" install.sh install.ps1 && fail "install scripts name the source repo"
for f in install.sh install.ps1; do
  gh api -X PUT "repos/$PUB/contents/$f" -f message="add $f" -f content="$(base64 < "$f" | tr -d '\n')" --jq .content.path >/dev/null
done

step "logged out: curl | sh installs the newest release"
mkdir -p "$WORK/anon/bin"
RAW="https://raw.githubusercontent.com/$PUB/main/install.sh"
retry loggedout sh -c "curl -fsSL '$RAW' -o '$WORK/anon/install.sh'" || fail "raw install.sh not reachable"
loggedout sh -c "INSTALL_DIR='$WORK/anon/bin' sh '$WORK/anon/install.sh'"
out=$("$WORK/anon/bin/hello")
[ "$out" = "hello v0.1.1" ] || fail "installed binary printed '$out', want 'hello v0.1.1'"
echo "installed: $out"
loggedout sh -c "VERSION=v0.1.0 INSTALL_DIR='$WORK/anon/bin' sh '$WORK/anon/install.sh'" >/dev/null
out=$("$WORK/anon/bin/hello")
[ "$out" = "hello v0.1.0" ] || fail "pinned install printed '$out'"

step "logged out: the Homebrew formula's URLs download and match"
FORMULA="$WORK/anon/hello.rb"
retry loggedout curl -fsSL "https://raw.githubusercontent.com/$TAP/main/Formula/hello.rb" -o "$FORMULA" || fail "formula not reachable"
grep -q "homepage \"https://github.com/$PUB\"" "$FORMULA" || fail "formula homepage is not the release repo"
grep -q "$SRC" "$FORMULA" && fail "formula names the source repo"
n=0
while read -r url; do
  read -r sum
  loggedout curl -fsSL "$url" -o "$WORK/anon/asset.tgz" || fail "formula URL does not download: $url"
  [ "$(sha256 "$WORK/anon/asset.tgz")" = "$sum" ] || fail "sha256 mismatch for $url"
  n=$((n + 1))
done < <(grep -E '^\s+(url|sha256) ' "$FORMULA" | sed -E 's/^ *(url|sha256) "(.*)"/\2/')
[ "$n" -eq 4 ] || fail "want 4 formula URLs, checked $n"
echo "checked $n formula URLs"
if command -v brew >/dev/null 2>&1; then
  echo "(brew present; the formula is checked by URL and checksum, not installed, to leave this machine's brew alone)"
fi

step "logged out: the source stays private"
code=$(loggedout curl -s -o /dev/null -w '%{http_code}' "https://github.com/$SRC")
[ "$code" = "404" ] || fail "source repo answered $code logged out, want 404"

step "volt status and volt doctor read the release repo"
"$VOLT" status | tee "$WORK/status.log"
grep -E '^cmd/hello .*v0.1.1 +up to date' "$WORK/status.log" >/dev/null || fail "status did not show cmd/hello up to date"
"$VOLT" doctor > "$WORK/doctor.log" 2>&1 || true
for want in "release_repo $PUB can take release tags" "release_repo $PUB is writable" "$T2 is published in $PUB"; do
  grep -q "ok    $want" "$WORK/doctor.log" || { cat "$WORK/doctor.log"; fail "doctor lacks: $want"; }
done

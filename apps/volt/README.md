# volt — the family tool

The `volt` binary that builds, releases and ships Volt-family projects — and, by design, any Go repository at all. Design spec: [`docsi/RELEASE_PIPELINE_SPEC.md`](../../docsi/RELEASE_PIPELINE_SPEC.md); this README covers what is **built today**.

```sh
volt new cli mytool                      # scaffold from ubgo/volt-cli templates (--template cobra, --list)
volt status                              # per-stream: last tag, commits since, suggested next version
volt ci                                  # the gate: fmt, vet, golangci, race tests — changed modules
volt ci --fix                            # apply gofmt/lint auto-fixes, report what remains
volt build ./apps/demo --version v1.4.0   # cross-compile + archive + checksums into dist/
volt release ./cmd/notes v1.4.0          # tests → tag → build → publish → verify
volt release ./cmd/notes --bump patch    # same, next version computed from the stream
volt release --from-tag notes/v1.4.0     # (re)publish an existing tag — CI / recovery path
                                         # NOTE: pushing a tag releases nothing (ADR-R14) —
                                         # releases are the command above, or Run workflow with a tag
volt release ./cmd/notes --snapshot      # build everything, publish nothing
volt gen                                 # workflow stubs (manual-run by default, see ci_trigger) + install scripts, hash-guarded
volt gen install ./cmd/notes             # install scripts for one CLI of a multi-binary repo (its own tag stream)
volt gen skills                          # skillcmd wiring + one-time starter skill (see voltkit/skillcmd)
volt doctor                              # is this repo releasable? (tools, auth, remote, pins)
volt cover --badge coverage.svg          # coverage + self-contained README badge (--check for CI)
volt update                              # self-update from volt's own releases
volt upgrade --ref v0.2.0                # re-apply template evolution — three-way, edits survive
```

## What `volt build` does

Given a directory holding `package main`: cross-compiles it for every configured platform (default darwin/linux × amd64/arm64 + windows/amd64, `CGO_ENABLED=0`), stamps the version via ldflags, archives each binary (tar.gz; zip on windows), and writes a `sha256sum -c`-compatible `checksums.txt`. No network, no tokens, no git writes — safe to run anywhere, identical locally and in CI.

After every build it **verifies the stamp landed** by searching the binary for the rendered value — Go silently ignores `-X` for a symbol that does not exist, and `-s` (the strip default) removes the symbol table, so neither a green build nor `go tool nm` proves anything.

## Configuration

None required. An optional `.volt.yml` beside the built directory overrides what cannot be detected. The full annotated schema:

```yaml
# .volt.yml — every field optional; a missing file means all defaults.
binary: mycli                        # default: the directory name; also the CLI tag prefix (mycli/vX.Y.Z)
platforms: [darwin/arm64, darwin/amd64, linux/amd64, linux/arm64, windows/amd64]
extra_files: [README.md, LICENSE]    # shipped inside each release archive
extra_binaries: [../mycli-plugin]    # other `package main` dirs built and packed into the SAME archive,
                                     #   each named after its directory; install scripts install them too
module_tag: true                     # default true. A CLI whose directory is a Go module of its own
                                     #   below the repo root also gets the module's tag (<dir>/vX.Y.Z)
                                     #   at the release commit, so `go install <module>@latest` installs
                                     #   this release; false = the CLI tag only. See "Go module tag of a
                                     #   nested CLI" below
release_repo: acme/widgets-cli       # default: the repo the code is in. Another repo the release
                                     #   is published to (private source, public downloads): the
                                     #   GitHub release and its tag, `volt gen install` URLs and the
                                     #   brew formula all point there. See "Private source, public
                                     #   releases" below

ldflags:
  strip: true                        # -s -w (default true; set false for debug symbols)
  vars:                              # -X targets; a non-empty map REPLACES the default
    main.version: "{{.Version}}"     #   ubgo/buildinfo stamp map wholesale
    main.commit: "{{.ShortCommit}}"
  extra: ["-X main.channel=stable"]  # raw passthrough — the escape hatch

cgo: false                           # true needs a toolchain — see the spec's cgo section
toolchain:
  cc: "zig cc -target {{.ZigTarget}}"

brew:                                # Homebrew channel; omit to disable (skips loudly)
  tap: khanakia/homebrew-tap
  description: "One-line formula description"
  license: MIT

internal: true                       # never released: hidden from status, refused by
                                     # release, invisible to tag resolution; applies to
                                     # this directory AND everything under it

hooks:                               # project-owned scripts around the release
  pre_release: ./scripts/gate.sh     #   your own gate — runs before the tag; failure
                                     #   aborts with nothing created
  post_release: ./scripts/notify.sh  #   after publish+verify — notify, mirror;
                                     #   failure cannot un-release.
                                     #   Repo-root cwd; context via VOLT_TAG, VOLT_VERSION,
                                     #   VOLT_DIR, VOLT_BINARY, VOLT_KIND, VOLT_DIST.
                                     #   --snapshot runs neither; --from-tag runs post only

ci_trigger: manual                   # when the generated ci workflow runs. manual (default):
                                     #   workflow_dispatch / GitLab "Run pipeline" only, because
                                     #   CI minutes are a budget. push: every push and PR/MR.
                                     #   Re-run `volt gen` after changing it. Release is
                                     #   manual-only either way. Repo ROOT .volt.yml only.

forge: gitlab                        # ONLY for self-hosted hosts detection cannot classify;
                                     #   gitlab.com / github.com detect from the origin remote
                                     #   with zero config. Repo ROOT .volt.yml only.

generated:                           # written by `volt new` — the upgrade stamp; opaque
  ...                                # to build/release, do not edit by hand
```

## Release hooks — where each hook's output appears

Hooks run inside `volt release`, so their output lands wherever that command runs — which differs per hook because of the `--from-tag` rules:

| Hook | Where you see its output |
|---|---|
| `pre_release` | Only in the terminal of whoever runs `volt release <dir> <version>` — never in CI, because CI's release workflow runs `--from-tag`, which skips the gate by design (the tag exists; there is nothing left to prevent) |
| `post_release` | That same terminal, **and** the release-workflow Actions log when a tag is (re)published via Run workflow — the volt-action step prints `hook post_release: <script>` followed by the script's own output |

A `ci` workflow run never shows hook output: `volt ci` does not run hooks — they are release-time only.

### A worked example — the demo gate and announcer

[volt-demo-clis](https://github.com/ubgo/volt-demo-clis) wires both hooks on its `notes` stream. The gate is any executable that exits non-zero to refuse; this one refuses when an env var says releases are frozen:

```sh
#!/bin/sh
# scripts/release-gate.sh — pre_release: runs after tests, BEFORE the tag.
# Non-zero exit aborts the release with nothing created.
if [ "$RELEASE_BLOCKED" = "1" ]; then
  echo "gate: releases are blocked (RELEASE_BLOCKED=1) — refusing $VOLT_TAG" >&2
  exit 1
fi
echo "gate: ok — $VOLT_TAG ($VOLT_KIND at $VOLT_DIR)"
```

```sh
#!/bin/sh
# scripts/announce.sh — post_release: runs after publish+verify.
# Write OUTSIDE the repo: dirtying the working tree breaks --from-tag republishes.
LOG="${ANNOUNCE_LOG:-/tmp/volt-announce.log}"
echo "released $VOLT_TAG version=$VOLT_VERSION binary=$VOLT_BINARY dist=$VOLT_DIST" >> "$LOG"
```

Hooks inherit the caller's environment, so rehearsing the refusal path is one prefix — no config change, no commit:

```sh
$ RELEASE_BLOCKED=1 volt release ./cmd/notes --bump patch
bump patch: next version is v0.2.1
testing cmd/notes
hook pre_release: ./scripts/release-gate.sh
gate: releases are blocked (RELEASE_BLOCKED=1) — refusing notes/v0.2.1
Error: pre_release hook refused the release — nothing was tagged
$ git tag -l 'notes/v0.2.1'        # nothing — locally or on the remote
```

(`RELEASE_BLOCKED` is the demo script's own convention, not a volt flag — volt only runs the script and honors its exit code. Your gate can check anything: a freeze file, a calendar API, CI status.)

And the successful path, as it appears in a release-workflow Actions log ([live run](https://github.com/ubgo/volt-demo-clis/actions/runs/32577876195)) — `pre_release` absent because `--from-tag` skips it:

```
released notes/v0.2.1 — 6 asset(s), verified
hook post_release: ./scripts/announce.sh
announce: logged notes/v0.2.1 to /tmp/volt-announce.log
```

**Sequencing rule for new `.volt.yml` keys:** volt rejects unknown config keys loudly (typo protection), which makes config forward-incompatible on purpose — an older volt refuses a newer repo's `.volt.yml` outright. So a feature adding a config key ships in this order: release the volt that understands the key → bump volt-action's default `version` (move its `v1` tag) → only then commit the key to any repo's `.volt.yml`. Committing the key first breaks that repo's CI releases until the new volt reaches the runners (seen live: `hooks:` committed while runners still installed volt/v0.4.0 → `field hooks not found in type voltcfg.Config`).

## `volt upgrade` — template evolution, edits survive

A project scaffolded by `volt new` can take later template improvements without losing its own changes:

```sh
volt upgrade --ref v0.2.0
# updated      .editorconfig      ← new template file created
# updated      .volt.yml          ← generation stamp advanced
# updated      README.md          ← template change AND your edits, merged
# upgraded to v0.2.0 (6f2b6df) — review with git diff, then commit
```

The mechanic (the cruft / copier-update model): re-render the template at the **recorded commit** with the **recorded inputs** from `.volt.yml`'s `generated:` stamp — that is the old state, byte-identical to what `volt new` originally wrote — render the target ref the same way, and apply the difference to your project **three-way**.

### Design notes worth knowing

- **The merge engine is `git merge-file`, never a hand-rolled diff3.** A merge engine that silently corrupts is the worst failure this feature could have; git's is twenty years hardened, its conflict markers are ones every developer already knows how to resolve, and git was a hard dependency anyway.
- **"Old" means the recorded *commit*, never the recorded ref.** Tags can move after you scaffold; if the old side were re-fetched by ref, a moved tag would silently change the computed diff for every previously scaffolded project. `scaffold` passes 40-hex SHAs through unresolved for exactly this reason.

### Guarantees

| Behaviour | Rule |
|---|---|
| Clean tree required | the upgrade is one reviewable `git diff`, revertible with `git checkout` |
| Your edits are never eaten — either direction | template deletes a file you edited → yours is kept; **you** deleted a file the template changed → stays deleted (a deletion is an edit) |
| No common ancestor → conflict, never a silent pick | a file both you and the template created surfaces both versions in markers |
| Idempotent | a second run reports `already at <ref>` and changes nothing |
| Conflicts exit non-zero | `N file(s) have conflict markers — resolve them, then commit`; scripts cannot mistake a half-merged tree for success |

## Packages

| Package | Owns |
|---|---|
| [`platform`](./platform) | GOOS/GOARCH targets, asset-name contract, zig triples |
| [`buildmeta`](./buildmeta) | template variables (`{{.Version}}` …) resolved from git, strict rendering |
| [`voltcfg`](./voltcfg) | `.volt.yml` loading — defaults with overrides, typos rejected loudly |
| [`gobuild`](./gobuild) | the build orchestrator: matrix, ldflags, stamp verification |
| [`archive`](./archive) | tar.gz / zip / `checksums.txt`, pure stdlib, deterministic |
| [`detect`](./detect) | CLI vs library via `go list` (ADR-R06: detected, never configured) |
| [`gitx`](./gitx) | git operations: dirty check, tag lifecycle, race-detecting push, ≤3-tag batching constant |
| [`relname`](./relname) | rule one: tag composition + manifest-free tag→directory resolution |
| [`changelog`](./changelog) | `## [x.y.z]` section extraction with a generated fallback |
| [`forge`](./forge) | THE seam to any code host: detection, repo identity, URL shapes, publish drivers, auth probes, per-forge CI file sets. Implementations: GitHub (gh), GitLab (glab — live E2E pending). Nothing outside it may name a forge (docs/proposals/forge-provider.md, docsi/FORGE_GITLAB_PLAN.md) |
| [`publish`](./publish) | the `Publisher` interface, gh implementation, publish verification |
| [`release`](./release) | the orchestrator: push check → tests → reserve → build → publish → verify (ADR-R10) |
| [`cicheck`](./cicheck) | module discovery, changed-vs-base narrowing, the per-module gate |
| [`genfiles`](./genfiles) | hash-guarded generated files (ADR-R11), their embedded templates, the skills lint + `gen skills` targets |
| [`streams`](./streams) | stream discovery for `status`/`--bump`: prefixes, newest versions, commits-since |
| [`scaffold`](./scaffold) | `volt new`: pinned-ref template fetch, `_base`+variant overlay, generation stamp |
| [`covercheck`](./covercheck) | `volt cover`: per-module profiles, statement-weighted merge, SVG badge |
| [`upgrade`](./upgrade) | `volt upgrade`: stamp parsing, old/new re-render, three-way merge via `git merge-file` |

This module deliberately imports **nothing from voltkit** (ADR-R08) — every kit-specific value is a config default. Unknown subcommands exec `volt-<name>` from PATH (the kubectl/git plugin model, ADR-R12), wired in before any plugin exists because retrofitting dispatch changes argument parsing.

## Testing

Three levels; the first two run in `task ci` at the repo root.

1. **Unit tests** (`task volt:test`) — pin the public contracts: asset-name format, checksums format and determinism, ldflags ordering, the missing-stamp warning, `--native-only` skip reporting, config-typo rejection, kind-detection hard errors. Race-clean.
2. **Smoke** (`task volt:smoke`) — builds this tool, uses it to build `apps/demo` for the host platform, verifies `checksums.txt` with `shasum -c`, extracts the archive, and asserts the binary reports the stamped version. The artifact is verified, not the exit code. Assumes `tar` + `shasum` (macOS/Linux); zip is covered by unit tests.
3. **Self-hosting** — volt releasing volt: live since `volt/v0.1.0` (2026-08-21), and every volt release since has been cut by the previous one.

## Credentials — how volt authenticates, and testing with `GH_TOKEN`

Volt never stores tokens. Publishing and probing go through the `gh` CLI, and every `gh` call volt makes runs as one credential, chosen in this order:

```
GH_TOKEN / GITHUB_TOKEN          used as is (CI, or a token you pass)
GH_ACCOUNT=<login>               that gh login's stored token (gh auth token --user <login>)
git config credential.https://github.com.username
                                 the gh login git is told to use for github.com in this repo
gh's active account              what plain `gh` would use
```

**Locally** with one gh login that means zero setup. **With several gh logins** (a personal and a work account, say) the active one is whichever you switched to last, which need not be the one that owns the repository; pick it per command or per repository:

```sh
GH_ACCOUNT=alice volt release ./cmd/notes --bump patch        # this command
git config credential.https://github.com.username alice       # this repository, for git and volt alike
```

A `GH_ACCOUNT` that gh has no login for is an error, never a silent fallback. A git username gh has no login for falls back to the active account, and the release log says so. **In CI** the generated workflow surfaces a token as `GH_TOKEN` (the automatic `github.token` by default), and `gh` picks it up — volt needs no plumbing of its own.

### Go module tag of a nested CLI

A CLI tag (`mycli/v1.4.0`) is for people and install scripts; Go never reads it. When the CLI's directory has its own `go.mod` below the repo root (say `tools/cmd/mycli`, module `example.com/repo/tools/cmd/mycli`), `go install example.com/repo/tools/cmd/mycli@latest` resolves the newest tag named by that directory, `tools/cmd/mycli/vX.Y.Z`. Without it the go-install channel never moves: it stays on whatever module tag someone once made by hand, however many CLI releases follow.

So `volt release` of such a CLI pushes both tags at the same commit, `mycli/v1.4.0` and `tools/cmd/mycli/v1.4.0`, and warms the module proxy for the module (a warning on failure, an error under `--strict`, as for libraries). The GitHub release stays under the CLI tag; the module tag gets none. Before anything permanent it refuses a module tag that would be wrong: the same version already tagged at another commit, or a newer module version already tagged (which `@latest` would keep installing). `--from-tag <cli tag>` adds a missing module tag at the CLI tag's commit, so an older release can be repaired; `--from-tag <module tag>` is refused with the CLI tag to use instead. No module tag is made, with a warning saying why, when Go could not use it: the module path does not end with its directory, or the version's major does not match the path (`v2+` needs `/v2`). A CLI that is a package of an enclosing module, the repo-root CLI, and a one-segment directory named like its binary (whose CLI tag already is the module tag) get no second tag. `module_tag: false` turns it off.

### Private source, public releases (`release_repo`)

A CLI whose code is private can still be installed by anyone: set `release_repo` in the CLI directory's `.volt.yml` to a public repository that holds only the releases.

```yaml
# cmd/widgets/.volt.yml in the private acme/widgets repository
binary: widgets
release_repo: acme/widgets-cli       # public; created with one commit (a README)
brew:
  tap: acme/homebrew-tap
```

`volt release cmd/widgets --bump patch` then:

- pushes the tag `widgets/vX.Y.Z` to `origin` as always (and the module tag of a nested CLI module), so the source repository keeps the commit each version was built from, and `volt status` and `--bump` keep reading versions from it;
- creates a tag of the same name in `acme/widgets-cli`, at the head of its default branch (it has no source to tag), and the GitHub release there, with `gh release create --verify-tag --repo acme/widgets-cli`; every `gh release` call names the release repository;
- checks first, with nothing tagged, that the release repository exists and has a commit, and that the publishing account can push to it (the push check below, against the release repository);
- writes a Homebrew formula whose `homepage` and download URLs are in `acme/widgets-cli`;
- leaves the CHANGELOG link out of generated release notes, since the CHANGELOG is in the private repository (a `## [X.Y.Z]` section, when present, is still used as the notes).

`volt gen install cmd/widgets` writes `install.sh` and `install.ps1` that list tags in, download from, and print their own `curl | sh` line for `acme/widgets-cli`. Commit them to `acme/widgets-cli` (the command says so): that is where their raw URL points and where people without access to the source can fetch them. `volt status` and `volt doctor` ask the release repository whether each such stream's newest tag has its release there, and name `volt release --from-tag <tag>` when one is missing. A re-run (`--from-tag`) reuses the tag already in the release repository.

From CI, the token must be able to write the release repository: the workflow's automatic token can write only its own repository, so pass a token with access to both as `GH_TOKEN`. GitLab is supported the same way (`--repo` on every `glab` call, the release created with `--ref` set to the release project's default branch) but has not been run live. Proven live by `task e2e:release-repo` (`scripts/e2e-release-repo.sh`): it creates a throwaway private source repository, a public release repository and a public tap, releases twice, installs with `curl | sh` and checks every formula URL and checksum while logged out, then deletes all three.

### The push check

Before anything permanent (before the tests, long before the tag) `volt release` checks that it can publish:

- **git** can push to `origin`: a `git push --dry-run` with git's own credentials, which opens the remote's receive side without sending anything;
- **the GitHub account** volt will publish as has push permission on the repository (`gh api repos/<owner>/<repo> --jq .permissions.push`).

If either cannot write, the release stops with nothing tagged and the error names the account, why it was chosen, any other logged-in gh account that *can* push, and how to pick it. Volt never switches to that account by itself: publishing under an identity you did not pick is a wrong answer that looks right. An app or Actions token reports no permissions to this check; volt then proceeds and logs that it was not checked, since the workflow's `permissions:` block governs that token. `--snapshot` publishes nothing and skips the check; `--from-tag` checks only the GitHub side, as the tag is already pushed.

### Rehearsing CI behaviour locally

Because `GH_TOKEN` outranks your keychain, setting it for one command **fully replaces your identity** — exactly what a runner experiences:

```sh
GH_TOKEN=github_pat_XXXX volt doctor        # behave as the CI token would
GH_TOKEN=github_pat_XXXX volt release . --snapshot
GH_TOKEN=garbage         volt doctor        # rehearse the expired/revoked-token path
gh auth status                              # shows WHICH credential is currently winning
gh auth token                               # prints your keychain token if you need it explicitly
```

Use cases, with how to build each token (github.com → Settings → Developer settings → Fine-grained tokens):

| To rehearse… | Token to use | What you should see |
|---|---|---|
| the healthy CI setup | fine-grained PAT, *Contents: read+write* on the target repo | doctor green |
| an expired/revoked secret | any invalid string | auth failure, clearly named |
| a token that cannot SEE a private repo | PAT scoped to no repositories | 404 (private repos 404 rather than 403) |
| read-only access | PAT with *Contents: read* only | visible but unwritable |

One boundary to know: `GH_TOKEN` and `GH_ACCOUNT` govern only the **gh side** — publishing, release verification, doctor's checks. Pushing tags uses git's own credentials (SSH key / credential helper) and ignores them; the push check above tests both sides, because either one lacking write access used to surface only after the other had made something permanent.

## Skills integration

Projects with a managed `skills/` directory get three behaviours: `volt gen skills` writes the [`voltkit/skillcmd`](../../skillcmd) wiring (plus a one-time starter skill), `volt ci` lints the SKILL.md frontmatter contract (presence-gated; `skills.managed: false` in `.volt.yml` opts a directory out of both), and CLI releases attach `skills_<version>.tar.gz` — the bundle the served `skills` command fetches, per binary version. Harness installation is never volt's job: that is `npx skills add <owner>/<repo>` (skills.sh).

## Status

Self-hosting since 2026-08-21: `volt/v0.1.0` was released by volt itself, and [`volt-action@v1`](https://github.com/ubgo/volt-action) runs `volt ci` / `volt release --from-tag` green on real runners. Install: `brew install khanakia/tap/volt`, or a release archive.

## Developing volt

The dev loop (`task install`, dev-version stamping, brew shadowing, the releases-are-always-manual rule) lives in the repo's [CONTRIBUTING.md](../../CONTRIBUTING.md).

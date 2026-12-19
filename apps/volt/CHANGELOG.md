# Changelog

All notable changes to the `volt` tool (`apps/volt`, tags `volt/vX.Y.Z`) are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Releases before 0.3.3 are described on their GitHub release pages.

## [0.3.7] - 2026-12-19

### Added

- `release_repo: owner/name` in a CLI directory's `.volt.yml`: publish the release to another repository than the one the code is in. The use case is a CLI whose source is private but which anyone should be able to install with `curl | sh` or `brew install`. Until now volt published to the source repository only, and the documented route, a `post_release` hook copying the release elsewhere, could not fix the generated install scripts or the Homebrew formula: both pointed at the private repository and failed for everyone without access to it. With `release_repo` set, `volt release` still pushes the tag to `origin`, then creates the same tag in the release repository (at the head of its default branch) and the GitHub release there, with every `gh release` call naming that repository; the push check runs against the release repository and also refuses one with no commit, before anything is tagged; the formula's homepage and download URLs name it; `volt gen install` writes scripts that list tags in, download from and print their `curl | sh` line for it; `volt status` and `volt doctor` report a newest tag with no release there and the `--from-tag` command that finishes it. Unset, nothing changes. Pinned by `TestReleaseRepoReachesTargetAndFormula`, `TestGH_ReleaseRepoCreatesTagThenRelease`, `TestGenInstallUsesReleaseRepo`, `TestPublishTargetPreflightChecksReleaseRepo` and the other `release_repo` tests, and proven live by `task e2e:release-repo`, which releases from a throwaway private repository to a throwaway public one, installs through the generated `install.sh` and checks every formula URL and checksum while logged out, then deletes the repositories.

## [0.3.6] - 2026-12-12

### Fixed

- `volt --version` of a binary from `go install github.com/ubgo/voltkit/apps/volt@latest` printed `dev (unknown)`: only a release build stamps volt's version, and `go install` stamps nothing. An unstamped build now takes the version and commit the Go toolchain recorded (`runtime/debug.ReadBuildInfo`), so it prints the release it installed (`volt version v0.3.6 (unknown)`; `go install` from a module has no commit to record). A stamped value always wins. Because a build of an untagged commit now reports a pseudo-version, `volt update` treats a pseudo-version or `+dirty` version as a working-tree build, like `dev`, and refuses to replace it without `--force`. Pinned by `TestVersion_GoInstallOfATagPrintsIt`, which serves this module at a made-up version from a local module proxy and installs it with `go install`, `TestFromBuildInfo` and `TestIsDevBuild`.

## [0.3.5] - 2026-12-12

### Fixed

- `go install <module>@latest` now installs the CLI just released when the CLI's directory is a Go module of its own below the repo root. volt tagged such a release `<binary>/vX.Y.Z` only, which Go never reads: it resolves a nested module by tags named after its directory (`<dir>/vX.Y.Z`). So the go-install channel stayed on whatever module tag had once been made by hand; one repository released its CLI four times while `@latest` kept installing a month-old version. `volt release` of such a CLI now also pushes `<dir>/vX.Y.Z` at the same commit and warms the module proxy for it. Before anything permanent it refuses a module tag that would be wrong (the same version at another commit, or a newer module version that `@latest` would keep picking); `--from-tag <cli tag>` adds a missing module tag at the CLI tag's commit, and `--from-tag <module tag>` is refused with the CLI tag to use. No module tag is made, with a warning, when Go could not use it (a module path that does not end with its directory, or a major version that does not match the path). Pinned by `TestNestedCLIModuleGetsItsModuleTag` and the other tests in `release/moduletag_test.go`.

### Added

- `module_tag` in a CLI directory's `.volt.yml`: on by default; `module_tag: false` keeps the CLI tag only.

## [0.3.4] - 2026-12-04

### Fixed

- `volt release` no longer leaves a release half done because of a permission problem. It ran `gh` as a subprocess, which uses gh's active account, so on a machine logged in to gh with several accounts it published as whichever account was active. On a repository owned by a personal account while the active gh account was a work account with read-only access, the tag was pushed with git's credentials and `gh release create` then failed with `HTTP 404 Not Found`, leaving a pushed tag with no GitHub release; earlier releases of the same repository had ended the same way without anyone noticing. Before the tests and before anything permanent, `volt release` now checks that git can push to `origin` (a dry-run push) and that the GitHub account it will publish as has push permission on the repository, and stops with nothing tagged when either cannot write. The error names the account, why it was chosen, any other logged-in gh account that can push, and how to choose one. Pinned by `TestPublishCheckRefusalTagsNothing`, `TestGitPushCheckRefusalTagsNothing` and `TestCheckPublish_ActiveAccountWithoutPushRefuses`.

### Added

- The GitHub account volt publishes as can be chosen: `GH_TOKEN` or `GITHUB_TOKEN` is used as is (as before), otherwise `GH_ACCOUNT=<login>` picks a gh login, otherwise git's `credential.https://github.com.username` for the repository does, otherwise gh's active account is used. Every `gh` call volt makes goes through one function (`forge/ghcli`) that applies the choice, and the token is never printed. Volt does not fall back to another account on its own: it names the candidates and leaves the choice to you.

## [0.3.3] - 2026-11-13

### Fixed

- `volt build` and `volt release` stamp every binary as a clean build again. Archives used to be written into `dist/` between platform builds, so with `dist/` inside a checkout that does not ignore it, `go build` saw untracked files and stamped every binary after the first with `vcs.modified=true`. Archives and `checksums.txt` are now staged in a temporary directory and moved into `dist/` after the last compile. Pinned by `TestRunKeepsVCSStampClean`.

[0.3.7]: https://github.com/ubgo/voltkit/releases/tag/volt/v0.3.7
[0.3.6]: https://github.com/ubgo/voltkit/releases/tag/volt/v0.3.6
[0.3.5]: https://github.com/ubgo/voltkit/releases/tag/volt/v0.3.5
[0.3.4]: https://github.com/ubgo/voltkit/releases/tag/volt/v0.3.4
[0.3.3]: https://github.com/ubgo/voltkit/releases/tag/volt/v0.3.3

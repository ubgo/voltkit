# Changelog

All notable changes to the `volt` tool (`apps/volt`, tags `volt/vX.Y.Z`) are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Releases before 0.3.3 are described on their GitHub release pages.

## [0.3.4] - 2026-12-04

### Fixed

- `volt release` no longer leaves a release half done because of a permission problem. It ran `gh` as a subprocess, which uses gh's active account, so on a machine logged in to gh with several accounts it published as whichever account was active. On a repository owned by a personal account while the active gh account was a work account with read-only access, the tag was pushed with git's credentials and `gh release create` then failed with `HTTP 404 Not Found`, leaving a pushed tag with no GitHub release; earlier releases of the same repository had ended the same way without anyone noticing. Before the tests and before anything permanent, `volt release` now checks that git can push to `origin` (a dry-run push) and that the GitHub account it will publish as has push permission on the repository, and stops with nothing tagged when either cannot write. The error names the account, why it was chosen, any other logged-in gh account that can push, and how to choose one. Pinned by `TestPublishCheckRefusalTagsNothing`, `TestGitPushCheckRefusalTagsNothing` and `TestCheckPublish_ActiveAccountWithoutPushRefuses`.

### Added

- The GitHub account volt publishes as can be chosen: `GH_TOKEN` or `GITHUB_TOKEN` is used as is (as before), otherwise `GH_ACCOUNT=<login>` picks a gh login, otherwise git's `credential.https://github.com.username` for the repository does, otherwise gh's active account is used. Every `gh` call volt makes goes through one function (`forge/ghcli`) that applies the choice, and the token is never printed. Volt does not fall back to another account on its own: it names the candidates and leaves the choice to you.

## [0.3.3] - 2026-11-13

### Fixed

- `volt build` and `volt release` stamp every binary as a clean build again. Archives used to be written into `dist/` between platform builds, so with `dist/` inside a checkout that does not ignore it, `go build` saw untracked files and stamped every binary after the first with `vcs.modified=true`. Archives and `checksums.txt` are now staged in a temporary directory and moved into `dist/` after the last compile. Pinned by `TestRunKeepsVCSStampClean`.

[0.3.4]: https://github.com/ubgo/voltkit/releases/tag/volt/v0.3.4
[0.3.3]: https://github.com/ubgo/voltkit/releases/tag/volt/v0.3.3

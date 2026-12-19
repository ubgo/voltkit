// release_cmd.go — `volt release`: tag, build, publish, verify (spec,
// build-order step 2; ordering per ADR-R10).
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/ubgo/voltkit/apps/volt/changelog"
	"github.com/ubgo/voltkit/apps/volt/forge"
	"github.com/ubgo/voltkit/apps/volt/publish"
	"github.com/ubgo/voltkit/apps/volt/release"
	"github.com/ubgo/voltkit/apps/volt/streams"
	"github.com/ubgo/voltkit/apps/volt/voltcfg"

	"github.com/spf13/cobra"
)

func newReleaseCommand() *cobra.Command {
	var (
		fromTag       string
		snapshot      bool
		fromArtifacts bool
		strict        bool
		bump          string
	)
	cmd := &cobra.Command{
		Use:   "release [<dir> <version>]",
		Short: "Tag, build, publish and verify a release",
		Long: `The human path:      volt release ./cmd/notes v1.4.0
The CI path:         volt release --from-tag notes/v1.4.0   (tag already exists)
Dry run:             volt release <dir> --snapshot          (build all, publish nothing)

Order is fixed by design: push check → tests → reserve tag → build → publish
→ verify. Everything reversible happens before anything permanent; a failure
after the tag exists is recovered by re-running --from-tag (idempotent).

The push check stops the release, with nothing tagged, when git cannot push
to origin or the GitHub account volt publishes as cannot write the
repository. That account is, in order: GH_TOKEN (or GITHUB_TOKEN); the gh
login named by GH_ACCOUNT; the gh login named by git config
credential.https://github.com.username; gh's active account.

  GH_ACCOUNT=<login> volt release ./cmd/notes --bump patch

With release_repo: owner/name in the directory's .volt.yml (private source,
public downloads), the GitHub release and a tag of the same name go to that
repository, the account must be able to write it, and the tag is still
pushed to origin as well.`,
		Args: cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			o := release.Options{
				Root:          ".",
				FromTag:       fromTag,
				Snapshot:      snapshot,
				FromArtifacts: fromArtifacts,
				Strict:        strict,
				WarmProxy:     publish.WarmProxy,
				Log:           cmd.OutOrStdout(),
			}
			switch {
			case fromTag != "":
				if len(args) != 0 {
					return fmt.Errorf("--from-tag takes no positional arguments")
				}
				// The tag's commit was tested when the tag was made; the
				// re-run exists to finish publishing, not to re-gate.
				o.SkipTests = true
			case snapshot && len(args) >= 1:
				o.Dir = args[0]
			case bump != "" && len(args) == 1:
				o.Dir = args[0]
				v, err := streams.Next(".", o.Dir, bump)
				if err != nil {
					return err
				}
				o.Version = v
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "bump %s: next version is %s\n", bump, v)
			case len(args) == 2:
				o.Dir, o.Version = args[0], args[1]
			default:
				return fmt.Errorf("usage: volt release <dir> <version> | volt release <dir> --bump patch|minor|major | volt release --from-tag <tag> | volt release <dir> --snapshot")
			}

			// The forge seam (docs/proposals/forge-provider.md): publisher
			// and repo identity come from the detected forge — command code
			// never names GitHub.
			f, err := detectForge(".")
			if err != nil {
				return err
			}
			source := f.RepoOf(".")
			o.Target = func(releaseRepo string) release.Target {
				return publishTarget(f, source, forge.Repo(releaseRepo), snapshot)
			}
			// Brew config travels from the released directory's .volt.yml.
			if o.Dir != "" {
				if cfg, err := voltcfg.Load(o.Dir); err == nil {
					o.Brew = publish.BrewConfig(cfg.Brew)
				}
			}
			res, err := release.Run(o)
			for _, w := range res.Warnings {
				fmt.Fprintf(os.Stderr, "WARN: %s\n", w)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&fromTag, "from-tag", "", "(re)publish an existing tag — the CI/recovery path")
	cmd.Flags().BoolVar(&snapshot, "snapshot", false, "build everything, publish nothing, keep dist/")
	cmd.Flags().BoolVar(&fromArtifacts, "from-artifacts", false, "publish pre-built archives from dist/ (refuses an incomplete platform set)")
	cmd.Flags().BoolVar(&strict, "strict", false, "skipped channels and proxy warm-up failures become errors")
	cmd.Flags().StringVar(&bump, "bump", "", "compute the next version from the stream's newest tag: patch, minor or major")
	return cmd
}

// publishTarget is where a release publishes: the source repository, or the
// released directory's release_repo when it names another one. With a
// release repository the generated notes carry no CHANGELOG link, since the
// CHANGELOG lives in the source repository, which the release's readers
// may not be able to open. The credential check (and, for a separate
// release repository, the check that it can take a tag) runs against the
// repository the release is written to.
func publishTarget(f forge.Forge, source, releaseRepo forge.Repo, snapshot bool) release.Target {
	if releaseRepo == source {
		releaseRepo = ""
	}
	dest := source
	if releaseRepo != "" {
		dest = releaseRepo
	}
	t := release.Target{Publisher: f.Publisher(".", releaseRepo), Repo: dest.String()}
	if releaseRepo == "" && source != "" {
		t.ChangelogURL = f.FileURL(source, changelog.FileName)
	}
	// A snapshot publishes nothing, so it needs no check.
	c, ok := f.(forge.PublishChecker)
	if !ok || dest == "" || snapshot {
		return t
	}
	t.Preflight = func(log io.Writer) error {
		if rc, ok := f.(forge.ReleaseRepoChecker); ok && releaseRepo != "" {
			if err := rc.CheckReleaseRepo(".", releaseRepo); err != nil {
				return err
			}
		}
		return c.CheckPublish(".", dest, log)
	}
	return t
}

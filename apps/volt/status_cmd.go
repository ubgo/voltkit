// status_cmd.go — `volt status`: what is releasable, where each stream
// stands, and what needs releasing.
package main

import (
	"encoding/json"
	"fmt"

	"github.com/ubgo/voltkit/apps/volt/forge"
	"github.com/ubgo/voltkit/apps/volt/streams"

	"github.com/spf13/cobra"
)

func newStatusCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Per-stream release state: last tag, commits since, suggested next version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			list, err := streams.Discover(".")
			if err != nil {
				return err
			}
			if err := checkReleaseRepos(list); err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(list)
			}
			for _, s := range list {
				// Versions come from the source repository's tags, which
				// volt release pushes there too; a stream published
				// elsewhere says where, and whether the newest release
				// actually reached it.
				if s.ReleaseRepo != "" && s.LastVersion != "" {
					tag := s.Prefix + s.LastVersion
					if s.ReleaseMissing {
						_, _ = fmt.Fprintf(out, "%-16s %-8s %-9s NOT published in %s  → volt release --from-tag %s\n", s.Dir, s.Kind, s.LastVersion, s.ReleaseRepo, tag)
						continue
					}
				}
				switch {
				case s.LastVersion == "":
					_, _ = fmt.Fprintf(out, "%-16s %-8s unreleased            → volt release %s --bump patch starts at %s\n",
						s.Dir, s.Kind, s.Dir, streams.FirstVersion)
				case s.CommitsAhead == 0:
					_, _ = fmt.Fprintf(out, "%-16s %-8s %-9s up to date\n", s.Dir, s.Kind, s.LastVersion)
				default:
					_, _ = fmt.Fprintf(out, "%-16s %-8s %-9s %d commit(s) since  → suggest %s\n",
						s.Dir, s.Kind, s.LastVersion, s.CommitsAhead, s.Suggested)
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "machine-readable output")
	return cmd
}

// checkReleaseRepos marks each stream with a release_repo whose newest tag
// has no release in that repository. Only those streams cost a network call;
// the rest of status stays offline.
func checkReleaseRepos(list []streams.Stream) error {
	var f forge.Forge
	for i, s := range list {
		if s.ReleaseRepo == "" || s.LastVersion == "" {
			continue
		}
		if f == nil {
			var err error
			if f, err = detectForge("."); err != nil {
				return err
			}
		}
		list[i].ReleaseMissing = !f.Publisher(".", forge.Repo(s.ReleaseRepo)).ReleaseExists(s.Prefix + s.LastVersion)
	}
	return nil
}

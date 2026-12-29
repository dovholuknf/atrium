package cli

import (
	_ "embed"
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/text"
	"github.com/spf13/cobra"
)

// What version this is. Every packaging format and `atrium restart` need an answer.

// Version is stamped at build time by the linker, with -X github.com/dovholuknf/atrium/internal/cli.Version=0.0.3.
// Empty means versionInfoOf answers `<base>+<shorthash>`, the base being the VERSION file. scripts/version.sh is the
// rule every build path stamps with.
var Version = ""

//go:embed VERSION
var baseVersion string

// Commit is stamped the same way, and falls back to the revision Go recorded.
var Commit = ""

// Tree is `clean` or `modified`, stamped the same way. It wins over Go's own flag, which counts untracked files.
var Tree = ""

func init() { api.RunningCommit = runningCommit }

func versionInfo() (version, commit, dirty string) { return versionInfoOf(Commit, Tree) }

// versionInfoOf is versionInfo for the stamped commit and tree state given.
func versionInfoOf(stampedCommit, stampedTree string) (version, commit, dirty string) {
	version, commit = Version, stampedCommit
	info, ok := debug.ReadBuildInfo()
	if ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				if commit == "" {
					commit = s.Value
				}
			case "vcs.modified":
				if s.Value == "true" {
					dirty = "modified"
				}
			}
		}
	}
	if version == "" {
		version = strings.TrimSpace(baseVersion)
		if len(commit) >= 7 {
			version += "+" + commit[:7]
		}
	}
	switch stampedTree {
	case "clean":
		dirty = ""
	case "modified":
		dirty = "modified"
	}
	return version, commit, dirty
}

// VersionLine is one line, for a log or a header.
func VersionLine() string { return versionLineOf(Commit, Tree) }

// versionLineOf is VersionLine for the stamped commit and tree state given.
func versionLineOf(stampedCommit, stampedTree string) string {
	version, commit, dirty := versionInfoOf(stampedCommit, stampedTree)
	out := "atrium " + version
	if commit != "" {
		commit = text.Shorten(commit, 12)
		out += " (" + commit
		if dirty != "" {
			out += ", " + dirty
		}
		out += ")"
	}
	return out
}

func newVersion() *cobra.Command {
	var short bool
	c := &cobra.Command{
		Use:   "version",
		Short: "What this binary is.",
		Long: "Prints the version, the commit it was built from, the board it carries, and " +
			"the platform.\n\nThe board hash is the same one `/v1/health` reports and the " +
			"same one a popped-out window compares itself against, so two binaries with the " +
			"same version and different board hashes is a thing you can see rather than a " +
			"thing you deduce.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			version, commit, dirty := versionInfo()
			if short {
				fmt.Fprintln(out, version)
				return nil
			}
			fmt.Fprintf(out, "atrium   %s\n", version)
			if commit != "" {
				line := commit
				if dirty != "" {
					line += " (" + dirty + ")"
				}
				fmt.Fprintf(out, "commit   %s\n", line)
			}
			// A build id that moved without the version means a build from a working tree.
			fmt.Fprintf(out, "board    %s\n", api.BuildID)
			fmt.Fprintf(out, "platform %s/%s\n", runtime.GOOS, runtime.GOARCH)
			fmt.Fprintf(out, "go       %s\n", strings.TrimPrefix(runtime.Version(), "go"))
			return nil
		},
	}
	c.Flags().BoolVar(&short, "short", false, "just the version, for a script")
	return c
}

// runningCommit is the full commit this binary was built from, or "" when the build does not say. It is what a room
// sends its hub and what the hub reports as its own, so the deploy queue can compare both with the branch.
func runningCommit() string {
	_, commit, _ := versionInfo()
	return commit
}

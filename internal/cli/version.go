package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

// BuildInfo describes the running binary.
type BuildInfo struct {
	GoVersion string
	Version   string
	Commit    string
	Date      string
}

func (b BuildInfo) String() string {
	return fmt.Sprintf("bumpkin %s built with %s from %s on %s",
		b.Version, b.GoVersion, b.Commit, b.Date)
}

func newVersionCommand(info BuildInfo) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Long:  "Print the version, commit hash, and build date of bumpkin.",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return printVersion(cmd, info) },
	}
}

func printVersion(cmd *cobra.Command, info BuildInfo) error {
	_, err := fmt.Fprintln(cmd.OutOrStdout(), info)
	return err
}

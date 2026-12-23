package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/benny123tw/bumpkin/internal/git"
)

func newCurrentCommand() *cobra.Command {
	var prefix string
	cmd := &cobra.Command{
		Use:   "current",
		Short: "Show the current version (latest tag)",
		Long: `Show the current version by displaying the latest semver tag.

This command is useful for scripting and CI/CD pipelines where you need
to quickly check the current version without launching the interactive UI.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			repo, err := git.Open(".")
			if err != nil {
				return &ExitError{Code: ExitNotGitRepo, Message: "not a git repository"}
			}
			if !cmd.Flags().Changed("prefix") {
				cfg, err := nearestConfig(cmd)
				if err != nil {
					return fmt.Errorf("failed to get working directory: %w", err)
				}
				prefix = cfg.Prefix
			}
			tag, err := repo.LatestTag(prefix)
			if err != nil {
				return fmt.Errorf("failed to get latest tag: %w", err)
			}
			if tag == nil {
				fmt.Fprintln(cmd.OutOrStdout(), "No version tags found")
				return nil
			}
			fmt.Fprintln(cmd.OutOrStdout(), tag.Name)
			return nil
		},
	}
	cmd.Flags().StringVarP(&prefix, "prefix", "p", "v", "Tag prefix to filter versions")
	return cmd
}

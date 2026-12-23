package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/benny123tw/bumpkin/internal/config"
)

const configTemplate = `# Bumpkin configuration
# See https://github.com/benny123tw/bumpkin for documentation

# Tag prefix (default: "v")
prefix: v

# Git remote (default: "origin")
remote: origin

# Hooks - commands to run at different stages
hooks:
  # Commands to run before creating the tag
  # pre-tag:
  #   - go test ./...
  #   - golangci-lint run

  # Commands to run after creating the tag
  # post-tag:
  #   - echo "Tagged ${BUMPKIN_NEW_VERSION}"

  # Commands to run after pushing
  # post-push:
  #   - goreleaser release
`

func newInitCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Create a .bumpkin.yaml configuration file",
		Long: `Create a .bumpkin.yaml configuration file with default settings.

This command creates a starter configuration file in the current directory
with sensible defaults and commented examples for hooks.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			for _, name := range config.FileNames {
				if _, err := os.Stat(name); err == nil {
					return fmt.Errorf("%s already exists", name)
				}
			}
			name := config.FileNames[0]
			//nolint:gosec // The config file holds no secrets
			if err := os.WriteFile(name, []byte(configTemplate), 0o644); err != nil {
				return fmt.Errorf("failed to create %s: %w", name, err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created %s\n", name)
			return nil
		},
	}
}

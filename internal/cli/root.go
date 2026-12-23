// Package cli is the bumpkin command line.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"syscall"

	"github.com/charmbracelet/fang"
	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/benny123tw/bumpkin/internal/config"
	"github.com/benny123tw/bumpkin/internal/conventional"
	"github.com/benny123tw/bumpkin/internal/executor"
	"github.com/benny123tw/bumpkin/internal/git"
	"github.com/benny123tw/bumpkin/internal/tui"
	"github.com/benny123tw/bumpkin/internal/version"
)

type rootOptions struct {
	bumps        map[version.BumpType]*bool
	conventional bool

	request     executor.Request
	configPath  string
	yes         bool
	json        bool
	showVersion bool
}

// newRootCommand returns the root command with its flags and subcommands.
func newRootCommand(info BuildInfo) *cobra.Command {
	opts := &rootOptions{bumps: map[version.BumpType]*bool{}}
	cmd := &cobra.Command{
		Use:   "bumpkin",
		Short: "Semantic version tagger for git repositories",
		Long: `Bumpkin is a CLI tool that helps you tag commits by analyzing
conventional commit history and providing version options to select or customize.

Run without flags for interactive mode, or use flags for automation.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.showVersion {
				return printVersion(cmd, info)
			}
			return opts.run(cmd)
		},
	}

	cmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		// The flags after the wrong one are not parsed.
		if cmd.Flags().Lookup("json") != nil && slices.Contains(os.Args, "--json") {
			opts.json = true
		}
		return opts.fail(cmd, ExitInvalidArgs, err.Error(), nil)
	})

	flags := cmd.Flags()
	bumpFlag := func(name string, bump version.BumpType, usage string) {
		opts.bumps[bump] = flags.Bool(name, false, usage)
	}
	bumpFlag("patch", version.BumpPatch, "Bump patch version (x.y.Z)")
	bumpFlag("minor", version.BumpMinor, "Bump minor version (x.Y.0)")
	bumpFlag("major", version.BumpMajor, "Bump major version (X.0.0)")
	bumpFlag("alpha", version.BumpPrereleaseAlpha, "Bump to alpha prerelease")
	bumpFlag("beta", version.BumpPrereleaseBeta, "Bump to beta prerelease")
	bumpFlag("rc", version.BumpPrereleaseRC, "Bump to release candidate")
	bumpFlag("release", version.BumpRelease, "Promote prerelease to release")
	flags.StringVar(&opts.request.CustomVersion, "set-version", "", "Set specific version")
	flags.BoolVarP(&opts.conventional, "conventional", "c", false,
		"Auto-detect bump type from conventional commits")

	flags.StringVarP(&opts.request.Prefix, "prefix", "p", "v", "Tag prefix")
	flags.StringVarP(&opts.request.Remote, "remote", "r", "origin", "Git remote name")
	flags.StringVarP(&opts.configPath, "config", "C", config.FileNames[0], "Config file path")
	flags.BoolVarP(&opts.request.DryRun, "dry-run", "d", false, "Preview without making changes")
	flags.BoolVar(&opts.request.NoPush, "no-push", false, "Create tag but don't push")
	flags.BoolVar(&opts.request.NoHooks, "no-hooks", false, "Skip hook execution")
	flags.BoolVarP(&opts.yes, "yes", "y", false, "Skip confirmation in non-interactive mode")
	flags.BoolVar(&opts.json, "json", false, "Output result as JSON")
	flags.BoolVar(&opts.showVersion, "show-version", false, "Show version information")
	// Cobra answers --version itself. Sharing showVersion would make it answer
	// --show-version too, with a different text.
	flags.BoolP("version", "v", false, "Show version information")
	//nolint:errcheck // The flag exists
	flags.MarkHidden("version")

	cmd.AddCommand(
		newVersionCommand(info), newCurrentCommand(), newInitCommand(), newUpdateCommand(info),
	)
	return cmd
}

func (o *rootOptions) run(cmd *cobra.Command) error {
	cfg, err := o.loadConfig(cmd)
	if err != nil {
		return err
	}
	req := &o.request
	if !cmd.Flags().Changed("prefix") {
		req.Prefix = cfg.Prefix
	}
	if !cmd.Flags().Changed("remote") {
		req.Remote = cfg.Remote
	}
	req.PreTagHooks = cfg.Hooks.PreTag
	req.PostTagHooks = cfg.Hooks.PostTag
	req.PostPushHooks = cfg.Hooks.PostPush
	req.HookDir = cfg.Dir
	if o.json {
		req.HookStdout = os.Stderr // So that stdout is only the JSON
	}

	var bumps []version.BumpType
	for bump, set := range o.bumps {
		if *set {
			bumps = append(bumps, bump)
		}
	}
	if req.CustomVersion != "" {
		if _, err := version.Parse(req.CustomVersion); err != nil {
			return o.fail(cmd, ExitInvalidArgs, "invalid custom version", err)
		}
		bumps = append(bumps, version.BumpCustom)
	}
	bumpFlags := len(bumps)
	if o.conventional {
		bumpFlags++
	}

	req.Repository, err = openRepository()
	if err != nil {
		return o.fail(cmd, exitCode(err), err.Error(), nil)
	}
	switch {
	case bumpFlags == 0 && o.json:
		return o.fail(cmd, ExitInvalidArgs, "--json needs a version flag, for example --patch", nil)
	case bumpFlags == 0:
		return tui.Run(*req)
	case bumpFlags > 1:
		return o.fail(cmd, ExitInvalidArgs, "only one bump type flag can be specified", nil)
	case o.conventional:
		req.BumpType = recommendBump(req.Repository, req.Prefix)
	default:
		req.BumpType = bumps[0]
	}

	if !o.yes && !req.DryRun {
		return o.askForYes(cmd)
	}
	result, err := executor.Execute(cmd.Context(), *req)
	if err != nil {
		code := exitCode(err)
		if cmd.Context().Err() != nil {
			code = ExitUserCancelled
		}
		return o.failWith(cmd, result, code, "bump failed", err)
	}
	if o.json {
		return o.printJSON(cmd, result, nil)
	}
	o.printText(cmd, result)
	return nil
}

// openRepository opens the repository of the working directory. Only if there is none, the
// exit code says so. A broken one is another error.
func openRepository() (*git.Repository, error) {
	repo, err := git.Open(".")
	if errors.Is(err, git.ErrNotRepository) {
		return nil, &ExitError{Code: ExitNotGitRepo, Message: err.Error()}
	}
	return repo, err
}

// loadConfig loads the file named by --config, or else the nearest one in the
// repository. Only a broken --config file is an error.
func (o *rootOptions) loadConfig(cmd *cobra.Command) (*config.Config, error) {
	if cmd.Flags().Changed("config") {
		cfg, err := config.LoadFile(o.configPath)
		if err != nil {
			return nil, o.fail(cmd, ExitGeneralError,
				fmt.Sprintf("failed to load config file %q", o.configPath), err)
		}
		return cfg, nil
	}
	cfg, err := nearestConfig(cmd)
	if err != nil {
		return nil, o.fail(cmd, ExitGeneralError, "failed to get working directory", err)
	}
	return cfg, nil
}

// nearestConfig loads the nearest config file in the repository. If that fails, it prints a
// warning and returns the defaults.
func nearestConfig(cmd *cobra.Command) (*config.Config, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(dir)
	if err == nil && cfg.Dir != "" && cfg.Dir != dir {
		err = git.CheckTrusted(cmd.Context(), cfg.Dir) // Its hooks may be somebody else's
	}
	if err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(),
			"Warning: failed to load config: %v (using defaults)\n", err)
		return config.Default(), nil
	}
	return cfg, nil
}

// recommendBump returns the bump that the commits since the latest tag call for,
// or a patch if they cannot be read.
func recommendBump(repo *git.Repository, prefix string) version.BumpType {
	tag, err := repo.LatestTag(prefix)
	if err != nil {
		return version.BumpPatch
	}
	commits, err := repo.CommitsSince(tag)
	if err != nil {
		return version.BumpPatch
	}
	messages := make([]string, len(commits))
	for i, commit := range commits {
		messages[i] = commit.Message
	}
	return conventional.RecommendBump(messages)
}

// askForYes shows the planned bump and fails, since only --yes can confirm it.
func (o *rootOptions) askForYes(cmd *cobra.Command) error {
	plan := o.request
	plan.DryRun = true
	result, err := executor.Execute(cmd.Context(), plan)
	if err != nil {
		return o.fail(cmd, ExitGeneralError, "bump failed", err)
	}
	if !o.json {
		fmt.Fprintf(cmd.OutOrStdout(), "Will bump version: %s → %s\n"+
			"Use --yes to skip this confirmation, or run in interactive mode.\n",
			result.PreviousVersion, result.NewVersion)
	}
	return o.failWith(cmd, result, ExitGeneralError,
		"confirmation required: use --yes flag to proceed", nil)
}

// fail returns an error with an exit code, after printing it as JSON if requested.
func (o *rootOptions) fail(cmd *cobra.Command, code int, message string, err error) error {
	return o.failWith(cmd, nil, code, message, err)
}

// failWith is fail for a release that may have got as far as result, which can be nil.
func (o *rootOptions) failWith(
	cmd *cobra.Command, result *executor.Result, code int, message string, err error,
) error {
	exitErr := &ExitError{Code: code, Message: message, Err: err}
	if o.json {
		if result == nil {
			result = &executor.Result{}
		}
		//nolint:errcheck // The original error matters more
		o.printJSON(cmd, result, exitErr)
	}
	return exitErr
}

func (o *rootOptions) printJSON(cmd *cobra.Command, result *executor.Result, err error) error {
	var message string
	if err != nil {
		message = err.Error()
	}
	encoder := json.NewEncoder(cmd.OutOrStdout())
	encoder.SetIndent("", "  ")
	return encoder.Encode(struct {
		Success          bool     `json:"success"`
		PreviousVersion  string   `json:"previous_version"`
		NewVersion       string   `json:"new_version"`
		TagName          string   `json:"tag_name"`
		CommitHash       string   `json:"commit_hash"`
		TagCreated       bool     `json:"tag_created"`
		Pushed           bool     `json:"pushed"`
		DryRun           bool     `json:"dry_run"`
		PostPushWarnings []string `json:"post_push_warnings,omitempty"`
		Error            string   `json:"error,omitempty"`
	}{
		err == nil, result.PreviousVersion, result.NewVersion, result.TagName, result.CommitHash,
		result.TagCreated, result.Pushed, o.request.DryRun, result.PostPushWarnings, message,
	})
}

func (o *rootOptions) printText(cmd *cobra.Command, result *executor.Result) {
	out := cmd.OutOrStdout()
	if o.request.DryRun {
		fmt.Fprintln(out, "[DRY RUN]")
	}
	const yes = "yes"
	created := "no (dry run)"
	if result.TagCreated {
		created = yes
	}
	pushed := "no"
	switch {
	case result.Pushed:
		pushed = yes
	case o.request.NoPush:
		pushed = "no (--no-push)"
	case o.request.DryRun:
		pushed = "no (dry run)"
	}
	fmt.Fprintf(out, "Version: %s → %s\nTag: %s\nCommit: %s\nTag created: %s\nPushed: %s\n",
		result.PreviousVersion, result.NewVersion, result.TagName, result.CommitHash[:7],
		created, pushed)
	if len(result.PostPushWarnings) > 0 {
		fmt.Fprintln(out, "\nPost-push hook warnings:")
		for _, warning := range result.PostPushWarnings {
			fmt.Fprintf(out, "  - %s\n", warning)
		}
	}
}

// Execute runs the CLI. On failure it prints the error and exits with its code.
func Execute(info BuildInfo) {
	err := fang.Execute(context.Background(), newRootCommand(info),
		fang.WithNotifySignal(os.Interrupt, syscall.SIGTERM), fang.WithErrorHandler(printError))
	if err != nil {
		os.Exit(exitCode(err))
	}
}

// printError prints an error in color on a terminal, and as one line for logs and scripts.
func printError(w io.Writer, styles fang.Styles, err error) {
	switch {
	case errors.As(err, &tui.ReleaseError{}): // The UI has shown it
	case term.IsTerminal(os.Stderr.Fd()):
		fang.DefaultErrorHandler(w, styles, err)
	default:
		fmt.Fprintf(w, "Error: %v\n", err)
	}
}

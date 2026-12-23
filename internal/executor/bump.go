// Package executor performs a release: tag, push and hooks.
package executor

import (
	"cmp"
	"context"
	"fmt"
	"os"

	"github.com/benny123tw/bumpkin/internal/git"
	"github.com/benny123tw/bumpkin/internal/hooks"
	"github.com/benny123tw/bumpkin/internal/version"
)

// Request describes a version bump. The interactive UI uses it as its
// configuration and picks the version itself.
type Request struct {
	Repository    *git.Repository
	BumpType      version.BumpType
	CustomVersion string // Only for BumpCustom
	Prefix        string // Default "v"
	Remote        string // Default "origin"
	DryRun        bool
	NoPush        bool
	NoHooks       bool
	PreTagHooks   []string
	PostTagHooks  []string
	PostPushHooks []string
	HookDir       string   // Default is the working directory
	HookStdout    *os.File // Default is os.Stdout. The interactive UI shows the output itself
}

// Result is the outcome of a version bump.
type Result struct {
	PreviousVersion  string
	NewVersion       string
	TagName          string
	CommitHash       string
	TagCreated       bool
	Pushed           bool
	PostPushWarnings []string // Failed post-push hooks
}

// nextVersion returns the version that bumpType leads to from previous.
func nextVersion(
	previous version.Version, bumpType version.BumpType, custom string,
) (version.Version, error) {
	if bumpType != version.BumpCustom {
		return version.Bump(previous, bumpType), nil
	}
	return version.Parse(custom)
}

// Execute performs a version bump. On error the result is non-nil if it got as far
// as running hooks, and says whether the tag was created and pushed.
func Execute(ctx context.Context, req Request) (*Result, error) {
	req.Prefix = cmp.Or(req.Prefix, "v")
	req.Remote = cmp.Or(req.Remote, "origin")
	if req.NoHooks {
		req.PreTagHooks, req.PostTagHooks, req.PostPushHooks = nil, nil, nil
	}

	previous, tag, err := req.Repository.LatestVersion(req.Prefix)
	if err != nil {
		return nil, fmt.Errorf("failed to get latest tag: %w", err)
	}
	if req.BumpType == version.BumpRelease && tag != nil && previous.Prerelease == "" {
		return nil, fmt.Errorf("there is nothing to release: %s is not a prerelease", tag.Name)
	}
	next, err := nextVersion(previous, req.BumpType, req.CustomVersion)
	if err != nil {
		return nil, fmt.Errorf("invalid custom version: %w", err)
	}
	head, err := req.Repository.GetHEAD()
	if err != nil {
		return nil, fmt.Errorf("failed to get HEAD: %w", err)
	}

	result := &Result{
		PreviousVersion: previous.String(),
		NewVersion:      next.String(),
		TagName:         req.Prefix + next.String(),
		CommitHash:      head,
	}
	if req.DryRun {
		return result, nil
	}
	hookCtx := hooks.Context{
		Version:         result.NewVersion,
		PreviousVersion: result.PreviousVersion,
		TagName:         result.TagName,
		Prefix:          req.Prefix,
		Remote:          req.Remote,
		CommitHash:      head,
		Dir:             req.HookDir,
		Stdout:          req.HookStdout,
	}

	for _, command := range req.PreTagHooks {
		if err := hooks.Run(ctx, []string{command}, hookCtx); err != nil {
			return result, fmt.Errorf("pre-tag hook failed: %w", err)
		}
		// The hook may have made a commit, which is then the one to tag.
		if hookCtx.CommitHash, err = req.Repository.GetHEAD(); err != nil {
			return result, err
		}
	}
	if err := ctx.Err(); err != nil {
		return result, fmt.Errorf("cancelled before the tag was created: %w", err)
	}

	commit, err := req.Repository.CreateTag(result.TagName, "Release "+result.TagName)
	if err != nil {
		return result, fmt.Errorf("failed to create tag: %w", err)
	}
	result.TagCreated, result.CommitHash, hookCtx.CommitHash = true, commit, commit

	if err := hooks.Run(ctx, req.PostTagHooks, hookCtx); err != nil {
		return result, fmt.Errorf("post-tag hook failed (tag already created): %w", err)
	}

	if !req.NoPush {
		hasRemote, err := req.Repository.HasRemote(req.Remote)
		if err != nil {
			return result, fmt.Errorf("failed to check remote: %w", err)
		}
		if hasRemote {
			if err := req.Repository.PushTag(ctx, result.TagName, req.Remote); err != nil {
				return result, fmt.Errorf("failed to push tag: %w", err)
			}
			result.Pushed = true
		}
	}

	if result.Pushed {
		result.PostPushWarnings = hooks.RunFailOpen(ctx, req.PostPushHooks, hookCtx)
	}
	return result, nil
}

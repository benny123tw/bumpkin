package executor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benny123tw/bumpkin/internal/git"
	"github.com/benny123tw/bumpkin/internal/gittest"
	"github.com/benny123tw/bumpkin/internal/version"
)

func open(t *testing.T, repo *gittest.Repo) *git.Repository {
	t.Helper()
	r, err := git.Open(repo.Dir)
	require.NoError(t, err)
	return r
}

const fail = "fail"

type scenario struct {
	pre, post, push         string // "", "ok" or "fail"
	remote                  string // "", "ok" or "broken"
	dryRun, noPush, noHooks bool
}

type outcome struct {
	Trace      string // What each hook saw: its phase, then whether the tag exists locally and remotely
	TagCreated bool
	Pushed     bool
	Warnings   int
	Err        string
}

// specify is the behaviour that the README documents, written without looking at Execute.
func specify(s scenario) (o outcome) {
	if s.dryRun {
		return o
	}
	if s.noHooks {
		s.pre, s.post, s.push = "", "", ""
	}
	trace := func(phase, result string) {
		if result != "" {
			o.Trace += fmt.Sprintf("%s:%t:%t ", phase, o.TagCreated, o.Pushed)
		}
	}
	trace("pre", s.pre)
	if s.pre == fail {
		o.Err = "pre-tag hook failed"
		return o
	}
	o.TagCreated = true
	trace("post", s.post)
	if s.post == fail {
		o.Err = "post-tag hook failed (tag already created)"
		return o
	}
	if !s.noPush && s.remote == "broken" {
		o.Err = "failed to push tag"
		return o
	}
	o.Pushed = !s.noPush && s.remote == "ok"
	if o.Pushed {
		trace("push", s.push)
		if s.push == fail {
			o.Warnings = 1
		}
	}
	return o
}

// TestEveryScenario runs Execute on every combination and compares it with specify. It
// proves the phase order and the failure rules for these inputs, with real repositories.
func TestEveryScenario(t *testing.T) {
	states := []string{"", "ok", fail}
	for _, remote := range []string{"", "ok", "broken"} {
		for flags := range 8 {
			t.Run(fmt.Sprintf("%s-%d", remote, flags), func(t *testing.T) {
				t.Parallel()
				repo := gittest.New(t, "a", "b")
				repo.Git("tag", "v1.2.3", "HEAD~1")
				remoteTag := "/dev/null/none"
				switch remote {
				case "ok":
					remoteTag = filepath.Join(repo.AddRemote("origin").Dir, "refs/tags/v1.2.4")
				case "broken":
					repo.Git("remote", "add", "origin", "/dev/null/none")
				}
				for i := range 27 {
					s := scenario{
						states[i%3], states[i/3%3], states[i/9], remote,
						flags&1 > 0, flags&2 > 0, flags&4 > 0,
					}
					assert.Equal(t, specify(s), execute(t, repo, remoteTag, s), "%+v", s)
				}
			})
		}
	}
}

func execute(t *testing.T, repo *gittest.Repo, remoteTag string, s scenario) outcome {
	t.Helper()
	localTag, log := filepath.Join(repo.Dir, ".git/refs/tags/v1.2.4"), repo.Dir+".log"
	defer func() {
		for _, file := range []string{localTag, remoteTag, log} {
			_ = os.Remove(file)
		}
	}()
	hook := func(phase, state string) []string {
		if state == "" {
			return nil
		}
		return []string{
			fmt.Sprintf(
				`has() { test -f "$1" && printf ":true" || printf ":false"; }; (printf %s; has %s; has %s; printf " ") >> %s; %t`,
				phase,
				localTag,
				remoteTag,
				log,
				state == "ok",
			),
		}
	}
	result, err := Execute(t.Context(), Request{
		Repository: open(t, repo),
		BumpType:   version.BumpPatch,
		DryRun:     s.dryRun,
		NoPush:     s.noPush,
		NoHooks:    s.noHooks,
		PreTagHooks: hook(
			"pre",
			s.pre,
		),
		PostTagHooks:  hook("post", s.post),
		PostPushHooks: hook("push", s.push),
	})
	require.NotNil(t, result)
	assert.Equal(t, "1.2.3", result.PreviousVersion)
	assert.Equal(t, "1.2.4", result.NewVersion)
	assert.Equal(t, "v1.2.4", result.TagName)
	assert.Equal(t, repo.Git("rev-parse", "HEAD"), result.CommitHash)
	_, statErr := os.Stat(localTag)
	assert.Equal(t, result.TagCreated, statErr == nil)
	_, statErr = os.Stat(remoteTag)
	assert.Equal(t, result.Pushed, statErr == nil)

	trace, _ := os.ReadFile(log)
	o := outcome{string(trace), result.TagCreated, result.Pushed, len(result.PostPushWarnings), ""}
	if err != nil {
		o.Err, _, _ = strings.Cut(err.Error(), ":")
	}
	return o
}

func TestVersions(t *testing.T) {
	repo := gittest.New(t, "a")
	execute := func(req Request) (string, error) {
		req.Repository, req.DryRun = open(t, repo), true
		result, err := Execute(t.Context(), req)
		if err != nil {
			return "", err
		}
		return result.PreviousVersion + " " + result.TagName, nil
	}
	for _, c := range []struct {
		req  Request
		want string
	}{
		{Request{BumpType: version.BumpMinor}, "0.0.0 v0.1.0"},
		{Request{BumpType: version.BumpPrereleaseRC, Prefix: "rel-"}, "0.0.0 rel-0.0.1-rc.0"},
		{Request{BumpType: version.BumpCustom, CustomVersion: "v2"}, "0.0.0 v2.0.0"},
		{Request{BumpType: version.BumpCustom, CustomVersion: "3.0.0-x+y"}, "0.0.0 v3.0.0-x+y"},
	} {
		got, err := execute(c.req)
		require.NoError(t, err)
		assert.Equal(t, c.want, got)
	}
	_, err := execute(Request{BumpType: version.BumpCustom, CustomVersion: "nope"})
	require.ErrorContains(t, err, "invalid custom version")
}

func TestFailuresBeforeTheTag(t *testing.T) {
	_, err := Execute(
		t.Context(),
		Request{Repository: open(t, gittest.New(t)), BumpType: version.BumpPatch},
	)
	require.ErrorContains(t, err, "failed to get HEAD")

	repo := gittest.New(t, "a")
	repo.Git("tag", "v1.0.0")
	_, err = Execute(t.Context(), Request{
		Repository: open(t, repo), BumpType: version.BumpCustom, CustomVersion: "1.0.0",
	})
	require.EqualError(t, err, `failed to create tag: tag "v1.0.0" already exists`)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, hooks := range [][]string{nil, {" "}, {"true"}} {
		_, err = Execute(ctx, Request{
			Repository: open(t, repo), BumpType: version.BumpPatch, PreTagHooks: hooks,
		})
		require.ErrorIs(t, err, context.Canceled)
	}
	assert.Equal(t, "v1.0.0", repo.Git("tag"))
}

// TestHooksGetTheCommit covers hooks that commit. A pre-tag hook gets the commit that would
// be tagged if it did nothing, and the later hooks and the result get the tagged one.
func TestHooksGetTheCommit(t *testing.T) {
	repo := gittest.New(t, "a")
	repo.AddRemote("origin")
	pre := `[ "$BUMPKIN_COMMIT" = "$(git rev-parse HEAD)" ] && git commit -q --allow-empty -m bump`
	later := `[ "$BUMPKIN_COMMIT" = "$(git rev-parse "$TAG^{commit}")" ] && git commit -q --allow-empty -m next`
	for _, repack := range []string{"", " && git repack -adq"} {
		result, err := Execute(t.Context(), Request{
			Repository: open(t, repo), BumpType: version.BumpPatch, HookDir: repo.Dir,
			PreTagHooks:   []string{pre + repack, pre + repack},
			PostTagHooks:  []string{later, later},
			PostPushHooks: []string{later, later},
		})
		require.NoError(t, err)
		assert.Empty(t, result.PostPushWarnings)
		assert.Equal(t, repo.Git("rev-parse", result.TagName+"^{commit}"), result.CommitHash)
		assert.Equal(t, repo.Git("rev-parse", "HEAD~4"), result.CommitHash)
	}
}

// TestReleaseNeedsAPrerelease covers a dry run too, which once promised the existing tag.
func TestReleaseNeedsAPrerelease(t *testing.T) {
	repo := gittest.New(t, "a")
	for _, tag := range []string{"v1.0.0", "v1.1"} {
		repo.Git("tag", tag)
		for _, dryRun := range []bool{true, false} {
			_, err := Execute(t.Context(), Request{
				Repository: open(t, repo), BumpType: version.BumpRelease, DryRun: dryRun,
			})
			require.EqualError(t, err, "there is nothing to release: "+tag+" is not a prerelease")
		}
	}
}

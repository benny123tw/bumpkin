package git

import (
	"context"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benny123tw/bumpkin/internal/gittest"
	"github.com/benny123tw/bumpkin/internal/version"
)

func mustOpen(t *testing.T, dir string) *Repository {
	t.Helper()
	repo, err := Open(dir)
	require.NoError(t, err)
	return repo
}

func hashes(t *testing.T, repo *Repository, tag *Tag) []string {
	t.Helper()
	commits, err := repo.CommitsSince(tag)
	require.NoError(t, err)
	result := []string{}
	for _, c := range commits {
		result = append(result, c.Hash)
	}
	return result
}

// randomRepo returns a repository with a random history and random tags.
func randomRepo(t *testing.T, r *rand.Rand, linear bool) *gittest.Repo {
	t.Helper()
	commits := make([]gittest.Commit, 1+r.IntN(20))
	for i := range commits {
		c := gittest.Commit{Message: fmt.Sprintf("feat: %d\n\nbody", i), Time: r.IntN(10)}
		if i > 0 {
			c.Parents = []int{i - 1}
			if other := r.IntN(i); !linear && other != i-1 {
				c.Parents = append(c.Parents, other)
			}
		}
		commits[i] = c
	}
	repo := gittest.New(t)
	repo.Import(commits)
	head := repo.Git("rev-parse", "HEAD")
	for range r.IntN(8) {
		name := []string{"v", "", "api/v", "nightly-", "vv"}[r.IntN(5)] + []string{
			"0.1.0", "0.2.0", "0.10.0", "1.0.0-rc.1", "1.0.0-rc.10", "1.0.0", "1", "x", "2024.01.01",
		}[r.IntN(9)]
		target := fmt.Sprintf(
			"%s~%d",
			head,
			r.IntN(len(repo.Lines("rev-list", "--first-parent", head))),
		)
		if r.IntN(2) == 0 {
			repo.Git("tag", "-f", name, target)
		} else {
			repo.Git("tag", "-f", "-a", "-m", "release", name, target)
		}
		if r.IntN(3) == 0 {
			repo.Git("pack-refs", "--all")
		}
	}
	return repo
}

// forRandomRepos runs a property on random repositories, reproducible by seed.
func forRandomRepos(t *testing.T, linear bool, property func(*testing.T, *gittest.Repo)) {
	t.Helper()
	for seed := range uint64(15) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // Reproducible test data
			property(t, randomRepo(t, r, linear))
		})
	}
}

// TestLatestTagIsTheHighest also covers tags that are nested, packed or not versions.
func TestLatestTagIsTheHighest(t *testing.T) {
	forRandomRepos(t, true, func(t *testing.T, repo *gittest.Repo) {
		for _, prefix := range []string{"v", ""} {
			var want version.Version
			found := false
			for _, name := range repo.Lines("tag", "--list", prefix+"*") {
				v, err := version.Parse(name)
				if err == nil && (!found || want.LessThan(v)) {
					want, found = v, true
				}
			}
			got, tag, err := mustOpen(t, repo.Dir).LatestVersion(prefix)
			require.NoError(t, err)
			assert.Equal(t, want, got)
			assert.Equal(t, found, tag != nil)
		}
	})
}

func TestCommitsSinceMatchesGitOnLinearHistory(t *testing.T) {
	forRandomRepos(t, true, func(t *testing.T, repo *gittest.Repo) {
		r := mustOpen(t, repo.Dir)
		assert.Equal(t, repo.Lines("rev-list", "HEAD"), hashes(t, r, nil))
		for _, name := range repo.Lines("tag") {
			assert.Equal(
				t,
				repo.Lines("rev-list", name+"..HEAD"),
				hashes(t, r, &Tag{Name: name}),
				name,
			)
		}
	})
}

func TestCommitsSinceNothingIsTheWholeHistory(t *testing.T) {
	forRandomRepos(t, false, func(t *testing.T, repo *gittest.Repo) {
		assert.ElementsMatch(
			t,
			repo.Lines("rev-list", "HEAD"),
			hashes(t, mustOpen(t, repo.Dir), nil),
		)
	})
}

func TestCommitFields(t *testing.T) {
	repo := gittest.New(t, "\n feat: a \n\nbody\n\n")
	commits, err := mustOpen(t, repo.Dir).CommitsSince(nil)
	require.NoError(t, err)
	require.Len(t, commits, 1)
	c := commits[0]
	assert.Equal(t, "feat: a \n\nbody", c.Message)
	assert.Equal(t, "feat: a ", c.Subject)
	assert.Equal(t, "Ann", c.Author)
	assert.Equal(t, repo.Git("log", "-1", "--format=%at"), fmt.Sprint(c.Timestamp.Unix()))
}

// TestEveryViewSeesTheSameRepository covers subdirectories, linked worktrees and the
// worktreeConfig extension, which go-git alone refuses to open (586f7fc, f8a5b71).
func TestEveryViewSeesTheSameRepository(t *testing.T) {
	for _, extension := range []bool{false, true} {
		repo := gittest.New(t, "a", "b")
		if extension {
			repo.Git("config", "core.repositoryFormatVersion", "1")
			repo.Git("config", "extensions.worktreeConfig", "true")
		}
		repo.Git("tag", "v1.2.3", "HEAD~1")
		repo.Write("deep/er/file", "")
		linked := filepath.Join(gittest.TempDir(t), "linked")
		repo.Git("worktree", "add", "-q", linked)

		for dir, root := range map[string]string{
			repo.Dir: repo.Dir, filepath.Join(repo.Dir, "deep", "er"): repo.Dir, linked: linked,
		} {
			r := mustOpen(t, dir)
			assert.Equal(t, root, r.Path)
			tag, err := r.LatestTag("v")
			require.NoError(t, err)
			require.NotNil(t, tag, dir)
			assert.Equal(t, "v1.2.3", tag.Name)
			assert.Equal(t, repo.Lines("rev-list", "v1.2.3..HEAD"), hashes(t, r, tag))
		}
	}
}

func TestOpenOutsideARepository(t *testing.T) {
	for _, dir := range []string{t.TempDir(), "/does/not/exist"} {
		_, err := Open(dir)
		assert.EqualError(t, err, "not a git repository (or any of the parent directories)")
	}
}

func TestEmptyRepository(t *testing.T) {
	r := mustOpen(t, gittest.New(t).Dir)
	tag, err := r.LatestTag("v")
	require.NoError(t, err)
	assert.Nil(t, tag)
	_, err = r.GetHEAD()
	require.ErrorContains(t, err, "failed to get HEAD")
	_, err = r.CommitsSince(nil)
	require.ErrorContains(t, err, "failed to get HEAD")
	require.ErrorContains(t, r.CreateTag("v1.0.0", "x"), "failed to get HEAD")
}

func TestCreateTag(t *testing.T) {
	repo := gittest.New(t, "a", "b")
	r := mustOpen(t, repo.Dir)
	require.NoError(t, r.CreateTag("v1.0.0", "Release v1.0.0"))
	assert.Equal(t, "tag Ann Release v1.0.0",
		repo.Git("tag", "--list", "--format=%(objecttype) %(taggername) %(contents)"))
	head, err := r.GetHEAD()
	require.NoError(t, err)
	assert.Equal(t, head, repo.Git("rev-parse", "v1.0.0^{commit}"))

	repo.Git("commit", "-q", "--allow-empty", "-m", "c")
	require.EqualError(t, r.CreateTag("v1.0.0", "again"), `tag "v1.0.0" already exists`)
	assert.Equal(t, head, repo.Git("rev-parse", "v1.0.0^{commit}"), "an existing tag never moves")
}

// TestPushTagUsesTheUsersGitConfig covers a95eff8 and 86c5996.
func TestPushTagUsesTheUsersGitConfig(t *testing.T) {
	repo := gittest.New(t, "a")
	remote := repo.AddRemote("mirror")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	repo.Git("config", "--global", "url."+remote.Dir+".insteadOf", "https://example.invalid/repo")
	repo.Git("remote", "add", "origin", "https://example.invalid/repo")
	repo.Git("tag", "v1.0.0")
	repo.Git("tag", "v2.0.0")

	require.NoError(t, mustOpen(t, repo.Dir).PushTag(t.Context(), "v1.0.0", "origin"))
	assert.Equal(t, "refs/tags/v1.0.0", remote.Git("for-each-ref", "--format=%(refname)"),
		"only the given tag is pushed")
}

// TestPushTagNeverPrompts covers 1b2975f. Git shows the pre-push hook its environment.
func TestPushTagNeverPrompts(t *testing.T) {
	repo := gittest.New(t, "a")
	repo.AddRemote("origin")
	repo.Git("tag", "v1.0.0")
	repo.Write(".git/hooks/pre-push", "#!/bin/sh\necho \"prompt=$GIT_TERMINAL_PROMPT\"\nexit 1\n")
	assert.ErrorContains(
		t,
		mustOpen(t, repo.Dir).PushTag(t.Context(), "v1.0.0", "origin"),
		"prompt=0",
	)
}

func TestPushTagFailures(t *testing.T) {
	repo := gittest.New(t, "a")
	repo.AddRemote("origin")
	repo.Git("tag", "v1.0.0")
	r := mustOpen(t, repo.Dir)
	require.Error(t, r.PushTag(t.Context(), "v9.9.9", "origin"), "no such tag")
	require.Error(t, r.PushTag(t.Context(), "v1.0.0", "nowhere"), "no such remote")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, r.PushTag(cancelled, "v1.0.0", "origin"), context.Canceled)
}

func TestHasRemote(t *testing.T) {
	repo := gittest.New(t, "a")
	repo.AddRemote("up")
	for name, want := range map[string]bool{"up": true, "origin": false} {
		got, err := mustOpen(t, repo.Dir).HasRemote(name)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

// The tests below document invariants that do not hold. Each passes while the bug exists.

func TestCounterexample_CommitsMergedAfterTheTagAreMissed(t *testing.T) {
	repo := gittest.New(t)
	repo.Import([]gittest.Commit{
		{Message: "init", Time: 1},
		{Message: "feat!: on a branch", Time: 2, Parents: []int{0}},
		{Message: "fix: released", Time: 3, Parents: []int{0}, Tag: "v1.0.0"},
		{Message: "Merge branch", Time: 4, Parents: []int{2, 1}},
	})
	assert.Len(t, repo.Lines("rev-list", "v1.0.0..HEAD"), 2)
	assert.Equal(
		t,
		repo.Lines("rev-parse", "HEAD"),
		hashes(t, mustOpen(t, repo.Dir), &Tag{Name: "v1.0.0"}),
		"the breaking change is left out, so --conventional recommends a patch",
	)
}

func TestCounterexample_TagOutsideTheHistoryReturnsEverything(t *testing.T) {
	repo := gittest.New(t)
	repo.Import([]gittest.Commit{
		{Message: "feat: released", Time: 1},
		{Message: "hotfix", Time: 2, Parents: []int{0}, Tag: "v1.0.1"},
		{Message: "fix: next", Time: 3, Parents: []int{0}},
	})
	assert.Len(t, repo.Lines("rev-list", "v1.0.1..HEAD"), 1)
	assert.Len(t, hashes(t, mustOpen(t, repo.Dir), &Tag{Name: "v1.0.1"}), 2)
}

func TestCounterexample_TagOfATagReturnsEverything(t *testing.T) {
	repo := gittest.New(t, "a", "b")
	repo.Git("tag", "-a", "-m", "x", "inner", "HEAD~1")
	repo.Git("tag", "-a", "-m", "x", "v1.0.0", "inner")
	assert.Len(t, repo.Lines("rev-list", "v1.0.0..HEAD"), 1)
	assert.Len(t, hashes(t, mustOpen(t, repo.Dir), &Tag{Name: "v1.0.0"}), 2)
}

func TestCounterexample_OnlyThePrefixVWorks(t *testing.T) {
	repo := gittest.New(t, "a")
	for _, prefix := range []string{"ver", "release-", "api/v"} {
		repo.Git("tag", prefix+"1.2.3")
		tag, err := mustOpen(t, repo.Dir).LatestTag(prefix)
		require.NoError(t, err)
		assert.Nil(t, tag, prefix)
	}
}

func TestCounterexample_CancelledPushWaitsForGitsChildren(t *testing.T) {
	t.Parallel()
	repo := gittest.New(t, "a")
	repo.AddRemote("origin")
	repo.Git("tag", "v1.0.0")
	repo.Write(".git/hooks/pre-push", "#!/bin/sh\nsleep 1\n")
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := mustOpen(t, repo.Dir).PushTag(ctx, "v1.0.0", "origin")
	require.Error(t, err)
	assert.Greater(t, time.Since(start), 900*time.Millisecond)
	assert.False(t, slices.Contains(strings.Fields(err.Error()), "deadline"))
}

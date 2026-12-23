package git

import (
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

// TestAnyPrefixWorks tags random versions with several prefixes, of which some start with
// others, and checks that each prefix has its own latest version.
func TestAnyPrefixWorks(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Reproducible test data
	prefixes := []string{"v", "ver", "version-", "release-", "release-v", "api/", "api/v", "1x"}
	for range 4 {
		repo := gittest.New(t, "a")
		want := map[string]version.Version{}
		for range 10 {
			prefix := prefixes[r.IntN(len(prefixes))]
			v := version.Version{Major: r.Uint64N(20), Minor: r.Uint64N(20), Patch: r.Uint64N(20)}
			repo.Git("tag", "-f", prefix+v.String())
			if want[prefix].LessThan(v) {
				want[prefix] = v
			}
		}
		for _, prefix := range prefixes {
			got, tag, err := mustOpen(t, repo.Dir).LatestVersion(prefix)
			require.NoError(t, err)
			assert.Equal(t, want[prefix], got, prefix)
			if tag != nil {
				assert.Equal(t, prefix+got.String(), tag.Name)
			}
		}
	}
}

// TestPrefixSelectsAReleaseLine checks prefixes that include a part of the version.
func TestPrefixSelectsAReleaseLine(t *testing.T) {
	repo := gittest.New(t, "a")
	for _, tag := range []string{"v1.2.3", "v1.9.0", "v2.0.0", "1.4.0", "3.0.0"} {
		repo.Git("tag", tag)
	}
	for prefix, want := range map[string]string{
		"v": "v2.0.0", "v1": "v1.9.0", "v1.": "v1.9.0", "v1.2": "v1.2.3", "v1.2.3": "v1.2.3",
		"v2": "v2.0.0", "1": "1.4.0", "": "3.0.0",
	} {
		tag, err := mustOpen(t, repo.Dir).LatestTag(prefix)
		require.NoError(t, err)
		require.NotNil(t, tag, prefix)
		assert.Equal(t, want, tag.Name, prefix)
	}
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

// ancestors returns a commit and all that it contains.
func ancestors(commits []gittest.Commit, i int) map[int]bool {
	all := map[int]bool{i: true}
	for _, parent := range commits[i].Parents {
		maps.Copy(all, ancestors(commits, parent))
	}
	return all
}

// TestCommitsSinceAnyTag tags every commit of random histories, in and outside of HEAD, and
// compares the result with the definition: what HEAD contains and the tag does not.
// Histories take from a day to two months, and clocks are up to a year off.
func TestCommitsSinceAnyTag(t *testing.T) {
	const day = 24 * 60 * 60
	for seed := range uint64(40) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // Reproducible test data
			step, skew := []int{0, day / 10, 2 * day}[r.IntN(3)], []int{1, day, 365 * day}[r.IntN(3)]
			commits := make([]gittest.Commit, 2+r.IntN(30))
			for i := range commits {
				c := gittest.Commit{
					Message: fmt.Sprint(i),
					Time:    i*step - r.IntN(skew),
					Tag:     fmt.Sprint("t", i),
				}
				if i > 0 && r.IntN(20) > 0 { // Else another root
					c.Parents = []int{max(i-1-r.IntN(4), 0)}
					if other := r.IntN(i); r.IntN(3) == 0 && other != c.Parents[0] {
						c.Parents = append(c.Parents, other)
					}
				}
				commits[i] = c
			}
			repo := gittest.New(t)
			repo.Import(commits)
			args := []string{"rev-parse"}
			for _, c := range commits {
				args = append(args, c.Tag)
			}
			hash := repo.Lines(args...)

			opened, head := mustOpen(t, repo.Dir), len(commits)-1
			for i, c := range commits {
				want, released := []string{}, ancestors(commits, i)
				for _, j := range slices.Backward(slices.Sorted(maps.Keys(ancestors(commits, head)))) {
					if !released[j] {
						want = append(want, hash[j])
					}
				}
				got := hashes(t, opened, &Tag{Name: c.Tag})
				if step > skew {
					assert.Equal(t, want, got, "newest first")
				} else {
					assert.ElementsMatch(t, want, got)
				}
			}
		})
	}
}

// TestCommitsSinceBehindAWrongClock merges a branch that forked long before the tag, with one
// commit in between that claims to be older than all others.
func TestCommitsSinceBehindAWrongClock(t *testing.T) {
	const released = slack + 500
	commits := make([]gittest.Commit, released)
	for i := range commits {
		commits[i] = gittest.Commit{Message: fmt.Sprint(i), Time: i + 1}
		if i > 0 {
			commits[i].Parents = []int{i - 1}
		}
	}
	commits[released-100].Time = 0
	commits[released-1].Tag = "v1.0.0"
	commits = append(
		commits,
		gittest.Commit{Message: "side", Time: released + 1, Parents: []int{5}},
		gittest.Commit{
			Message: "merge",
			Time:    released + 2,
			Parents: []int{released - 1, released},
		},
	)
	repo := gittest.New(t)
	repo.Import(commits)
	assert.Equal(t, repo.Lines("rev-parse", "HEAD", "HEAD^2"),
		hashes(t, mustOpen(t, repo.Dir), &Tag{Name: "v1.0.0"}))
}

// TestManyPackfiles checks that a history in more packfiles than a process may open can be
// read. The limit needs a process of its own.
func TestManyPackfiles(t *testing.T) {
	const packs, limit = 60, "50"
	if os.Getenv("MANY_PACKFILES") != "" {
		assert.Len(t, hashes(t, mustOpen(t, "."), nil), packs)
		return
	}
	repo := gittest.New(t)
	repo.Git("config", "maintenance.auto", "false") // It would combine the packfiles
	repo.Git("config", "gc.auto", "0")
	for i := range packs {
		repo.Git("commit", "-q", "--allow-empty", "-m", fmt.Sprint(i))
		repo.Git("repack", "-q", "-d")
	}
	//nolint:gosec // The test starts itself
	cmd := exec.CommandContext(t.Context(), "sh", "-c",
		"ulimit -n "+limit+` && exec "$0" -test.run='^TestManyPackfiles$'`, os.Args[0])
	cmd.Dir, cmd.Env = repo.Dir, append(os.Environ(), "MANY_PACKFILES=1")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

// TestCommitsSinceUnusualTags covers a tag of a tag, and one that is not of a commit.
func TestCommitsSinceUnusualTags(t *testing.T) {
	repo := gittest.New(t, "a", "b")
	repo.Git("tag", "-a", "-m", "x", "inner", "HEAD~1")
	repo.Git("tag", "-a", "-m", "x", "nested", "inner")
	repo.Git("tag", "tree", "HEAD^{tree}")
	r := mustOpen(t, repo.Dir)
	assert.Equal(t, repo.Lines("rev-parse", "HEAD"), hashes(t, r, &Tag{Name: "nested"}))
	assert.Equal(t, repo.Lines("rev-list", "HEAD"), hashes(t, r, &Tag{Name: "tree"}))
}

// TestCommitsSinceInAShallowClone checks that missing history is no error, since CI often
// clones only the last commits.
func TestCommitsSinceInAShallowClone(t *testing.T) {
	origin := gittest.New(t, "a", "b", "c", "d", "e")
	origin.Git("tag", "v1.0.0", "HEAD~2")
	for depth := 1; depth <= 5; depth++ {
		dir := filepath.Join(gittest.TempDir(t), "clone")
		origin.Git("clone", "-q", "--depth", fmt.Sprint(depth), "file://"+origin.Dir, dir)
		r := mustOpen(t, dir)
		assert.Equal(
			t,
			origin.Lines("rev-list", "-n", fmt.Sprint(depth), "HEAD"),
			hashes(t, r, nil),
		)
		tag, err := r.LatestTag("v")
		require.NoError(t, err)
		require.Equal(t, depth > 2, tag != nil)
		if tag != nil {
			assert.Equal(t, origin.Lines("rev-list", "v1.0.0..HEAD"), hashes(t, r, tag))
		}
	}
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
	_, err = r.CreateTag("v1.0.0", "x")
	require.ErrorContains(t, err, "failed to get HEAD")
}

func TestCreateTag(t *testing.T) {
	repo := gittest.New(t, "a", "b")
	r := mustOpen(t, repo.Dir)
	commit, err := r.CreateTag("v1.0.0", "Release v1.0.0")
	require.NoError(t, err)
	assert.Equal(t, repo.Git("rev-parse", "v1.0.0^{commit}"), commit)
	assert.Equal(t, "tag Ann Release v1.0.0",
		repo.Git("tag", "--list", "--format=%(objecttype) %(taggername) %(contents)"))
	head, err := r.GetHEAD()
	require.NoError(t, err)
	assert.Equal(t, head, repo.Git("rev-parse", "v1.0.0^{commit}"))

	repo.Git("commit", "-q", "--allow-empty", "-m", "c")
	_, err = r.CreateTag("v1.0.0", "again")
	require.EqualError(t, err, `tag "v1.0.0" already exists`)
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

// TestPushSucceedsWithBackgroundProcess checks that a push counts as done when git is, even
// if it left a process behind that keeps the output open.
func TestPushSucceedsWithBackgroundProcess(t *testing.T) {
	t.Parallel()
	repo := gittest.New(t, "a")
	remote := repo.AddRemote("origin")
	repo.Git("tag", "v1.0.0")
	repo.Write(".git/hooks/pre-push", "#!/bin/sh\nsleep 20 &\n")
	start := time.Now()
	require.NoError(t, mustOpen(t, repo.Dir).PushTag(t.Context(), "v1.0.0", "origin"))
	assert.Less(t, time.Since(start), 10*time.Second)
	assert.Equal(t, "v1.0.0", remote.Git("tag"))
}

// TestCancelledPushEnds checks that children of git which go on, like a hook or ssh, do not
// hold up the cancellation.
func TestCancelledPushEnds(t *testing.T) {
	t.Parallel()
	repo := gittest.New(t, "a")
	repo.AddRemote("origin")
	repo.Git("tag", "v1.0.0")
	repo.Write(".git/hooks/pre-push", "#!/bin/sh\nexec sleep 20\n")
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := mustOpen(t, repo.Dir).PushTag(ctx, "v1.0.0", "origin")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 10*time.Second)
}

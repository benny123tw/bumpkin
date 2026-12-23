package config

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
}

// TestLoadKeepsEveryString writes random configurations as JSON, which is also YAML.
func TestLoadKeepsEveryString(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Reproducible test data
	alphabet := []rune("ab1 -:#'\"{}[]$&|>%@`\\\n\t~日")
	str := func() string {
		s := make([]rune, r.IntN(12))
		for i := range s {
			s[i] = alphabet[r.IntN(len(alphabet))]
		}
		return string(s)
	}
	list := func() (l []string) {
		for range r.IntN(4) {
			l = append(l, str())
		}
		return l
	}
	dir := t.TempDir()
	for range 2000 {
		cfg := Config{Prefix: str(), Remote: str(), Hooks: Hooks{list(), list(), list()}}
		data, err := json.Marshal(map[string]any{
			"prefix": cfg.Prefix, "remote": cfg.Remote, "hooks": map[string]any{
				"pre-tag":   cfg.Hooks.PreTag,
				"post-tag":  cfg.Hooks.PostTag,
				"post-push": cfg.Hooks.PostPush,
			},
		})
		require.NoError(t, err)
		write(t, dir, ".bumpkin.yaml", string(data))
		got, err := Load(dir)
		require.NoError(t, err)

		cfg.Prefix, cfg.Remote = cmp.Or(cfg.Prefix, "v"), cmp.Or(cfg.Remote, "origin")
		assert.Equal(t, cfg.Prefix, got.Prefix)
		assert.Equal(t, cfg.Remote, got.Remote)
		for i, want := range [][]string{cfg.Hooks.PreTag, cfg.Hooks.PostTag, cfg.Hooks.PostPush} {
			hooks := [][]string{got.Hooks.PreTag, got.Hooks.PostTag, got.Hooks.PostPush}[i]
			assert.Equal(t, append([]string{}, want...), append([]string{}, hooks...), "%s", data)
		}
	}
}

// TestFileChoice covers df99a33: both extensions work, and .yaml wins.
func TestFileChoice(t *testing.T) {
	contents := map[string]string{"valid": "prefix: ", "broken": "prefix: [", "empty": "# "}
	const absent = "absent"
	states := []string{absent, "valid", "broken", "empty"}
	for _, yamlState := range states {
		for _, ymlState := range states {
			dir := t.TempDir()
			used, name := absent, ""
			for file, state := range map[string]string{".bumpkin.yaml": yamlState, ".bumpkin.yml": ymlState} {
				if state == absent {
					continue
				}
				write(t, dir, file, contents[state]+file)
				if used == absent || file == ".bumpkin.yaml" {
					used, name = state, file
				}
			}
			cfg, err := Load(dir)
			if used == "broken" {
				require.ErrorContains(t, err, "failed to parse config file")
				continue
			}
			require.NoError(t, err)
			want := Default()
			if used != absent {
				want.Dir = dir
			}
			if used == "valid" {
				want.Prefix = name
			}
			assert.Equal(t, want, cfg, "%s %s", yamlState, ymlState)
		}
	}
}

func TestLoadFile(t *testing.T) {
	dir := t.TempDir()
	write(
		t,
		dir,
		"x.yaml",
		"prefix: rel-\nhooks:\n  pre-tag: [a]\n  post-tag: [b, c]\n  post-push: [d]\n",
	)
	cfg, err := LoadFile(filepath.Join(dir, "x.yaml"))
	require.NoError(t, err)
	assert.Equal(
		t,
		&Config{
			Prefix: "rel-", Remote: "origin",
			Hooks: Hooks{[]string{"a"}, []string{"b", "c"}, []string{"d"}},
		},
		cfg,
	)

	_, err = LoadFile(dir)
	require.ErrorContains(t, err, "failed to read config file")
}

// TestNearestFileWins puts config files in every set of the directories from the parent of
// the repository down to the working directory. It never looks outside of the repository.
func TestNearestFileWins(t *testing.T) {
	for _, gitEntry := range []string{"directory", "file"} { // A linked worktree has a file
		for set := range 1 << 4 {
			outside := t.TempDir()
			dirs := []string{outside}
			for _, name := range []string{"repo", "a", "b"} {
				dirs = append(dirs, filepath.Join(dirs[len(dirs)-1], name))
			}
			require.NoError(t, os.MkdirAll(dirs[3], 0o750))
			if gitEntry == "file" {
				write(t, dirs[1], ".git", "gitdir: elsewhere")
			} else {
				require.NoError(t, os.Mkdir(filepath.Join(dirs[1], ".git"), 0o750))
			}
			want := Default()
			for i, dir := range dirs {
				if set>>i&1 == 0 {
					continue
				}
				prefix := fmt.Sprint("prefix", i)
				write(t, dir, FileNames[i%2], "prefix: "+prefix)
				if i > 0 {
					want.Prefix, want.Dir = prefix, dir
				}
			}
			got, err := Load(dirs[3])
			require.NoError(t, err)
			assert.Equal(t, want, got, "%04b", set)
		}
	}
}

func TestCounterexample_MissingFileIsNotAnError(t *testing.T) {
	cfg, err := LoadFile(filepath.Join(t.TempDir(), "typo.yaml"))
	require.NoError(t, err)
	assert.Equal(t, Default(), cfg)
}

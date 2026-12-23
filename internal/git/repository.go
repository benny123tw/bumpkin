package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/go-git/go-billy/v5/osfs"
	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/go-git/go-git/v5/storage/filesystem/dotgit"
)

// Repository wraps a git repository.
type Repository struct {
	Path    string // Worktree root
	repo    *gogit.Repository
	storage *filesystem.Storage
}

// ErrNotRepository is the error of Open if there is no repository, not even a broken one.
var ErrNotRepository = errors.New("not a git repository (or any of the parent directories)")

// Open opens the git repository that contains path, searching parent directories.
func Open(path string) (*Repository, error) {
	r, err := open(path)
	if errors.Is(err, gogit.ErrRepositoryNotExists) {
		return nil, ErrNotRepository
	}
	if err != nil {
		return nil, fmt.Errorf("failed to open repository: %w", err)
	}
	return r, nil
}

func open(path string) (*Repository, error) {
	root, gitDir, err := findGitDir(path)
	if err != nil {
		return nil, err
	}

	// A linked worktree keeps refs and objects in the main repository.
	dir := osfs.New(gitDir)
	common, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	repoFS := dotgit.NewRepositoryFilesystem(dir, nil)
	if target := strings.TrimSpace(string(common)); target != "" {
		repoFS = dotgit.NewRepositoryFilesystem(dir, osfs.New(resolvePath(gitDir, target)))
	}

	// Without an open packfile go-git reopens it for every object it reads.
	storage := filesystem.NewStorageWithOptions(
		repoFS, cache.NewObjectLRUDefault(), filesystem.Options{MaxOpenDescriptors: 32},
	)
	worktree := osfs.New(root)
	repo, err := gogit.Open(tolerantStorage{storage}, worktree)
	if err != nil {
		return nil, err
	}
	return &Repository{Path: worktree.Root(), repo: repo, storage: storage}, nil
}

// tolerantStorage hides the worktreeConfig extension, which go-git refuses to open. The
// extension only adds a per-worktree config file, so refs and objects are unaffected.
type tolerantStorage struct{ *filesystem.Storage }

func (s tolerantStorage) Config() (*config.Config, error) {
	cfg, err := s.Storage.Config()
	if err == nil && cfg.Raw != nil && cfg.Raw.HasSection("extensions") {
		cfg.Raw.Section("extensions").RemoveOption("worktreeConfig")
	}
	return cfg, err
}

// CheckTrusted returns an error if git refuses to work in dir, above all because the
// repository belongs to another user.
func CheckTrusted(ctx context.Context, dir string) error {
	cmd := exec.CommandContext(ctx, "git", "rev-parse")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git does not trust %s: %w: %s", dir, err, bytes.TrimSpace(out))
	}
	return nil
}

// findGitDir walks up from path to the worktree root and returns it with its git directory.
func findGitDir(path string) (root, gitDir string, err error) {
	root, err = filepath.Abs(path)
	if err != nil {
		return "", "", err
	}
	for {
		gitDir = filepath.Join(root, gogit.GitDirName)
		info, err := os.Stat(gitDir)
		if err == nil && info.IsDir() {
			return root, gitDir, nil
		}
		if err == nil {
			gitDir, err = readGitFile(gitDir)
			return root, gitDir, err
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", "", err
		}
		parent := filepath.Dir(root)
		if parent == root {
			return "", "", gogit.ErrRepositoryNotExists
		}
		root = parent
	}
}

// readGitFile returns the git directory that a .git file (linked worktree or submodule) points to.
func readGitFile(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(content), "\n")
	target, ok := strings.CutPrefix(line, "gitdir: ")
	if !ok {
		return "", errors.New(".git file has no gitdir prefix")
	}
	return resolvePath(filepath.Dir(path), strings.TrimSpace(target)), nil
}

func resolvePath(base, target string) string {
	if filepath.IsAbs(target) {
		return target
	}
	return filepath.Join(base, target)
}

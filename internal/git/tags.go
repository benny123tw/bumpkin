package git

import (
	"errors"
	"fmt"
	"strings"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/benny123tw/bumpkin/internal/version"
)

// Tag is a tag whose name is a prefix and a semantic version.
type Tag struct {
	Name    string
	Version version.Version
}

// LatestTag returns the tag with the highest version among those starting with
// prefix, or nil if there is none. It reads tag names only, never tag objects.
func (r *Repository) LatestTag(prefix string) (*Tag, error) {
	refs, err := r.repo.Tags()
	if err != nil {
		return nil, fmt.Errorf("failed to list tags: %w", err)
	}

	var latest *Tag
	err = refs.ForEach(func(ref *plumbing.Reference) error {
		name := ref.Name().Short()
		number, ok := strings.CutPrefix(name, prefix)
		if !ok {
			return nil
		}
		// The prefix may be a part of the version, like v1. Otherwise the version follows it,
		// but release-v1.2.3 has the prefix release-v and not release-.
		v, err := version.Parse(name)
		if err != nil && !strings.HasPrefix(number, "v") {
			v, err = version.Parse(number)
		}
		if err == nil && (latest == nil || latest.Version.LessThan(v)) {
			latest = &Tag{Name: name, Version: v}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to iterate tags: %w", err)
	}
	return latest, nil
}

// LatestVersion returns the version of the latest tag and the tag itself, or 0.0.0
// and nil if there is no such tag.
func (r *Repository) LatestVersion(prefix string) (version.Version, *Tag, error) {
	tag, err := r.LatestTag(prefix)
	if err != nil || tag == nil {
		return version.Version{}, nil, err
	}
	return tag.Version, tag, nil
}

// CreateTag creates an annotated tag at HEAD, with HEAD's author as the tagger. It returns
// the hash of the tagged commit.
func (r *Repository) CreateTag(name, message string) (string, error) {
	head, err := r.repo.Head()
	if err != nil {
		return "", fmt.Errorf("failed to get HEAD: %w", err)
	}
	commit, err := r.repo.CommitObject(head.Hash())
	if err != nil {
		return "", fmt.Errorf("failed to get commit: %w", err)
	}

	_, err = r.repo.CreateTag(name, commit.Hash, &gogit.CreateTagOptions{
		Tagger: &object.Signature{
			Name:  commit.Author.Name,
			Email: commit.Author.Email,
			When:  time.Now(),
		},
		Message: message,
	})
	if errors.Is(err, gogit.ErrTagExists) {
		return "", fmt.Errorf("tag %q already exists", name)
	}
	if err != nil {
		return "", fmt.Errorf("failed to create tag: %w", err)
	}
	return commit.Hash.String(), nil
}

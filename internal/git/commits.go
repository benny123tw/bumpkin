package git

import (
	"fmt"
	"strings"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
)

// Commit is a git commit.
type Commit struct {
	Hash      string
	Message   string // Full message, trimmed
	Subject   string // First line of Message
	Author    string
	Timestamp time.Time
}

// CommitsSince returns the commits from HEAD back to tag, newest first, or the
// whole history when tag is nil.
func (r *Repository) CommitsSince(tag *Tag) ([]*Commit, error) {
	defer r.storage.Close()

	var stop plumbing.Hash
	if tag != nil {
		ref, err := r.repo.Tag(tag.Name)
		if err != nil {
			return nil, fmt.Errorf("tag %q not found: %w", tag.Name, err)
		}
		stop = ref.Hash()
		if annotated, err := r.repo.TagObject(stop); err == nil {
			stop = annotated.Target
		}
	}

	head, err := r.repo.Head()
	if err != nil {
		return nil, fmt.Errorf("failed to get HEAD: %w", err)
	}
	history, err := r.repo.Log(&gogit.LogOptions{
		From:  head.Hash(),
		Order: gogit.LogOrderCommitterTime,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get commit log: %w", err)
	}

	var commits []*Commit
	err = history.ForEach(func(c *object.Commit) error {
		if c.Hash == stop {
			return storer.ErrStop
		}
		message := strings.TrimSpace(c.Message)
		subject, _, _ := strings.Cut(message, "\n")
		commits = append(commits, &Commit{
			Hash:      c.Hash.String(),
			Message:   message,
			Subject:   subject,
			Author:    c.Author.Name,
			Timestamp: c.Author.When,
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to iterate commits: %w", err)
	}
	return commits, nil
}

// GetHEAD returns the commit hash of HEAD.
func (r *Repository) GetHEAD() (string, error) {
	head, err := r.repo.Head()
	if err != nil {
		return "", fmt.Errorf("failed to get HEAD: %w", err)
	}
	return head.Hash().String(), nil
}

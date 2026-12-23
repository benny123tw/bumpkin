package git

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// Commit is a git commit.
type Commit struct {
	Hash      string
	Message   string // Full message, trimmed
	Subject   string // First line of Message
	Author    string
	Timestamp time.Time
}

// slack is how many released commits to read beyond the oldest commit that is not, since
// clocks differ and a commit can be older than its parent. Git itself reads 5.
const slack = 1000

// CommitsSince returns the commits that HEAD contains and tag does not, newest first, or
// the whole history when tag is nil. It is what "git log tag..HEAD" shows.
func (r *Repository) CommitsSince(tag *Tag) ([]*Commit, error) {
	defer r.storage.Close()

	head, err := r.repo.Head()
	if err != nil {
		return nil, fmt.Errorf("failed to get HEAD: %w", err)
	}
	w := walk{repo: r.repo, seen: map[plumbing.Hash]bool{}, released: map[plumbing.Hash]bool{}}
	if w.shallow, err = r.storage.Shallow(); err != nil {
		return nil, fmt.Errorf("failed to read shallow commits: %w", err)
	}
	if tag != nil {
		ref, err := r.repo.Tag(tag.Name)
		if err != nil {
			return nil, fmt.Errorf("tag %q not found: %w", tag.Name, err)
		}
		// A tag may also point to a file or a directory, which contains no commits.
		err = w.add(r.peel(ref.Hash()), true)
		if err != nil && !errors.Is(err, plumbing.ErrObjectNotFound) {
			return nil, fmt.Errorf("failed to read tag %q: %w", tag.Name, err)
		}
	}
	if err := w.add(head.Hash(), false); err != nil {
		return nil, fmt.Errorf("failed to read HEAD: %w", err)
	}
	history, err := w.run()
	if err != nil {
		return nil, fmt.Errorf("failed to iterate commits: %w", err)
	}

	commits := make([]*Commit, len(history))
	for i, c := range history {
		message := strings.TrimSpace(c.Message)
		subject, _, _ := strings.Cut(message, "\n")
		commits[i] = &Commit{
			Hash:      c.Hash.String(),
			Message:   message,
			Subject:   subject,
			Author:    c.Author.Name,
			Timestamp: c.Author.When,
		}
	}
	return commits, nil
}

// peel returns what a tag points to, through any annotated tags in between.
func (r *Repository) peel(hash plumbing.Hash) plumbing.Hash {
	for {
		tag, err := r.repo.TagObject(hash)
		if err != nil {
			return hash
		}
		hash = tag.Target
	}
}

// walk goes back through the history from HEAD and from the tag at once, newest first, and
// marks what it reaches from the tag as released.
type walk struct {
	repo     *gogit.Repository
	shallow  []plumbing.Hash  // Commits whose parents a shallow clone lacks
	queue    []*object.Commit // Oldest first
	seen     map[plumbing.Hash]bool
	released map[plumbing.Hash]bool
}

// add queues a commit, unless that would tell nothing new about it.
func (w *walk) add(hash plumbing.Hash, released bool) error {
	if w.released[hash] || (w.seen[hash] && !released) {
		return nil
	}
	commit, err := w.repo.CommitObject(hash)
	if err != nil {
		return err
	}
	w.seen[hash], w.released[hash] = true, released
	i, _ := slices.BinarySearchFunc(w.queue, commit, func(a, b *object.Commit) int {
		return a.Committer.When.Compare(b.Committer.When)
	})
	w.queue = slices.Insert(w.queue, i, commit)
	return nil
}

// run returns the commits that are not released.
func (w *walk) run() ([]*object.Commit, error) {
	unreleased := func(c *object.Commit) bool { return !w.released[c.Hash] }
	var found []*object.Commit
	var oldest time.Time // In found
	var extra int
	for len(w.queue) > 0 {
		last := len(w.queue) - 1
		commit := w.queue[last]
		w.queue = w.queue[:last]

		if unreleased(commit) {
			found = append(found, commit)
			if len(found) == 1 || commit.Committer.When.Before(oldest) {
				oldest = commit.Committer.When
			}
		} else if !slices.ContainsFunc(w.queue, unreleased) &&
			(len(found) == 0 || commit.Committer.When.Before(oldest)) {
			if extra++; len(found) == 0 || extra > slack {
				break // What is left contains nothing in found
			}
		}
		if slices.Contains(w.shallow, commit.Hash) {
			continue
		}
		for _, parent := range commit.ParentHashes {
			if err := w.add(parent, w.released[commit.Hash]); err != nil {
				return nil, err
			}
		}
	}
	return slices.DeleteFunc(found, func(c *object.Commit) bool { return !unreleased(c) }), nil
}

// GetHEAD returns the commit hash of HEAD.
func (r *Repository) GetHEAD() (string, error) {
	head, err := r.repo.Head()
	if err != nil {
		return "", fmt.Errorf("failed to get HEAD: %w", err)
	}
	return head.Hash().String(), nil
}

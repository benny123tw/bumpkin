// Package conventional recommends a version bump from Conventional Commits messages.
package conventional

import (
	"regexp"
	"slices"
	"strings"

	"github.com/benny123tw/bumpkin/internal/version"
)

var (
	knownTypes = []string{
		"feat", "fix", "docs", "style", "refactor", "perf",
		"test", "build", "ci", "chore", "revert",
	}

	// Groups: 1=type, 2=! (optional)
	headerPattern         = regexp.MustCompile(`^([a-zA-Z]+)(?:\([^)]+\))?(!)?\s*:\s*.+$`)
	breakingFooterPattern = regexp.MustCompile(`(?m)^BREAKING[ -]CHANGE\s*:\s*`)
)

// RecommendBump returns the bump that the commit messages call for: major for a
// breaking change, minor for feat or perf, and patch otherwise.
func RecommendBump(messages []string) version.BumpType {
	bump := version.BumpPatch
	for _, message := range messages {
		commitType, breaking := parse(message)
		if breaking {
			return version.BumpMajor
		}
		if commitType == "feat" || commitType == "perf" {
			bump = version.BumpMinor
		}
	}
	return bump
}

// parse returns the lowercase commit type, or "" if it is not a known type, and
// whether the commit is a breaking change.
func parse(message string) (commitType string, breaking bool) {
	header, body, _ := strings.Cut(message, "\n")
	if match := headerPattern.FindStringSubmatch(strings.TrimSpace(header)); match != nil {
		if t := strings.ToLower(match[1]); slices.Contains(knownTypes, t) {
			commitType, breaking = t, match[2] == "!"
		}
	}
	return commitType, breaking || breakingFooterPattern.MatchString(strings.TrimSpace(body))
}

package conventional

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/benny123tw/bumpkin/internal/version"
)

// TestEveryHeader builds every combination of type, scope, "!" and footer.
func TestEveryHeader(t *testing.T) {
	types := map[string]version.BumpType{"wat": version.BumpPatch, "feature": version.BumpPatch}
	for _, name := range knownTypes {
		types[name] = version.BumpPatch
	}
	types["feat"], types["perf"] = version.BumpMinor, version.BumpMinor
	footers := map[string]bool{
		"":                                     false,
		"\n\nbody":                             false,
		"\n\nno BREAKING CHANGE: here":         false,
		"\n\nBREAKING CHANGES: x":              false,
		"\n\nBREAKING CHANGE: x":               true,
		"\n\nBREAKING-CHANGE: x":               true,
		"\n\nbody\n\nBREAKING CHANGE: x\nmore": true,
	}
	for name, bump := range types {
		for _, header := range []string{name, strings.ToUpper(name)} {
			for _, scope := range []string{"", "(api)", "(a b/c)"} {
				for _, bang := range []string{"", "!"} {
					for footer, breaking := range footers {
						message := header + scope + bang + ": text" + footer
						known := name != "wat" && name != "feature"
						want := bump
						if breaking || bang == "!" && known {
							want = version.BumpMajor
						}
						assert.Equal(t, want, RecommendBump([]string{message}), "%q", message)
					}
				}
			}
		}
	}
}

func TestNotConventional(t *testing.T) {
	for _, message := range []string{
		"", "text", "Merge branch 'main'", "feat", "feat:", "feat: ", "feat add", "feat (a): x", "feat()!: x", "!: x", "feat-x: y",
	} {
		assert.Equal(t, version.BumpPatch, RecommendBump([]string{message}), "%q", message)
	}
}

// TestRecommendationIsTheLargest also shows that the order of commits is irrelevant.
func TestRecommendationIsTheLargest(t *testing.T) {
	assert.Equal(t, version.BumpPatch, RecommendBump(nil))
	pool := []string{
		"fix: a",
		"feat: b",
		"perf(x): c",
		"docs: d",
		"text",
		"fix!: e",
		"chore: f\n\nBREAKING CHANGE: g",
	}
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Reproducible test data
	for range 5000 {
		messages := make([]string, 1+r.IntN(4))
		want := version.BumpPatch
		for i := range messages {
			messages[i] = pool[r.IntN(len(pool))]
			want = max(want, RecommendBump(messages[i:i+1]))
		}
		assert.Equal(t, want, RecommendBump(messages), "%q", messages)
	}
}

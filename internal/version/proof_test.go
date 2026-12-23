package version

import (
	_ "embed"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

//go:embed bump.smt2
var proofs string

func z3(t *testing.T, script string) string {
	t.Helper()
	path, err := exec.LookPath("z3")
	if err != nil {
		t.Skip("z3 is not installed")
	}
	cmd := exec.CommandContext(t.Context(), path, "-in", "-T:60")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	return string(out)
}

func TestProofs(t *testing.T) {
	lines := strings.Split(strings.TrimSpace(z3(t, proofs)), "\n")
	require.Len(t, lines, 16)
	for i := 0; i < len(lines); i += 2 {
		want := "unsat"
		if strings.HasPrefix(lines[i], "COUNTEREXAMPLE") {
			want = "sat"
		}
		assert.Equal(t, want, lines[i+1], lines[i])
	}
}

// TestProofsCanFail breaks the model and expects the first claim to be refuted.
func TestProofsCanFail(t *testing.T) {
	broken := strings.Replace(
		proofs,
		"(minor v) (inc (patch v)) stable",
		"(minor v) (patch v) stable",
		1,
	)
	require.NotEqual(t, proofs, broken)
	assert.Contains(t, z3(t, broken), "patch, minor and major increase the version\nsat\n")
}

// TestModelMatchesCode asks z3 for a version on which the model and the Go code differ.
func TestModelMatchesCode(t *testing.T) {
	kinds := map[BumpType]string{
		BumpPatch: "Patch", BumpMinor: "Minor", BumpMajor: "Major", BumpRelease: "Release",
		BumpPrereleaseAlpha: "(Prerelease 0.0)", BumpPrereleaseBeta: "(Prerelease 1.0)",
		BumpPrereleaseRC: "(Prerelease 2.0)",
	}
	model, _, _ := strings.Cut(proofs, "(push)")
	var sb strings.Builder
	sb.WriteString(model + "(assert (or false\n")
	all := versions()
	for i, v := range all {
		for bump, kind := range kinds {
			fmt.Fprintf(&sb, "(distinct (bump %s %s) %s)\n", kind, smt(v), smt(Bump(v, bump)))
		}
		other := all[(i*37+11)%len(all)]
		if smtPrerelease(v.Prerelease) != untyped &&
			smtPrerelease(other.Prerelease) != untyped {
			fmt.Fprintf(&sb, "(distinct (lt %s %s) %t)\n", smt(v), smt(other), v.LessThan(other))
		}
	}
	sb.WriteString("))(check-sat)")
	assert.Equal(t, "unsat\n", z3(t, sb.String()))
}

// untyped marks a prerelease that the model does not cover.
const untyped = "untyped"

func smt(v Version) string {
	return fmt.Sprintf("(ver #x%016x #x%016x #x%016x %s)",
		v.Major, v.Minor, v.Patch, smtPrerelease(v.Prerelease))
}

// smtPrerelease maps types to numbers in string order.
func smtPrerelease(pre string) string {
	if pre == "" {
		return "stable"
	}
	preType, number, _ := strings.Cut(pre, ".")
	n, err := strconv.ParseUint(number, 10, 64)
	if err != nil {
		return untyped
	}
	rank := map[string]string{
		"alpha": "0.0",
		"beta":  "1.0",
		"dev":   "1.5",
		"rc":    "2.0",
		"x-y":   "3.0",
	}
	return fmt.Sprintf("(typed %s #x%016x)", rank[preType], n)
}

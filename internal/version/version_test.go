package version

import (
	"cmp"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const maxNumber = math.MaxUint64

var (
	bumpNames = map[BumpType]string{
		BumpPatch: "patch", BumpMinor: "minor", BumpMajor: "major", BumpRelease: "release",
		BumpPrereleaseAlpha: "alpha", BumpPrereleaseBeta: "beta", BumpPrereleaseRC: "rc",
	}
	prereleases = []string{
		"", "alpha.0", "alpha.1", "alpha.10", "beta.0", "beta.9", "rc.0", "rc.2",
		"alpha", "alpha.1.2", "dev.3", "0", "1.x", "x-y.1",
	}
)

// versions returns every combination of small and extreme numbers with prereleases.
func versions() (all []Version) {
	numbers := []uint64{0, 1, 2, 10, maxNumber}
	for _, major := range numbers {
		for _, minor := range numbers {
			for _, patch := range numbers {
				for _, pre := range prereleases {
					all = append(all, Version{major, minor, patch, pre, ""})
				}
			}
		}
	}
	return all
}

func mustParse(t *testing.T, s string) Version {
	t.Helper()
	v, err := Parse(s)
	require.NoError(t, err)
	return v
}

func TestParseInvertsString(t *testing.T) {
	for _, v := range versions() {
		for _, metadata := range []string{"", "build.5"} {
			v.Metadata = metadata
			assert.Equal(t, v, mustParse(t, v.String()))
			assert.Equal(t, v, mustParse(t, "v"+v.String()))
		}
	}
}

func TestParse(t *testing.T) {
	for _, s := range []string{"", "v", "x", "1.2.3.4", "1.2.x", "1.2.3-", "1.2.3-01", "-1.0.0"} {
		_, err := Parse(s)
		assert.Error(t, err, "%q", s)
	}
	// Parsing is lenient, so tags with these names count as versions.
	assert.Equal(t, Version{Major: 1}, mustParse(t, "v1"))
	assert.Equal(t, Version{Major: 1, Minor: 2}, mustParse(t, "1.2"))
	assert.Equal(t, Version{Major: 1, Minor: 2, Patch: 3}, mustParse(t, "01.2.3"))
	assert.Equal(t, Version{Major: 1, Minor: 2, Patch: 3}, mustParse(t, "vv1.2.3"))
}

// compare orders versions by the rules of semver.org section 11, without the library.
func compare(a, b Version) int {
	if c := cmp.Or(
		cmp.Compare(a.Major, b.Major), cmp.Compare(a.Minor, b.Minor), cmp.Compare(a.Patch, b.Patch),
	); c != 0 || a.Prerelease == b.Prerelease {
		return c
	}
	if a.Prerelease == "" || b.Prerelease == "" {
		return cmp.Compare(len(b.Prerelease), len(a.Prerelease))
	}
	as, bs := strings.Split(a.Prerelease, "."), strings.Split(b.Prerelease, ".")
	for i := range min(len(as), len(bs)) {
		x, errX := strconv.Atoi(as[i])
		y, errY := strconv.Atoi(bs[i])
		var c int
		switch {
		case errX == nil && errY == nil:
			c = cmp.Compare(x, y)
		case errX == nil:
			c = -1
		case errY == nil:
			c = 1
		default:
			c = strings.Compare(as[i], bs[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(as), len(bs))
}

func TestLessThanFollowsTheSpec(t *testing.T) {
	all := versions()
	for i, a := range all {
		for _, b := range all[i%7:] {
			if a.LessThan(b) != (compare(a, b) < 0) {
				t.Fatalf("%s < %s is %t", a, b, a.LessThan(b))
			}
		}
	}
}

func TestBump(t *testing.T) {
	cases := map[string]map[BumpType]string{
		"1.2.3": {
			BumpPatch: "1.2.4", BumpMinor: "1.3.0", BumpMajor: "2.0.0", BumpCustom: "1.2.3",
			BumpPrereleaseAlpha: "1.2.4-alpha.0", BumpPrereleaseRC: "1.2.4-rc.0",
		},
		"1.2.3-alpha.1": {
			BumpPatch: "1.2.4", BumpMinor: "1.3.0", BumpMajor: "2.0.0", BumpRelease: "1.2.3",
			BumpPrereleaseAlpha: "1.2.3-alpha.2", BumpPrereleaseBeta: "1.2.3-beta.0",
		},
		"1.2.3-alpha": {BumpPrereleaseAlpha: "1.2.4-alpha.0", BumpRelease: "1.2.3"},
		"1.2.3-dev.7": {BumpPrereleaseAlpha: "1.2.3-alpha.0"},
	}
	for from, bumps := range cases {
		for bump, want := range bumps {
			assert.Equal(
				t,
				want,
				Bump(mustParse(t, from), bump).String(),
				"%s %s",
				from,
				bumpNames[bump],
			)
		}
	}
}

func TestBumpDropsMetadata(t *testing.T) {
	for _, v := range versions() {
		v.Metadata = "build.5"
		for bump := range bumpNames {
			assert.Empty(t, Bump(v, bump).Metadata)
		}
	}
}

// TestBumpIncreases checks bump.smt2's claims on the Go code, and that they are the only
// reasons for a bump not to increase the version.
func TestBumpIncreases(t *testing.T) {
	order := map[BumpType]string{
		BumpPrereleaseAlpha: "alpha", BumpPrereleaseBeta: "beta", BumpPrereleaseRC: "rc",
	}
	for _, v := range versions() {
		_, number, _ := strings.Cut(v.Prerelease, ".")
		_, err := strconv.Atoi(number)
		typed := err == nil
		for bump, name := range bumpNames {
			preType, isPrerelease := order[bump]
			var exception string
			switch {
			case bump == BumpMajor && v.Major == maxNumber,
				bump == BumpMinor && v.Minor == maxNumber,
				(bump == BumpPatch || isPrerelease && !typed) && v.Patch == maxNumber:
				exception = "the number overflows"
			case bump == BumpRelease && v.Prerelease == "":
				exception = "a stable version is already released"
			case isPrerelease && typed && v.PrereleaseType() > preType:
				exception = "the prerelease type goes backwards"
			}
			next := Bump(v, bump)
			assert.Equal(
				t,
				exception == "",
				v.LessThan(next),
				"%s %s -> %s %s",
				name,
				v,
				next,
				exception,
			)
		}
	}
}

// Atoi accepts a sign, but semver compares "-1" as text, which sorts after numbers.
func TestCounterexample_NegativePrereleaseNumberGoesBackwards(t *testing.T) {
	v := mustParse(t, "1.0.0-alpha.-1")
	next := Bump(v, BumpPrereleaseAlpha)
	assert.Equal(t, "1.0.0-alpha.0", next.String())
	assert.True(t, next.LessThan(v))
}

func TestCounterexample_PrereleaseNumberOverflows(t *testing.T) {
	next := Bump(mustParse(t, fmt.Sprintf("1.0.0-rc.%d", math.MaxInt64)), BumpPrereleaseRC)
	_, err := Parse(next.String())
	assert.NoError(t, err)
	assert.Equal(t, fmt.Sprintf("rc.%d", math.MinInt64), next.Prerelease)
}

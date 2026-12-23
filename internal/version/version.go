// Package version parses, orders and bumps semantic versions.
package version

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// Version is a semantic version. The zero value is 0.0.0.
type Version struct {
	Major      uint64
	Minor      uint64
	Patch      uint64
	Prerelease string
	Metadata   string
}

// Prerelease type identifiers.
const (
	PrereleaseAlpha = "alpha"
	PrereleaseBeta  = "beta"
	PrereleaseRC    = "rc"
)

// Parse parses a version string with or without a "v" prefix.
func Parse(s string) (Version, error) {
	if s == "" {
		return Version{}, errors.New("empty version string")
	}
	s = strings.TrimPrefix(s, "v")
	sv, err := semver.NewVersion(s)
	if err != nil {
		return Version{}, fmt.Errorf("invalid version %q: %w", s, err)
	}
	return Version{sv.Major(), sv.Minor(), sv.Patch(), sv.Prerelease(), sv.Metadata()}, nil
}

func (v Version) String() string { return v.semver().String() }

// LessThan reports whether v precedes other. Metadata is ignored.
func (v Version) LessThan(other Version) bool { return v.semver().LessThan(other.semver()) }

func (v Version) semver() *semver.Version {
	return semver.New(v.Major, v.Minor, v.Patch, v.Prerelease, v.Metadata)
}

// PrereleaseType returns the part of the prerelease before the first dot.
func (v Version) PrereleaseType() string {
	preType, _, _ := strings.Cut(v.Prerelease, ".")
	return preType
}

// BumpType is a kind of version bump.
type BumpType int

// The bump types. BumpCustom means the caller supplies the version.
const (
	BumpPatch BumpType = iota + 1
	BumpMinor
	BumpMajor
	BumpCustom
	BumpPrereleaseAlpha
	BumpPrereleaseBeta
	BumpPrereleaseRC
	BumpRelease
)

// Bump returns v with bumpType applied. BumpCustom returns v unchanged.
func Bump(v Version, bumpType BumpType) Version {
	switch bumpType {
	case BumpPatch:
		return Version{Major: v.Major, Minor: v.Minor, Patch: v.Patch + 1}
	case BumpMinor:
		return Version{Major: v.Major, Minor: v.Minor + 1}
	case BumpMajor:
		return Version{Major: v.Major + 1}
	case BumpRelease:
		return Version{Major: v.Major, Minor: v.Minor, Patch: v.Patch}
	case BumpPrereleaseAlpha:
		return bumpPrerelease(v, PrereleaseAlpha)
	case BumpPrereleaseBeta:
		return bumpPrerelease(v, PrereleaseBeta)
	case BumpPrereleaseRC:
		return bumpPrerelease(v, PrereleaseRC)
	case BumpCustom:
	}
	return v
}

// bumpPrerelease increments the number of a "type.N" prerelease of the same type,
// and otherwise starts at preType.0. A version whose prerelease is absent or not of
// the form "type.N", or whose N is the largest number, moves to the next patch first.
func bumpPrerelease(v Version, preType string) Version {
	next := Version{Major: v.Major, Minor: v.Minor, Patch: v.Patch, Prerelease: preType + ".0"}

	current, number, _ := strings.Cut(v.Prerelease, ".")
	n, err := strconv.ParseUint(number, 10, 64)
	switch {
	case err != nil || current == "" || current == preType && n == math.MaxUint64:
		next.Patch++
	case current == preType:
		next.Prerelease = fmt.Sprintf("%s.%d", preType, n+1)
	}
	return next
}

// Command bumpkin tags releases of git repositories.
package main

import (
	"cmp"
	"fmt"
	"regexp"
	"runtime/debug"
	"strings"

	"github.com/benny123tw/bumpkin/internal/cli"
)

// Set by GoReleaser.
var (
	version = "unknown"
	commit  = "?"
	date    = ""
)

var semverTag = regexp.MustCompile(`v\d+\.\d+\.\d+`)

func main() {
	info := cli.BuildInfo{Version: version, Commit: commit, Date: date, GoVersion: "unknown"}
	if build, ok := debug.ReadBuildInfo(); ok {
		info.GoVersion = build.GoVersion
		if date == "" {
			info = sourceBuildInfo(build)
		}
	}
	cli.Execute(info)
}

// sourceBuildInfo describes a binary made by go build or go install. Only go build
// records VCS settings, and only go install records a module sum.
func sourceBuildInfo(build *debug.BuildInfo) cli.BuildInfo {
	version := build.Main.Version
	if semverTag.MatchString(version) {
		version = strings.TrimPrefix(version, "v")
	}
	settings := map[string]string{}
	for _, setting := range build.Settings {
		settings[setting.Key] = setting.Value
	}
	return cli.BuildInfo{
		GoVersion: build.GoVersion,
		Version:   version,
		Date:      cmp.Or(settings["vcs.time"], "(unknown)"),
		Commit: fmt.Sprintf("(%s, modified: %s, mod sum: %q)",
			cmp.Or(settings["vcs.revision"], "unknown"),
			cmp.Or(settings["vcs.modified"], "?"), build.Main.Sum),
	}
}

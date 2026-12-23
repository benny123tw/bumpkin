package main

import (
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/benny123tw/bumpkin/internal/cli"
)

// TestSourceBuildInfo covers 0fb8f3b and 66525be: the version has no v, as in releases.
func TestSourceBuildInfo(t *testing.T) {
	for from, want := range map[string]string{
		"v1.2.3": "1.2.3", "v0.10.0-rc.1": "0.10.0-rc.1", "v1.2.4-0.20260101000000-abcdefabcdef": "1.2.4-0.20260101000000-abcdefabcdef",
		"(devel)": "(devel)", "": "",
	} {
		installed := &debug.BuildInfo{
			GoVersion: "go1.25",
			Main:      debug.Module{Version: from, Sum: "h1:x"},
		}
		assert.Equal(t, cli.BuildInfo{
			GoVersion: "go1.25", Version: want, Date: "(unknown)",
			Commit: `(unknown, modified: ?, mod sum: "h1:x")`,
		}, sourceBuildInfo(installed))

		built := &debug.BuildInfo{
			GoVersion: "go1.25",
			Main:      debug.Module{Version: from},
			Settings: []debug.BuildSetting{
				{
					Key:   "vcs.revision",
					Value: "abc",
				},
				{Key: "vcs.time", Value: "today"},
				{Key: "vcs.modified", Value: "true"},
			},
		}
		assert.Equal(t, cli.BuildInfo{
			GoVersion: "go1.25",
			Version:   want,
			Date:      "today",
			Commit:    `(abc, modified: true, mod sum: "")`,
		}, sourceBuildInfo(built))
	}
}

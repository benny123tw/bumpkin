package cli

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benny123tw/bumpkin/internal/gittest"
)

// The platforms in .goreleaser.yaml, and others whose names contain them.
var platforms = []string{
	"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "linux-arm", "linux-386",
	"windows-amd64", "windows-arm64", "windows-arm", "freebsd-amd64",
}

func assetName(platform string) string {
	name := "bumpkin-v2.0.0-" + platform
	if strings.HasPrefix(platform, "windows") {
		name += ".exe"
	}
	return name
}

// server publishes release v2.0.0. Each binary contains its own name.
type server struct {
	*httptest.Server
	tag      string
	status   map[string]int    // By path, if it is not 200
	files    map[string]string // By path
	requests atomic.Int32
}

func newServer(t *testing.T) *server {
	t.Helper()
	s := &server{tag: "v2.0.0", status: map[string]int{}, files: map[string]string{}}
	for _, platform := range platforms {
		name := assetName(platform)
		s.files["/"+name] = name
		s.files["/"+name+".sha256"] = "decoy"
		s.files["/"+checksumsFile] += fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(name)), name)
	}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests.Add(1)
		if status, ok := s.status[r.URL.Path]; ok {
			w.WriteHeader(status)
			return
		}
		if r.URL.Path != "/latest" {
			fmt.Fprint(w, s.files[r.URL.Path])
			return
		}
		var assets []map[string]string
		for path := range s.files {
			assets = append(
				assets,
				map[string]string{"name": path[1:], "browser_download_url": s.URL + path},
			)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": s.tag, "assets": assets})
	}))
	t.Cleanup(s.Close)
	return s
}

// updaterFor returns an updater for a binary in its own directory.
func (s *server) updaterFor(t *testing.T, current, platform string) (u *updater, exe string) {
	t.Helper()
	exe = filepath.Join(gittest.TempDir(t), "bumpkin")
	require.NoError(t, os.WriteFile(exe, []byte("old"), 0o600))
	u = newUpdater(current)
	u.latestURL = s.URL + "/latest"
	u.goos, u.goarch, _ = strings.Cut(platform, "-")
	u.exePath = func() (string, error) { return exe, nil }
	return u, exe
}

func content(t *testing.T, path string) string {
	t.Helper()
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(got)
}

// TestUpdateInstallsTheBinaryOfThePlatform covers 662d194 and dbc8ff1.
func TestUpdateInstallsTheBinaryOfThePlatform(t *testing.T) {
	s := newServer(t)
	for _, platform := range platforms {
		u, exe := s.updaterFor(t, "1.0.0", platform)
		link := exe + "-link"
		require.NoError(t, os.Symlink(exe, link))
		u.exePath = func() (string, error) { return link, nil }

		stdout, _, err := execute(t, u.command(), "--yes")
		require.NoError(t, err)
		assert.Equal(t, "Updated bumpkin 1.0.0 -> v2.0.0\n", stdout)
		assert.Equal(t, assetName(platform), content(t, exe))
		target, err := os.Readlink(link)
		require.NoError(t, err)
		assert.Equal(t, exe, target, "the link is kept")
	}
}

// TestBrokenReleasesLeaveTheBinaryUntouched covers the checksum check and every request.
func TestBrokenReleasesLeaveTheBinaryUntouched(t *testing.T) {
	const platform = "linux-amd64"
	asset := assetName(platform)
	for want, breakIt := range map[string]func(*server){
		"HTTP 500":           func(s *server) { s.status["/latest"] = 500 },
		"no tag name":        func(s *server) { s.tag = " " },
		"no release asset":   func(s *server) { delete(s.files, "/"+asset) },
		"is missing":         func(s *server) { delete(s.files, "/"+checksumsFile) },
		"returned HTTP 503":  func(s *server) { s.status["/"+asset] = 503 },
		"returned HTTP 403":  func(s *server) { s.status["/"+checksumsFile] = 403 },
		"replace binary":     func(s *server) { s.files["/"+asset] = "tampered" },
		"not found":          func(s *server) { s.files["/"+checksumsFile] = "" },
		"invalid SHA-256":    func(s *server) { s.files["/"+checksumsFile] = "abcd  " + asset },
		"invalid latest ver": func(s *server) { s.tag = "nightly" },
	} {
		s := newServer(t)
		breakIt(s)
		u, exe := s.updaterFor(t, "1.0.0", platform)
		_, _, err := execute(t, u.command(), "--yes")
		require.ErrorContains(t, err, want)
		assert.Equal(t, "old", content(t, exe), want)
		files, err := os.ReadDir(filepath.Dir(exe))
		require.NoError(t, err)
		assert.Len(t, files, 1, "no temporary files are left")
	}
}

func TestUpdateOnlyGoesForward(t *testing.T) {
	versions := []string{ // In order. Two only look like local builds
		"0.9.0", "1.0.0-rc.1", "1.0.0-rc.20260101000000-abcdefabcdef", "1.0.0", "v1.0.1",
		"1.0.2+build.20260101000000-abcdefabcdef", "1.10.0",
	}
	s := newServer(t)
	for i, current := range versions {
		for j, latest := range versions {
			s.tag = latest
			u, exe := s.updaterFor(t, current, "linux-amd64")
			stdout, _, err := execute(t, u.command(), "--check")
			require.NoError(t, err)
			assert.Equal(t, i < j, strings.Contains(stdout, "An update is available"), stdout)
			assert.Equal(t, "old", content(t, exe), "--check installs nothing")

			_, _, err = execute(t, u.command(), "--check=false", "--yes")
			require.NoError(t, err)
			assert.Equal(t, i < j, content(t, exe) != "old", "%s to %s", current, latest)
		}
	}
}

func TestUpdatePrompt(t *testing.T) {
	s := newServer(t)
	for answer, install := range map[string]bool{
		"y\n": true, "Y": true, "Yes \n": true, "YES\n": true,
		"": false, "\n": false, "n\ny\n": false, "yep\n": false,
	} {
		u, exe := s.updaterFor(t, "1.0.0", "linux-amd64")
		cmd := u.command()
		cmd.SetIn(strings.NewReader(answer))
		stdout, _, err := execute(t, cmd)
		require.NoError(t, err)
		assert.Equal(t, install, content(t, exe) != "old", "%q", answer)
		assert.Equal(t, !install, strings.HasSuffix(stdout, "Update cancelled.\n"), "%q", answer)
	}
}

// TestUpdateRefuses also reaches the managed binaries through a link outside their
// directory, as Homebrew installs them.
func TestUpdateRefuses(t *testing.T) {
	s := newServer(t)
	for _, current := range []string{
		"unknown", "(devel)", "",
		"0.0.0-20260101000000-abcdefabcdef",         // No tag yet
		"1.0.1-0.20260101000000-abcdefabcdef",       // Commits after v1.0.0
		"1.0.0-rc.1.0.20260101000000-abcdefabcdef",  // Commits after v1.0.0-rc.1
		"1.0.1-0.20260101000000-abcdefabcdef+dirty", // And changes
		"1.0.0+dirty",
	} {
		u, _ := s.updaterFor(t, current, "linux-amd64")
		stdout, _, err := execute(t, u.command(), "--check")
		require.EqualError(t, err, "self-update unavailable for development builds")
		assert.Contains(t, stdout, "go install github.com/benny123tw/bumpkin/cmd/bumpkin@latest")
	}
	assert.Zero(t, s.requests.Load(), "development builds need no release")

	readOnly := filepath.Join(gittest.TempDir(t), "bin")
	cellar := filepath.Join(gittest.TempDir(t), "Cellar/bumpkin/1.0.0")
	caskroom := filepath.Join(gittest.TempDir(t), "usr/local/Caskroom/bumpkin/1.0.0")
	homebrew := filepath.Join(gittest.TempDir(t), "opt/homebrew/bin")
	for dir, reason := range map[string]string{
		readOnly: "is not writable", cellar: "is managed by a package manager",
		caskroom: "is managed by a package manager", homebrew: "is managed by a package manager",
	} {
		if dir == readOnly && os.Geteuid() == 0 {
			continue // Root can write everywhere
		}
		u, exe := s.updaterFor(t, "1.0.0", "linux-amd64")
		require.NoError(t, os.MkdirAll(dir, 0o750))
		moved := filepath.Join(dir, "bumpkin")
		require.NoError(t, os.Rename(exe, moved))
		if dir == readOnly {
			require.NoError(
				t,
				os.Chmod(dir, 0o500),
			)
			t.Cleanup(
				func() { assert.NoError(t, os.Chmod(dir, 0o700)) },
			)
		}
		link := filepath.Join(gittest.TempDir(t), "bumpkin")
		require.NoError(t, os.Symlink(moved, link))
		for _, path := range []string{moved, link} {
			u.exePath = func() (string, error) { return path, nil }
			stdout, _, err := execute(t, u.command(), "--yes")
			require.NoError(t, err)
			assert.Contains(t, stdout, "Cannot self-update: ")
			assert.Contains(t, stdout, moved, "the resolved path")
			assert.Contains(t, stdout, reason)
			assert.Equal(t, "old", content(t, moved))
		}
	}

	s.status["/latest"] = 404
	u, exe := s.updaterFor(t, "1.0.0", "linux-amd64")
	stdout, _, err := execute(t, u.command(), "--yes")
	require.NoError(t, err)
	assert.Equal(t, "No release found to update to.\n", stdout)
	assert.Equal(t, "old", content(t, exe))
}

func TestUpdateIsRegistered(t *testing.T) {
	for _, name := range []string{"update", "upgrade"} {
		stdout, _, err := bumpkin(t, name, "--help")
		require.NoError(t, err)
		assert.Contains(t, stdout, "bumpkin update --check")
	}
}

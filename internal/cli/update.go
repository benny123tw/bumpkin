package cli

import (
	"bufio"
	"context"
	"crypto"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/minio/selfupdate"
	"github.com/spf13/cobra"

	"github.com/benny123tw/bumpkin/internal/version"
)

const (
	repoPath         = "benny123tw/bumpkin"
	checksumsFile    = "checksums.txt"
	maxMetadataBytes = 4 << 20
)

// packageManagerPaths are parts of the path of a binary that a package manager owns.
var packageManagerPaths = []string{
	"/Cellar/",          // Homebrew formulas (Intel)
	"/Caskroom/",        // Homebrew casks (Intel)
	"/opt/homebrew/",    // Homebrew (Apple Silicon)
	"/home/linuxbrew/",  // Linuxbrew
	"/nix/store/",       // Nix
	"/var/lib/flatpak/", // Flatpak
	"/snap/",            // Snap
}

// pseudoVersion matches the prerelease that Go gives to a build of a commit without a tag,
// for example in 1.2.4-0.20260101000000-abcdefabcdef.
var pseudoVersion = regexp.MustCompile(`(^|^0\.|\.0\.)\d{14}-[0-9a-f]{12}$`)

// updater replaces the running binary with the latest GitHub release.
type updater struct {
	current   string
	latestURL string
	goos      string
	goarch    string
	exePath   func() (string, error)
	checkOnly bool
	yes       bool
}

// release is the latest release and the assets needed to install it.
type release struct {
	version     string
	assetName   string
	assetURL    string
	checksumURL string
}

func newUpdateCommand(info BuildInfo) *cobra.Command {
	return newUpdater(info.Version).command()
}

func newUpdater(current string) *updater {
	return &updater{
		current:   current,
		latestURL: "https://api.github.com/repos/" + repoPath + "/releases/latest",
		goos:      runtime.GOOS,
		goarch:    runtime.GOARCH,
		exePath:   os.Executable,
	}
}

func (u *updater) command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "update",
		Aliases: []string{"upgrade"},
		Short:   "Update bumpkin to the latest release",
		Long: `Update bumpkin to the latest release published on GitHub.

Checks the latest GitHub release for benny123tw/bumpkin, and if a newer
version is available, downloads the binary for your platform, verifies it
against the published checksums, and replaces the running executable.

Use --check to see whether an update is available without installing it.`,
		Example: `  bumpkin update --check
  bumpkin update --yes
  bumpkin upgrade --yes`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return u.run(cmd) },
	}
	cmd.Flags().BoolVar(&u.checkOnly, "check", false, "Check for an update without installing it")
	cmd.Flags().BoolVarP(&u.yes, "yes", "y", false, "Skip the confirmation prompt")
	return cmd
}

func (u *updater) run(cmd *cobra.Command) error {
	out := cmd.OutOrStdout()

	current, err := version.Parse(u.current)
	// Parse fails for "unknown", "(devel)" and the like. Go adds "+dirty" for changes.
	if err != nil || pseudoVersion.MatchString(current.Prerelease) || current.Metadata == "dirty" {
		fmt.Fprintf(out, "Self-update is not available for development builds.\n"+
			"Install a released binary from https://github.com/%s/releases,\n"+
			"or run: go install github.com/%s/cmd/bumpkin@latest\n", repoPath, repoPath)
		return &ExitError{
			Code: ExitGeneralError, Message: "self-update unavailable for development builds",
		}
	}

	exePath, err := u.exePath()
	if err != nil {
		return fmt.Errorf("could not locate executable: %w", err)
	}
	if !u.checkOnly {
		exePath, err = filepath.EvalSymlinks(exePath)
		if err != nil {
			return fmt.Errorf("could not resolve executable path: %w", err)
		}
		if reason := cannotReplace(exePath); reason != "" {
			fmt.Fprintf(out, "Cannot self-update: %s.\nIf you installed bumpkin with a package "+
				"manager, update it there (e.g. `brew upgrade bumpkin`).\n", reason)
			return nil
		}
	}

	rel, err := u.latest(cmd.Context())
	if err != nil {
		return fmt.Errorf("failed to check for updates: %w", err)
	}
	if rel == nil {
		fmt.Fprintln(out, "No release found to update to.")
		return nil
	}
	latest, err := version.Parse(rel.version)
	if err != nil {
		return fmt.Errorf("invalid latest version %q: %w", rel.version, err)
	}
	available := current.LessThan(latest)

	switch {
	case u.checkOnly:
		status := "bumpkin is up to date."
		if available {
			status = "An update is available. Run `bumpkin update` to install it."
		}
		fmt.Fprintf(out, "Current version: %s\nLatest version:  %s\n%s\n",
			u.current, rel.version, status)
		return nil
	case !available:
		fmt.Fprintf(out, "bumpkin %s is already the latest version.\n", u.current)
		return nil
	case !u.yes && !u.confirm(cmd, rel.version):
		fmt.Fprintln(out, "Update cancelled.")
		return nil
	}

	if err := u.install(cmd.Context(), rel, exePath); err != nil {
		return fmt.Errorf("update failed: %w", err)
	}
	fmt.Fprintf(out, "Updated bumpkin %s -> %s\n", u.current, rel.version)
	return nil
}

func (u *updater) confirm(cmd *cobra.Command, latest string) bool {
	fmt.Fprintf(cmd.OutOrStdout(),
		"Update available: %s -> %s\nDo you want to update now? [y/N]: ", u.current, latest)
	line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	return slices.Contains([]string{"y", "yes"}, strings.ToLower(strings.TrimSpace(line)))
}

// cannotReplace returns why the binary cannot be replaced, or "" if it can. The new
// binary is written next to the old one, so the directory must be writable.
func cannotReplace(exePath string) string {
	for _, path := range packageManagerPaths {
		if strings.Contains(exePath, path) {
			return exePath + " is managed by a package manager"
		}
	}
	probe, err := os.CreateTemp(filepath.Dir(exePath), ".bumpkin-update-*")
	if err != nil {
		return "the binary at " + exePath + " is not writable"
	}
	_ = probe.Close()
	_ = os.Remove(probe.Name())
	return ""
}

// assetPattern matches the raw binary that GoReleaser builds for a platform.
func assetPattern(goos, goarch string) *regexp.Regexp {
	extension := ""
	if goos == "windows" {
		extension = `\.exe`
	}
	return regexp.MustCompile(fmt.Sprintf(`^bumpkin-.*-%s-%s%s$`,
		regexp.QuoteMeta(goos), regexp.QuoteMeta(goarch), extension))
}

// latest returns the latest release, or nil if there is none.
func (u *updater) latest(ctx context.Context) (*release, error) {
	resp, err := get(ctx, u.latestURL, "application/vnd.github+json")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch latest release: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("GitHub latest-release request returned HTTP %d", resp.StatusCode)
	}

	var payload struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	metadata := io.LimitReader(resp.Body, maxMetadataBytes)
	if err := json.NewDecoder(metadata).Decode(&payload); err != nil {
		return nil, fmt.Errorf("failed to decode latest release: %w", err)
	}

	rel := &release{version: payload.TagName}
	pattern := assetPattern(u.goos, u.goarch)
	for _, asset := range payload.Assets {
		if pattern.MatchString(asset.Name) {
			rel.assetName, rel.assetURL = asset.Name, asset.URL
		} else if asset.Name == checksumsFile {
			rel.checksumURL = asset.URL
		}
	}
	switch {
	case rel.assetURL == "":
		return nil, fmt.Errorf("no release asset for %s/%s", u.goos, u.goarch)
	case rel.checksumURL == "":
		return nil, errors.New("release is missing " + checksumsFile)
	case strings.TrimSpace(rel.version) == "":
		return nil, errors.New("latest release has no tag name")
	}
	return rel, nil
}

// install replaces the binary, or leaves it untouched if the checksum does not match.
func (u *updater) install(ctx context.Context, rel *release, exePath string) error {
	body, err := download(ctx, rel.checksumURL)
	if err != nil {
		return fmt.Errorf("failed to download %s: %w", checksumsFile, err)
	}
	checksums, err := io.ReadAll(io.LimitReader(body, maxMetadataBytes))
	_ = body.Close()
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", checksumsFile, err)
	}
	checksum, err := checksumFor(string(checksums), rel.assetName)
	if err != nil {
		return err
	}

	binary, err := download(ctx, rel.assetURL)
	if err != nil {
		return fmt.Errorf("failed to download %s: %w", rel.assetName, err)
	}
	defer binary.Close()
	// Not creativeprojects/go-selfupdate: it uses the unmaintained openpgp package (GO-2026-5932).
	err = selfupdate.Apply(binary, selfupdate.Options{
		TargetPath: exePath,
		Checksum:   checksum,
		Hash:       crypto.SHA256,
	})
	if err != nil {
		return fmt.Errorf("failed to replace binary: %w", err)
	}
	return nil
}

func get(ctx context.Context, url, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "bumpkin")
	return http.DefaultClient.Do(req)
}

func download(ctx context.Context, url string) (io.ReadCloser, error) {
	resp, err := get(ctx, url, "application/octet-stream")
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("download returned HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// checksumFor returns the SHA-256 checksum of an asset, given lines of "checksum name".
func checksumFor(checksums, assetName string) ([]byte, error) {
	for line := range strings.Lines(checksums) {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != assetName {
			continue
		}
		checksum, err := hex.DecodeString(fields[0])
		if err != nil || len(checksum) != crypto.SHA256.Size() {
			return nil, fmt.Errorf("invalid SHA-256 checksum for %s", assetName)
		}
		return checksum, nil
	}
	return nil, fmt.Errorf("checksum for %s not found", assetName)
}

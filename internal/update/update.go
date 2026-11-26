package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/schuettc/timewalk-cli/internal/buildinfo"
)

// DefaultBaseURL is where releases publish the manifests and the binaries.
const DefaultBaseURL = "https://get.timewalk.gg"

// Options configures a self-update run.
type Options struct {
	// Channel is "stable" or "dev". Empty uses the channel remembered in
	// ~/.timewalk/config.json, or stable. A non-empty value is remembered.
	Channel string

	// Check reports whether an update is available without downloading or
	// replacing the running binary.
	Check bool

	// BaseURL overrides DefaultBaseURL; tests point it at an httptest.Server.
	BaseURL string

	// Out receives the result line; nil is os.Stdout.
	Out io.Writer

	// currentVersion overrides buildinfo.Version for tests.
	currentVersion string

	// executablePath overrides os.Executable() for tests.
	executablePath string
}

var validChannels = map[string]bool{"stable": true, "dev": true}

// Run executes `timewalk update`: resolve the channel, fetch its manifest,
// compare versions and, unless Check is set, download the binary, verify its
// checksum and atomically replace the running executable.
func Run(opts Options) error {
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}

	channel, err := resolveChannel(opts.Channel)
	if err != nil {
		return err
	}

	baseURL := opts.BaseURL
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}

	manifest, err := fetchManifest(baseURL, channel)
	if err != nil {
		return err
	}

	current := opts.currentVersion
	if current == "" {
		current = buildinfo.Version
	}

	if compareVersions(manifest.Version, current) <= 0 {
		fmt.Fprintf(out, "timewalk %s is already up to date\n", current)
		return nil
	}

	if opts.Check {
		fmt.Fprintf(out, "update available: %s -> %s\n", current, manifest.Version)
		return nil
	}

	key := platformKey()
	entry, ok := manifest.Binaries[key]
	if !ok {
		return fmt.Errorf("no update available for this platform (%s)", key)
	}

	exePath := opts.executablePath
	if exePath == "" {
		p, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve current executable: %w", err)
		}
		exePath = p
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}

	if err := replaceBinary(exePath, entry); err != nil {
		return err
	}

	fmt.Fprintf(out, "updated timewalk %s -> %s\n", current, manifest.Version)
	return nil
}

// resolveChannel picks the channel: an explicit argument wins and is
// remembered; otherwise the remembered one; otherwise stable.
func resolveChannel(arg string) (string, error) {
	if arg != "" {
		if !validChannels[arg] {
			return "", fmt.Errorf("invalid channel %q: must be \"stable\" or \"dev\"", arg)
		}
		if err := saveChannel(arg); err != nil {
			return "", fmt.Errorf("remember channel: %w", err)
		}
		return arg, nil
	}
	if c := loadChannel(); validChannels[c] {
		return c, nil
	}
	return "stable", nil
}

// config is ~/.timewalk/config.json.
type config struct {
	Channel string `json:"channel,omitempty"`
}

func configPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".timewalk", "config.json"), nil
}

func loadChannel() string {
	path, err := configPath()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var c config
	if json.Unmarshal(data, &c) != nil {
		return ""
	}
	return c.Channel
}

func saveChannel(channel string) error {
	path, err := configPath()
	if err != nil {
		return err
	}
	c := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &c) // keep any other keys; a broken file is rewritten
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	c["channel"] = channel
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// replaceBinary downloads entry's binary, verifies it against entry.SHA256
// and atomically replaces exePath. On any failure the binary at exePath is
// left as it was: the download only lands in a sibling temp file, removed on
// error.
func replaceBinary(exePath string, entry BinaryEntry) error {
	dir := filepath.Dir(exePath)
	tmpPath := filepath.Join(dir, ".timewalk.update.tmp")

	// Clear a temp file left by a crashed run, then create it exclusively so
	// a concurrent update fails loudly instead of corrupting this one.
	if err := os.Remove(tmpPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove stale update temp file %s: %w", tmpPath, err)
	}
	tmpFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("another timewalk update appears to be running; retry in a moment (temp file %s already exists)", tmpPath)
		}
		return fmt.Errorf("create temp file for update: %w", err)
	}

	digest, err := downloadBinary(entry.URL, tmpFile)
	closeErr := tmpFile.Close()
	if err != nil {
		os.Remove(tmpPath)
		return err
	}
	if closeErr != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("write update to disk: %w", closeErr)
	}

	if digest != entry.SHA256 {
		os.Remove(tmpPath)
		return fmt.Errorf("update checksum mismatch: expected %s, got %s (download corrupted, try again)", entry.SHA256, digest)
	}

	if err := os.Chmod(tmpPath, 0o755); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("set executable permission on update: %w", err)
	}

	if runtime.GOOS == "windows" {
		// A running .exe can be renamed but not overwritten.
		oldPath := exePath + ".old"
		os.Remove(oldPath)
		if err := os.Rename(exePath, oldPath); err != nil {
			os.Remove(tmpPath)
			return fmt.Errorf("move current executable aside: %w", err)
		}
		if err := os.Rename(tmpPath, exePath); err != nil {
			if restoreErr := os.Rename(oldPath, exePath); restoreErr != nil {
				return fmt.Errorf("install update: %w; RESTORE ALSO FAILED (%v) — your previous binary is at %s, rename it back manually", err, restoreErr, oldPath)
			}
			return fmt.Errorf("install update: %w", err)
		}
		return nil
	}

	if err := os.Rename(tmpPath, exePath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("install update: %w", err)
	}
	return nil
}

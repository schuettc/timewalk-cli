// Package update implements the `timewalk update` self-update flow: fetching a
// channel manifest, comparing versions, downloading the matching binary,
// verifying its checksum, and atomically replacing the running executable.
package update

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// BinaryEntry describes one platform's downloadable artifact.
type BinaryEntry struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// Manifest is the shape served at <baseURL>/latest.json (stable channel) or
// <baseURL>/dev/latest.json (dev channel).
type Manifest struct {
	Version  string                 `json:"version"`
	Binaries map[string]BinaryEntry `json:"binaries"`
}

// httpClient makes every call; its timeout keeps a hung connection from
// hanging the update.
var httpClient = &http.Client{Timeout: 30 * time.Second}

// manifestURL builds the manifest URL for the given base URL and channel.
func manifestURL(baseURL, channel string) string {
	baseURL = strings.TrimRight(baseURL, "/")
	if channel == "dev" {
		return baseURL + "/dev/latest.json"
	}
	return baseURL + "/latest.json"
}

// fetchManifest downloads and parses the manifest for the given channel.
func fetchManifest(baseURL, channel string) (*Manifest, error) {
	url := manifestURL(baseURL, channel)
	resp, err := httpClient.Get(url)
	if err != nil {
		return nil, fmt.Errorf("fetch update manifest: %w (check your network connection and try again)", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch update manifest: %s returned %d (try again later)", url, resp.StatusCode)
	}

	var m Manifest
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return nil, fmt.Errorf("parse update manifest: %w", err)
	}
	return &m, nil
}

// downloadBinary streams the binary at url into w, returning its sha256 hex
// digest. It does not consult the manifest's expected checksum — callers
// compare the returned digest themselves.
func downloadBinary(url string, w io.Writer) (string, error) {
	resp, err := httpClient.Get(url)
	if err != nil {
		return "", fmt.Errorf("download update: %w (check your network connection and try again)", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download update: %s returned %d (try again later)", url, resp.StatusCode)
	}

	h := sha256.New()
	mw := io.MultiWriter(w, h)
	if _, err := io.Copy(mw, resp.Body); err != nil {
		return "", fmt.Errorf("download update: %w (check your network connection and try again)", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// platformKey returns the manifest binaries key for the running platform,
// e.g. "darwin_arm64".
func platformKey() string {
	return runtime.GOOS + "_" + runtime.GOARCH
}

// compareVersions compares two semver-ish versions of the form
// MAJOR.MINOR.PATCH[-dev.N]. It returns -1 if a < b, 0 if equal, 1 if
// a > b. A stable version is always newer than any -dev.* prerelease of
// the same MAJOR.MINOR.PATCH; between two -dev.N prereleases of the same
// base version, the higher N wins.
func compareVersions(a, b string) int {
	av, adev, aHasDev := parseVersion(a)
	bv, bdev, bHasDev := parseVersion(b)

	for i := 0; i < 3; i++ {
		if av[i] != bv[i] {
			if av[i] < bv[i] {
				return -1
			}
			return 1
		}
	}

	// Base versions equal: stable beats any dev prerelease of itself.
	if !aHasDev && !bHasDev {
		return 0
	}
	if !aHasDev && bHasDev {
		return 1
	}
	if aHasDev && !bHasDev {
		return -1
	}
	// Both are -dev.N of the same base: higher N wins.
	if adev != bdev {
		if adev < bdev {
			return -1
		}
		return 1
	}
	return 0
}

// parseVersion parses "MAJOR.MINOR.PATCH" or "MAJOR.MINOR.PATCH-dev.N" into
// its numeric base components and, if present, the dev prerelease number.
// Unparsable components are treated as 0, so malformed input degrades
// gracefully rather than panicking.
func parseVersion(v string) (base [3]int, dev int, hasDev bool) {
	v = strings.TrimPrefix(v, "v")

	main := v
	if idx := strings.Index(v, "-dev."); idx >= 0 {
		main = v[:idx]
		hasDev = true
		devStr := v[idx+len("-dev."):]
		dev, _ = strconv.Atoi(devStr)
	}

	parts := strings.SplitN(main, ".", 3)
	for i := 0; i < 3 && i < len(parts); i++ {
		n, _ := strconv.Atoi(parts[i])
		base[i] = n
	}
	return base, dev, hasDev
}

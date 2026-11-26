package update

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func setHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// fixture serves the stable and dev manifests and one binary at /download/timewalk_0.2.0.
// A manifest entry's URL "SERVER" is replaced by the server's binary URL.
func fixture(t *testing.T, stable, dev *Manifest, binary []byte) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	serve := func(m *Manifest) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			for k, e := range m.Binaries {
				if e.URL == "SERVER" {
					e.URL = srv.URL + "/download/timewalk_0.2.0"
					m.Binaries[k] = e
				}
			}
			_ = json.NewEncoder(w).Encode(m)
		}
	}
	mux.HandleFunc("/latest.json", serve(stable))
	mux.HandleFunc("/dev/latest.json", serve(dev))
	mux.HandleFunc("/download/timewalk_0.2.0", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(binary) })
	return srv
}

func fakeExecutable(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "timewalk")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func manifest(version, sha string) *Manifest {
	return &Manifest{Version: version, Binaries: map[string]BinaryEntry{platformKey(): {URL: "SERVER", SHA256: sha}}}
}

func TestRunReplacesTheBinaryWhenBehind(t *testing.T) {
	setHome(t)
	newBinary := []byte("new-binary")
	m := manifest("0.2.0", sha256Hex(newBinary))
	srv := fixture(t, m, m, newBinary)
	exe := fakeExecutable(t, "old-binary")

	var out bytes.Buffer
	if err := Run(Options{BaseURL: srv.URL, Out: &out, currentVersion: "0.1.0", executablePath: exe}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := "updated timewalk 0.1.0 -> 0.2.0\n"; out.String() != want {
		t.Errorf("out = %q, want %q", out.String(), want)
	}
	if got, _ := os.ReadFile(exe); string(got) != string(newBinary) {
		t.Errorf("exe = %q, want %q", got, newBinary)
	}
	if info, _ := os.Stat(exe); runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
		t.Errorf("exe mode = %o, want 0755", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(exe))
	for _, e := range entries {
		if e.Name() != filepath.Base(exe) && e.Name() != filepath.Base(exe)+".old" {
			t.Errorf("leftover file: %s", e.Name())
		}
	}
}

func TestRunUpToDateLeavesTheBinary(t *testing.T) {
	setHome(t)
	m := manifest("0.2.0", "unused")
	srv := fixture(t, m, m, nil)
	exe := fakeExecutable(t, "original")

	var out bytes.Buffer
	if err := Run(Options{BaseURL: srv.URL, Out: &out, currentVersion: "0.2.0", executablePath: exe}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := "timewalk 0.2.0 is already up to date\n"; out.String() != want {
		t.Errorf("out = %q, want %q", out.String(), want)
	}
	if got, _ := os.ReadFile(exe); string(got) != "original" {
		t.Error("binary changed on an up-to-date run")
	}
}

func TestRunChecksumMismatchLeavesTheBinary(t *testing.T) {
	setHome(t)
	m := manifest("0.2.0", sha256Hex([]byte("something else")))
	srv := fixture(t, m, m, []byte("new-binary"))
	exe := fakeExecutable(t, "original")

	err := Run(Options{BaseURL: srv.URL, Out: &bytes.Buffer{}, currentVersion: "0.1.0", executablePath: exe})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("err = %v, want a checksum mismatch", err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "original" {
		t.Errorf("binary changed after a checksum mismatch: %q", got)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(exe), ".timewalk.update.tmp")); !os.IsNotExist(err) {
		t.Errorf("temp file left behind: %v", err)
	}
}

func TestRunStaleTempFileDoesNotBlock(t *testing.T) {
	setHome(t)
	newBinary := []byte("new-binary")
	m := manifest("0.2.0", sha256Hex(newBinary))
	srv := fixture(t, m, m, newBinary)
	exe := fakeExecutable(t, "old-binary")
	if err := os.WriteFile(filepath.Join(filepath.Dir(exe), ".timewalk.update.tmp"), []byte("partial"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Run(Options{BaseURL: srv.URL, Out: &bytes.Buffer{}, currentVersion: "0.1.0", executablePath: exe}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got, _ := os.ReadFile(exe); string(got) != string(newBinary) {
		t.Errorf("exe = %q, want %q", got, newBinary)
	}
}

func TestRunNoBinaryForThisPlatform(t *testing.T) {
	setHome(t)
	m := &Manifest{Version: "0.2.0", Binaries: map[string]BinaryEntry{"plan9_mips": {URL: "SERVER", SHA256: "x"}}}
	srv := fixture(t, m, m, nil)
	exe := fakeExecutable(t, "original")
	err := Run(Options{BaseURL: srv.URL, Out: &bytes.Buffer{}, currentVersion: "0.1.0", executablePath: exe})
	if err == nil || !strings.Contains(err.Error(), platformKey()) {
		t.Fatalf("err = %v, want one naming %s", err, platformKey())
	}
}

func TestRunCheckReportsAndDoesNotReplace(t *testing.T) {
	setHome(t)
	m := manifest("0.2.0", "unused")
	srv := fixture(t, m, m, nil)
	exe := fakeExecutable(t, "original")

	var out bytes.Buffer
	if err := Run(Options{Check: true, BaseURL: srv.URL, Out: &out, currentVersion: "0.1.0", executablePath: exe}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := "update available: 0.1.0 -> 0.2.0\n"; out.String() != want {
		t.Errorf("out = %q, want %q", out.String(), want)
	}
	if got, _ := os.ReadFile(exe); string(got) != "original" {
		t.Error("binary changed during --check")
	}
}

func TestRunDevChannelReadsTheDevManifestAndIsRemembered(t *testing.T) {
	setHome(t)
	stable := manifest("0.1.0", "unused")
	dev := manifest("0.2.0-dev.3", "unused")
	srv := fixture(t, stable, dev, nil)
	exe := fakeExecutable(t, "original")

	var out bytes.Buffer
	if err := Run(Options{Channel: "dev", Check: true, BaseURL: srv.URL, Out: &out, currentVersion: "0.1.0", executablePath: exe}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := "update available: 0.1.0 -> 0.2.0-dev.3\n"; out.String() != want {
		t.Errorf("out = %q, want %q", out.String(), want)
	}
	// The next run with no --channel stays on dev.
	out.Reset()
	if err := Run(Options{Check: true, BaseURL: srv.URL, Out: &out, currentVersion: "0.1.0", executablePath: exe}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(out.String(), "0.2.0-dev.3") {
		t.Errorf("second run read the stable manifest: %q", out.String())
	}
	home, _ := os.UserHomeDir()
	if data, err := os.ReadFile(filepath.Join(home, ".timewalk", "config.json")); err != nil || !strings.Contains(string(data), `"dev"`) {
		t.Errorf("config.json = %s, %v", data, err)
	}
}

func TestRunNetworkFailureSaysWhatFailed(t *testing.T) {
	setHome(t)
	exe := fakeExecutable(t, "original")
	err := Run(Options{BaseURL: "http://127.0.0.1:1", Out: &bytes.Buffer{}, currentVersion: "0.1.0", executablePath: exe})
	if err == nil || !strings.Contains(err.Error(), "fetch update manifest") {
		t.Fatalf("err = %v", err)
	}
}

func TestResolveChannel(t *testing.T) {
	setHome(t)
	if _, err := resolveChannel("nightly"); err == nil {
		t.Error("resolveChannel(nightly) succeeded")
	}
	if got, err := resolveChannel(""); err != nil || got != "stable" {
		t.Errorf("resolveChannel(\"\") = %q, %v; want stable", got, err)
	}
}

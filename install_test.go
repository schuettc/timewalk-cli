package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A fake timewalk: it logs each call and, for status, says signed in only
// when FAKE_SIGNED_IN=1. The test PATH holds no timewalk, so every line in
// the log was run as the installed $HOME/.local/bin/timewalk.
const fakeTimewalk = `#!/bin/sh
echo "timewalk $*" >> "$FAKE_LOG"
if [ "$1" = status ]; then
  if [ "${FAKE_SIGNED_IN:-}" = 1 ]; then echo "Signed in."; exit 0; fi
  echo "Not signed in."; exit 1
fi
if [ "$1" = login ] && [ "${FAKE_LOGIN_FAIL:-}" = 1 ]; then echo "sign-in timed out"; exit 1; fi
exit 0
`

// A fake claude: it logs each call and prints FAKE_MARKETS and FAKE_PLUGINS
// for the two --json lists; with FAKE_CLAUDE_FAIL=1 every other call fails.
// Like the real one on macOS (Bun's kqueue refuses a terminal device: EINVAL),
// it dies when its stdin is a terminal, so the installer must give it none.
const fakeClaude = `#!/bin/sh
if [ -t 0 ]; then echo "error: EINVAL: invalid argument, kqueue" >&2; exit 1; fi
echo "claude $*" >> "$FAKE_LOG"
case "$*" in
  "plugin marketplace list --json") printf '%s\n' "${FAKE_MARKETS:-[]}" ;;
  "plugin list --json") printf '%s\n' "${FAKE_PLUGINS:-[]}" ;;
  *) if [ "${FAKE_CLAUDE_FAIL:-}" = 1 ]; then exit 1; fi ;;
esac
exit 0
`

type installRun struct {
	home, log string
	out       string
	err       error
}

// How the installer is run.
const (
	noTerminal = ""                                           // output captured: pi's setup prompt, CI
	inTerminal = "sh scripts/install.sh"                      // under a pty
	curlPipe   = "cat scripts/install.sh | sh"                // under a pty, the script on stdin
	noTTY      = "setsid -w sh scripts/install.sh </dev/null" // output a pty, but no controlling terminal
)

// noShell, passed as an env entry, leaves SHELL unset (Docker, env -i, cron).
const noShell = "-SHELL"

// runInstall runs scripts/install.sh against a file:// manifest serving the
// fake timewalk. A how other than noTerminal runs under a pty (util-linux
// script).
func runInstall(t *testing.T, how string, withClaude bool, env ...string) installRun {
	t.Helper()
	tty := how != noTerminal
	if tty && (runtime.GOOS != "linux" || !hasScript()) {
		t.Skip("needs util-linux script on linux")
	}
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	base := filepath.Join(tmp, "base")
	fakebin := filepath.Join(tmp, "fakebin")
	for _, d := range []string{home, base, fakebin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tw := filepath.Join(base, "tw")
	if err := os.WriteFile(tw, []byte(fakeTimewalk), 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(fakeTimewalk))
	manifest := fmt.Sprintf(`{"version":"9.9.9","binaries":{"%s_%s":{"url":"file://%s","sha256":"%s"}}}`,
		runtime.GOOS, runtime.GOARCH, tw, hex.EncodeToString(sum[:]))
	if err := os.WriteFile(filepath.Join(base, "latest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if withClaude {
		if err := os.WriteFile(filepath.Join(fakebin, "claude"), []byte(fakeClaude), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(tmp, "log")

	var cmd *exec.Cmd
	if tty {
		cmd = exec.Command("script", "-qec", how, "/dev/null")
	} else {
		cmd = exec.Command("sh", "scripts/install.sh")
	}
	cmd.Env = []string{
		"HOME=" + home,
		"PATH=" + fakebin + ":/usr/bin:/bin",
		"TIMEWALK_INSTALL_BASE=file://" + base,
		"FAKE_LOG=" + log,
	}
	shell := "SHELL=/bin/bash"
	for _, e := range env {
		if e == noShell {
			shell = ""
			continue
		}
		cmd.Env = append(cmd.Env, e)
	}
	if shell != "" {
		cmd.Env = append(cmd.Env, shell)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return installRun{home: home, log: readLog(t, log), out: strings.ReplaceAll(out.String(), "\r\n", "\n"), err: err}
}

func hasScript() bool {
	_, err := exec.LookPath("script")
	return err == nil
}

func readLog(t *testing.T, path string) string {
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

const bashPathLine = `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc`

func lastLines(s string, n int) []string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) < n {
		return lines
	}
	return lines[len(lines)-n:]
}

// pi's setup prompt and CI run the installer with its output captured: no
// sign-in and no claude, but the exact PATH line.
func TestInstallWithNoTerminalRunsNoSignInOrClaude(t *testing.T) {
	r := runInstall(t, noTerminal, true)
	if r.err != nil {
		t.Fatalf("install: %v\n%s", r.err, r.out)
	}
	if strings.Contains(r.log, "timewalk login") || strings.Contains(r.log, "claude") {
		t.Errorf("log = %q, want no login and no claude", r.log)
	}
	for _, want := range []string{
		"installed timewalk 9.9.9 to " + r.home + "/.local/bin/timewalk\n",
		"To put timewalk on your PATH, run: " + bashPathLine + "\n",
		"next: timewalk login\n",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("output lacks %q:\n%s", want, r.out)
		}
	}
}

func TestInstallInATerminalSignsInAndAddsThePlugin(t *testing.T) {
	r := runInstall(t, inTerminal, true)
	if r.err != nil {
		t.Fatalf("install: %v\n%s", r.err, r.out)
	}
	want := "timewalk status\ntimewalk login\n" +
		"claude plugin marketplace list --json\nclaude plugin marketplace add schuettc/timewalk-cli\n" +
		"claude plugin list --json\nclaude plugin install timewalk@timewalk\n"
	if r.log != want {
		t.Errorf("log =\n%s\nwant\n%s", r.log, want)
	}
	got := lastLines(r.out, 3)
	wantEnd := []string{"Put timewalk on your PATH: " + bashPathLine, "then open a new terminal.", "Restart Claude Code, then ask for a game."}
	if strings.Join(got, "\n") != strings.Join(wantEnd, "\n") {
		t.Errorf("output ends\n%s\nwant\n%s\nfull:\n%s", strings.Join(got, "\n"), strings.Join(wantEnd, "\n"), r.out)
	}
}

// A tester re-running the installer to update.
func TestInstallInATerminalAgainUpdatesThePlugin(t *testing.T) {
	r := runInstall(t, inTerminal, true,
		"FAKE_SIGNED_IN=1",
		`FAKE_MARKETS=[{"name": "timewalk", "source": "github", "repo": "schuettc/timewalk-cli"}]`,
		`FAKE_PLUGINS=[{"id": "timewalk@timewalk", "version": "f3f9797fda2c"}]`)
	if r.err != nil {
		t.Fatalf("install: %v\n%s", r.err, r.out)
	}
	want := "timewalk status\n" +
		"claude plugin marketplace list --json\nclaude plugin marketplace update timewalk\n" +
		"claude plugin list --json\nclaude plugin update timewalk@timewalk\n"
	if r.log != want {
		t.Errorf("log =\n%s\nwant\n%s", r.log, want)
	}
	if !strings.HasSuffix(r.out, "Restart Claude Code, then ask for a game.\n") {
		t.Errorf("output:\n%s", r.out)
	}
}

func TestInstallInATerminalWithoutClaudeCodePointsAtTheGuide(t *testing.T) {
	r := runInstall(t, inTerminal, false)
	if r.err != nil {
		t.Fatalf("install: %v\n%s", r.err, r.out)
	}
	if strings.Contains(r.log, "claude") {
		t.Errorf("log = %q, want no claude", r.log)
	}
	wantEnd := "Then add timewalk to Claude Code (or pi): https://github.com/schuettc/timewalk-cli/blob/main/docs/testers.md\n"
	if !strings.HasSuffix(r.out, wantEnd) {
		t.Errorf("output ends wrong, want %q:\n%s", wantEnd, r.out)
	}
}

// Docker, env -i and cron run with no SHELL: the installer still finishes.
func TestInstallWithNoShellAndNoTerminalStillFinishes(t *testing.T) {
	r := runInstall(t, noTerminal, true, noShell)
	if r.err != nil {
		t.Fatalf("install: %v\n%s", r.err, r.out)
	}
	for _, want := range []string{
		`To put timewalk on your PATH, run: echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.profile` + "\n",
		"next: timewalk login\n",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("output lacks %q:\n%s", want, r.out)
		}
	}
}

// Output to a terminal but no terminal to read (/dev/tty won't open): the
// installer runs as with no terminal instead of dying on the /dev/tty test.
func TestInstallWithNoControllingTerminalRunsAsNonInteractive(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("needs setsid")
	}
	r := runInstall(t, noTTY, true)
	if r.err != nil {
		t.Fatalf("install: %v\n%s", r.err, r.out)
	}
	if strings.Contains(r.log, "timewalk login") || strings.Contains(r.log, "claude") {
		t.Errorf("log = %q, want no login and no claude", r.log)
	}
	if !strings.HasSuffix(r.out, "next: timewalk login\n") {
		t.Errorf("output:\n%s", r.out)
	}
}

// curl | sh: the script is stdin, so everything that reads reads /dev/tty.
func TestInstallFromAPipeInATerminalSignsInAndAddsThePlugin(t *testing.T) {
	r := runInstall(t, curlPipe, true)
	if r.err != nil {
		t.Fatalf("install: %v\n%s", r.err, r.out)
	}
	want := "timewalk status\ntimewalk login\n" +
		"claude plugin marketplace list --json\nclaude plugin marketplace add schuettc/timewalk-cli\n" +
		"claude plugin list --json\nclaude plugin install timewalk@timewalk\n"
	if r.log != want {
		t.Errorf("log =\n%s\nwant\n%s", r.log, want)
	}
	if !strings.HasSuffix(r.out, "Restart Claude Code, then ask for a game.\n") {
		t.Errorf("output:\n%s", r.out)
	}
}

// A refused or unfinished sign-in ends with how to sign in, not "ask for a game".
func TestInstallInATerminalWhenSignInFailsEndsWithTheRetry(t *testing.T) {
	r := runInstall(t, inTerminal, true, "FAKE_LOGIN_FAIL=1")
	if r.err != nil {
		t.Fatalf("install: %v\n%s", r.err, r.out)
	}
	if !strings.Contains(r.log, "claude plugin install timewalk@timewalk") {
		t.Errorf("log = %q, want the plugin added after a failed sign-in", r.log)
	}
	last := lastLines(r.out, 1)[0]
	if last != "To finish, run: "+r.home+"/.local/bin/timewalk login" || strings.Contains(r.out, "ask for a game") {
		t.Errorf("output ends %q:\n%s", last, r.out)
	}
}

// A failing claude plugin command ends with that command to retry, and exits 1.
func TestInstallInATerminalWhenThePluginFailsEndsWithTheRetry(t *testing.T) {
	r := runInstall(t, inTerminal, true, "FAKE_SIGNED_IN=1", "FAKE_CLAUDE_FAIL=1")
	if r.err == nil {
		t.Fatalf("install succeeded with a failing claude plugin command:\n%s", r.out)
	}
	last := lastLines(r.out, 1)[0]
	if last != "To finish, run: claude plugin marketplace add schuettc/timewalk-cli, then restart Claude Code." || strings.Contains(r.out, "ask for a game") {
		t.Errorf("output ends %q:\n%s", last, r.out)
	}
}

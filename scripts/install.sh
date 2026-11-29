#!/bin/sh
# install.sh — installer for the timewalk CLI.
#
#   curl -fsSL https://get.timewalk.gg | sh
#   curl -fsSL https://get.timewalk.gg | sh -s -- --channel dev
#
# Supports macOS and Linux (amd64, arm64). On Windows, use install.ps1.
#
# Run in a terminal, it also signs you in (unless you already are) and, when
# Claude Code is installed, adds or updates the timewalk plugin with
# `claude plugin`. Run with its output captured (pi's setup prompt, CI,
# scripts), it only installs the binary and prints the next steps.
set -eu

BASE="${TIMEWALK_INSTALL_BASE:-https://get.timewalk.gg}"
CHANNEL="stable"

while [ $# -gt 0 ]; do
  case "$1" in
    --channel)
      if [ $# -lt 2 ]; then
        echo "error: --channel requires an argument (stable|dev)" >&2
        exit 1
      fi
      CHANNEL="$2"
      shift 2
      ;;
    --channel=*)
      CHANNEL="${1#--channel=}"
      shift
      ;;
    -h|--help)
      echo "usage: install.sh [--channel stable|dev]"
      exit 0
      ;;
    *)
      echo "unknown option: $1" >&2
      exit 1
      ;;
  esac
done

for tool in curl mktemp; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "error: $tool is required to install timewalk but was not found in PATH" >&2
    exit 1
  fi
done

case "$CHANNEL" in
  stable) MANIFEST_URL="$BASE/latest.json" ;;
  dev)    MANIFEST_URL="$BASE/dev/latest.json" ;;
  *) echo "unknown channel: $CHANNEL (stable|dev)" >&2; exit 1 ;;
esac

OS=$(uname -s | tr '[:upper:]' '[:lower:]')   # darwin|linux
case "$OS" in
  darwin|linux) ;;
  *) echo "unsupported OS: $OS (timewalk supports darwin and linux; use install.ps1 on Windows)" >&2; exit 1 ;;
esac

ARCH=$(uname -m)
case "$ARCH" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "unsupported arch: $ARCH" >&2; exit 1 ;;
esac
KEY="${OS}_${ARCH}"

MANIFEST=$(curl -fsSL "$MANIFEST_URL") || {
  echo "error: could not fetch $MANIFEST_URL — check your network and retry" >&2; exit 1; }

if [ -z "$MANIFEST" ]; then
  echo "error: manifest at $MANIFEST_URL was empty — check your network and retry" >&2
  exit 1
fi

# No jq dependency: extract url and sha256 for our platform key with sed.
ENTRY=$(printf '%s' "$MANIFEST" | tr -d '\n' | sed -n "s/.*\"$KEY\"[^{]*{\([^}]*\)}.*/\1/p")
URL=$(printf '%s' "$ENTRY" | sed -n 's/.*"url"[^"]*"\([^"]*\)".*/\1/p')
SHA=$(printf '%s' "$ENTRY" | sed -n 's/.*"sha256"[^"]*"\([^"]*\)".*/\1/p')
[ -n "$URL" ] && [ -n "$SHA" ] || { echo "no binary for $KEY in manifest" >&2; exit 1; }

TMP=$(mktemp)
trap 'rm -f "$TMP"' EXIT
trap 'rm -f "$TMP"; exit 130' INT TERM

curl -fsSL "$URL" -o "$TMP" || { echo "download failed — retry: curl -fsSL $BASE | sh" >&2; exit 1; }

if [ ! -s "$TMP" ]; then
  echo "error: downloaded file for $KEY is empty — retry: curl -fsSL $BASE | sh" >&2
  exit 1
fi

ACTUAL=$( (shasum -a 256 "$TMP" 2>/dev/null || sha256sum "$TMP" 2>/dev/null) | cut -d' ' -f1 )
if [ -z "$ACTUAL" ]; then
  echo "error: no sha256 tool found (need shasum or sha256sum) — cannot verify download" >&2
  exit 1
fi
[ "$ACTUAL" = "$SHA" ] || { echo "checksum mismatch — aborting" >&2; exit 1; }

DEST="$HOME/.local/bin"
mkdir -p "$DEST" 2>/dev/null || DEST="/usr/local/bin"
mkdir -p "$DEST" 2>/dev/null || {
  echo "error: could not create install directory $DEST — try running with sufficient permissions" >&2
  exit 1
}

if ! install -m 755 "$TMP" "$DEST/timewalk" 2>/dev/null; then
  echo "error: could not install to $DEST/timewalk — try running with sufficient permissions (e.g. sudo)" >&2
  exit 1
fi

# Remember the dev channel, so `timewalk update` stays on it.
if [ "$CHANNEL" = "dev" ]; then "$DEST/timewalk" update --channel dev --check >/dev/null 2>&1 || true; fi

VERSION=$(printf '%s' "$MANIFEST" | tr -d '\n' | sed -n 's/.*"version"[^"]*"\([^"]*\)".*/\1/p')
echo "installed timewalk ${VERSION:-unknown} to $DEST/timewalk"

# Interactive: stdout is a terminal, and stdin is one or /dev/tty opens
# (under `curl | sh` stdin is this script, so prompts read </dev/tty).
interactive() { [ -t 1 ] && { [ -t 0 ] || { true </dev/tty; } 2>/dev/null; }; }

# The exact line that puts $DEST on PATH for the user's shell; empty when it
# is already there.
path_line() {
  case ":$PATH:" in *":$DEST:"*) return 0 ;; esac
  if [ "$DEST" = "$HOME/.local/bin" ]; then dir='$HOME/.local/bin'; else dir="$DEST"; fi
  SH="${SHELL:-}"
  case "${SH##*/}" in
    zsh)  echo "echo 'export PATH=\"$dir:\$PATH\"' >> ~/.zshrc" ;;
    bash) if [ "$OS" = darwin ]; then rc='~/.bash_profile'; else rc='~/.bashrc'; fi
          echo "echo 'export PATH=\"$dir:\$PATH\"' >> $rc" ;;
    fish) echo "fish_add_path $dir" ;;
    *)    echo "echo 'export PATH=\"$dir:\$PATH\"' >> ~/.profile" ;;
  esac
}
PATH_LINE=$(path_line)

if ! interactive; then
  if [ -n "$PATH_LINE" ]; then echo "To put timewalk on your PATH, run: $PATH_LINE"; fi
  echo "next: timewalk login"
  exit 0
fi

SIGNIN_FAILED=""
if ! "$DEST/timewalk" status </dev/tty >/dev/null 2>&1; then
  echo "Signing you in to timewalk: finish in your browser."
  if ! "$DEST/timewalk" login </dev/tty; then
    echo "Sign-in didn't finish. If sign-in is refused, ask the person who invited you to add your email; then run $DEST/timewalk login."
    SIGNIN_FAILED=1
  fi
fi

# plugin_step runs one `claude plugin` command; on failure it says how to
# retry and keeps the command for the last line and the exit status.
# claude gets no input (</dev/null): these commands read none, and on macOS
# Claude Code dies watching a terminal as stdin (EINVAL, kqueue).
PLUGIN_FAILED=""
plugin_step() {
  if ! claude plugin "$@" </dev/null; then
    echo "Adding the timewalk plugin to Claude Code failed: run claude plugin $* to try again."
    PLUGIN_FAILED="claude plugin $*"
  fi
}

HAVE_CLAUDE=""
if command -v claude >/dev/null 2>&1; then
  HAVE_CLAUDE=1
  if claude plugin marketplace list --json </dev/null 2>/dev/null | grep -q '"repo": *"schuettc/timewalk-cli"'; then
    plugin_step marketplace update timewalk
  else
    plugin_step marketplace add schuettc/timewalk-cli
  fi
  if [ -z "$PLUGIN_FAILED" ]; then
    if claude plugin list --json </dev/null 2>/dev/null | grep -q '"id": *"timewalk@timewalk"'; then
      plugin_step update timewalk@timewalk
    else
      plugin_step install timewalk@timewalk
    fi
  fi
fi

if [ -n "$PATH_LINE" ]; then
  echo "Put timewalk on your PATH: $PATH_LINE"
  echo "then open a new terminal."
fi
if [ -z "$HAVE_CLAUDE" ]; then
  echo "Then add timewalk to Claude Code (or pi): https://github.com/schuettc/timewalk-cli/blob/main/docs/testers.md"
elif [ -z "$SIGNIN_FAILED" ] && [ -z "$PLUGIN_FAILED" ]; then
  echo "Restart Claude Code, then ask for a game."
fi
# A step that failed ends the run with how to finish it.
if [ -n "$SIGNIN_FAILED" ]; then echo "To finish, run: $DEST/timewalk login"; fi
if [ -n "$PLUGIN_FAILED" ]; then
  echo "To finish, run: $PLUGIN_FAILED, then restart Claude Code."
  exit 1
fi

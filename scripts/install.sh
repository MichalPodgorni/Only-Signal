#!/usr/bin/env bash
# Installs only-signal for the current user. No root needed.
set -euo pipefail
cd "$(dirname "$0")/.."

SIGNAL_CLI_VERSION=0.14.11
SIGNAL_CLI_SHA256=ec27e647a24fc308fa538bdedc5e47bb3029d4736993f3a067e5ffa3b834310a

bin="$HOME/.local/bin"
units="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
apps="${XDG_DATA_HOME:-$HOME/.local/share}/applications"

# Also when the source changed since, or an update would install the old program again.
if [[ ! -x only-signal || -n "$(find cmd internal go.mod go.sum -newer only-signal -print -quit 2>/dev/null)" ]]; then
  command -v go >/dev/null || { echo "Go is needed to build only-signal: https://go.dev/dl/" >&2; exit 1; }
  echo "Building only-signal..."
  make build
fi

mkdir -p "$bin" "$units" "$apps"
# The service may only write to these two, so they have to exist before it starts.
config="${XDG_CONFIG_HOME:-$HOME/.config}/only-signal"
data="${XDG_DATA_HOME:-$HOME/.local/share}/only-signal"
(umask 077 && mkdir -p "$config" "$data")

if ! command -v signal-cli >/dev/null && [[ ! -x "$bin/signal-cli" ]]; then
  if [[ "$(uname -sm)" != "Linux x86_64" ]]; then
    echo "Install signal-cli $SIGNAL_CLI_VERSION or newer first: https://github.com/AsamK/signal-cli" >&2
    exit 1
  fi
  echo "Downloading signal-cli $SIGNAL_CLI_VERSION (about 120 MB)..."
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  curl -fL --proto '=https' -o "$tmp/signal-cli.tar.gz" \
    "https://github.com/AsamK/signal-cli/releases/download/v$SIGNAL_CLI_VERSION/signal-cli-$SIGNAL_CLI_VERSION-Linux-native.tar.gz"
  echo "$SIGNAL_CLI_SHA256  $tmp/signal-cli.tar.gz" | sha256sum --check --quiet
  mkdir "$tmp/out"
  tar -xzf "$tmp/signal-cli.tar.gz" -C "$tmp/out" --no-same-owner
  found="$(find "$tmp/out" -type f -name signal-cli -print -quit)"
  [[ -n "$found" ]] || { echo "signal-cli was not in the download" >&2; exit 1; }
  install -m 755 "$found" "$bin/signal-cli"
fi

install -m 755 only-signal "$bin/only-signal"
sed "s|^ReadWritePaths=.*|ReadWritePaths=\"$data\" \"$config\"|" packaging/only-signal.service > "$units/only-signal.service"
chmod 644 "$units/only-signal.service"
sed "s|^Exec=.*|Exec=\"$bin/only-signal\" open|" packaging/only-signal.desktop > "$apps/only-signal.desktop"

command -v ffmpeg >/dev/null || echo "Tip: install ffmpeg, or voice messages will arrive as plain audio files."

systemctl --user daemon-reload
systemctl --user enable only-signal.service
systemctl --user restart only-signal.service

echo
echo "Installed and running. Open the control panel with:"
echo "  $bin/only-signal open"

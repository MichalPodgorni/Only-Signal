#!/usr/bin/env bash
# Removes the program. Your accounts and chats stay until you delete them yourself.
set -euo pipefail
systemctl --user disable --now only-signal.service 2>/dev/null || true
rm -f "$HOME/.local/bin/only-signal" \
  "${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/only-signal.service" \
  "${XDG_DATA_HOME:-$HOME/.local/share}/applications/only-signal.desktop"
systemctl --user daemon-reload
echo "Removed. Still on disk:"
echo "  ${XDG_DATA_HOME:-$HOME/.local/share}/only-signal   (accounts; disconnect them in the panel before deleting)"
echo "  ${XDG_CONFIG_HOME:-$HOME/.config}/only-signal"
echo "  $HOME/.local/bin/signal-cli"

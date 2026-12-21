#!/usr/bin/env bash
# Opens the control panel of a bridge that runs in Docker on another machine.
#
#   scripts/remote-panel.sh user@server
#
# The panel only listens on the server's own 127.0.0.1, so this carries it through
# SSH to this computer, asks the bridge for a one-time link and opens it here.
# Set DOCKER="sudo docker" if your user on the server isn't allowed to use docker,
# and LOCAL_PORT if 18377 is taken on this computer.
set -euo pipefail

host="${1:?usage: $0 user@server}"
docker="${DOCKER:-docker}"
port="${LOCAL_PORT:-18377}"
sock="$(mktemp -u "${XDG_RUNTIME_DIR:-/tmp}/only-signal-ssh.XXXXXX")"

ssh -f -N -M -S "$sock" -o ExitOnForwardFailure=yes -L "127.0.0.1:$port:127.0.0.1:8377" "$host"
trap 'ssh -S "$sock" -O exit "$host" 2>/dev/null' EXIT

link="$(ssh -S "$sock" "$host" "$docker exec only-signal only-signal url")"
link="${link/127.0.0.1:8377/127.0.0.1:$port}"
xdg-open "$link" 2>/dev/null || echo "Open this in your browser: $link"
read -rp "The panel is open. Press Enter to close it. "

#!/usr/bin/env bash
# Run only during an assigned native acceptance slot, from an unlocked desktop.
set -euo pipefail
umask 077
scripts=$(cd "$(dirname "$0")" && pwd -P)
exec python3 -I -B "$scripts/macos_widget_acceptance.py" "$@"

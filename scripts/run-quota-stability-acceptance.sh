#!/usr/bin/env bash
# Run native commands only in the authorized A8 session.
set -euo pipefail
umask 077
scripts=$(cd "$(dirname "$0")" && pwd -P)
exec /usr/local/bin/python3 -I -B "$scripts/quota_stability_acceptance.py" "$@"

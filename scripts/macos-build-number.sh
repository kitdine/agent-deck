#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 ]]; then
  echo "usage: macos-build-number.sh <tag>" >&2
  exit 2
fi

tag=$1
if [[ ! $tag =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.(0|[1-9][0-9]*))?$ ]]; then
  echo "expected a stable or rc.N semantic version tag: $tag" >&2
  exit 2
fi

major=${BASH_REMATCH[1]}
minor=${BASH_REMATCH[2]}
patch=${BASH_REMATCH[3]}
rc=${BASH_REMATCH[5]:-}
if [[ ${#minor} -gt 2 || ${#patch} -gt 2 ]]; then
  echo "minor and patch must be in 0–99: $tag" >&2
  exit 2
fi
if [[ -n $rc && (${#rc} -gt 2 || $rc -lt 1 || $rc -gt 98) ]]; then
  echo "release candidate number must be in 1–98: $tag" >&2
  exit 2
fi

suffix=${rc:-99}
if [[ $major == 0 ]]; then
  printf '%s\n' "$((minor * 10000 + patch * 100 + suffix))"
else
  # Append the three two-digit slots without overflowing shell arithmetic.
  printf -v build '%s%02d%02d%02d' "$major" "$minor" "$patch" "$suffix"
  # Sparkle's standard version comparator compares numeric parts as signed 64-bit integers.
  LC_ALL=C
  if [[ ${#build} -gt 19 || (${#build} -eq 19 && $build > 9223372036854775807) ]]; then
    echo "build number is too large for Sparkle: $tag" >&2
    exit 2
  fi
  printf '%s\n' "$build"
fi

#!/usr/bin/env bash
set -euo pipefail

# Removes the LaunchServices registrations of bundles the caller has just
# produced, with the extensions inside them. Each argument is one bundle of a
# build configuration, or a temporary XCTest root, which belongs to one run and
# is searched for bundles. Other bundles of the same products directory, and an
# installed copy, are never touched. A failure of the registration tool is
# ignored: the caller's result does not depend on it.
#
#   AGENTDECK_LSREGISTER  LaunchServices registration tool

lsregister=${AGENTDECK_LSREGISTER:-/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister}
for target in "$@"; do
  case "$target" in
  /*) ;;
  *) echo "refusing a relative path: $target" >&2; exit 2 ;;
  esac
  [[ -d $target && ! -L $target ]] || continue
  target=$(cd "$target" && pwd -P)
  case "$target" in
  */DerivedData/Build/Products/*/*/*) echo "refusing a path inside a bundle: $target" >&2; exit 2 ;;
  */DerivedData/Build/Products/*/*.app | */DerivedData/Build/Products/*/*.appex) ;;
  /private/tmp/agentdeck-macos-xctest.*) ;;
  *) echo "refusing a path that is not a build product: $target" >&2; exit 2 ;;
  esac
  [[ -x $lsregister ]] || continue
  find "$target" -type d \( -name '*.app' -o -name '*.appex' \) -print0 |
    while IFS= read -r -d '' bundle; do
      "$lsregister" -u "$bundle" >/dev/null 2>&1 || true
    done
done

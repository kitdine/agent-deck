#!/usr/bin/env bash

# The helper is shared across product roots in one worktree. The product root
# can also be shared across worktrees. Keep both locks in the shell until its
# EXIT trap finishes.
lock_macos_build() {
  local repo_root=$1 product_root=$2
  mkdir -p "$repo_root/apps/macos/build" "$product_root"
  macos_locked_helper=$(cd "$repo_root/apps/macos/build" && pwd -P)
  macos_locked_products=$(cd "$product_root" && pwd -P)
  if [[ ${AGENTDECK_MACOS_LOCKED_HELPER_ROOT:-} == "$macos_locked_helper" &&
        ${AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT:-} == "$macos_locked_products" ]] &&
     ( : >&8 && : >&9 ) 2>/dev/null; then
    return
  fi
  exec 8>"$macos_locked_helper/.agentdeck-worktree.lock"
  lock_macos_fd 8 worktree "$macos_locked_helper"
  exec 9>"$macos_locked_products/.agentdeck-products.lock"
  lock_macos_fd 9 "product root" "$macos_locked_products"
}

lock_macos_fd() {
  local fd=$1 label=$2 root=$3 code
  /usr/bin/lockf -s -t 0 "$fd" && return 0
  code=$?
  if [[ $code -eq 75 ]]; then
    printf 'Another AgentDeck macOS build or test holds the %s lock for %s. Retry after it finishes.\n' "$label" "$root" >&2
  else
    printf 'Cannot acquire the AgentDeck macOS %s lock for %s (lockf exit %s).\n' "$label" "$root" "$code" >&2
  fi
  return "$code"
}

# Xcode and helper tools can launch processes that outlive the command.
macos_child() {
  "$@" 8>&- 9>&-
}

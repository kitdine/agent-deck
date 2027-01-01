#!/bin/bash
# Synthetic app-server. Only the isolated fixture creates an executable copy.
set -eu
[[ ${1:-} == app-server && $HOME == /private/tmp/agentdeck-menubar-acceptance.*/home ]] || exit 1
IFS= read -r mode < "$HOME/codex-mode.json"
account=fixture-a
email=fixture-a@example.test
usage_account=$account
[[ $mode != *codex-b* ]] || { account=fixture-b; email=fixture-b@example.test; usage_account=$account; }
[[ $mode != *codex-conflict* ]] || usage_account=fixture-other
while IFS= read -r line; do
  case "$line" in
  *'"method":"initialize"'*)
    printf '%s\n' '{"id":1,"result":{}}' ;;
  *account/rateLimits/read*)
    if [[ $mode == *codex-fail* ]]; then
      printf '%s\n' '{"id":2,"error":{"code":-32000,"message":"synthetic failure"}}'
    elif [[ $mode == *codex-empty* ]]; then
      printf '{"id":2,"result":{"accountId":"%s","rateLimitsByLimitId":{}}}\n' "$usage_account"
    else
      printf '{"id":2,"result":{"accountId":"%s","rateLimits":{"planType":"prolite","primary":{"usedPercent":0,"windowDurationMins":300},"secondary":{"usedPercent":82,"windowDurationMins":10080}}}}\n' "$usage_account"
    fi ;;
  *account/read*)
    if [[ $mode == *codex-signout* ]]; then
      printf '%s\n' '{"id":3,"result":{"requiresOpenaiAuth":true,"account":null}}'
    else
      printf '{"id":3,"result":{"requiresOpenaiAuth":true,"account":{"type":"chatgpt","email":"%s","planType":"prolite"},"workspaceRouting":{"chatgptAccountId":"%s"}}}\n' "$email" "$account"
    fi ;;
  esac
done

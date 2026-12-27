#!/usr/bin/env bash
# Frozen real-data acceptance corpus. See .agent-instructions/project-rules.md,
# "Real acceptance corpus". The corpus lives outside Git and never enters CI.
#
#   real-corpus.sh freeze              Copy the whitelisted live sources into a new read-only snapshot.
#   real-corpus.sh verify [ID]         Check a snapshot against its manifest.
#   real-corpus.sh clone  [ID] DEST [--with-state]
#                                      Make a disposable writable working copy (APFS clone).
#   real-corpus.sh baseline [ID]       (Re)compute the independent raw-fact baseline.
#   real-corpus.sh list                List snapshots.
#
# ID defaults to the newest snapshot. AGENTDECK_CORPUS_ROOT overrides ~/.agentdeck-corpus.
# Live sources are only read: files are cloned with cp -c and every SQLite check
# runs on a private clone, never on the live file.
set -euo pipefail
umask 077

root=${AGENTDECK_CORPUS_ROOT:-$HOME/.agentdeck-corpus}
src_home=${AGENTDECK_CORPUS_SOURCE_HOME:-$HOME}

die() { echo "real-corpus: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null || die "missing tool: $1"; }

resolve() {
  local id=${1:-}
  if [[ -z "$id" || "$id" == latest ]]; then
    id=$(find "$root" -mindepth 1 -maxdepth 1 -type d -name '20*' 2>/dev/null | sort |
      while read -r d; do if is_sealed "$d"; then echo "$d"; fi; done | tail -1)
    [[ -n "$id" ]] || die "no sealed snapshot under $root"
    id=$(basename "$id")
  fi
  is_sealed "$root/$id" || die "not a sealed snapshot: $root/$id"
  printf '%s\n' "$root/$id"
}

# A snapshot counts only once sealing finished: the top directory is flagged
# last, after its contents, so an in-progress freeze is never accepted.
is_sealed() { [[ -f "$1/corpus.json" ]] && [[ "$(stat -f %Sf "$1")" == *uchg* ]]; }

# clone_path SRC DEST: copy-on-write clone of a file or directory tree, keeping
# relative layout. Missing sources are recorded, not fatal.
clone_path() {
  local src=$1 dest=$2
  if [[ ! -e "$src" ]]; then
    echo "absent: ${src#"$src_home"/}" >>"$snap/.absent"
    return 0
  fi
  mkdir -p "$(dirname "$dest")"
  /bin/cp -c -R -p "$src" "$dest"
}

# Copy a SQLite database with its -wal/-shm so the corpus keeps the live shape,
# then prove the trio is consistent on a private scratch clone. Retries cover
# a writer committing between the three copies.
clone_sqlite() {
  local src=$1 dest=$2 attempt check
  [[ -e "$src" ]] || { echo "absent: ${src#"$src_home"/}" >>"$snap/.absent"; return 0; }
  mkdir -p "$(dirname "$dest")"
  for attempt in 1 2 3 4 5; do
    rm -f "$dest" "$dest-wal" "$dest-shm"
    local s
    for s in "" -wal -shm; do
      if [[ -e "$src$s" ]]; then /bin/cp -c -p "$src$s" "$dest$s"; fi
    done
    check=$(mktemp -d "$work/sqlcheck.XXXXXX")
    for s in "" -wal -shm; do
      if [[ -e "$dest$s" ]]; then /bin/cp -c "$dest$s" "$check/db$s"; fi
    done
    if [[ "$(sqlite3 "$check/db" 'PRAGMA quick_check;' 2>/dev/null | head -1)" == ok ]]; then
      rm -rf "$check"
      return 0
    fi
    rm -rf "$check"
    sleep 2
  done
  die "inconsistent SQLite copy after retries: ${src#"$src_home"/}"
}

# Antigravity root whitelist: exactly the tree shape AgentDeck admits
# (internal/platform/antigravity.go AntigravityPathKind). Agent scratch files,
# credentials, binaries, caches, crash dumps and daemon state stay out.
clone_agy_root() {
  local from=$1 to=$2 conv log
  [[ -d "$from" ]] || return 0
  mkdir -p "$to"
  clone_sqlite "$from/conversation_summaries.db" "$to/conversation_summaries.db"
  if [[ -f "$from/settings.json" ]]; then clone_path "$from/settings.json" "$to/settings.json"; fi
  if [[ -f "$from/cache/onboarding.json" ]]; then clone_path "$from/cache/onboarding.json" "$to/cache/onboarding.json"; fi
  if [[ -d "$from/conversations" ]]; then
    mkdir -p "$to/conversations"
    find "$from/conversations" -mindepth 1 -maxdepth 1 -type f -print0 | while IFS= read -r -d '' conv; do
      /bin/cp -c -p "$conv" "$to/conversations/"
    done
  fi
  if [[ -d "$from/brain" ]]; then
    find "$from/brain" -mindepth 4 -maxdepth 4 -type f -path '*/.system_generated/logs/*' \
      \( -name transcript.jsonl -o -name transcript_full.jsonl \) -print0 |
      while IFS= read -r -d '' log; do clone_path "$log" "$to/${log#"$from"/}"; done
  fi
}

# T3 records are kept only as a cross-check reference: provider, thread, turn
# and run projections. Auth, pairing, device, webhook and settings tables are
# never copied.
t3_tables=(orchestration_v2_projection_threads orchestration_v2_projection_provider_threads
  orchestration_v2_projection_provider_turns orchestration_v2_projection_provider_sessions
  orchestration_v2_projection_provider_session_bindings orchestration_v2_projection_runs
  orchestration_v2_projection_run_attempts orchestration_v2_projection_subagents
  orchestration_v2_projection_turn_item_counts orchestration_v2_projection_thread_item_counts)

export_t3_reference() {
  local db=$src_home/.t3/userdata/statev2.sqlite out=$snap/reference/t3-projections.sqlite tmp t sql=""
  [[ -e "$db" ]] || { echo "absent: .t3/userdata/statev2.sqlite" >>"$snap/.absent"; return 0; }
  mkdir -p "$snap/reference"
  tmp=$(mktemp -d "$work/t3.XXXXXX")
  local s
  for s in "" -wal -shm; do if [[ -e "$db$s" ]]; then /bin/cp -c "$db$s" "$tmp/db$s"; fi; done
  for t in "${t3_tables[@]}"; do
    if [[ -n "$(sqlite3 "$tmp/db" "select 1 from sqlite_master where type='table' and name='$t'")" ]]; then
      sql+="CREATE TABLE out.$t AS SELECT * FROM main.$t;"
    fi
  done
  sqlite3 "$tmp/db" "ATTACH '$out' AS out; $sql"
  chflags -R nouchg "$tmp"; rm -rf "$tmp"
}

clone_agentdeck_state() {
  local from=$src_home/.agentdeck to=$snap/state/.agentdeck f
  [[ -d "$from" ]] || return 0
  mkdir -p "$to"
  clone_sqlite "$from/agentdeck.sqlite3" "$to/agentdeck.sqlite3"
  clone_sqlite "$from/sessions.sqlite3" "$to/sessions.sqlite3"
  # Telemetry: the journal segments and the recorded Codex config only. The
  # receiver token and listener/receiver bindings are credentials or live
  # endpoints and stay out.
  if [[ -d "$from/telemetry/journal" ]]; then
    mkdir -p "$to/telemetry/journal"
    find "$from/telemetry/journal" -maxdepth 1 -type f -name 'seg-*.jsonl' -print0 |
      while IFS= read -r -d '' f; do /bin/cp -c -p "$f" "$to/telemetry/journal/"; done
  fi
  for f in telemetry/codex-config.json scan-receipts.json desktop-derived-cache.json desktop-serving-snapshot.json; do
    if [[ -e "$from/$f" ]]; then clone_path "$from/$f" "$to/$f"; fi
  done
}

# Read-only plus the user-immutable flag: even the owner cannot change, add or
# delete files by accident. Removing a snapshot needs chflags -R nouchg first.
seal_contents() {
  find "$1" -mindepth 1 -exec chmod a-w {} +
  find "$1" -mindepth 1 -exec chflags uchg {} +
}
seal() { seal_contents "$1"; chmod a-w "$1"; chflags uchg "$1"; }

write_manifest() {
  (cd "$snap" && find . -type f ! -name MANIFEST.sha256 ! -name corpus.json ! -name baseline.json -print0 |
    sort -z | xargs -0 shasum -a 256) >"$snap/MANIFEST.sha256"
}

cmd_freeze() {
  need jq; need sqlite3; need shasum
  local id
  id=$(date +%Y%m%dT%H%M%S)
  mkdir -p "$root"; chmod 700 "$root"
  # mkdir is the reservation: a concurrent freeze in the same second fails
  # here, before it owns anything, and its cleanup never touches this path.
  # Work happens in a hidden staging directory that discovery ignores; it is
  # published under its ID only after its contents are sealed.
  [[ ! -e "$root/$id" ]] || die "snapshot $id already exists; retry"
  mkdir "$root/.staging-$id" || die "snapshot $id is already being frozen; retry"
  snap=$root/.staging-$id
  work=$(mktemp -d "${TMPDIR:-/tmp}/real-corpus.XXXXXX")
  sealed=0
  # An unsealed partial snapshot this process reserved is removed: only
  # sealed snapshots may exist.
  trap 'rm -rf "$work"; if [[ ${sealed:-1} == 0 && -n "${snap:-}" && -d "$snap" ]]; then chflags -R nouchg "$snap"; chmod -R u+w "$snap"; rm -rf "$snap"; fi' EXIT
  local h=$snap/home started
  started=$(date -u +%FT%TZ)

  clone_path "$src_home/.codex/sessions" "$h/.codex/sessions"
  clone_path "$src_home/.codex/archived_sessions" "$h/.codex/archived_sessions"
  clone_path "$src_home/.codex/session_index.jsonl" "$h/.codex/session_index.jsonl"
  clone_path "$src_home/.claude/projects" "$h/.claude/projects"

  local r
  for r in antigravity-cli antigravity antigravity-ide; do
    clone_agy_root "$src_home/.gemini/$r" "$h/.gemini/$r"
  done
  # T3 runs Antigravity through ACP with a private home per instance; it does
  # not write to ~/.gemini. Keep the instance path so ACP discovery sees the
  # real layout.
  local inst rel
  for inst in "$src_home"/.t3/userdata/providers/antigravity/*/antigravity-acp; do
    [[ -d "$inst" ]] || continue
    rel=${inst#"$src_home"/}
    clone_agy_root "$inst" "$h/$rel"
  done

  clone_agentdeck_state
  export_t3_reference

  # Refuse to seal anything that looks like a credential.
  local leaked
  leaked=$(cd "$snap" && find . -type f \( -iname '*oauth*' -o -iname '*token*' -o -name '*.key' -o -name 'auth.json' -o -iname '*credential*' -o -iname '*secret*' \) )
  [[ -z "$leaked" ]] || die "credential-like files in snapshot, not sealed: $leaked"

  jq -n --arg id "$id" --arg started "$started" --arg sealed "$(date -u +%FT%TZ)" \
    --arg host "$(scutil --get LocalHostName 2>/dev/null || hostname -s)" \
    --rawfile absent <(cat "$snap/.absent" 2>/dev/null || true) \
    --arg source_home "$src_home" \
    '{id:$id, started:$started, sealed:$sealed, host:$host, source_home:$source_home,
      layout:{home:"home/ — use as HOME", state:"state/.agentdeck — prior AgentDeck state for upgrade runs", reference:"reference/ — T3 projections, cross-check only"},
      absent:($absent|split("\n")|map(select(.!="")))}' >"$snap/corpus.json"
  rm -f "$snap/.absent"
  write_manifest
  baseline_at "$snap"
  seal_contents "$snap"
  mv "$snap" "$root/$id" || die "could not publish snapshot $id"
  snap=$root/$id
  sealed=1
  chmod a-w "$snap"; chflags uchg "$snap"
  echo "sealed $snap"
}

cmd_verify() {
  local s; s=$(resolve "${1:-}")
  (cd "$s" && shasum -a 256 -c --quiet MANIFEST.sha256) && echo "ok $(basename "$s")"
}

cmd_clone() {
  local with_state="" a
  local -a pos=()
  for a in "$@"; do
    if [[ "$a" == --with-state ]]; then with_state=1; else pos+=("$a"); fi
  done
  local id dest
  case ${#pos[@]} in
    1) id=""; dest=${pos[0]} ;;
    2) id=${pos[0]}; dest=${pos[1]} ;;
    *) die "usage: clone [ID] DEST [--with-state]" ;;
  esac
  [[ ! -e "$dest" ]] || die "destination exists: $dest"
  local s
  s=$(resolve "$id") || exit 1
  mkdir -p "$dest"
  dest=$(cd "$dest" && pwd -P)
  /bin/cp -c -R "$s/home" "$dest/home"
  chflags -R nouchg "$dest"; chmod -R u+w "$dest"
  local partial=""
  if [[ -n "$with_state" ]]; then
    # An upgrade clone without its prior databases would silently become a
    # clean install and skip the migration it is meant to exercise.
    local need
    for need in agentdeck.sqlite3 sessions.sqlite3; do
      if [[ ! -s "$s/state/.agentdeck/$need" ]]; then
        partial+="state/.agentdeck/$need: missing from the snapshot; not an upgrade starting state"$'\n'
      fi
    done
  fi
  if [[ -n "$with_state" && -d "$s/state/.agentdeck" ]]; then
    /bin/cp -c -R "$s/state/.agentdeck" "$dest/home/.agentdeck"
    chflags -R nouchg "$dest/home/.agentdeck"; chmod -R u+w "$dest/home/.agentdeck"
    chmod 700 "$dest/home/.agentdeck"
    # scan-receipts.json is a transient runtime journal bound to the original
    # state root's state_id; carrying it into a relocated clone makes
    # scanruntime refuse foreign-root receipts on startup.
    rm -f "$dest/home/.agentdeck/scan-receipts.json"
    relocate_state "$s" "$dest"
  fi
  # An Antigravity summary may name its root by absolute path (cli-design
  # allows it). Such a value still points at the frozen home and AgentDeck
  # rejects that whole summary DB under the clone's HOME. A summary DB that
  # cannot be inspected is not a confirmed zero either. The data stays as
  # frozen, so the clone is marked partial and the command fails: it must not
  # pass as full Antigravity acceptance.
  local db abs
  while IFS= read -r -d '' db; do
    if ! abs=$(sqlite3 "$db" "select count(*) from conversation_summaries where substr(app_data_dir,1,1)='/'" 2>/dev/null) || [[ ! "$abs" =~ ^[0-9]+$ ]]; then
      partial+="${db#"$dest"/}: summary DB could not be inspected"$'\n'
    elif [[ "$abs" != 0 ]]; then
      partial+="${db#"$dest"/}: $abs absolute app_data_dir value(s); unreadable under this clone's HOME"$'\n'
    fi
  done < <(find "$dest/home" -name conversation_summaries.db -print0)
  echo "corpus=$(basename "$s")"
  echo "HOME=$dest/home"
  echo "state-dir=$dest/home/.agentdeck"
  if [[ -n "$partial" ]]; then
    printf '%s' "$partial" >"$dest/PARTIAL"
    printf 'PARTIAL: coverage is incomplete in this clone (see %s):\n%s' "$dest/PARTIAL" "$partial" >&2
    exit 3
  fi
}

# Prior AgentDeck state stores absolute source paths under the frozen home.
# Left alone they would make acceptance open live files. In the disposable
# clone only, every column named path or *_path that starts with the frozen
# home is rewritten to the clone's home, in ordinary tables and in FTS5
# tables (session_documents keys documents by source_path, so it must stay
# in step with session_metadata). Afterwards any absolute value outside
# the clone's home, whatever its origin, marks the clone partial; values that
# are not absolute paths (such as otel: identities) are not files and pass.
# Project directories and document text are content, not sources, and stay.
relocate_state() {
  local s=$1 dest=$2 old new db cols t c left sql
  old=$(jq -r '.source_home // empty' "$s/corpus.json")
  [[ -n "$old" ]] || old=$HOME
  new=$dest/home
  for db in "$dest/home/.agentdeck"/*.sqlite3; do
    [[ -s "$db" ]] || continue
    if ! cols=$(sqlite3 "$db" "select m.name, p.name from sqlite_master m, pragma_table_info(m.name) p
        where m.type='table' and m.name not like 'sqlite_%'
          and (m.sql not like '%VIRTUAL TABLE%' or m.sql like '%USING fts5%')
          and (p.name = 'path' or p.name like '%\_path' escape '\')"); then
      partial+="${db#"$dest"/}: schema could not be inspected for source paths"$'\n'
      continue
    fi
    sql="BEGIN;"
    while IFS='|' read -r t c; do
      [[ -n "$t" ]] || continue
      sql+="UPDATE \"$t\" SET \"$c\" = '$new' || substr(\"$c\", $(( ${#old} + 1 ))) WHERE substr(\"$c\", 1, $(( ${#old} + 1 ))) = '$old/';"
    done <<<"$cols"
    sql+="COMMIT;"
    if ! sqlite3 "$db" "$sql"; then
      partial+="${db#"$dest"/}: source path relocation failed"$'\n'
      continue
    fi
    while IFS='|' read -r t c; do
      [[ -n "$t" ]] || continue
      if ! left=$(sqlite3 "$db" "select count(*) from \"$t\" where substr(\"$c\", 1, 1) = '/' and substr(\"$c\", 1, $(( ${#new} + 1 ))) <> '$new/'"); then
        left=unknown
      fi
      if [[ "$left" != 0 ]]; then partial+="${db#"$dest"/}: $t.$c has file paths outside the clone ($left)"$'\n'; fi
    done <<<"$cols"
  done
}

# Independent raw facts. Deliberately shares no code with AgentDeck: a mismatch
# is a question to explain, not automatically an AgentDeck defect.
cmd_baseline() {
  local s
  s=$(resolve "${1:-}") || exit 1
  [[ -n "$s" ]] || die "no snapshot resolved"
  baseline_at "$s"
}

baseline_at() {
  need jq; need sqlite3
  local s=$1
  [[ -n "$s" && -d "$s/home" ]] || die "baseline: not a snapshot directory: ${s:-<empty>}"
  local h=$s/home tmp
  tmp=$(mktemp -d "${TMPDIR:-/tmp}/real-corpus-baseline.XXXXXX")

  # Codex: per rollout, sum last_token_usage over token_count events.
  local codex_files
  codex_files=$(find "$h/.codex" -type f \( -name '*.jsonl' -o -name '*.jsonl.zst' \) ! -name session_index.jsonl 2>/dev/null || true)
  printf '%s\n' "$codex_files" | while IFS= read -r f; do
    [[ -n "$f" ]] || continue
    if [[ "$f" == *.zst ]]; then zstd -dcq "$f"; else cat "$f"; fi |
      jq -R -c 'fromjson? | select(.type=="event_msg" and .payload.type=="token_count" and .payload.info.last_token_usage != null)
        | .payload.info.last_token_usage | [.input_tokens//0, .cached_input_tokens//0, .output_tokens//0, .reasoning_output_tokens//0]'
  done | awk -F'[][,]' '{n++; a+=$2; b+=$3; c+=$4; d+=$5} END {printf "{\"token_count_events\":%d,\"input\":%d,\"cached_input\":%d,\"output\":%d,\"reasoning_output\":%d}\n", n,a,b,c,d}' >"$tmp/codex.json"

  # Claude: assistant usage, de-duplicated by message id + request id.
  { find "$h/.claude/projects" -type f -name '*.jsonl' -print0 2>/dev/null || true; } | xargs -0 cat |
    jq -R -r 'fromjson? | select(.type=="assistant" and .message.usage != null and .message.id != null)
      | [(.message.id + "/" + (.requestId // "")), (.message.usage.input_tokens//0), (.message.usage.output_tokens//0),
         (.message.usage.cache_creation_input_tokens//0), (.message.usage.cache_read_input_tokens//0)] | @tsv' |
    sort -u -t$'\t' -k1,1 |
    awk -F'\t' '{n++; a+=$2; b+=$3; c+=$4; d+=$5} END {printf "{\"messages\":%d,\"input\":%d,\"output\":%d,\"cache_creation\":%d,\"cache_read\":%d}\n", n,a,b,c,d}' >"$tmp/claude.json"

  # Antigravity roots, native and T3 ACP.
  local agy="[]" r db rows conv brain kind
  while IFS= read -r r; do
    [[ -n "$r" ]] || continue
    conv=$(find "$r/conversations" -type f -name '*.db' 2>/dev/null | wc -l | tr -d ' ' || true)
    brain=$(find "$r/brain" -mindepth 1 -maxdepth 1 -type d 2>/dev/null | wc -l | tr -d ' ' || true)
    rows=null
    if [[ -e "$r/conversation_summaries.db" ]]; then
      db=$(mktemp -d "$tmp/agy.XXXXXX")
      local x; for x in "" -wal -shm; do if [[ -e "$r/conversation_summaries.db$x" ]]; then /bin/cp -c "$r/conversation_summaries.db$x" "$db/s.db$x"; chflags nouchg "$db/s.db$x"; chmod u+w "$db/s.db$x"; fi; done
      rows=$(sqlite3 "$db/s.db" "select name from sqlite_master where type='table'" |
        while read -r t; do printf '{"%s":%s}\n' "$t" "$(sqlite3 "$db/s.db" "select count(*) from \"$t\"")"; done | jq -s 'add // {}')
    fi
    kind=native; if [[ "$r" == */.t3/* ]]; then kind=t3-acp; fi
    agy=$(jq -c --arg root "${r#"$h"/}" --arg kind "$kind" --argjson conv "$conv" --argjson brain "$brain" --argjson rows "${rows:-null}" \
      '. + [{root:$root, kind:$kind, conversation_dbs:$conv, brain_dirs:$brain, summary_rows:$rows}]' <<<"$agy")
  done < <({ find "$h/.gemini" -mindepth 1 -maxdepth 1 -type d \( -name 'antigravity-cli' -o -name 'antigravity' -o -name 'antigravity-ide' \) || true
             find "$h/.t3" -type d -name 'antigravity-acp' || true; } 2>/dev/null | sort)

  # File inventory per source family.
  local inv
  inv=$(cd "$s" && for p in home/.codex/sessions home/.codex/archived_sessions home/.claude/projects home/.gemini home/.t3 state reference; do
      [[ -e "$p" ]] || continue
      printf '{"%s":{"files":%s,"bytes":%s,"zst":%s}}\n' "$p" "$(find "$p" -type f | wc -l | tr -d ' ')" \
        "$(find "$p" -type f -print0 | xargs -0 stat -f %z | awk '{s+=$1} END {print s+0}')" \
        "$(find "$p" -type f -name '*.zst' | wc -l | tr -d ' ')"
    done | jq -s 'add')

  jq -n --slurpfile codex "$tmp/codex.json" --slurpfile claude "$tmp/claude.json" --argjson agy "$agy" --argjson inv "$inv" \
    --arg computed "$(date -u +%FT%TZ)" \
    '{computed:$computed,
      rules:{codex:"sum of payload.info.last_token_usage over event_msg/token_count, all rollouts incl. .zst",
             claude:"assistant message.usage, unique by message.id + requestId",
             antigravity:"conversation .db count, brain dir count, summary DB row counts per table"},
      inventory:$inv, codex:$codex[0], claude:$claude[0], antigravity:$agy}' >"$tmp/baseline.json"
  # Everything fallible ran in scratch. Unseal only for the replacement and
  # restore the seal on every exit path, failure included.
  if [[ ! -w "$s" ]]; then
    trap 'seal "$s"; chflags -R nouchg "$tmp" 2>/dev/null; rm -rf "$tmp"' EXIT
    chflags nouchg "$s"; chmod u+w "$s"
    if [[ -e "$s/baseline.json" ]]; then chflags nouchg "$s/baseline.json"; chmod u+w "$s/baseline.json"; fi
    mv "$tmp/baseline.json" "$s/baseline.json"
    seal "$s"
    trap - EXIT
  else
    mv "$tmp/baseline.json" "$s/baseline.json"
  fi
  chflags -R nouchg "$tmp"; rm -rf "$tmp"
  echo "baseline $(basename "$s")"
}

cmd_list() {
  find "$root" -mindepth 1 -maxdepth 1 -type d -name '20*' 2>/dev/null | sort | while read -r d; do
    if is_sealed "$d"; then printf '%s\t%s\n' "$(basename "$d")" "$(jq -r .sealed "$d/corpus.json")"; fi
  done
}

case ${1:-} in
  freeze) cmd_freeze ;;
  verify) cmd_verify "${2:-}" ;;
  clone) shift; cmd_clone "$@" ;;
  baseline) cmd_baseline "${2:-}" ;;
  list) cmd_list ;;
  *) sed -n '2,13p' "$0"; exit 2 ;;
esac

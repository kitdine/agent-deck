---
status: active
version: 60
updated: 2026-12-31
created: 2026-07-14
---

# AgentDeck CLI Design

This document describes what the system does and must keep doing. It is revised
in place as the contract changes and is not superseded by a dated replacement.
Integrated project and release state is recorded in `docs/status.md`. Unmerged
topic progress is recorded in the owning topic's `tasks.md`. Issue intake,
deferred work, and version-planning direction live in Beads. Withdrawn directions
and standing principles are recorded below under Non-Goals.

## Product Definition

AgentDeck is a small local tool for managing Codex and Claude provider
configuration, usage cost, session history, and extensions. The first release
is a single Go CLI named `agentdeck`. A later macOS menubar application will use
the same versioned JSON interface instead of reimplementing the core domains.

Antigravity (client ID `antigravity`, display name `Antigravity`, executable
`agy`) joins Codex and Claude for local usage, pricing, session search and
classification, extension inventory, diagnostics, portable backup, and
subscription quota. Provider and credential management, `run`, `shell`, and
the attribution Hooks remain Codex and Claude only; see Provider and
Credential Management.

AgentDeck releases target macOS. The Go module builds for Linux amd64 and
arm64, and portable Go tests run on Linux amd64. Keep platform adapters
separate from domain contracts.

## Goals

The first CLI release will:

- switch Codex and Claude providers while preserving unrelated client state;
- calculate local session cost from Codex and Claude JSONL usage records and
  Antigravity's native session summaries and logs;
- apply a provider multiplier to money without changing token counts;
- index selected user-visible session content for local search;
- discover and diagnose plugins, MCP servers, and skills through native
  client adapters;
- create an encrypted portable backup of AgentDeck state and credentials;
- identify every binary build with a version, commit, build time, and Go
  version suitable for support diagnostics;
- provide explicit user-local install and ownership-checked uninstall targets;
- expose stable JSON for the Swift menu-bar application, and since v0.5.0 ship
  that application: a menu-bar reading surface, its settings window, and a
  WidgetKit extension, all reading the same JSON boundary;
- remain on-demand by default, with an optional foreground watcher.

## Non-Goals

The first release will not:

- run a daemon or install a LaunchAgent;
- extend the CLI itself into a GUI. The desktop application v0.5.0 adds is a
  separate macOS bundle that *invokes* this CLI and parses its JSON; no command
  gains an interactive graphical mode, and the CLI remains complete and
  supported on its own. See Desktop Application;
- issue an authenticated request of its own to a vendor billing, subscription,
  or usage API. Subscription quota (see Subscription Quota) does not cross this
  line: a desktop refresh or an explicit sample may invoke the user's own
  already-authenticated Codex or Claude client command and reads what that
  command reports on stdout, a person's explicit manual refresh or a due planned
  read may invoke the user's own unmodified official `agy` under the Antigravity
  rules of Subscription Quota, and Claude quota also reads non-credential account
  and quota cache fields of the client's local configuration file. The Widget
  reads only the App Group projection, and `agentdeck quota` reads only stored
  state and that local file. None of them touches a credential or makes a request
  of its own to any vendor endpoint. The reported figures are the client's own
  report, not an AgentDeck measurement — no vendor field surfaced here is a
  published API contract, and a field the client does not report is shown with an
  explicit reason or omitted as that field's rule says, never estimated;
- select, store, or refresh a client account, plan, or OAuth token; probe a
  configured endpoint to verify that a relay or wrapper reaches the upstream its
  provider names or forwards whatever a client's own authentication requires; or
  model a chain of proxies behind the one address a client can be pointed at.
  Subscription quota reads no token, key, or session data of its own to reach
  the client it invokes, and this prohibition is what keeps that invocation
  from becoming an exception to it rather than an instance of it;
- reconcile estimates against invoices;
- support custom model prices;
- install, update, uninstall, or resolve dependencies for extensions;
- merge a backup into an existing AgentDeck database;
- publish to homebrew-core, sign or notarize the **CLI archives**, or provide
  system-wide privileged installers; binary distribution starts with GitHub
  Releases and a personal Homebrew tap as defined in Release and Distribution.
  The v0.5.0 desktop application is the one signed and notarized artifact,
  because macOS refuses to run an unnotarized bundle a user downloaded; it is
  not a system-wide privileged installer, though in-app Sparkle updates may
  request macOS administrator authorization when replacing an installation the
  current user cannot write to;
- maintain compatibility aliases for the legacy Python and Bash commands.

### Withdrawn directions and standing principles

These planning decisions moved here on 2026-12-06 from the retired
[roadmap](../archive/roadmap.md#withdrawn-candidates), so that a withdrawn
direction is not rediscovered as a gap. They constrain direction; they do not
assign release membership, and unfinished work is carried only in Beads. Reopen
a withdrawn direction only when its stated reason stops holding, through an
authorized planning decision recorded here with its reason.

Withdrawn:

- **Homebrew core submission.** Not important to this project; the personal tap
  already serves the stable and release-candidate channels.
- **Claude subscription or account switching.** Technically reachable — the
  login state is a single per-system-user macOS Keychain entry — but withdrawn:
  OAuth refresh tokens rotate server-side, so a saved snapshot silently expires
  and cannot be validated offline; persisting another product's credential
  contradicts this project's no-plaintext-credential rule; cross-application
  Keychain access is hard to justify in the trust model; and a failed write
  leaves the user unable to authenticate with no rollback path.
- **Extension mutation lifecycle.** The preview/plan/apply/ownership/rollback
  engine and its GUI, previously planned as two whole releases, would chase each
  client's evolving extension format and duplicate management surfaces the
  clients already ship. Extension work is bounded to cross-client observability.
  The roadmap named a `v0.9.0` observability release as the replacement; that
  bundle was retired on 2026-11-18, and the observability candidates are
  unversioned Beads issues.
- **Credit conversion proposal.** The early proposal to convert subscription
  use into credits and relate estimated credits to displayed monetary figures was
  retired by the operator, and the choice of price source was reopened
  (retained in the archived roadmap's v0.8.0 pricing direction). The replacement
  values a session's attributable calls at their API-equivalent cost and, for
  each account and quota window, divides that cost by the share of the window the
  session consumed; this is the conditional `quota_valuation` estimate defined
  under the quota valuation rules. Estimated figures are never presented as
  actual subscription debits, balances or invoices. This is distinct from the
  Antigravity `credits_reported` and `credits_source` fields, which publish only
  what that client itself reports and are neither converted nor estimated.

Superseded:

- **Desktop update check.** Withdrawn from `v0.5.0` entirely on 2026-08-18 — no
  menu item, no preference, no copy, no network request — because the Cask and a
  direct download already carry an upgrade path, so an in-app check would have
  added the product's only outbound request to duplicate one. On 2026-12-06 the
  user superseded that withdrawal: automatic updating is to be implemented, with
  the update check folded into it, under Beads `ad-auto-update`. The earlier
  decision reflected the absence of an update capability rather than a rejection
  of one. On 2026-12-20 the product owner decided to adopt Sparkle 2's standard
  behavior for checking, downloading, verifying, replacing, relaunching, and
  presenting update windows in official release builds of the desktop app,
  superseding the "There is no update discovery" rule; see
  [Desktop Snapshot Contract](#desktop-snapshot-contract) and
  [Desktop Channel](#desktop-channel).

Standing principles:

- Each machine remains its own authoritative store. Cross-device support is
  read-only aggregation, never bidirectional synchronization.
- Proactive behavior, such as alerting and scheduled evaluation, is hosted by
  the menu-bar application. Reminders and scheduled evaluation introduce no
  daemon, LaunchAgent, or network listener of their own. This limit does not
  change the optional, default-off, loopback-only OTel receiver, which runs only
  with the App under
  [Serving Publications and Optional Telemetry](#serving-publications-and-optional-telemetry).
- Alert rules stay in the Go core, which evaluates them and decides which notices
  are due; the menu-bar application hosts that evaluation and delivers the
  notices under its own identity.
- The GUI stays macOS-only. Support for another platform starts with the CLI,
  and capability layering between CLI and GUI is explicit rather than accidental.
- Cost keeps distinct dimensions: third-party API use with a provider multiplier
  and official API use are real spend computed locally, while subscription use is
  quota. API-equivalent cost is retained as the reference baseline for every
  mode.

## User Interface

One executable owns every user-facing command:

```text
agentdeck provider ...
agentdeck usage ...
agentdeck session ...
agentdeck extension ...
agentdeck run ...
agentdeck watch ...
agentdeck backup ...
agentdeck doctor
agentdeck version
agentdeck --version
```

The command groups are:

```text
agentdeck provider list|show|status|current|add|update|remove|use|recover
agentdeck credential list|show|add|update|remove

agentdeck usage scan|summary|stats|sessions|diagnose|rebuild
agentdeck price status|list|update|history|override

agentdeck session scan|list|search|show
agentdeck session exclude|rebuild|purge-index

agentdeck extension scan|list|show|doctor
agentdeck extension adopt|enable|disable|release

agentdeck run codex|claude -- <client arguments>
agentdeck scan [--scope usage|session]
agentdeck watch [--interval <duration>] [--domains usage,session,extension]

agentdeck backup create|list|inspect|restore
agentdeck install claim [--takeover]
agentdeck doctor [--full]
agentdeck state migrate
agentdeck version
```

Global flags are:

```text
--format text|json|ndjson
--no-color
--state-dir <path>
--quiet
--version
```

`--state-dir` exists for tests and portable isolated execution. It does not
change Codex or Claude source paths unless their adapter-specific test paths are
also explicitly overridden. NDJSON is valid only for `watch` and the explicit
`scan` event stream.

Default `text` output is a human-facing interactive contract, not a serialized
representation of internal DTOs. List and metric collections use the shared
bordered ASCII grid with aligned, scannable columns;
single-resource commands use labeled fields; empty results state that no items
were found; mutation commands report the completed action without exposing
secrets or internal envelope fields. Raw JSON objects or arrays must appear only
when the caller explicitly selects `--format json`. The JSON envelope and field
names remain stable independently of text presentation.

Usage reports use the shared width-aware command-layer primitives for section
titles, bars, aligned fields, and responsive rows. Text remains a presentation
contract: layout may change without changing JSON fields or values. Session
token components remain separate fields; at narrow widths secondary fields move
to continuation lines and long identity values are wrapped losslessly. If one
or more events cannot be priced, the complete `catalog_base_cost` and
`provider_cost` remain unavailable; the cost display uses `≈` for the computable sum and `UNPRICED` for
the affected model names.

## Architecture

The implementation uses focused Go packages:

```text
cmd/agentdeck
internal/provider
internal/usage
internal/session
internal/extension
internal/watch
internal/backup
internal/doctor
internal/store
internal/platform
internal/output
internal/buildinfo
```

The canonical module is `github.com/kitdine/agent-deck`. Dependencies are
committed under `vendor/` and every test, vet, and build command uses
`-mod=vendor`; module downloads are limited to the explicit maintenance flow
that runs `go mod tidy` followed by `go mod vendor`.

`cmd/agentdeck` uses `spf13/cobra` for the command hierarchy, global flags,
argument validation, and help text. Command handlers adapt Cobra input to
focused internal services; domain packages do not depend on Cobra.

- `provider` validates definitions, selects credentials, updates native client
  configuration, and records provider selection history.
- `usage` parses usage events, attributes runs, imports price catalogs, and
  calculates cost.
- `session` extracts approved visible conversation fields and maintains the
  local FTS index.
- `extension` defines the common inventory and capability model while native
  Codex and Claude adapters preserve their own formats.
- `watch` coordinates non-blocking incremental scans and emits versioned change
  events without owning domain data.
- `backup` creates, authenticates, inspects, and restores encrypted portable
  archives without persisting plaintext credentials.
- `doctor` coordinates read-only checks through narrow store and domain
  interfaces rather than parsing another domain's tables directly.
- `store` owns SQLite schemas, migrations, transactions, locks, permissions,
  and backups.
- `credentialvault` owns private key-file lifecycle, machine-bound key
  derivation, authenticated encryption, and non-disclosure errors.
- `platform` owns state paths, stable machine identity, filesystem replacement,
  process discovery, and OS-specific client paths.
- `output` owns stable JSON envelopes, text rendering, warnings, and errors.

Domain packages do not parse another domain's database tables directly. Shared
operations are exposed through narrow store interfaces and tested contracts.

## Local State

The installed owner normally uses `$HOME/.agentdeck`; a program that is not
the installed owner uses `$HOME/.agentdeck-dev`. Both have the same state layout:

```text
~/.agentdeck/
├── agentdeck.sqlite3
├── sessions.sqlite3
├── credential.key
├── project-attribution.enabled
└── backups/
    ├── codex/
    ├── claude/
    └── portable/
```

### Installation ownership and isolated state

Installation identity is not the build version, branch, working directory, or
an environment flag. The process resolves its executable through symbolic links
and compares that physical path with the single user receipt at
`<account>/Library/Application Support/AgentDeck/installation.json`. Here
`account` comes from the system account database, not `$HOME`. A valid receipt
names one executable and one channel: `homebrew_cask`, `homebrew_formula`,
`make`, or `local_app`. Its version-1 fields are `receipt_version`, `executable`,
`channel`, `installed_at`, and `installation_id`; unknown fields are invalid.
The receipt is private, atomically written, and not followed through a symlink.
If the recorded executable no longer exists, the receipt is stale and the reason
is `receipt_missing`, even when the receipt file itself remains.

| Process | No `--state-dir` | Explicit `--state-dir` |
| --- | --- | --- |
| Installed owner | `$HOME/.agentdeck` | Uses the requested directory subject to the state guard |
| Not installed, no eligible formula renewal | `$HOME/.agentdeck-dev` | Uses an isolated directory; refuses the real state root or any of its descendants |
| Current formula keg eligible for renewal | Renews before choosing the default, then uses the installed default | Renews when accessing the real root; an explicitly isolated directory does not trigger renewal |

Default-directory selection respects `$HOME`; the protected real root is the
system account's `.agentdeck`, including its symlink entries, physical target
and descendants. Physical path resolution also covers aliases and `..` after
symlinks; it does not lexically clean away a link before resolving it. A
non-owner is refused before opening, creating, locking, migrating, or reading
contents beneath that root, including on read-only paths. Unsafe path resolution
fails closed. There is no environment or flag bypass.

Access to real state requires a shared `ownership.lock` session, with identity
rechecked under the lock; the lock remains held through all file/database use.
Receipt changes take the exclusive lock. Each wait is bounded at five seconds:
state access can return `ownership_busy`, and installation handoff can return
`owner_running`. `ownership_busy` means that another AgentDeck program is
upgrading or using AgentDeck data; it says nothing about whether this program is
installed. Its message and guidance name that cause, ask for a later retry, and
never suggest another program or omitting `--state-dir`. Only lock contention
is `ownership_busy`. When `ownership.lock` cannot be opened or locked for any
other reason, for example its permissions, access returns
`ownership_lock_unavailable` instead, whose guidance is to check access to the
lock file; it neither claims another program nor waits for one. Long-running consumers
revalidate before each round, close
handles on ownership loss, and return `state_ownership_refused`. Stop the App,
watcher, telemetry listener and affected client activity before handing ownership
to another path or installation method. The existing `state.lock` has a separate
purpose and does not replace the ownership session.

A non-owner also cannot write AgentDeck-managed client or shell configuration
within the real account home, regardless of `--state-dir`. Read-only client-log
and configuration discovery is unchanged: an isolated AgentDeck state root is
not a sandbox for source logs. All uninstalled processes share the default
development root; incompatible development schemas can still yield
`schema_ahead` there. Use a distinct isolated `--state-dir` when needed.

The state layout and installed-process behavior below remain unchanged; this
ownership boundary does not grant a database downgrade or change schema support.

The root and subdirectories use mode `0700`. SQLite databases, WAL and journal
sidecars, the credential key file, backups, locks, and temporary files use mode
`0600`.

`agentdeck.sqlite3` stores provider definitions, client mappings, credential
metadata and authenticated ciphertext, multiplier snapshots, provider
selections, exact runs, usage events, model prices, extension inventory,
managed-extension state, settings, schema metadata, and operation journal
records. Credential plaintext is never stored in SQLite.

`sessions.sqlite3` stores the separately purgeable and rebuildable session
metadata and FTS5 index. Keeping visible conversation text out of the core
database lets a user remove the index without losing providers, costs, or
backup configuration.

No `providers.json` is used by AgentDeck. Legacy files are not imported or
modified automatically.

`scan-worker-diagnostics.log` is the scan worker's private failure log beside
the scan receipts. Each failed serving round, including refreshes after the day
snapshot settles, appends one line keyed by its round: the stage, affected
domain, public classification code, error type chain, SQLite result-code names,
and file-operation and errno names. It never contains error text, paths, or
session content, and an identifier the worker could not have generated is
written as `invalid`. The file is mode `0600`, refuses a symbolic link, rotates
once at 256 KiB, and is never included in a portable backup. Public result codes
and receipts are unchanged by it.

`project-attribution.enabled` is an empty `0600` machine-local derived-state
marker. Its absence lets managed client functions bypass AgentDeck without
starting a process; its presence means only that a full eligibility check may
be needed. It is not a source of truth and is never included in a portable
backup. After committing a selection, a provider switch makes a best-effort
refresh from current selections. Refresh failure never rolls back or fails the
completed switch and may leave the marker missing or stale. A stale marker can
cause only an unnecessary resolver process, while a missing marker can
temporarily suppress otherwise eligible shell attribution; both are diagnosed
by `shell status` and `doctor`, and a later successful refresh may repair them.

The state root is AgentDeck's persistent working directory, but the process
does not change its current working directory to the state root. Project-scoped
extension discovery and full diagnostics continue to observe the directory from
which the user invoked AgentDeck. The following locations have separate
ownership and lifecycles:

```text
~/.local/bin/agentdeck                 # installed executable by default
~/.local/share/agentdeck/              # installation ownership manifest
~/.agentdeck/                          # persistent AgentDeck user state
~/.agentdeck-dev/                      # default state of a non-owner
<account>/Library/Application Support/AgentDeck/
    installation.json                 # user installation receipt
    ownership.lock                    # advisory ownership session lock
<invocation directory>/                # project context, never owned by AgentDeck
~/.codex/ and ~/.claude/               # client state, accessed only by contract
```

Uninstall removes only validated installation artifacts. It never removes the
state root, credential key file, backups, client files, or project files.
The receipt, ownership lock, installer-private cleanup manifests and retained
cleanup helpers are installation metadata, not portable state. Backup/restore
neither exports them nor grants ownership on the destination machine.

## Build Identity and Installation

`internal/buildinfo` is the single source of binary identity. It exposes string
variables with safe development defaults and a value object used by the CLI and
backup service:

```text
version    dev
commit     unknown
branch     unknown
build_time unknown
go_version runtime.Version()
```

Make builds inject `VERSION`, `COMMIT`, `BRANCH`, and `BUILD_TIME` with
`-ldflags -X`. Version is the nearest Git tag, falling back to `v0.0.0`, with a
`-dev` suffix unless HEAD is exactly at a clean tag. Commit is the full Git SHA,
branch is the current Git branch, and build time is the actual UTC build time in
`YYYY-MM-DD HH:MM:SS` form. Callers may explicitly override every injected
value. Direct Go builds outside Make retain the stable development defaults.

Both `agentdeck version` and `agentdeck --version` emit the same build identity.
Text output uses five fixed support-facing lines in this order:

```text
Release Version: <version>
Git Commit Hash: <commit>
Git Branch: <branch>
Go Version: <go_version>
UTC Build Time: <build_time>
```

`--format json` uses the existing versioned envelope with command `version` and
a data object containing exactly `version`, `commit`, `branch`, `build_time`,
and `go_version`. `--version` is a root-only flag and accepts the same global
output flags as the `version` command. NDJSON remains exclusive to `watch`.

Backup creation records the same `buildinfo.Version` in
`manifest.agentdeck_version`; it no longer supplies a separate hard-coded
development value. Inspect and restore continue treating that field as archive
provenance rather than an instruction to replace the running binary.

The Make installation contract is user-local and opt-in:

```text
PREFIX  defaults to $HOME/.local
BINDIR  defaults to $PREFIX/bin
DATADIR defaults to $PREFIX/share/agentdeck
```

`make install` builds and stages the binary, sets mode `0755`, and verifies its
SHA-256. The staged helper takes the exclusive ownership lock, publishes the
executable and writes the user receipt in one session. The installer also keeps
its path/hash/completion manifest and an immutable per-installation cleanup
record. Existing destinations require `FORCE=1`; a different live owner requires
the separate `TAKEOVER=1` decision. FORCE authorizes replacement only at that
target and is not ownership takeover. Neither option overrides an active
ownership session.

`make uninstall` reads the manifest and removes the executable only when the
requested install path and current SHA-256 both match. A missing, malformed,
path-mismatched, or hash-mismatched manifest fails closed. Cleanup also compares
the original installation ID, channel and executable with the receipt under the
exclusive lock. A superseded installation is skipped, not upgraded into authority
to remove the newer one. A missing/invalid receipt while the target remains is
not deletion permission: reinstall through the original method before retrying.
It removes matching owned artifacts, never the state roots or client files;
unrecorded installation directories may remain.

`make install-macos-app` similarly publishes the bundle from `MACOS_APP`
(default `apps/macos/build/DerivedData/Build/Products/Release/AgentDeck.app`),
with channel `local_app`. `APPDIR` defaults to `/Applications` and `BIN_LINK` to
`/usr/local/bin/agentdeck`; the latter links to `Contents/Helpers/agentdeck`.
`make uninstall-macos-app` uses that installation's retained cleanup helper and
record. Local App publication, matching receipt removal, Widget unregistration
and target removal remain inside the exclusive ownership session. Missing or
damaged cleanup material fails closed; scripts do not add an unlocked fallback
deletion. Use the same installation paths for upgrade and uninstall.

The public `agentdeck install claim [--takeover]` is for Homebrew formula
installations only. The executable must be in the current opt-selected
`agentdeck` or `agentdeck-rc` keg. Claim records its physical Cellar path, not the
mutable opt link, and writes only the receipt, never the state database or client
configuration. Another still-existing owner requires `--takeover` after its
sessions stop. Retained old kegs cannot claim.

Formula upgrades renew automatically only when a valid `homebrew_formula`
receipt names a removed keg in the same Homebrew prefix and formula, and the
running program is the new opt-selected keg. Renewal rechecks these conditions
under the exclusive lock. A renewal lock failure refuses this invocation instead
of silently switching to empty development data. Keeping the old keg, changing
prefix or switching stable/RC does not renew; make an explicit claim. Existing
formula users first adopting this contract must claim once because no old
receipt exists. Registration/unregistration helpers are internal installer
protocols, not public recovery commands.

Development and automated tests use an isolated temporary `PREFIX`; they do not
execute install or uninstall against the real user home. Release archives,
checksums, and Homebrew tap distribution are defined in Release and
Distribution below. Signed or notarized archives and system-wide privileged
installation remain later release work. Managed shell completion installation
is the next user-local usability phase defined below.

### Release and Distribution

The binary distribution channel is GitHub Releases on the public
`github.com/kitdine/agent-deck` repository plus a personal Homebrew tap.
`homebrew-core` submission is out of scope for now.

`make release-archive` packages the existing `build-all` outputs after
stripping. For version `<ver>` (from the same Git-tag derivation as build
identity) it produces exactly:

```text
dist/agentdeck_<ver>_darwin_arm64.tar.gz    (contains one file: agentdeck)
dist/agentdeck_<ver>_darwin_amd64.tar.gz    (contains one file: agentdeck)
dist/agentdeck_<ver>_checksums.txt          (SHA-256 per archive)
```

Archives contain the stripped binary — the same artifact class the
`check-arm64-size` gate measures. Packaging is deterministic and local; it
performs no network access and no uploads.

A manual GitHub Actions preflight (`.github/workflows/release-preflight.yml`)
accepts an exact pushed commit SHA and an isolated-real-state evidence ID. It
runs the checks from `make release-verify`, with the full race suite split into
six arm64 macOS shards, at most three running concurrently, and the other
checks in `make release-verify-without-race`. Once those checks and the desktop
preflight pass, it builds and verifies commit-bound candidate artifacts and
uploads evidence without publishing a tag or release. A successful preflight
does not select RC or stable publication.

A GitHub Actions release workflow (`.github/workflows/release.yml`) triggers on
pushed `v*` tags and rejects a tag unless that exact commit SHA has successful
preflight evidence. It reuses same-SHA L4 and isolated-real-state results, then
runs only version-specific `make release-artifact-verify` for embedded identity,
checksums, installation, and distribution before creating the GitHub Release
with the two archives and the checksum file attached. Release
notes follow the repository release-note structure and are finalized at tag
time. `make release-tag TAG=<tag> RELEASE_NOTES=<file>` creates the annotated
tag with `--cleanup=verbatim` and verifies that its message exactly matches the
source file, preserving Markdown headings. In Actions, release-note extraction
force-fetches the remote annotated tag object into a private ref, verifies that
it resolves to `GITHUB_SHA`, and supplies the extracted message through
`gh release create --notes-file`. It does not use `--notes-from-tag`, because
tag-event checkout may leave the public local tag ref pointing at the peeled
commit and make GitHub CLI fall back to that commit message. The release job
needs only `contents: write` permission. A separate CI workflow verifies pull
requests and integration-branch pushes. Pushing tags and publishing releases
remain explicitly authorized manual decisions; the workflow only automates the
mechanics after a tag is pushed.

The Homebrew tap lives in the separate repository `kitdine/homebrew-tap` and
keeps stable and release-candidate channels under distinct formula identities.
`Formula/agentdeck.rb` is the stable channel, installed with
`brew install kitdine/tap/agentdeck`. `Formula/agentdeck-rc.rb` is the opt-in RC
channel, installed with `brew install kitdine/tap/agentdeck-rc`; it accepts only
strict `v<major>.<minor>.<patch>-rc.<number>` tags. Both formulae install the
released binary as `agentdeck` and generate bash, zsh, and fish completions under
the standard Homebrew paths, so they must not be installed together. The RC
formula deliberately does not use `conflicts_with`: under Homebrew's formula
trust model that declaration loads the stable formula even after it has been
uninstalled, while direct installation trusts only the requested RC formula.
Switching channels is therefore an explicit uninstall/install operation.
Homebrew removes only its Cellar and linked artifacts and does not remove
AgentDeck state under `~/.agentdeck/`. Once the RC formula is installed,
`brew update && brew upgrade kitdine/tap/agentdeck-rc` follows later candidates.

#### Desktop Channel

Since v0.5.0 a release also publishes the desktop application, from the same
commit and carrying the same version. The App, its embedded helper, the
standalone CLI archives, the Cask, the Formula, the release title, and the tag
must all report one release version and one source commit.

```text
dist/AgentDeck_<tag>_universal.dmg
dist/AgentDeck_<tag>_universal.zip
dist/AgentDeck_<tag>_checksums.txt
```

Every stable release (`vX.Y.Z`) also publishes its own `appcast.xml` release
asset. `CFBundleVersion` (and Sparkle's `sparkle:version`) is derived
deterministically from the release tag's semantic version so higher versions
always exceed lower ones and release candidates sort below their corresponding
stable release. Release packaging injects the Sparkle feed URL and EdDSA public
key into `AgentDeck.app/Contents/Info.plist` before signing; Debug builds, local
builds, and ordinary automated tests carry neither key and include no updater.

`make package-macos-app` signs the built bundle inside-out — nested code
(the embedded helper, Sparkle's internal components before `Sparkle.framework`,
and the Widget extension) sealed before the enclosing App signature — submits a
scratch ZIP carrier, and staples and validates the bundle before
copying it into the DMG. The finished DMG is then submitted, stapled, and
validated independently; its ticket is keyed to the disk image rather than to
the bundle inside it. The published ZIP is assembled last from that same stapled
bundle, so neither direct-download artifact needs the network to clear
Gatekeeper on first launch. For every stable release, the release workflow signs
that final ZIP with Sparkle EdDSA and generates `appcast.xml` with embedded
Markdown release notes (without signing the XML feed itself); only the highest
published stable release is marked `latest` on GitHub Releases so
`releases/latest/download/appcast.xml` serves as the active feed. Release
candidates are published as prereleases and do not publish an `appcast.xml`.
Missing credentials fail the run rather than leaving an unnotarized artifact
that looks released, and notarization is refused outright under the ad-hoc
identity.

`kitdine/tap/agentdeck-app` is the desktop Cask and `agentdeck-app-rc` its
opt-in RC channel, mirroring the two CLI formulae. The Cask declares
`auto_updates true`, installs `AgentDeck.app`, and exposes the embedded helper
and the three shell completions packaged inside the bundle, so a Cask install
provides the `agentdeck` command too.

Exactly one installation may own that command, and the exclusion is declared in
two places because Homebrew supports only one of them as a stanza:
`conflicts_with` accepts `cask:` alone, so the opposing cask channel is declared
there, while the CLI-only formulae are refused by the Cask's `preflight`, which
aborts when `agentdeck` or `agentdeck-rc` is present in the Cellar and prints
the two-command migration. That migration — `brew uninstall agentdeck` then
`brew install --cask agentdeck-app` — leaves `~/.agentdeck` untouched in either
direction, and a Cask uninstall removes App-owned artifacts only.

Homebrew operations and in-app Sparkle updates follow distinct replacement and
registration paths:

- **Homebrew operations (`install`/`upgrade`/`reinstall`).** Homebrew owns App
  publication, replacement, rollback, and deletion outside AgentDeck's ownership
  lock, and the Cask's `postflight` registers the installed helper as
  `homebrew_cask`; it does not use takeover or publish files through the helper.
  Same-path, same-channel upgrades are not ownership handoffs: a matching path
  remains installed without comparing binary generations or hashes. `postflight`
  still requests the exclusive lock first. Only when it is refused as
  `owner_running`, the channel is `homebrew_cask`, no staged source is supplied,
  and a valid existing receipt already matches that exact executable and
  channel, registration exits `0` without changing the receipt or its ID/time.
  Otherwise normal refusal applies. Successful locked registration writes a
  fresh ID/time.
- **In-app Sparkle updates.** Sparkle replaces the bundle at the same path
  without running `postflight`, preserving the existing installation receipt
  (installation ID, timestamp, and channel) and helper/completion links. Because
  Homebrew does not run during an in-app update, `brew info` and the Caskroom
  recorded version may lag behind the actually installed bundle version. How a
  subsequent `brew upgrade` behaves with `auto_updates true` is governed by
  Homebrew and is not separately verified by AgentDeck.

The Cask uninstaller quits the App, conditionally unregisters the exact Widget
path and lets Homebrew remove the App and linked artifacts. Homebrew upgrades
and reinstalls by running that same uninstall before installing and tells the
script nothing about which it is, so the script finds the nearest `brew.rb`
among its ancestor processes and, when that command is `upgrade`, `reinstall`
or `install` or its alias `instal` (`brew install` upgrades a Cask that is
already installed), leaves
the Widget registered, so that placed widgets are not removed while the App is replaced
at the same path. When it cannot tell, it unregisters. An upgrade runs the
uninstall definition saved with the installed version, so this takes effect
from the first upgrade that starts from a version carrying it. It does not
unregister installation ownership or delete the receipt: the missing helper
makes that receipt stale, so the next installation needs no takeover. Neither
formula nor Cask uninstall removes AgentDeck user state.

This contract does **not** guarantee that Cask file replacement waits for all
old CLI/worker sessions, or that delayed local-App cleanup is safe when mixed
with same-path Cask replacement. PlugInKit output-format/exit-0 diagnostic
ambiguity also remains a limitation. On upgrade, persistent postflight failures
such as `owned_by_other` or a brew HOME/system-account mismatch can make
Homebrew's rollback remove the old App too; fix the cause and reinstall.
An old installed Cask's unconditional Widget-unregistration definition can also
block its first upgrade before the new template takes effect. New templates do
not retroactively repair that definition; see the manual's
[Cask troubleshooting](cli-manual.md#cask-故障排查与已知限制).

The Cask update is a pull request into `kitdine/homebrew-tap` writing `Casks/`
and never `Formula/`, opened only after the DMG it points at is published. It
is a second, independent channel from the Formula flow, and publication never
pushes the tap default branch directly.

#### Version Number Semantics

The tag shape above states syntax; this states what each position promises
during the `0.x` line before any `v1.0.0`. MAJOR stays `0` for the whole line;
raising it is a separate, explicit stability declaration, not a consequence of
any single change.

MINOR (`0.Y.0`) is required whenever a release adds, removes, or renames a
command, subcommand, or flag; migrates the schema of `agentdeck.sqlite3` or
`sessions.sqlite3`; changes stdout text, JSON, NDJSON, or exit-code semantics;
changes a user-visible number — cost, coverage, token attribution, or a count —
for unchanged input; adds, removes, or renames a stable typed error code; ships
persisted data an earlier release cannot read; or rewrites rather than
clarifies a promised behavior in this document.

PATCH (`0.Y.Z`) covers everything else: defect fixes that restore already
promised behavior, performance and robustness work, internal refactors,
documentation accuracy corrections, and improved diagnostic or error message
text that keeps its typed code and exit code. A patch release must be safe to
downgrade from — schema, persisted formats, and the stdout contract stay
byte-compatible with the prior release.

The operator-approved `v0.6.5` `launchservices-recovery` feature is an
explicit output exception to the MINOR and PATCH rules above, limited to
read-only LaunchServices doctor diagnostics and their health presentation.
After the feature's requirements, surfaces, architecture and decomposition pass
independent review, the release may add only the declared diagnostic
checks/codes, optional diagnostic fields and consequent doctor/health warning
counts. Those diagnostic outputs are not byte-compatible with v0.6.0 for an
affected machine; release documentation must state that exception. This does
not permit command/flag changes, exit-code changes, database or persisted-format
changes, different existing-check semantics, unrelated count changes or any
other new feature in a patch release. The general MINOR/PATCH rule continues to
apply to every other subject. Doctor does not automatically unregister or clean
system registrations, restart daemons or rebuild system databases.

The operator's 2026-10-07 B decision retains `v0.6.5` and adds one separate,
narrow exception to the schema-migration and byte-compatible-schema rules:
the already-delivered PR #24 addition of
`session_sources.parser_context TEXT NOT NULL DEFAULT ''` in
`sessions.sqlite3`, including its CREATE TABLE declaration and additive ALTER
TABLE upgrade from published v0.6.0 (`a5e969d7ad60cfaaee7fec13cbe1704d4cdb2c52`).
This source parser checkpoint supports the existing session-attribution repair;
it does not authorize another schema migration, a core-schema or credential
change, new commands/flags/exit codes, other persisted-format changes, or a
general schema exception for patch releases. All non-excepted subjects retain
the general MINOR/PATCH rule. Release documentation must disclose this addition.

The exception does not waive compatibility or safety: isolated synthetic-data
verification must establish upgrade, v0.6.0 readback and old/new round trips,
preservation of session documents and exclusions, and isolation from core
account/provider/credential data and external-client configuration. Older
binaries may ignore the extra checkpoint column and reparse the rebuildable
index; equality of parser checkpoints across versions is not promised. Failed
or unverified compatibility keeps the contract boundary open. This decision
does not authorize product repairs, production migration or installation, OS
registration, or release acceptance; same-SHA preflight and real-data/install/
Widget acceptance retain their separate requirements.

Rewording an error message, including replacing leaked internal text with
actionable guidance, is PATCH; adding or renaming the typed `code` in the JSON
error envelope is MINOR, because "Output and Errors" pins typed error codes
through stable fixtures. This document's own `version:` frontmatter is
independent of the release version: raising it does not oblige a minor
release, and a minor release does not oblige raising it — a patch release may
raise it when it adds or clarifies a rule without changing promised behavior.

Any version that touches persisted data, the pricing read path, or a
configuration file owned by an external client requires a manual technical
preflight bound to the exact pushed commit before any tag. The preflight runs
L4 and cites validation against an isolated copy of real local data. Its result
does not choose a release channel; RC, stable release, or no publication remains
an explicit user decision.

For either a stable or supported RC release, a dependent macOS job renders the
matching formula from the released checksum asset, installs it from an isolated
temporary tap, runs `brew test`, and smoke-loads each generated completion.
Only after those checks pass does it use the repository secret
`HOMEBREW_TAP_TOKEN` to push a formula-specific branch and open a pull request
in `kitdine/homebrew-tap`: stable tags target `Formula/agentdeck.rb` on
`agentdeck-<tag>`, while RC tags target `Formula/agentdeck-rc.rb` on
`agentdeck-rc-<tag>`. The RC pull request does not change the stable formula.
The token must be fine-grained to that repository with Contents and Pull
requests write access. Other prerelease identifiers remain GitHub-only. A
manual `workflow_dispatch` accepts an existing stable or RC tag and runs only
this Homebrew verification/PR job; it does not recreate or edit the GitHub
Release. A tap-installed binary reports the selected tag version, not `dev`,
and each formula's `test` block asserts that contract plus all three completion
paths.

### Managed Shell Completion Installation

`agentdeck completion fish|zsh|bash` remains a standard output-only generator.
It never edits shell configuration by itself. `make install` owns the persistent
installation workflow and generates exactly one completion script under:

```text
$PREFIX/share/agentdeck/completions/agentdeck.<shell>
```

The installer walks its process ancestry to identify the actual invoking
`fish`, `zsh`, or `bash` process rather than trusting Make's recipe shell or the
login-shell-only `SHELL` variable. `COMPLETION_SHELL=fish|zsh|bash|none`
provides a deterministic override; `none` explicitly opts out. Detection
failure stops before any installation change. `COMPLETION_RC=<path>` overrides
the default configuration path. Defaults are:

```text
fish  ${XDG_CONFIG_HOME:-$HOME/.config}/fish/config.fish
zsh   ${ZDOTDIR:-$HOME}/.zshrc
bash  $HOME/.bash_profile for a detected login shell, otherwise $HOME/.bashrc
```

The installer atomically inserts one exact managed block while preserving all
unrelated bytes and the existing file mode. It records whether a separator
newline was required for an rc file that lacked a trailing newline, so forced
upgrade and uninstall can remove exactly the bytes owned by AgentDeck:

```text
# >>> agentdeck completion >>>
source "<shell-escaped canonical completion path>"
# <<< agentdeck completion <<<
```

Paths containing a newline or NUL are rejected, and the source path is escaped
for the detected shell. A symlinked rc path is accepted only when its canonical
target is a regular file owned by the current user; the symlink itself remains
unchanged. Missing rc files are created only at the resolved per-user default or
an explicit `COMPLETION_RC` path. Duplicate, partial, foreign, or modified
AgentDeck markers fail closed.

The install ownership manifest advances to version 2 and records canonical
paths plus SHA-256 values for the binary, generated completion, and exact
managed block, along with the selected shell, rc path, and separator ownership.
Installation stages all artifacts before changing the rc file and restores the
original rc on any later failure. `FORCE=1` upgrades only an existing AgentDeck
installation whose version 1 or version 2 manifest and owned artifacts validate.
That manifest check proves ownership and absence of post-install tampering, not
binary provenance. Before replacement, the installer also executes both the
installed and staged binaries, requires a valid AgentDeck text version contract,
and prints their identities and SHA-256 values. It is not generic permission to
replace unrelated files and does not substitute for signed release provenance.

Uninstall validates every version 2 artifact and the exact managed block before
removing anything. Changes outside the block are allowed. A missing, duplicated,
or edited block, a path mismatch, or an artifact hash mismatch removes nothing.
After validation, uninstall atomically removes only the managed block, generated
completion, binary, and manifest, leaving the rc file and all unrelated content
in place. Binary-only version 1 manifests remain readable for upgrade and
uninstall compatibility.

## Provider and Credential Management

A custom provider is a named logical group for one or more credentials, its
aggregate supported clients, authentication mode, an optional wrapper URL, and
client-specific model mappings. Each credential owns its base endpoint, client
bindings, and one non-negative decimal cost multiplier. An absent multiplier
means `1`. Boolean, negative, non-finite, and non-numeric values are invalid.
AgentDeck additionally exposes an immutable built-in provider named `official`,
selectable for Codex and Claude. It is always visible to `provider list|show`,
has no endpoint or credential reference, and never initializes or accesses the
encrypted credential store. Its only stored state is an optional wrapper URL;
it holds no provider definition row, credential, or ciphertext.

The provider, credential, and runtime-attribution client domain is Codex and
Claude. `provider add|update` and `credential add|update` validate every
`--clients` member, `provider use` and `credential list` validate `--client`,
and `provider status [name]` keeps its two-client matrix. `run <client>`,
`shell env <client>`, `shell setup|status|remove`, `shell-init`, and
`usage hook` accept only Codex and Claude; `usage hook setup|status|remove
--client all` expands to those two and never writes Antigravity's
`hooks.json`, and `usage hook event` accepts only a concrete Codex or Claude
client. `antigravity` in any of these positions is `invalid_argument` with
exit `2` and the existing per-entry message, refused before any configuration,
credential, or process side effect. AgentDeck creates no provider selection or
run binding for Antigravity and stores no provider row for it; its usage is
attributed to the built-in `official` provider (see Antigravity pricing). The
Provider switcher in the menu-bar header is for Codex and Claude only.

Authentication is decided by which provider is selected, not by a separate
setting. A custom provider always writes its selected credential into client
configuration; the built-in provider never writes one and leaves the client on
the login it already owns — Codex's own OpenAI or ChatGPT login, or Claude's
own subscription login. There is no third combination: a custom upstream
without a credential cannot authenticate, and a client's own login is only
meaningful against that client's own vendor.

The multiplier applies only after base price calculation:

```text
provider_cost = catalog_base_cost * multiplier_snapshot
```

The displayed `pricing.cost` uses the multiplier for confirmed routes and
uses one when attribution is uncertain. Tokens and catalog base costs keep
their original quantities and rates. Each
successful provider selection and exact run stores its own multiplier snapshot,
so later credential edits do not rewrite historical cost.

### Provider Wrappers

A wrapper is a proxy the user runs in front of one upstream — a local or LAN
compression, logging, or routing layer. It is an optional provider-owned URL,
not an entity of its own, and any provider may carry one, including the built-in
`official`.

The URL is stored once per provider, not per credential and not per client. Per
provider, because a wrapper instance is configured with one upstream address, so
it aligns with the service a provider names rather than with one of that
provider's keys; every credential under that provider reaches the same upstream
through it. Not per client, because one wrapper instance serves both client
protocols on one address, and the existing client-aware `/v1` rule already
resolves both forms from one stored base — Codex appends exactly one `/v1`,
Claude uses the base unchanged. Wrapper URLs are otherwise validated and
always normalized like a Codex-bound credential endpoint, regardless of which
clients the provider actually serves: a trailing `/v1` is stripped
unconditionally, never preserved the way a Claude-only credential's endpoint
would be.

The route is chosen per switch and never stored as an attachment:

```text
agentdeck provider set-wrapper <provider> --url <url> [--kind headroom|plain]
agentdeck provider set-wrapper <provider> --clear
agentdeck provider use <name> [--via]
```

Wrapper kind defaults to `plain`; `--clear` removes both the wrapper URL and its
kind declaration. `provider list`, `provider show`, and `provider status` report
the kind as additive wrapper metadata.

`--via` writes the provider's wrapper URL as the endpoint field; without it the
switch is direct. Both directions are ordinary switches, so inserting or
removing a proxy changes no stored configuration, and a wrapper configured once
can never silently route a later switch that did not ask for it. The route is
recorded in the selection snapshot and reported as part of the effective route,
because once written, `--via` and a direct switch are indistinguishable in the
client file.

A wrapper overrides the endpoint field alone. Provider identity, credential,
multiplier, and usage attribution are unchanged by it, because inserting a layer
in front of an account does not change which account is billed. This holds for
`official` too: subscription usage routed through a proxy stays attributed to
`official` instead of splitting one subscription into a second provider name.

AgentDeck cannot see a wrapper's own upstream configuration and never probes it.
A wrapper must front the upstream its provider names; nothing validates that,
and a wrapper pointed elsewhere misattributes every event it carries. The same
limit applies when a provider's credentials do not share one endpoint: one
wrapper cannot front two upstreams, and AgentDeck does not check for it.

AgentDeck models one override and no chain: a client can be pointed at exactly
one address, and any further hop behind it is configured inside the proxies
themselves.

Custom providers may have multiple named credentials. A credential name is
unique within its provider, one credential may bind to Codex and Claude, and a
provider/client may have multiple credentials. Users select by provider name and
credential short name. `--credential` is the only user-facing shorthand flag.
The immutable logical reference is always
`<provider>-<credential>-ref`, including `<provider>-default-ref`; client
bindings do not participate in the reference. `--credential-ref` and
`--credential-clients` are not part of the public CLI. Credential records store
references and metadata in `provider_credentials` and authenticated ciphertext
in the one-to-one `credential_secrets` table. The secret table stores the
credential ID, algorithm version, key version, random nonce, ciphertext, and
update time. It never stores plaintext.

The first credential write lazily creates `<state-dir>/credential.key` through
an exclusive atomic `0600` write. The versioned key file contains a 256-bit
random seed. AgentDeck combines that seed with a stable platform machine
identity through HKDF-SHA256 and derives an AES-256-GCM key; macOS uses
`IOPlatformUUID`, not hostname or a boot-scoped identifier. The raw machine
identity is never persisted. A derived key ID in SQLite detects a different
machine before decryption. Each credential uses a fresh random nonce and binds
its logical reference and format version as authenticated associated data.

This model protects a copied database when the private key file or machine
identity is absent. It does not claim to protect against a process running as
the same OS user that can read both the database and key file. Obfuscating a
salt or deriving a key from public machine data alone is not considered
encryption-key protection.

Credential endpoints use one stored base form. URL parsing and trailing-slash
normalization happen before persistence. When the credential binds Codex and
the normalized URL path ends in `/v1`, AgentDeck removes that final segment
before storing it. Codex configuration always appends exactly one `/v1` to the
stored base; Claude configuration uses the stored base unchanged. A
Claude-only credential therefore preserves a user-supplied final `/v1`, while a
credential bound to both clients follows the Codex-aware normalization rule.
Endpoints must be absolute URLs with a scheme and host. Userinfo, query strings,
and fragments are rejected so credentials cannot be embedded in endpoint
metadata and client configuration cannot receive ambiguous suffixes.

`provider add` is the primary one-step setup flow for both provider creation and
later credential addition:

```text
agentdeck provider add <provider> --credential <short-name> \
  --endpoint <base-endpoint> --clients <clients> [--multiplier <decimal>]
```

A provider's wrapper URL is not part of this flow; it is set separately with
`provider set-wrapper` so that adding or rotating a credential never changes
routing, and changing routing never touches a secret.

If the provider does not exist, the command creates its logical definition and
the credential. If the provider exists and the named credential does not, the
command merges the new client bindings into the provider's aggregate clients
and adds the credential. If the named credential already has identical
endpoint, multiplier, and bindings and its secret is present, the command is a
successful no-op and does not read another secret. Different metadata is an
`invalid_provider` error directing the user to `credential update`. Existing
metadata with a missing secret directs the user to `credential update --rotate`
instead of repairing it implicitly. Provider and credential existence,
normalized metadata, bindings, logical reference, database collisions, and
encrypted-secret row collisions are checked before prompting for a new value.

Top-level `credential add|update` use the same credential service,
normalization, collision checks, reader, encryption path, and SQLite
transactions as `provider add`. `credential add` accepts the same
credential-owned metadata. `provider update` infers the credential when exactly
one exists and otherwise requires `--credential`; it updates the same
credential metadata as `credential update`. Provider/credential creation,
metadata updates with optional secret rotation, and removal commit metadata and
ciphertext atomically in one SQLite transaction. They require no external
secret-store compensation or recovery journal.

When stdin is a terminal, credential commands print a reference-specific prompt
to stderr, read with terminal echo disabled, and emit a newline after input.
When stdin is not a terminal, they read exactly one line for automation and do
not print a prompt. Empty credentials are `invalid_argument` failures. Secret
values are never accepted as command-line arguments or environment variables
and never appear in plaintext in stdout, stderr, JSON envelopes, logs,
databases, fixtures, or shell history.

A custom provider switch validates the provider, selected credential, client
binding, endpoint, and multiplier before changing client state. Its primary CLI
is:

```text
agentdeck provider use <name> [--client codex|claude] [--credential <name>] \
  [--via]
```

Unique client and credential choices are inferred. Codex resolves to
`~/.codex/config.toml` and Claude resolves to `~/.claude/settings.json`; an
advanced `--config-path` flag supports non-standard installations. The CLI
never asks users to choose a backup path. Each switch creates a unique private
backup at
`<state-dir>/client-backups/<client>/<operation-id>.redacted.toml|json`, records
that path in the pending operation, atomically replaces only the documented
client configuration fields, and commits the completed operation plus an
immutable selection snapshot in one database transaction. Endpoint and
multiplier come from the selected credential, not the provider group. Provider,
credential, client, endpoint, and multiplier attribution always come from that
same completed operation. A failed or incomplete selection leaves the prior
completed selection authoritative. A successful no-op selection is still
recorded because it expresses operator intent for sessions started afterward.

### Owned Client Configuration Fields

AgentDeck owns exactly two transport fields per client. For Codex it also owns
one project-attribution mapping entry and never writes, clears, or reorders any
other field or header mapping:

| Client | Endpoint field | Credential field | Project-attribution mapping |
| --- | --- | --- | --- |
| Codex | `[model_providers.custom].base_url` | `[model_providers.custom].experimental_bearer_token` | `[model_providers.custom].env_http_headers["X-Headroom-Project"] = "HEADROOM_PROJECT"` |
| Claude | `env.ANTHROPIC_BASE_URL` | `env.ANTHROPIC_AUTH_TOKEN` | None; attribution is launch-environment only |

The Codex mapping stores an environment-variable name, never a project value.
A successful `--via` switch writes it only when the selected wrapper is
declared `headroom`; every other switch removes only
`X-Headroom-Project` from the managed mapping while preserving all unrelated
header mappings.

Two independent rules decide what those two fields receive, symmetrically for
both clients. The selected provider decides the credential field; the route
decides the endpoint field:

```text
credential field = the decrypted secret, for a custom provider
                   else removed, for the built-in provider

endpoint field   = the provider's wrapper URL, with --via
                   else the selected credential's endpoint, for a custom provider
                   else removed, for the built-in provider
```

All four combinations are valid:

| | Direct | `--via` |
| --- | --- | --- |
| Built-in `official` | Both fields removed; the client uses its own login against its own vendor | Wrapper URL written, credential field removed; the client's own login reaches the vendor through the proxy |
| Custom provider | Credential's endpoint and its secret written | Wrapper URL written, the same secret still written; the proxy forwards it to the upstream that issued it |

Switching a custom provider between direct and `--via` changes the endpoint
field alone and leaves the written credential byte-identical.

Removing a field that is already absent is a successful no-op. Codex keeps
`model_provider = "custom"`, sets `[model_providers.custom].name` to the
provider name, and creates the custom table or its `name` field when either is
missing; existing `name` spacing and inline comments are preserved while its
value changes, and all other TOML fields, comments, ordering, and formatting
remain unchanged. Claude keeps its `env` object even when the last owned key is
removed, and every unowned key inside and outside `env` is carried through
unchanged. AgentDeck never reads, checks, writes, backs up, or deletes
`~/.codex/auth.json`, and never reads or writes Claude's stored login
credentials; each client alone owns its authentication.

Claude recognizes credential sources AgentDeck does not own, and any of them
overrides a built-in-provider selection without changing a field AgentDeck may
touch. When a Claude switch selects `official` and `env.ANTHROPIC_API_KEY` or an
`apiKeyHelper` setting is present, AgentDeck completes the switch and reports
the conflicting source on stderr. It never removes a field it does not own to
force its own selection to win.

A Claude client reads `~/.claude/settings.json` while it runs, but a process
that has already authenticated keeps that authentication: introducing a first
credential to a session that started without one is the sole transition that
can take effect live, while replacing or removing an existing key does not
cause re-authentication. AgentDeck has no per-session authentication state, so
it cannot know whether any given running session already holds a key, and a
successful Claude switch therefore reports one of two conservative,
direction-aware restart advisories on stderr, selected by whether the
completed selection carries a credential: a credential write states both
possible outcomes (a session that started without a key may adopt it live; an
already-keyed session keeps its current key until restart), and a
credential-free selection states only the guaranteed boundary (removing a key
does not re-authenticate an already-keyed session, and adoption of other
configuration changes is not established until restart). Neither text claims
that the switch reached every running session. The advisory is informational;
it does not change the exit status or the JSON envelope.

Whether the managed settings file matches a completed selection
(`ClaudeConfigMatchesSnapshot`) is a fact about the file on disk, not about
which credential a running client is currently presenting. After key
replacement or removal, the two can differ indefinitely: a match proves the
write completed, not that any running session re-authenticated.


AgentDeck changes Codex provider configuration on disk but cannot update
configuration already loaded by a running Codex client. Every successful Codex
switch therefore reports on stderr that the operator should start a new Codex
session or restart the running one to ensure the switch is applied. This
application-boundary advisory does not claim that Codex live-reloads provider
configuration, and it does not copy Claude's live-settings or conflicting-source
language. It follows the same informational, `--quiet`, exit-status, and JSON
envelope rules as the Claude advisories and effective-route line.

### Project Attribution

Project attribution is optional and scoped to an explicitly declared Headroom
wrapper. A client route is eligible only when its latest completed selection
used `--via`, the selected endpoint still equals the provider's current
wrapper URL, and the wrapper kind is still `headroom`. Eligibility is evaluated
per client and is observable through `agentdeck shell status`.

For `agentdeck run`, a completed selection for the requested client is also a
precondition for launching it: without one, the command exits with an error and
does not start the client. Once `agentdeck run` has decided to launch, failure
to derive or inject attribution does not block the child process. Managed shell
functions are fail-open: unreadable state, no completed selection, a direct
selection, a stale wrapper URL, or any other ineligible route omits attribution
and still executes the real client.

The project identity is the same cleaned full working-directory path used by
session indexing. Only its basename reaches the wire, percent-encoded as a URL
path segment; a literal `+` is encoded as `%2B` so path-style and form-style
decoders agree. Empty or nameless directory references produce no value.
AgentDeck never persists the full identity or wire value in its database or in
client configuration.

Eligible launches use one header with client-specific environment transport:

| Client | Launch environment | Request header |
| --- | --- | --- |
| Codex | `HEADROOM_PROJECT=<wire-value>` | `X-Headroom-Project`, through the managed `env_http_headers` mapping |
| Claude | `ANTHROPIC_CUSTOM_HEADERS`, preserving unrelated lines and appending `X-Headroom-Project: <wire-value>` | `X-Headroom-Project` |

A user-supplied value always wins. Codex leaves an existing
`HEADROOM_PROJECT` unchanged. Claude leaves an existing
`X-Headroom-Project` header unchanged, matched case-insensitively, and
preserves every unrelated custom-header line.

#### Resolver and compatibility primitive

`agentdeck shell env <codex|claude>` is the supported resolver used by managed
shell functions. For an eligible route it writes only the final environment
value to stdout. An ineligible route, unreadable state, or unavailable project
value produces empty stdout and exit status `0`; the real client must still be
launched. An unsupported client is a standard invalid-argument error.

The hidden `agentdeck shell-init --project-environment <client>` form remains a
byte-equivalent alias of `agentdeck shell env <client>` while any released
managed block or generated wrapper may call it. It is not a second contract and
must not diverge.

`agentdeck shell-init <bash|fish|zsh>` remains callable but is hidden from
recommended help. It writes sourceable `codex` and `claude` functions to
stdout only: running it does not install, activate, or persist anything. Bash
and zsh may use `eval "$(agentdeck shell-init <shell>)"`; fish uses
`agentdeck shell-init fish | source`. Persistent configuration uses
`agentdeck shell setup`.

This compatibility primitive cannot be removed while any of these dependencies
exist:

- managed blocks call it dynamically so a binary upgrade can change generated
  functions without rewriting startup files;
- generated wrappers and older managed blocks call the hidden resolver alias;
- `v0.2.1-rc.1` exposed manual sourcing through the Homebrew RC and manual, so
  deleting it would break already configured shell startup.

Like `completion`, `shell-init` is outside the GUI JSON data contract because
stdout is a shell program. Argument errors still use the standard error
envelope (`exit 2`, `command: shell-init`, `code: invalid_argument`).

#### Managed shell lifecycle

The reusable lifecycle shape is:

```text
agentdeck shell setup [bash|fish|zsh] [--rc <path>]
agentdeck shell status [bash|fish|zsh] [--rc <path>]
agentdeck shell remove [bash|fish|zsh] [--rc <path>]
```

With no target, every shell in use is covered. A shell is in use when its
default startup file already exists or it is the invoking shell. The invoking
shell is always included and its missing default startup file may be created;
another installed shell is not included merely because its executable exists.
Zsh uses `${ZDOTDIR:-$HOME}/.zshrc`. Fish uses
`${XDG_CONFIG_HOME:-$HOME/.config}/fish/config.fish`. Bash chooses
`.bash_profile` or `.bashrc` from the invoking shell's login state and also
includes existing default Bash startup files. An explicit shell limits the
operation to that shell, including an absent default file; `--shell` is the
flag equivalent of the positional shell. `--rc` selects a non-default startup
file and therefore requires a single-shell operation.

`setup` atomically installs an AgentDeck-owned managed block. It is idempotent:
an identical block is `unchanged`, and a recognized older block may be upgraded
safely. Duplicate, truncated, edited, or hash-invalid managed regions are not
overwritten. `status` is read-only and reports persistent state as
`absent`, `configured`, `modified`, or `invalid`; current-session JSON
activation state as `active`, `inactive`, or `inherited_from_ancestor`; and
each client's route eligibility with its reason. Text renders the inherited
case as `inactive (marker inherited from ancestor shell)`. An explicit missing
shell still produces one `absent` result.

`remove` deletes only a validated AgentDeck-owned managed block, preserving
every other byte, including command-completion blocks. Absence is an idempotent
success. Edited or invalid managed regions are not automatically removed.
Removal prints a missing-safe current-session deactivation command; executing
it succeeds whether the functions are present or absent.

Explicit multi-target lifecycle operations report every target and continue
after an individual failure. Explicit `shell setup` preserves successful
targets; any failed target makes the overall command fail. The all-or-nothing
rollback guarantee applies only to the automatic switch-time setup described
below, which restores each target's original bytes and existence state without
overwriting a concurrent replacement. Package installation and uninstallation
never invoke this lifecycle implicitly.

Managed blocks guard AgentDeck's presence. Bash and zsh use
`command -v agentdeck >/dev/null 2>&1 && ...`; fish uses
`if type -q agentdeck`. If the binary is absent from `PATH`, the block is
silent and inert and the real clients remain usable, including after package
uninstall. Only binary absence is suppressed: when AgentDeck is found, a
generation or source failure remains visible.

#### Switch-time setup and advisories

After a successful `provider use --via` leaves at least one client eligible,
the command may write startup files only when all of these are true: output is
text, `--quiet` is not set, stderr is a TTY, `--no-shell-setup` is not set,
the user has not persistently declined, and no valid managed block is installed.
It then runs the same all-or-nothing setup over every shell in use. JSON,
NDJSON, non-TTY, quiet, and explicitly suppressed invocations never write
startup files. `shell remove` records the persistent decline; an explicit
`shell setup` clears it. Automatic setup failure never rolls back the completed
provider switch and degrades only to the unconfigured advisory.

Attribution advisories are informational stderr only, are suppressed by
`--quiet`, never enter JSON output, and never change exit status:

- switching into an eligible route with configured integration says attribution
  is in effect, new shells are persistently covered, and gives the current-shell
  activation command;
- switching into an eligible route without configured integration suggests one
  `agentdeck shell setup`;
- switching out of an eligible route with configured integration says the
  functions remain installed but immediately stop injecting;
- other route/configuration combinations emit no attribution advisory.

`provider set-wrapper` guidance describes the prerequisites—an eligible route,
the derived marker, and configured shell integration—and never claims that
attribution is already active merely because wrapper metadata was changed.

Managed integration can attribute directly launched CLI clients. AgentDeck
does not attribute GUI app launches and makes no claim that a GUI app reads
project-scoped settings. A user may independently maintain project-scoped
settings such as `.claude/settings.local.json`; AgentDeck documents that recipe
but never creates or modifies the file.

#### Negative gate and invocation cost

Managed functions first test
`<state-root>/project-attribution.enabled`. When it is absent they execute the
real client without starting AgentDeck. When present they start one AgentDeck
resolver process and perform one read-only database open per client invocation;
the resolver still performs the complete per-client eligibility check. Exact
benchmark results and host method belong in the archived implementation plan,
not this living contract.
### Selecting the Built-in Provider

Selecting `official` returns the client to its own login state: Codex's
existing OpenAI or ChatGPT login, or Claude's existing subscription login. It
accepts `--client codex` and `--client claude`, takes no `--credential`, and
always removes the owned credential field. It removes the owned endpoint field
too on a direct switch; with `--via` the endpoint field carries the built-in
provider's own wrapper URL, which is how a client reaches its vendor under its
own login through a user-run proxy. The built-in provider does not create a
credential reference, encrypted secret row, or credential key file, and its
wrapper URL is the only state stored for it. It does create the same
operation-linked immutable selection snapshot as custom providers, containing
`official`, the selected client, no credential, the route taken, and multiplier
`1`. Historical attribution treats the completed
transaction time as the switch boundary.

Selecting `official` is not account or subscription management. AgentDeck
returns the client to whatever login that client already holds and never
enumerates, selects, stores, or refreshes an account, plan, or OAuth token.

Deleting a custom provider is allowed after use. The live definition and all
credential metadata and ciphertext are removed in one SQLite transaction,
while selection snapshots retain historical name, endpoint, credential name,
client, and multiplier attribution. Provider and credential deletion no longer
create external-secret recovery entries.

`provider list` and `provider show` read provider definitions without accessing
or decrypting credential ciphertext. Because endpoint and multiplier are
credential-owned, `provider list` shows provider name, type, aggregate clients,
credential count, and the provider's optional wrapper URL rather than a single
endpoint or multiplier. Credential
readiness belongs to `provider status` and top-level `credential` commands and
checks secret-row presence without decrypting values. Text `credential list`
contains `PROVIDER`, `NAME`, `REFERENCE`, `ENDPOINT`, `MULTIPLIER`, `CLIENTS`,
and `READY`; credential detail and JSON expose the same non-secret metadata. A
wrapper URL is provider-owned, so it appears in `provider list|show` and an
additive `wrapper_url` JSON field rather than on any credential. Output
never reports credential values or private compatibility references. Provider
definition JSON contains aggregate `clients` and `credential_count`, but no
endpoint, multiplier, credential reference, or nested credential details.
Provider status exposes credential detail only through the plural `credentials`
collection and has no deprecated singular `credential` projection.

Collection-shaped `text` results that use the shared ASCII grid renderer include
provider list/status/recovery collections, credential lists, session
list/search/document collections, extension lists, backup lists, and price
history. The usage report family (`usage summary`, `usage stats`, `usage
signals`, `usage sessions`, and `usage diagnose`) is explicitly excluded and
follows the dedicated responsive section, bar, and continuation-line contract
below. The
ASCII grid renderer uses only `+`, `-`, and `|`, adds one space of horizontal
cell padding, and draws a horizontal separator around the header and every data
row. It does not use Unicode box-drawing characters. Empty collections keep
their existing concise prose instead of rendering an empty grid, and detail
views keep their labeled-field layout.

For commands using the ASCII grid, column widths are calculated from terminal
display width rather than byte length so CJK and other wide text remain aligned.
Cells are left-aligned and are not truncated or wrapped. The implementation
uses one small width-focused dependency rather than a full table UI framework,
vendors it through the normal dependency workflow, and must continue to pass
the release size gate. JSON and NDJSON contracts are unchanged.

Text `provider status` uses the columns `CODEX ACTIVE` and `CLAUDE ACTIVE`.
Each active cell contains the selected credential shorthand; inactive cells and
the built-in `official` credential display `-`. Detail status includes one row
per client with active state, shorthand, and selection time. The additive JSON
`active[].selected_at` field retains the selection timestamp.

`provider current` returns the latest completed selection for each client as
`client`, `provider`, optional credential shorthand, whether the route went
through the provider's wrapper, the endpoint actually written, and
`selected_at`. `official` has no credential. Reporting the route and the written
endpoint is what keeps a wrapped selection distinguishable from a direct one
after the fact. Current/status reporting reads only selection and
credential metadata and never reads or decrypts credential values.

Every leaf command has a concise action description. Commands with positional
arguments additionally provide an `Arguments` section defining every value and
an `Examples` section with copyable invocations. `provider add` help explicitly
shows both first-provider creation and later credential addition, defines
`--credential` as the short name, and documents client-aware `/v1`
normalization. Help must expose defaults, managed paths, safety effects, and
advanced overrides without requiring users to consult source code.

Codex authentication/session files, including `auth.json`, and unrelated Claude
settings are never modified. Provider switching performs no endpoint health
check.

## Usage Collection and Attribution

Usage scanning reads existing local log files read-only:

```text
~/.codex/sessions/**/*.{jsonl,jsonl.zst}
~/.codex/archived_sessions/**/*.{jsonl,jsonl.zst}
~/.claude/projects/**/*.jsonl
~/.claude/projects/<project>/<session>/subagents/model-calls/*.jsonl.record
```

Claude's model-call record files are usage sources only. Session indexing
and search do not read them.

A source root such as `~/.claude/projects` may itself be a symbolic link.
Readers of that root follow it and
store source paths in the root's own spelling. Linked directories below a root
are not followed. A root link that loops or leads nowhere is a directory that
cannot be listed, and so is a root below such a link. A source that is itself
such a link is unreadable, and so is a known source below a directory link of
that kind. Such a directory link above no known source is not reported. The
usage and session indexes name the known sources; when one of them cannot be
opened, the other one still does. When two successive runs use different path
spellings for the same physical HOME, the new spelling can cause previously
counted malformed lines to be counted again and leave duplicate source and
session registrations that routine scanning does not clean up. In the tested
Codex and Claude samples, usage events, tokens, cost, and session-list counts
did not double.

The stored source path omits the Codex `.zst` suffix. When both files exist
at that logical path, the plain JSONL wins. A directory, a link that leads
nowhere or another name that is no regular file does not hide the other
representation. The scanner and session index use
decoded byte offsets. A change between plain JSONL and Zstandard preserves
the committed records when the decoded prefix matches, and parses only the
added complete records. Legacy checkpoints use their original anchors until
a new scan can store a full-prefix digest. Compressed sources are streamed
with a 64 MiB window and a 4 GiB decoded output limit. Individual records
use the same reading rules as plain JSONL.
The decoder writes no temporary transcript. A decode error or a changed
physical generation leaves that source's prior facts and checkpoint intact.
The scan publishes readable sources, completes removals, ownership and
classification. `scan`, `session scan` and `usage scan` then report partial
coverage in text and JSON, with a warning per source that gives its category,
its logical path relative to the user home and the reason. Doctor and desktop
health group these sources by category and reason, with a count and without
transcript text.

**Antigravity sources.** Antigravity usage and sessions come from three native
roots under the confirmed physical home—`.gemini/antigravity-cli` (CLI),
`.gemini/antigravity` (App 2.0), and `.gemini/antigravity-ide` (IDE)—plus each
T3 ACP instance root at `.t3/userdata/providers/antigravity/<instance>/antigravity-acp`.
ACP instances are enumerated afresh on every discovery, deletion check, and
watch fingerprint by listing direct entries of
`.t3/userdata/providers/antigravity` without following links; instance directory
names must be 1–128 characters from `[A-Za-z0-9._-]` not starting with `.`,
entries are capped at 256 (exceeding the cap reads no ACP root and marks partial
coverage), and admitted ACP roots are capped at 64 in ascending name order
(exceeding the cap reads the first 64 and marks partial coverage). Admission
walks each component from the home directory and rejects empty components,
`..`, symbolic links, unexpected file types, out-of-bounds targets, and roots
chosen through `GEMINI_HOME`, `ANTIGRAVITY_*`, `AGY_*`, or `T3CODE_HOME`; it
rechecks on open. Only the named files are read: inside an ACP root only
`conversation_summaries.db` (and existing `-wal`/`-shm` sidecars),
`brain/<conversation_id>/.system_generated/logs/{transcript.jsonl,transcript_full.jsonl}`,
and `conversations/<conversation_id>.db` (and sidecars) for completion are
admitted. The standalone Gemini CLI's top-level settings, credentials, accounts,
state, projects, and trusted-folder files, and all T3 or ACP content outside
that allowlist (including ACP `settings.json`, `cache/`, `installation_id`,
`daemon/`, `mcp/`, `log/`, and sibling T3 state), are excluded. Root-level
unreadable records for ACP use a fixed container-level record key
(`.agentdeck-acp/antigravity-acp` under the container) for container issues and
an irreversible instance-level record key derived from the instance entry's
normalized device and inode (without the instance directory name) for instance
issues, so the instance directory name never enters derived storage,
diagnostics, or backups.
The conversation database is used only to complete transcript responses under
the rules below. Each root's `conversation_summaries.db` is read through a
read-only snapshot of explicit columns of `conversation_summaries`; the main
file and existing `-wal`/`-shm` sidecars pass the same admission, no sidecar is
created and no checkpoint runs, and an active database without a trusted sidecar
is temporarily unreadable rather than opened `immutable`. An `app_data_dir`
value in a native summary may be empty or name an admitted native root by its
absolute path or its fixed directory name, such as `antigravity-cli`, and cannot
target an ACP root; in an ACP summary it may be empty, `antigravity-acp`, or
that root's own absolute path, resolving only to that root, and any other value
makes that summary database unreadable. Calls come from
`<app-data-dir>/brain/<conversation_id>/.system_generated/logs/transcript.jsonl`;
the sibling `transcript_full.jsonl` is used only when the main log is
unavailable and its shape is recognized, and to recover torn lines as described
below. Visible text is a record's `text`, or else its `content`; a prompt's
`content` contributes only the body of its leading `USER_REQUEST` element, not
the metadata Antigravity appends after it, and nothing when that element or
the metadata element appears in any other arrangement.
A complete line that is not valid JSON, typically the remainder of a record
Antigravity wrote without its head, is skipped. Whatever it carried is not
counted, the records around it are kept, and `usage scan` counts the line as
`malformed`. Step numbers identify what such lines held: when the steps missing
between the numbered records before and after them are exactly as many as the
lines, each of those steps that the sibling `transcript_full.jsonl` still holds
is read from it and its line is not counted as `malformed`. Any other count,
lines at the end of the log, a step already read, or a full log that is
missing, unreadable, changing, or without the step recovers nothing. Recovery
is best effort: the full log is a rolling window, so a session document
recovered from it is not restored by a later full read of the log once the
window has moved on, while the usage event already stored for it is kept.
When the sibling supplies a recovered record, its file observation becomes
part of the cursor key for usage and session. A change to that sibling alone
makes both re-read the primary. An unused sibling does not affect either cursor.
A read that resumes after torn lines counts only the lines of its own range, so
it can recover fewer steps than a full read would. A recovered step that the
primary log later holds with a different time, model or token count is
conflicting step evidence under the rule above. A full read with torn lines
and no recognized record, or a record over the per-record bound, remains
unreadable. A different physical log selected at the same path or during a
main/fallback handover is read as a first observation. A rename of the same
file does not remove its published-prefix protection under the same logical
source key. File identity checks
cannot detect every reuse of an inode.

A same-file rewrite containing torn lines and no longer matching this index's
published prefix is unreadable unless the other index has committed proof of a
clean rewrite that replaced this index's exact current publication. To issue
that proof, the publishing index needs eligible prior publications from both
indexes and must independently read a recognized, tear-free rewrite of both
prefixes. The proof binds the two authorized databases under one state root, the
logical source, the conversation, and the selected physical log. A first read,
an explicit session rebuild, or a read accepted by borrowing cannot establish
a replacement proof. Appends can carry an existing proof forward while it
remains valid.

The receiving index reads from the start under its own parser and verifies both
the clean rewrite boundary and the lender's current published boundary against
the log. Both cursors must fall on complete line boundaries with matching byte digests.
It rechecks the applicable proof and source stability before committing its own
events or documents and checkpoint independently. Missing, invalid, revoked,
unavailable, or superseded proof cannot relax the local rule. Without valid
proof, the scan preserves the old result and reports `source_unreadable`;
usage rebuild reports `usage_source_rebuild_failed`. Repeating the same scan or
merely adding valid lines cannot establish proof. Restore the protected prefix,
perform a complete clean rewrite, or retry after an existing eligible proof
becomes usable. Proof does not reconstruct missing calls or costs. See
[Session Search](#session-search) for the explicit session rebuild exception.

Each valid `PLANNER_RESPONSE` step is one call keyed by
`antigravity\x00<conversation_id>\x00<step_index>`, independent of root, log
file, offset, or mtime, so copies across roots, the main/fallback handover, and
replays count once; among copies the main log wins, then CLI, App, IDE, then
admitted ACP instances in ascending instance-directory name order, then the
canonical path. `CHECKPOINT` totals are never usage events. A call keeps
its raw model, UTC `created_at`, and verified non-negative tokens: plain input
is `input_tokens`, cache read is `cache_read_tokens`, output is
`output_tokens`, and cache write is zero; logical input and the context band
are plain input plus cache read, and each component is priced once.

Clients before mid-November 2026 wrote a `PLANNER_RESPONSE` without its model,
and the oldest without its token counts. The client keeps one generation record
per response in `<app-data-dir>/conversations/<conversation_id>.db`, table
`gen_metadata`, naming the model and the three counts. A response the
transcript leaves incomplete is completed from the generation whose
`last_step_index` is one less than its `step_index`:

- A response that carries all three usable counts and lacks a known model
  takes a name only from a generation with the same three counts and an
  agreed model across all occurrences of that step.
- A response that omits all three count fields takes the generation's counts
  and model only after a successful whole-log check. The check includes
  repeated steps, the prefix before the cursor, and every occurrence in
  `transcript_full.jsonl` when it supplies at least one recovered record.
  Counted responses without a generation do not block completion. Partial,
  invalid, overflowing, disputed, or mismatched counted evidence prevents
  backfill. A verified log with no count fields qualifies. An unreadable,
  oversized, changing, or cancelled check cannot establish agreement.
- The reader checks explicit names before accepting any generation evidence
  for a step. It compares all occurrences in the selected log and in a
  sibling used for recovery. Each admitted cross-root replica contributes
  one summary per step. Conflicting replica evidence withholds completion
  for that step and is reported by the scan. If the selected log exceeds
  the 256 MiB evidence limit, completion is declined and any admitted
  cross-root replica makes the scan report unverified agreement as a conflict.

For a log being read, the completion reader opens a private no-follow copy of
the database and any `-wal` and `-shm` sidecars. Before and after copying it
compares the device, inode, size, modification time, and file generation of
all four paths, including `-journal` and absent files. A present rollback
journal or a changed file set prevents completion. The reader queries only an
ordinary `gen_metadata` table with a stored `data` BLOB column. It skips
malformed records, disagreeing repeated protobuf facts, and counts whose sum
exceeds the supported range. The database is outside the watched paths. Usage
and session retain the checkpoint for a failed snapshot and re-read the log
when the failed snapshot changes. A host-side failure creating or writing the
private copy also schedules one retry on the next scan for that database
observation. When the database is missing or temporarily unavailable during
replay, a proved transcript prefix keeps its previously indexed model if the
recovery evidence is unchanged, the scan reports no conflict, and the suffix
supplies no recognized model. A change to an admitted replica also replays the
selected log in both domains.
A missing, oversized, or unrecognized database leaves the response incomplete
and the log eligible for normal incremental scanning. A generation names
its model by an internal enum, a gateway name and a display name. A known enum
decides the name; otherwise a display name that starts with a model family and
carries a version is used in transcript form (`Gemini 3.8 Flash (High)` is
`gemini-3.8-flash-high`, Claude versions take a hyphen); otherwise the gateway
name. A transcript that carries a known enum in place of a model name is read
as that name. An unknown enum stays as written unless a generation that
satisfies the completion rules supplies a name. Antigravity model names accept
one reasoning suffix, `-low`, `-medium`, `-high`, `-xhigh`, `-max` or
`-thinking`, after exact names and aliases have been tried. A replay can name
a stored call or tool call and fill missing counts. A stored known enum
establishes the same identity as its resolved name, so a different replayed
name conflicts. An unknown enum leaves the replay eligible to supply a name.
Replays preserve established names, counts, and compatible pricing selectors
bound to the invocation. An accepted request name also names its associated
unnamed tools, including when an occurrence without tool entries supplies the
name in the same scan that first supplies the tool. Tool calls map to the
existing work-signal categories: `read_file`, `view_file`,
`grep_search`, `list_dir`, and `find_by_name` are `read`; `write_file`,
`edit_file`, `write_to_file`, `replace_file_content`, and
`multi_replace_file_content` are `edit`; `run_command` is `bash`;
`call_mcp_tool` and `mcp_<server>_<tool>` are `mcp`; `enter_plan_mode`,
`exit_plan_mode`, and `update_steps` are `other` with planning evidence;
`invoke_subagent` is `other` with delegation evidence; anything else is
`other`. Raw arguments, commands, paths, and results are discarded after the
salted file digest is derived. A change to a summary, sidecar, or log during a
read does not advance the cursor and marks partial coverage. A source removed
by `agy conversations clean|compact`, by hand, or by deleting an ACP instance
leaves the session index only when the round has no Antigravity root-level
unreadable record, a fresh root enumeration at removal time is complete without
issues or truncation, every enumerated root confirms both logs and summary rows
are absent, and the deletion proof re-enumerates with the same digest before
commit; once confirmed, sessions present only in a removed ACP instance leave
the session index while confirmed historical usage and pricing evidence stay,
and a temporarily unreadable source keeps its previous facts. Failure isolation
is scoped by root family: a failure in one ACP root affects only that root's own
conversations and conversations with a readable log replica under that root,
leaving native conversations and other ACP instances unchanged (except that any
root-level failure defers removals and summary-only rewrites until a complete
round). Usage, session, and extension readers accept `antigravity`
wherever they accept a client, including `usage stats|signals --client`.

**Antigravity pricing.** Pricing looks up the full raw slug and current
explicit aliases first, then strips one recognized trailing reasoning tier
(`-low`, `-medium`, `-high`, `-xhigh`, `-max`, `-thinking`) and looks up once more; the tier
never acts as a speed tier, and internal IDs are priced only through an exact
ID or an explicit alias. The user-specified aliases `gemini-flash-worker-agy`
to `gemini-flash-latest` and `gemini-pro-orchestrator-g1-pro` to
`gemini-pro-latest` map two Antigravity agent names by name; they are the
user's decision of 2026-12-07, not vendor-published aliases. A match must resolve to
one supported first-party vendor (`google`, `anthropic`, `openai`, and so on)
with a rate valid at the call time. Every Antigravity call, past ones and T3
ACP calls included, is attributed to the built-in `official` provider with
`exact` quality and the `effective_route` reason, as the native sign-in of the
other clients is. Its billing channel is `personal_subscription`, which shows
the API-equivalent amount, unless native evidence bound to the call proves an
API key (`modelProvider == "gemini"`), which is `api_key`. Current settings, T3
authentication configuration (`t3-runtime-modes.json` or ACP `settings.json`),
file mtimes, and current account digests are no evidence of an API key for a
past call. AgentDeck does not switch Antigravity to an API key or another provider.
The ChatGPT subscription policy applies only to Codex
calls, so an Antigravity call to an OpenAI model uses the API-equivalent rate.
Models without a trusted rate keep their usage and appear in
`unpriced_models`, and a zero price requires an explicit rate or policy.

The scanner remembers a compressed source whose content is invalid, truncated,
empty or over a decoder limit, and skips that physical generation until the
file, the decoder or its limits change. Open, read and permission failures
remain available for diagnostics and do not suppress retries. `usage rebuild` and
`session rebuild` read every source again. A source it could not read keeps its
indexed data, and the next scan reads it in full even when its metadata still
matches the checkpoint. Damaged failure records are discarded and rebuilt.

A Codex source counts as removed only when neither its `.jsonl` nor its
`.jsonl.zst` file exists at the time of removal. A Claude source has one
physical file, either a project `.jsonl` or a model-call `.jsonl.record`.
A path whose parent is not a directory does not exist, and a
directory in place of the file is no source. A source is not removed while its
name or the nearest existing directory above it is a link that loops or leads
nowhere. A directory that cannot be listed is reported as an unreadable source,
and no source below it counts as removed. This holds beside a readable Codex
source of the directory's logical name; that issue's path ends in a slash.
An incomplete final record in an immutable compressed rollout is not stored,
does not contribute a record and does not leave its coverage pending.

The importer may read user-message text, allowlisted tool arguments, and shell
command strings transiently while it classifies a turn and derives file and
workflow signals. It reduces those values before constructing the persisted
record. The usage database retains timestamps, logical session/event/turn
identifiers, model IDs, token components, source ownership and byte ranges,
parser version, attribution metadata, and safe tool-call metadata: tool name,
start/completion time, terminal status, duration, bounded tool kind and MCP
server, a read-shaped-command flag, and a bounded `testing`/`chore`/empty
command hint. Per-file rows retain only a machine-salted path digest, a capped
base name, and write direction. The database does not retain raw prompt or
response text, raw tool arguments or results, shell command text, directory
structure or full target paths, attachments, environment data, reasoning, or
credentials.

**Codex rollout responses.** The first valid `session_meta` establishes the
source's canonical owner from `payload.id`, with `payload.session_id` as the
legacy fallback when `id` is absent or empty. The owner stays fixed across
append scans. On a fork, the scanner uses owner-bound native records, a
verified history boundary, and local launch and turn context to distinguish
local requests from inherited history. Inherited copies are excluded even
when the original source is unavailable.

A local top-level `token_usage_record` supplies the preferred usage vector
when its response ID, turn, time and tokens are valid and `thread_id` matches
the owner. A verified legacy `event_msg/token_count` still supplies usage for
a request without a paired native representation. Legacy usage is the
non-negative component-wise delta of successive valid `total_token_usage`
snapshots, with `last_token_usage` as the first, missing or reset fallback.
A missing total clears the cumulative baseline and an unchanged total emits
no usage event. The cursor persists the baseline across appends and restarts.
Legacy event identity uses the session, turn, model, timestamp and canonical
last/total snapshots to preserve separate invocations, even when they share
a timestamp. The stored `event_id` still identifies the logical turn.

Dual writes are paired one-to-one using the same owner, request boundary and
token vector. When the legacy record precedes the native one, pairing also
requires matching cumulative evidence. A `compaction_response_id` can link
a native response to a unique compatible legacy candidate in the same local
compaction segment, including across turn IDs. A verified pair contributes
one response with native usage and time. Cached input is part of input and is
subtracted before ordinary input pricing. Reasoning tokens are part of output.

**Guardian response attribution.** A valid Guardian `raw_response_completed`
in the requester's rollout can measure a response from a review, background
compaction, or classifier. When only the requester is proven, the response
contributes to the requester's subtree as a separate Guardian subtotal and
to global usage. Own invocations and session counts come from independently
verified execution and session evidence.

The internal response key combines the response ID digest with the
reconciliation scope and canonical thread ID. An execution is keyed by its
own thread until a Guardian request match can be verified. For that match,
the typed Guardian child must identify its direct root parent as the
requester in the native record, and the child's `root_turn_id` must match the
parent-side `guardian.parent_turn_id` for the same response ID. A verified
pair settles on the requester's Guardian key in either arrival order. The
source transaction moves a previously booked Guardian subtotal to the
child's own usage. If execution was already booked, the parent record
corroborates that response and the execution key is retired in the same
transaction. The verified execution supplies the measured usage. With the
same usage and pricing evidence, the move preserves token, amount and
response totals. Later verified model, tier, route or policy evidence can
reprice that same response. A pricing policy still requires its own evidence.

Unverified links keep independently proven executions in their original
threads. A measured response with ambiguous ownership can contribute once
globally while its tree position remains unresolved. Conflicting vectors
with no independently confirmed measurement keep only the occurrence and
raise `session_tree_response_conflict`. Occurrence records supply coverage
before aggregation and pagination. Raw response IDs, candidate vectors and
source provenance stay internal.

Claude retains these components independently:

```text
input_tokens
output_tokens
cache_creation.ephemeral_5m_input_tokens
cache_creation.ephemeral_1h_input_tokens
cache_read_input_tokens
```

Aggregate cache creation remains visible with the original token fields.
Pricing applies the documented five-minute cache-write rate to tokens with
unknown TTL, including the positive remainder after subtracting any reported
five-minute and one-hour buckets from the total. This default adds no warning.

**Claude compact usage.** A model-call record can supply usage for a Claude
context compaction. The scanner pairs a recorded compact send with its
answered compact return in the same file and session. The return needs a
request ID, a valid timestamp and valid nonzero usage, and the send supplies
the model. The return time is the usage event's timestamp. The scanner reads the
top-level usage totals and any reported cache-write split once. It does not
add the `iterations` breakdown to those totals.

A Claude request counts once within its session, across ordinary assistant
messages, compact records and archived copies. A later assistant message
can take over a verified matching request with the same usage without
increasing totals. A disagreement leaves the already counted values in place
unless evidence from the original record proves a correction. If the
available evidence cannot establish that a candidate is a distinct execution,
the scanner keeps any previously counted usage and defers the candidate.
Unresolved overlap makes coverage partial. Independently verified calls
still count. The scanner does not allocate group or mixed totals among
requests, models, dates or costs, or use research sample counts to backfill
usage or infer charges. A bare event such as `"type":"ai-title"` without
usage still cannot supply usage.

Changed compact record files are read from the start so a newly completed
return can be paired with an earlier send. Truncation, deleted lines and
rewrites that omit a previously counted call preserve that call. Subsequent
scans, rebuilds and restored copies reconcile it by request without counting
it again.

The Claude request index migration starts with empty request and source
indexes and keeps existing usage. The first usage scan after upgrade
considers all discoverable compact record files still on disk. It rereads
ordinary Claude logs where their history is needed to establish request
ownership. Unrelated unchanged compatible logs keep their checkpoints.
During scanning and rebuild, ordinary logs needed for a compact record are
processed before it. If a required source is unavailable, the scanner keeps
the prior usage and defers claims that need that evidence. Older compactions
without surviving per-call evidence cannot supply new usage.

Scanning is incremental per source. A stable per-file cursor and append
verification let normal scans reuse unchanged inputs. A mutation, forced
rebuild or parser version change re-reads a source from its start. A Codex
append can also require a re-read when later evidence changes the inherited
boundary, response pairing or request context. A parser version change can
make the first scan after upgrade read as much as a first-ever scan.
Schema 25 stores the platform change-time component beside identity, size, and
mtime. On supported filesystems an unchanged tuple avoids reopening every source
for an anchor hash; migrated zero values and platforms without stable change time
take the conservative reread path, so a same-size/mtime-preserving rewrite is not
certified unchanged.

Because that full re-read is expensive on real histories, long scans report
progress on standard error. Progress never goes to standard output, so JSON and
NDJSON output stays machine-parseable. Nothing is emitted for the first second,
leaving the common fast path silent; after that the scan reports processed and
total source files. `--quiet` suppresses progress entirely, and output that is
not an interactive terminal carries no ANSI escapes. Progress covers the
implicit scans performed by `usage stats`, `usage summary`, and `usage signals`
as well as explicit `usage scan` and `usage rebuild`. When a scan is triggered by a parser
version change rather than by new data, the progress output says so, because an
unexplained multi-minute wait after an upgrade is indistinguishable from a hang.

### Global Scan Contract

`agentdeck scan` requests one shared worker round for both usage and sessions.
Without `--scope` it waits for both domains; `--scope usage` or
`--scope session` changes only foreground waiting and presentation. The worker
continues the other domain after a scoped caller exits or disconnects. Text
success is exactly `Scan complete: usage.`, `Scan complete: session.`, or
`Scan complete: usage and sessions.`. A requested-domain failure returns a
non-zero exit and `Scan incomplete: <domains> failed.` without changing an
already exited scoped result.

Text and JSON modes put bounded English progress on stderr: waiting, checking,
importing committed aggregate counts, and calculating statistics. Non-TTY
progress has no cursor control; TTY uses one redrawn line; `--quiet` suppresses
progress but not final output or errors. No progress value contains a path,
source text, credential, percentage, or guessed total.

`--format ndjson` is the explicit version-1 `scan` event stream. Each line has
`schema_version: 1`, `command: "scan"`, UTC `generated_at`, `type`, `scope`,
`data`, and `partial`. Progress data carries a monotonic `sequence`, one of
`waiting|checking|importing|statistics|completed`, and aggregate usage/session
state plus committed/total/skipped counts. Exactly one final `type: "result"`
line carries `data.scope`, `data.usage`, and `data.session`. Unknown, malformed,
out-of-order, truncated, or over-limit events are failures; a slow or detached
subscriber cannot block ingestion or receive later console output.

Each domain reports every source failure encountered in that round in its own
`source_issues`, including failures discovered during commit validation and
failures already collected earlier in the scan. A recoverable change to one
source before commit does not prevent other valid sources from committing in
the same round. Only actual source failures are reported. Usage commits each
native Antigravity source that publishes usage data in its own transaction and
may batch coverage updates that reuse committed checkpoints, skipping entries
whose source observations fail recoverably. If an unchanged-set confirmation
fails source validation, session scanning falls back to the normal per-source
scan, which may batch writes. If source validation rolls back a regular
publication batch, the scanner retries the other prepared sources one at a time.
The public list keeps its existing filename labels and deduplicates identical
reported path, category, and reason combinations. The usage domain's terminal
`changes.malformed` totals skipped malformed records across clients from usage
results committed in that round.
The session domain's `scan.skipped` includes unchanged sources. A domain
can complete with source issues.
The envelope's `partial` can also reflect session problems, and the two
domains can complete independently. Desktop presentation uses the verified
usage terminal and its own source issues, subject to the
[application's refresh rules](#desktop-application).

When scan performance tracing is enabled, `scan.end` records round totals for
`read_bytes`, `read_calls`, and `read_ns`. They include measured log reads by
both Antigravity consumers and have no per-consumer or per-client breakdown.
Antigravity streams include full reads, resumed suffixes, replica and evidence
reads, fallback recovery, rereads and the bytes already read on failure or
cancellation. Unchanged sources that skip parsing contribute no stream bytes.
Prefix validation, anchor lookback, source discovery and SQLite copies are
outside these counters. The reader checks proof boundaries during the full
read it already needs.

`usage stats`, `usage summary`, and `usage signals` scan synchronously before
reporting so a report reflects current sources. Stats and summary provide
`--no-scan` to return the stored aggregate immediately for callers that prefer
staleness to waiting. `usage signals` deliberately has no stored-only mode: its
contract always attempts the scan before reading the persisted derivation. If
that scan fails, it returns the last committed signals with `partial: true` and
the stable `scan_incomplete` warning. No implicit scan moves to the background,
which would make report contents depend on a race.

Stored-only stats and summary also read persisted source coverage. Incomplete
history, unknown coverage, and known uncommitted updates produce respectively
`source_coverage_partial`, `source_coverage_unknown`, and `source_update_pending`.
They preserve committed values, exit successfully, and set JSON `partial: true`;
text warnings go to stderr. These warnings combine with existing pricing and
scan warnings. A legacy database without coverage is unknown, not complete.

### Model identity and invocation pricing

The usage index retains the model label reported by the client. Invocation
pricing applies the eligible Codex Guardian free rule before model identity
resolution, using the original label for tariff selection. A matching
`free_activity` rule returns zero API-equivalent cost and excludes the call
from quota samples.

For other calls, a response-bound actual model supplies the lookup ID when
present. Otherwise the logged label goes through normal catalog lookup,
including existing aliases and dated-ID rules. The embedded identity table is
a fallback for a non-Antigravity lookup miss with no actual model. It matches
the exact client and label.

A confirmed interval requires `scoped_vendor_identity` evidence and covers
`[from, to)`. The call must separately establish both the interval's
endpoint and an allowed credential channel. An official endpoint requires
exact official attribution. The credential channel must come from per-response
pricing facts. An inferred billing channel, public descriptions, a context
window or the number of local calls supplies no interval proof.

The production table contains one `display_name` entry, `codex-auto-review`,
with no confirmed interval. A lookup miss on this entry outside the free
path and without an actual model yields `model_mapping_unproven`.
An experimental table entry yields `model_experimental` on its fallback
path. A response model identical to the logged label skips the identity
table and emits no `model_resolution`. A confirmed mapping or a response
model different from the logged label retains its target in
`model_resolution` even when the target has no catalog match. A lookup miss
uses `model_unresolved` in the same-label, different-label and confirmed
mapping cases.

Invocation pricing in `session show <id> --tokens` can include
`model_resolution`. Text shows `MODEL MAPPING` for a table resolution or a
response fact that differs from the logged label. A confirmed interval
also identifies its rule and evidence source in `PRICE RULE`. Summary and
stats JSON include `mapped_models` and `unpriced_models`. Each unpriced
entry includes `unmapped_unpriced_calls` and `unmapped_reasons`, which cover
the remainder outside its mapping groups. The corresponding text uses
`MAPPED` for present groups and `UNPRICED` for the report's unpriced entries.
In the legacy layout without signals or pricing totals, `--top` caps the
separate `UNPRICED MODELS` list. It never truncates the `UNPRICED` model line.

### Serving Publications and Optional Telemetry

The macOS App restores a validated serving publication asynchronously before
starting background work. Opening or changing a panel consumes the in-memory
publication; it does not wait for a scan, quota probe, or telemetry event.
An empty state imports today's sources first and publishes committed partial
coverage before completing history. Unavailable domains remain unavailable,
never fabricated zeroes. A failed replacement preserves the last valid data.
Publication identity, schema, epoch, ownership, permissions, size, corruption,
and local-day validity are checked before binding a cached value.

The App's private v2 bootstrap terminal reports the final publication outcome
in `terminal.data.final_publication`, separately from the usage and session
results. `succeeded` includes the `publication_id` of the final snapshot whose
installation was confirmed on disk. `failed` means the final publication was
attempted without confirmation of installation. `not_attempted` means the worker
confirmed it did not reach final publication. These two outcomes omit the ID.
A missing field means the outcome is unknown. Replaying a persisted receipt
preserves the recorded outcome, including an absent field. The public v1 CLI
scan stream retains its existing bytes and domain outcomes.

The App confirms refresh success when both domains complete and the
`succeeded` ID matches a snapshot verified for the current ownership and
generation. On receipt replay or recovery, it checks the ID from the terminal
against the current verified snapshot. A preview or a prior ID provides no
final confirmation. A failed publication preserves the latest valid display
data and follows the existing refresh failure handling. An unattempted
publication follows the existing cancellation or domain failure handling.
For a completed round with an absent or unrecognized publication outcome, the
App keeps valid display data without recording refresh success or failure. If
no valid data is available, the App shows the existing first-read failure
surface with its retry action.

The default engine remains finite. File events trigger bounded updates; wake
and re-enabling automatic updates trigger bounded reconciliation. Disabling
automatic updates stops App file watching and polling, while startup, manual,
and CLI requests remain available. App quit stops App-owned watching and work
at checkpoints without cancelling accepted finite CLI obligations. Closing the
popover only detaches its display. Widget reads the bounded App Group projection
and never starts a helper or scans sources. Wire v1 stays compatible; internal
publication notifications do not extend the public v1 scan event stream.

The compiled pricing version combines the bundled catalog version with the
effective model identity table digest. Publication and derived pricing caches
check this value before reuse. A change in that digest can invalidate a cache
without rewriting stored events.

When an existing publication can still be served, its available health data
can be re-evaluated for the current clock. For an existing `price_freshness`
row, this requires a parseable, nonzero `basis_at` and a nonempty
`age_basis`. A verified change in usage revision also allows the reader
to replace an existing price-age row
from current catalog facts if it can open the core read-only and the facts
are present and recognizable. Neither path creates a missing row or
publishes new totals. An expired local-day window follows the existing
bootstrap path.

`telemetry status`, `config-preview`, `enable`, `disable`, and `import` expose
the optional loopback-only OTel receiver. Collection is off by default and runs
with the App; enabling it does not install a service or an independent engine.
Status separates configured preference, actual listener, producer configuration,
received observations, and reconciled usage. HTTP silence does not prove a
disconnect. Pending or unsupported observations do not increase totals.
Status uses the state index. For reception without usage, it takes the maximum
receiver time among the newest 4096 rows in the unmetered state by insertion
order, including imports in the window. If none is from the receiver, it
queries the exact receiver maximum in that state. An import-only tail can
require traversing that state index. A receiver record without
usage only proves reception: at most one per minute is stored, so a replay of the others
is counted as unmetered instead of duplicate. Records with token counts and all
imported records are stored as before. When the App cannot read status at
launch it retries with increasing delays, so collection still starts.

Codex Memories and exporter configuration are read-only observations of the
user-level config. Explicit Memories off stops collection without changing the
saved preference; unknown does not infer off. Memories on with no collection
warns about uncounted background usage. `enable --write-codex-config` is explicit
consent to append an AgentDeck-managed `[otel]` block; an existing exporter is
never overwritten. Disable removes only an unchanged managed block and retains
usage and journal data. Preview redacts the local token unless explicitly
revealed. No prompts, responses, or tool output enter the telemetry journal.
JSONL and OTel are reconciled per observation, as described under
[per-observation telemetry replacement](#source-identity-formats-and-retention),
so the same execution is never counted twice; unsupported producer capabilities
remain capture-only.

Attribution has three explicit qualities:

- `exact`: an exact run or an effective session route proves the provider and
  multiplier that the event used.
- `estimated`: a route effect is ambiguous, or the provider timeline supplies
  only a session-start snapshot.
- `unattributed`: no provider snapshot covers the session-start position; no
  multiplier-`1` default enters real spend.

Resolution for a single event is ordered and total. An exact run binding wins.
Otherwise the effective session-route sequence is positioned at event time;
known `SessionStart`, same-provider `ConfigChange`, and Claude's adopted
no-key-to-first-key transition are `exact`, while unknown or unproven route
effects are `estimated`. Otherwise the provider timeline is positioned at the
logical session start and is `estimated`. If that lookup has no row, a
client-wide existence check returns `before_adoption` when the client has no
timeline anywhere and `coverage_gap` when a timeline exists but does not cover
the position; both are `unattributed`.

Every event carries exactly one reason: `exact_run`, `effective_route`,
`ambiguous_route`, `timeline_snapshot`, `before_adoption`, or `coverage_gap`.
Antigravity events do not use the timeline: they are `official`, `exact`, and
`effective_route`.
`usage summary` exposes all six initialized keys in JSON and the non-zero keys
in text. Provider-cost fields are real-spend fields: non-spend-eligible and
partially priced events do not enter `known_provider_cost`, any such event makes
`provider_cost` unavailable, and `unattributed_catalog_base_cost` separately
reports complete catalog-base amounts for `before_adoption` and `coverage_gap`.
A logical session is split only at effective boundaries, and an old exact run
never captures later unwrapped events merely because the logical session ID
matches.

Overlapping or ambiguous client lifetimes are downgraded to `estimated`; the
tool never silently claims exact attribution. A second managed run for a client
that already has one is accepted rather than refused: both overlapping runs are
downgraded, because losing exactness is a smaller harm than preventing a client
from launching.
The wrapper waits for every started child and propagates a failed client exit
as a runtime failure in text and JSON modes. If wrapper bookkeeping or scanning
cannot prove the source range, it closes the run as `estimated` rather than
leaving an incomplete or falsely exact run. When the final scan cannot read a
source of the run's client, the run stays exact only if the source has the same
file generation as before the client started. Otherwise the run closes as
`estimated` with `wrapper_cleanup_failed` and the command exits `1`. A
directory that cannot be listed has no generation to compare. A link that could
not be resolved at either end and has the same generation and target does not
affect the run. If such a link
appeared on the path of a source, changed or was removed in between, the run
closes the same way even when the final scan reports no unreadable source. A source first
observed or restored during a managed run can bind only events at or after its
start.

Client lifecycle Hooks are the supported source of those boundaries.
`agentdeck usage hook setup|status|remove [--client codex|claude|all]` follows
the same lifecycle contract as `agentdeck shell setup|status|remove`: setup
merges only AgentDeck-owned entries and is idempotent, status reports `absent`,
`configured`, `modified`, or `invalid` without changing configuration, and
remove deletes only entries still matching the owned form, never rewriting an
edited or unverifiable region. No package installation path writes Hook
configuration. The two lifecycles deliberately share no implementation: Hooks
merge JSON — Codex `hooks.json`, Claude `settings.json` — while shell
integration owns a text block.

An owned entry is a command entry invoking
`agentdeck usage hook event <codex|claude>`. AgentDeck registers `SessionStart`
for Codex, and `SessionStart`, `ConfigChange`, and `SessionEnd` for Claude.
`configured` requires exactly one owned entry for every registered event; a
duplicate, a partial set, or an altered entry reports `modified`, and hook
configuration that cannot be decoded reports `invalid`. Writing Hook
configuration preserves unrelated hooks and unrelated keys, so a provider
switch and a Hook lifecycle command may touch `~/.claude/settings.json` in
either order without loss.

Codex may still require the user to trust a newly written Hook through its own
`/hooks` approval. AgentDeck reports that limitation and never modifies or
circumvents client trust state.

The handler `agentdeck usage hook event <codex|claude>` is hidden and accepts
only known, bounded lifecycle payloads. It writes nothing to standard output
and fails open at every step: oversized, malformed, or unrecognized input,
unavailable state, and any recording failure all end in success without output,
because no attribution outcome may prevent a client from starting, resuming,
reloading settings, or exiting. Other programs, such as Cursor, also run the
Hooks in a client's configuration, so after reading the bounded input, and before
any state access, the handler checks the marks of its caller. They are evidence
from the environment and the payload, not proof of which program ran it. An event
of either client is ignored when `CURSOR_VERSION` or `CURSOR_PROJECT_DIR` is set
to a non-empty value or the payload has a top-level `cursor_version` of any value;
this takes precedence over an inherited `CLAUDECODE=1`. A Claude event also
requires `CLAUDECODE=1`, which Claude Code documents for the Hook commands it
runs. Codex documents no such variable, so none is required for its events. An
ignored event ends in the same silent success, opens, creates, and upgrades no
state, and writes no refusal record.

The marks have two limits. A real Claude Hook that lacks `CLAUDECODE=1` is dropped
silently and establishes no Hook boundary: attribution keeps to an exact run, an
effective route already recorded, or the provider timeline at the session's start,
and is unattributed where none of them applies, while ordinary scans still read
its usage. A process that inherited `CLAUDECODE=1` and carries no Cursor mark is
admitted. The installed command is the same in every case.

An event that is about to be recorded upgrades older state first, as described under
[Transactions, Recovery, and Concurrency](#transactions-recovery-and-concurrency),
because no later scan can restore the provider in effect at that moment. The
handler waits for other programs' ownership, scan and state locks for at most
two minutes in total, and for `SessionEnd` one second. An upgrade that has
started is not cut short, and the client waits for it. The event is recorded
only if both databases are then usable, including when another program finished
the upgrade; otherwise it is dropped. A store-open refusal identified as
`schema_ahead` additionally attempts to write the bounded, private
`hook-refusals.json` diagnostic described under [Doctor](#doctor); this is not a
session route or a client payload. A diagnostic write failure is also swallowed,
and both stdout and stderr remain empty with exit `0`. The hidden handler uses
text format, not a JSON error envelope. When Hooks are absent, untrusted,
disabled, or failing, attribution falls back to the file-only estimated
behavior above; a client is never reported as unattributed merely because its
Hooks never ran.

A recorded effective boundary carries the logical session, the observed instant, and the
provider, multiplier, and wrapper state of the completed selection in effect,
together with the event that produced it. It stores no client payload beyond
the validated event shape. Persisted route quality remains compatibility data;
read-time classification derives the verdict and reason from the Hook event,
the positioned route, and its prior effective state. A boundary equal to that
session's most recent one is not recorded twice, so duplicate delivery is
harmless.

Two events establish boundaries. `SessionStart` does so for both clients, but
only when its transcript validates and a completed provider selection exists; a
`compact` source establishes none, because compaction continues the same
routing. For Claude, `ConfigChange` also does, and only for a user-settings
change to the managed settings file: AgentDeck reconciles that file against the
current selection and records either the matching provider, or provider
`unknown` when the two disagree or no selection exists, rather than guessing
which side is stale. A `ConfigChange` boundary is therefore possible where
`SessionStart` would record nothing. `SessionEnd` is registered but records no
boundary.

Schema v17 creates `usage_session_routes` for those boundaries and drops the
single-active-run index, which is what makes an overlapping managed run a
downgrade rather than a refusal.

Incremental import tracks inode or platform file identity, path, cursor,
partial line state, size, modification time, and prefix hashes. It detects
append, equal-length prefix rewrite, growing rewrite, truncate, replacement,
archive move, and interrupted final lines. Stable event keys prevent duplicate
counting when files move or snapshots repeat.

Usage source cursors record a parser version. Schema v11 initializes existing
sources to an outdated version so the next normal usage scan atomically rebuilds
each source with invocation-level Codex events; new sources record the current
parser version immediately. A parser-only rebuild preserves completed exact-run
attribution by reapplying the recorded source byte ranges to the new event keys.
If one source cannot be rebuilt, its previous cursor, events, sessions, and run
bindings remain usable.

Schema v12 adds the persisted Codex cumulative cursor. Parser version 2 forces
source-atomic rebuilds so source rebuild, mutation, and parser invalidation all
restart cumulative state from byte zero. Stable Codex event identity uses the
logical session/turn/model/timestamp and canonical usage snapshots, never the
source path, so archived copies do not duplicate cost.

Schema v13 adds source-owned safe tool-call metadata. Parser version 3 rebuilds
each source atomically to populate it. Tool-call identity uses the logical
client/session call ID, never the source path; duplicate archives therefore do
not duplicate activity, and candidate-only orphan recovery re-homes tool
ownership when an original or archive disappears. If the last source
disappears, the tool records remain available to usage queries. Source mutation, parser-version rebuild, and failed
candidate retry retain the same atomicity and unchanged-source isolation
guarantees as usage events.

Schema v20 adds `turn_index` to usage events and tool calls, adds bounded
`tool_kind` and `mcp_server` metadata, creates `usage_tool_files`, and reserves
`usage_work_signals`. Parser version 5 re-reads already indexed sources so
Codex and Claude histories backfill the same turn and tool reductions. Schema
v21 is the delivered classifier schema: it replaces the still-empty reserved
signals table with pending/classified state, message and intent reductions,
source ownership, and the final activity category fields; it also adds the
bounded command-read and command-hint reductions used by workflow and
cross-scan classification. Parser version 6 re-reads version-5 sources so an
upgraded database backfills classifications instead of showing empty signals.
The core database schema at that historical boundary was v21.

Usage parser version 8 restores current Codex work-signal envelopes and replays
older Codex source projections on the next normal scan. That Codex-only upgrade
did not change the Claude parser. Derived Activity/Workflow/Tooling values may
change as missing history is recovered; usage event identity and token facts
remain authoritative.

Usage parser version 9 records per-request pricing facts. The first normal scan
after the upgrade reads every present source at an older version once, plain or
compressed, of both clients; no older version stays current. A Codex source at
version 8 or a Claude source at version 7 or 8 only gains facts for the requests
it owns and whose stored values it still proves. Its events, tool metadata, work
signals, sessions, run bindings and OTel ownership are not rewritten, and
records past the stored cursor are imported as an append. Other older sources
and replaced content follow the source-atomic rebuild above. Facts and the new
version commit together per source, so an interrupted or failed scan resumes
with the remaining sources. Requests whose source is gone keep no facts. The
session index parser version is unchanged.

Once counted, usage is retained for every client when its source disappears.
The usage store keeps the events, tool metadata, work signals, run bindings,
and session aggregates. Existing duplicate sources for the affected client and
session can take ownership of matching stable keys, and copies discovered later
use the same stable keys. A
`usage rebuild` that could not read a source leaves pending transfers to the
next scan. A scan ends them, and a stored source of an affected session that it
could not see, such as one below a directory it could not list, is read in full
when it is next seen.
Retention does not cause unchanged files to be opened in later routine scans.
The session search index continues to remove text and metadata when the last
physical representation of its source disappears.

Using two spellings for the same home directory, such as a symlink and its
target, can register the same source and session twice. The first scan under
the second path can count previously skipped malformed lines again. Routine
scans do not consolidate these registrations.

Each inventory classifies paths as added, appended, mutated, or removed. Normal
scan and watch skip unchanged historical files unless a parser replay or a
known dependency requires a read. Processing and checkpointing use the same stable
inventory. If the same source identity grows while it is being scanned, the
scanner revalidates the bounded snapshot bytes and cursor anchor, commits that
stable prefix, and leaves the later suffix visible to the next poll. Truncate,
replacement, identity change, or changes inside the validated snapshot remain
hard mutations rather than being accepted as append-only growth. Byte
revalidation applies even when the final size and modification time match the
inventory entry, while remaining bounded to the cursor anchor and the snapshot
suffix instead of rereading the complete historical prefix.
A content reset reads the affected source again and commits its events,
exact-run source metadata and session aggregation in one transaction. Counted
records it no longer contains are detached rather than deleted, as described
under [no withdrawal](#source-identity-formats-and-retention). A missing source
keeps its committed usage facts through routine scan and explicit rebuild.

The Claude compact retention rules above also apply when a surviving source no
longer contains a previously counted call.
No round of `watch --domains usage` opens or creates the session database or
its sidecars, including when a session proof might help. It uses only local
protection. A clean rewrite missed during usage-only watch may be impossible
to verify later. Before its first round this watch upgrades older state like a
command that writes, as described under
[Transactions, Recovery, and Concurrency](#transactions-recovery-and-concurrency);
this is the only time it may touch the session database. If an earlier upgrade
may be unfinished, it first reads the version that database has committed.
Without a core database it checks whether a session database exists, reads the
version of one that does, and never creates one. An index that it has to read
but cannot, or that is damaged, ends the watch with an error before the first
round.

`usage rebuild` also operates one source transaction at a time instead of
deleting all rebuildable usage tables before scanning. A failed source keeps
its prior events, cursor, event-to-run bindings, exact-run source ranges, and
session aggregation; successful sources may still complete. Duplicate stable
event keys use deterministic canonical-path ownership. Rebuild processes the
same priority from highest to lowest, and a lower-priority source cannot update
an event still owned by a higher-priority source whose transaction failed.
Claude compact records follow the ordinary-log dependencies and request
deduplication rules above.
The command returns success with
`partial: true` and a stable `usage_source_unstable` or
`usage_source_rebuild_failed` warning, and does not advance the usage watch
checkpoint until every source succeeds. A forced rebuild of unchanged content
does not increment `source_resets` and preserves valid event-to-run bindings and
exact-run source ranges, while a detected mutation continues to invalidate
bindings whose byte ranges can no longer be trusted. Text `--quiet` still emits
partial rebuild warnings and suppresses only a complete warning-free success.
For Antigravity, forcing a usage rebuild reads the log again and retains the
local protected-prefix check.

The JSON counts of `usage scan` and `usage rebuild` also include `replaced`,
`removed`, `unsupported`, and, when it is not zero, `native_conflicts`. Text
output shows none of these four. `replaced` counts
every stored event the scan changed, the same events `updated` counts, plus
each already checkpointed Codex or Claude source that was read again from its
start because its content was reset, its parser version changed, or a rebuild
forced it; an Antigravity source adds to it only through updated events.
`removed` is always zero: a source that disappears keeps its committed usage
facts, and sessions leaving the session index are counted by the session
scan's own `removed`. `unsupported` is not the sum of the other categories.
For a Codex or Claude record it increases together with `unsupported_usage`,
for a record that looks like usage but cannot be parsed into an event, so for
these clients the two are equal; `ignored_non_usage` and `malformed` records
never add to it. For Antigravity it counts each `PLANNER_RESPONSE` without a
valid `created_at` or `step_index`, which is skipped and not counted as a call;
Antigravity records never add to `unsupported_usage` or `ignored_non_usage`.

Claude compact records use the existing JSON fields. `imported` counts a newly
stored event key, including a new assistant key used in a takeover, so it can
increase without a net increase in measured usage. `updated` counts changes
to existing event keys. A checkpointed compact source adds one to `replaced`
on a reset, parser-version change or explicit rebuild. Reading an unchanged
prefix again to pair a new return on append does not itself add to `replaced`.
`removed` stays zero through deduplication and source removal.
Unsupported model-call records and newly reported unresolved overlaps add to
`unsupported` and `unsupported_usage` together. Non-model-call records and
returns with no usage or zero usage count toward `ignored_non_usage`, while
unparseable complete records count toward `malformed`.

`native_conflicts` counts Antigravity step evidence that
cannot be reconciled: one for each source whose selected log disagrees with an
admitted cross-root replica on a step's time, model, or token counts, whose
replica disagrees with the generation record a step would be completed from,
or whose agreement cannot be verified because the selected log exceeds the
256 MiB evidence limit while a replica exists; and one
for each step whose time, model, token counts, or pricing selectors differ from
the call already stored under the same key. The stored call keeps its values,
and the later step is rejected together with its tool calls and work signals;
steps that do not conflict are still published. A source with any conflict
keeps no usage checkpoint and no coverage for that generation, is reported as
an unreadable `transcript` source with `source_unreadable`, and is read again
from its start on every scan, so `watch` keeps retrying it on the next poll.
`usage rebuild` reports such a source as `usage_source_rebuild_failed` and adds
none of its counts.

If connection verification identifies a different database, the writer rolls
back that attempt and releases the connection. An ordinary batch can retry
on a fresh connection. If it exhausts those attempts and still identifies a
different database, the batch fails. An exclusive transaction does not
take this retry path. If the ordinary batch exhausts connection verification
attempts and the final connection's identity is unknown, the affected
Antigravity sources are skipped and retried automatically on a later scan.
Usage and session scan results report these as `transcript` source issues
with reason `source_proof_unverifiable`. Scan warnings and the existing
doctor source check distinguish this reason from `source_unreadable`,
including for logs with the same display name.

`usage summary` without an argument covers all history. The `daily`, `weekly`,
and `monthly` shortcuts cover today, the current Monday-based week, and the
current month in the machine timezone.

`usage stats` defaults to `period=7d`, `group-by=auto`, and `metric=tokens`.
It accepts `today`, `7d`, `30d`, `week`, `month`, `6m`, and `all`, or an
inclusive local-date `--from/--to` pair. Explicit grouping supports hour, day,
Monday-based week, and month; `period=week` is the current local Monday 00:00
through now and remains distinct from rolling `7d`. Filters accept client,
exact model, and exact runtime provider name. One indexed
`event_at` range query loads filtered events once, then one aggregation pass
produces totals, trend buckets, model ranking, client share, runtime provider
ranking, averages, peak,
pricing coverage, and activity. Schema v10 adds the time-range index and does
not add a persistent statistics table. Migration and all new writes canonicalize
`usage_events.event_at` to UTC RFC3339Nano and recompute session first/last from
those canonical events. Summary ranges, stats ranges, earliest-event lookup, and
session boundaries therefore compare absolute time rather than raw RFC3339 text
that may contain different offsets. The range report performs one event load,
one effective-price load, and one metadata-only provider-timeline load; run
multiplier, session attribution, provider snapshots, and price selection are
resolved during the single in-memory aggregation without per-event SQL or
credential-value access.

The usage report folds tokens and amounts over measured responses. Each
`usage stats` total, bucket and grouping counts distinct verified
`(client, root_session_id)` pairs reached by its filtered execution events.
A window with only a child's execution still counts the verified root once.
Guardian subtotals contribute usage and cost without adding a session from
the requester anchor. `average_tokens_per_session`,
`average_cost_per_session` and `known_average_cost_per_session` use the
corresponding root count, with the existing price completeness rules. Cache
rankings continue to describe each execution node's own events. For clients
without a Codex tree, each session retains its existing identity and count.

Non-interactive `usage stats` includes `WORK KIND`, `WORKFLOW`, and `TOOLING`
after `ACTIVITY BY WEEKDAY / HOUR` and before `COVERAGE`, with no enabling
flag. `usage stats --interactive` remains unchanged and carries no work-signal
sections.

`usage signals` reads the same persisted derivation directly. It reuses the
usage family's `--period`, `--client`, `--format`, and `--no-color` semantics;
adds repeatable `--kind` plus `--sub` and `--activity`; and deliberately has no
`--top`. `--kind` selects Activity, Workflow, or Tooling families. `--activity`
accepts a category or subcategory, restricts every family to the same turns,
implies `--sub`, renormalizes displayed shares inside that filtered scope, and
leaves absolute cost and event counts unchanged. Text distinguishes measured zero from an
unavailable em dash and exits `0` for data-present, empty, and partially
attributed scopes. JSON uses the normal `usage.signals` envelope and lifts
`period` and `client` beside additive `activity`, `workflow`, and `tooling`
objects. Activity carries `cost_basis` and ordered kind/subcategory rows. Its cost
uses the same amounts as the usage panel, including confirmed route multipliers;
Workflow carries nullable `first_edit_seconds`, `files_touched`, `retries`,
`edits_per_session`, `top_file`, and `top_file_edits`; Tooling carries calls,
groups, kind rows, and the top MCP server/count. Only bounded base names reach
either surface.

The runtime provider dimension groups events by the provider configuration
selected through AgentDeck (for example `official` or a custom relay), not by
the price-catalog vendor. Each event's provider name is derived during the same
in-memory aggregation, mirroring the existing attribution quality branches: an
exact run-bound event uses the recorded `usage_runs.provider`; an estimated
event uses the most recent lifecycle boundary at or before it, or the
provider-timeline snapshot at its session start when no boundary applies; an
event whose session predates every recorded provider selection is grouped as
`unknown`.
`unknown` is an explicit unattributed bucket, never silently mapped to
`official`, and `--provider unknown` selects exactly those events. Each
selection snapshot also records whether the route went through the provider's
wrapper. That route is reported metadata and never a grouping key: a wrapper
carries no billing relationship, so events routed through one stay under their
provider's name and `--provider <name>` selects them whether the route was
wrapped or direct. Subscription traffic routed through a proxy therefore stays
under `official` at multiplier `1` rather than appearing as a separate
provider. Provider
dimensions are keyed per client — the same provider name under Codex and
Claude denotes different vendors and different cache-rate semantics, so they
are never merged across clients. No schema change stores provider on events;
the dimension is derived, and `usage_events` stays as is. The `--provider`
value is an open set and is not enumerated at parse time; a non-empty value
filters the whole report — totals, buckets, models, clients, providers, cache
sessions, activity, peak, and coverage all reflect only matching events, the
same global-filter semantics as `--client` and `--model`. Tool-call activity
rows carry no run binding, so under a provider filter they are attributed by
the session-start snapshot alone; this session-level approximation is the only
attribution difference from token events and applies only when `--provider` is
set.

The stable stats JSON data object contains `range`, `timezone`, `totals`,
`buckets`, `models`, `clients`, `providers`, all cache-relevant
`cache_sessions`, `activity`,
`peak`, `coverage`, and sorted `unpriced_models`. Totals, buckets, models,
clients, providers, and cache sessions expose input, output, cached-read, and
cache-write
components. Codex model/session cache hit rate is cached input divided by
input. Claude logical input is ordinary input plus cache read plus cache write,
and its model/session hit rate is cache read divided by that logical input;
cache writes remain a token volume rather than a second hit-rate percentage.
Mixed totals and buckets expose components without inventing one cross-client
cache rate. Pricing completeness affects only cost fields and cost ranking:
unpriced models continue to participate in tokens, shares, sessions, events,
cache, activity, and tool counts. `providers` entries are client-scoped
dimensions sorted like models (known metric value descending, then client,
then name) and expose the same share, cost, cache, session, and event fields.

Text always uses the approved responsive balanced layout and the shared
command-layer primitives. `MODELS`, `CLIENTS`, and `PROVIDERS` use share bars
with a fixed 100% baseline; `TREND` uses magnitude bars whose full scale is the
named peak of that series. Share is printed once, while tokens, cost, pricing
status, and sessions align in detail columns. `CLIENTS` exposes the same detail
depth as the other dimensions. Cache is a structured model section followed by
a capped subordinate session list; copyable detail commands render in a
separate full-width block, and the complete
session identifier remains available without making the primary row unbounded.
KPI values, including `AVG COST / SESSION`, `PEAK`, and `PRICED`, are stated in
the header region once. The renderer uses up to 260 visible cells and permits
at most one column below 120 cells, two at 120–179, three at 180–239, and four
at 240 or more. It assigns whole `TREND`, `MODELS`, `CLIENTS`, `PROVIDERS`,
`CACHE`, and `COVERAGE` panels to columns and falls back when the shortest
column would be below 60% of the tallest or an added column would reduce
maximum height by less than 15%. Target panel width is approximately 56–80
cells. KPI cards use 2×3 below 120 cells, 3×2 at 120–179, and 6×1 at 180 or
more. Three or more consecutive zero-valued Trend buckets collapse into one
range row in text only. Heatmaps, model activity, detail commands, and warnings
remain full-width. Narrow terminals keep identity and primary values and move
secondary fields to lossless continuation lines without exceeding detected
width. JSON shape and values never depend on this layout. Ranges spanning at
least seven local
calendar days include a full-width 7-by-24 activity heatmap; hour ranges omit
it. TTY color is optional and `--no-color` or redirected output contains no ANSI
escapes. `timezone` is a stable IANA identifier when the machine zone can be
resolved and otherwise an explicit `UTC+HH:MM` offset. Hour bucket boundaries
retain their RFC3339 offsets so both hours in a DST fold remain distinct.

`usage stats --interactive` is explicit and read-only. It requires text output,
TTY stdin/stdout, a usable `TERM`, and at least 48x10; this preflight happens
before opening the store, scanning, or entering raw mode. The viewer exposes
Overview, Trend, Models, Clients, Providers, Cache, and Coverage, with
section-local page, selection, and viewport state and 20-row pages. Left/Right
or Tab changes section, Up/Down/Home/End changes selection, PageUp/PageDown
changes page, `?` toggles help, and `q` or standalone Escape exits. Resize,
Ctrl-C, EOF, cancellation, and errors restore the terminal before reporting.
`--top` is applied before interactive paging; JSON is rejected before state
creation and ordinary `usage stats` is the fallback for unsupported terminals.

`usage stats --model <model> --activity` adds that model's active session/day
range, safe tool-call totals, completion/failure counts, available durations,
and deterministic tool-name distribution. Signal derivation may transiently
read the allowlisted inputs described above, but raw arguments, results,
commands, messages, and paths are neither persisted nor returned by the
report.

For `metric=cost`, cost ranking, shares, and peaks use the amount that can
be priced. Related totals and buckets show `≈` when only part of their
usage is priced. Cost is unavailable when no usage can be priced. Known
zero-cost calls are included in coverage. The structured report exposes
`pricing.cost` and `pricing.unpriced_models`.

### Source Identity, Formats, and Retention

**Source identity.** Core schema 42 (`SourceRowIdentitySchemaVersion`, the
current version) records the identity of each usage source. It adds
`client`, `source_kind`, `format_id` and `adapter_cursor` to
`usage_source_files`, together with private tables for usage correction
evidence and pending usage replays. The migration derives one known client
for each row from the database evidence it already holds: the client encoded
in the stored key (a typed `otel:` key or a logical key), an `agy:` value in
the row's legacy identity field, and the clients of the events stored under
that exact key. Any one of these is enough, and every piece that is present
must agree; it then fills `client` and `source_kind`. Conflicting or
insufficient rows stay empty, `format_id` and `adapter_cursor` stay empty, and
an empty client is never evidence for any client. The migration reads no
source file and no `HOME`.
A later routine scan completes the identity of an unchanged source from its
verified discovery root through the existing checkpoint path, without
opening its content or changing its parser revision. `format_id` is written
only when a read recognizes the format. Stored source keys keep their
spelling, so existing paths, `agy:` and `otel:` identities and the published
`source_path` values do not change.

**Format registration.** Each client registers the formats it can read, and
each format carries its own revision per domain. Recognition uses structure
only: client version strings never decide admission, and the failure of one
format does not veto another.

| Format | Client | Kind | Usage revision | Session revision |
| --- | --- | --- | --- | --- |
| `codex-rollout/v1` | codex | transcript | 16, compatible since 16 | 7 |
| `claude-project-jsonl/v1` | claude | transcript | 16, compatible since 9 | 6 |
| `antigravity-transcript/v1` | antigravity | conversation | 16, compatible since 9; reader version 6 stays in the cursor key | 6 |
| `codex-otel/v1` | codex | telemetry | — | 6 |

A stored revision below the compatible floor or above the current revision
replays that source; the facts-only upgrades of Claude versions 7 and 8 and
Antigravity version 8 are registered steps of the same rule. Rows without a
known client keep the revision rule that applied to every non-Codex source
before the registry. Raising one format's
revision in one domain replays only the sources that format selects in that
domain, together with their declared dependencies. The registered values
equal the versions that were effective before schema 42, so the upgrade
itself replays no source.

**Unrecognized sources.** A source whose read reaches a stable end with
complete decodable records but no valid structure of any registered format
is unrecognized. It publishes no facts in that domain, keeps its previous
facts and cursor, marks coverage partial, and is reported as a source issue
with reason `source_format_unrecognized` under the category of its discovery
root (`codex_active`, `codex_archive`, `claude_project`, otherwise
`transcript`). Usage and session domains judge and report independently.
A compressed stream that cannot be read keeps its existing read-error
reason. The judgment is remembered for the physical generation together
with a digest of the registered formats, recognizer versions and domain
revisions. The same generation is not read again, including by `usage
rebuild`, which returns both the general `usage_source_rebuild_failed` warning
and the source warning, for example
`codex_active ".codex/sessions/x.jsonl": source_format_unrecognized`. The
path appears only in CLI source issues; the desktop shows the aggregated
reason. It behaves as
a remembered unreadable source in `watch` and does not by itself cause
`scan_pending`. A changed file or a changed registration judges the source
again, and once recognized its records count once. A zero-byte or
whitespace-only plain JSONL source completes coverage in both domains without
an issue. A trailing non-blank partial line waits for more input instead of
being judged. `doctor` groups the issue under the existing source check, and
the desktop health detail shows it in the existing unreadable-source row with
its own wording, without paths or format details.

**No withdrawal.** Usage that has been counted stays counted for every
client, even when its session, record or whole source is later deleted,
moved, truncated or rewritten. A content reset reads the source again in one
transaction and merges record by record instead of replacing the source's
events:

- A record that is present again under the same key, or a copy that takes
  over the same key, adds nothing. A confirmed in-place revision under the
  same key updates the value; an older copy, a lower-priority copy or an empty
  field never overwrites a verified newer value.
- A counted record that a complete rewrite or truncation no longer contains
  is detached instead of deleted. Its event moves to the source key
  `detached:<client>:<SHA-256 of the original stored key>` and keeps its event
  key, time, tokens, model, project, pricing and attribution evidence. When the
  record reappears, it resumes under its key and is not counted again. Tool
  calls and work signals are still rebuilt from the source.
- Records with a native identity prove the same execution by that identity.
  Legacy Codex `token_count` records without an ID are never re-keyed from a
  changed cumulative hash, a time or a matching turn.
- When a changed range cannot be resolved, the counted value stays and the
  new candidate waits. The independent new records and the read cursor still
  commit, usage coverage stays partial, and the report warns
  `source_coverage_partial`. `usage diagnose --format json` reports the
  number of waiting candidates as `usage_evidence_conflict`, without keys,
  paths or content; this is not a source issue reason. An unchanged scan does
  not read the source again for it.

**Codex log truncation.** When one scan detects both a truncation and an
append, it holds any unexplained increase in cumulative usage for review.
If another program truncates the log in place while Codex is running and
AgentDeck scans it before the next append, Codex may still use the original
counter. In that case the next scan counts the missing usage again without
warning. Later scans and `usage rebuild` do not correct the overcount.

The Codex native response ledger follows the same rules: a response that
loses its representation keeps its measured usage and attribution unless an
equivalent representation or an independent correction is proved.

**Client-scoped attribution.** Ownership, takeover and session start times
are scoped by client and session ID. Sources and sessions of different clients
are never deduplicated against, taken over by or withdrawn by each other, even
when their session IDs are equal. Only Codex transcript evidence, as listed
below, can replace or suppress Codex telemetry.

**Per-observation telemetry replacement.** JSONL and OTel are reconciled per
OTel observation within the Codex execution thread. Schema 42 removes the
trigger that withdrew every OTel contribution of a thread when a JSONL fact
arrived; settlement compares individual observations instead.

- JSONL evidence for a thread is a counted execution with positive usage
  from one of the thread's Codex transcript sources, or a counted execution
  without a source checkpoint row that still carries the thread: a measured
  native execution whose stored representation names the thread, or a fact
  detached from the thread. A missing checkpoint row covers both a deleted
  file and a file whose first checkpoint has not been published yet.
- When OTel was counted first, a JSONL execution is compared only with the
  thread's counted observations it may overlap. An observation is proved not
  to overlap when both carry native response IDs and they differ, or when the
  observation has no ID, was received by the local receiver before the
  execution's verified local start, and its record time, if present, is valid
  and no later than its receipt. With no possible overlap the JSONL execution counts
  independently and every counted observation keeps its contribution. When
  exactly one observation may overlap, both carry the same native response
  ID, and model, UTC accounting day and every token column are equal, the
  JSONL execution replaces that observation; the replacement and its mapping
  commit in the publication transaction (`jsonl_equivalent_execution`). In
  any other case the counted OTel keeps its contribution and the JSONL
  execution waits as a candidate, as described under no withdrawal.
- When JSONL was counted first, a pending observation is compared with the
  thread's JSONL evidence; it is proved not to overlap an execution only when
  both carry native response IDs and they differ. A pending observation
  without an ID that may overlap any of that evidence ends as
  `jsonl_overlap_suppressed`. A pending observation whose response ID matches
  exactly one execution with equal model, UTC accounting day and token
  columns ends as `jsonl_equivalent_execution`. Both end without a
  contribution, and neither terminal state is reopened by a later scan,
  replay, restart or source removal. Any other possible overlap, including a
  matching ID that is not unique or not equal and an execution without an
  ID, keeps the observation waiting as an uncounted candidate. A pending
  observation with no possible overlap follows ordinary settlement and is
  counted once it settles, subject to the legacy guard below.
- Counted positive legacy facts without a native response key, from a
  canonically named rollout that has no source checkpoint row, reserve its
  thread. The guard applies only to a pending observation that the
  comparison above leaves without a possible overlap: one without an ID ends
  as `jsonl_retained_legacy_suppressed`, and one with an ID stays pending
  instead of settling. It guards only new admission and never changes counted
  OTel usage.
- The thread's OTel marker is removed only when its last OTel contribution has
  been replaced; while other contributions remain counted, the marker stays.
- Metadata alone, a page gap, zero usage, a file name or an unknown-client
  row never suppresses or replaces OTel usage. Removing a source never
  withdraws usage counted on either side.

## Price Catalog

The 2026-11-30 decision makes [models.dev](https://models.dev/api.json) the
current price source. The importer uses first-party model IDs across vendors
and explicit aliases. Client and runtime provider remain useful dimensions
for usage reporting. They do not restrict model price lookup. Rate selection
uses model, per-request context band, execution mode, cache TTL, and
applicable subscription policies. Codex cumulative deltas cannot establish
a request boundary. Use the last request input when present and the lower
band otherwise. Absent execution mode means Standard. Anthropic cache
writes default to five minutes and the one-hour rate is twice the applicable
input rate. OpenAI cache writes use the catalog rate. Context switches are
whole-call and apply above the stated threshold.

Supported dated vendor rules take precedence only within their documented
historical intervals. Other recorded calls use the current catalog and its
fallbacks. A dated model ID first uses the exact models.dev entry, then the
undated models.dev entry, before consulting legacy catalogs. Explicit official component overrides
apply ahead of subscription policies on eligible dates. Missing mode prices
fall back to Standard and mark the result partial. Historical date-only
cutovers use UTC midnight, while Guardian and subscription context changes
use the published announcement times.

`agentdeck price update` explicitly downloads the models.dev document.
`--file` imports exact JSON bytes from a local snapshot or its gzip archive.
This replaces the commit pin because models.dev publishes a mutable API URL.
An imported version records that URL, the retrieval time and a SHA-256 of the
source JSON. The importer accepts at least 100 priced first-party models, including at
least ten OpenAI and ten Anthropic models. Invalid model rows are counted
and skipped. Valid imports activate the selected immutable version in one
transaction, including replay of a previously stored version. The download
path makes at most three attempts. It retries transport failures while
the request context remains live, response read or close errors,
HTTP 408, 429 or status 500 and above, and truncated JSON detected as unexpected
end of input. The local file path makes one attempt.
Normal scans and reports use local catalog data.

### Catalog age and update attempts

The current models.dev catalog's content digest selects its online
confirmation. Use the recorded download time if it is usable. When the
digest matches the bundled bytes, compare it with the bundled retrieval
time and use the later time. Equal times use the bundled source. A successful
download confirms bytes already stored. A successful local import records
the attempt without establishing a new online confirmation.

Without an online confirmation, use the earliest usable `effective_from`
recorded for that digest as a lower bound. The bundled retrieval time is
also a first-seen candidate for the bundled digest. Age counts elapsed
24-hour periods. A usable basis becomes stale after more than 720 hours.
Through 720 hours, an online-confirmed basis is `current` and a lower
bound is `unverified`. A missing or future basis is `unknown` and carries
its reason in place of an age.

The existing `settings` table holds `price_catalog_confirmed_online:<digest>`
and `price_update_last_attempt`. A successful update saves its attempt with
catalog activation, and a download saves its confirmation in that same
transaction. After an unsuccessful update the command returns its original
error and attempts to save the failure separately. That write can fail.
When the latest recorded attempt failed, a failure explanation applies
if its time is missing or later than a usable age basis, or if the basis
itself is missing or in the future. A later recorded success, including
a file import, replaces the failed attempt. The failure guidance in text
`price status`, `doctor`, and desktop Health describes a new download and
confirmation of the current models.dev catalog. This online command can
select different content from the file that failed to import.

A successful `price status` shows the catalog age, confirmation and
last-update rows when freshness is available. It shows `FIRST SEEN` when
the first-seen time is recorded. JSON exposes `data.freshness` when the
current content is recognizable and retains the existing `data.retrieved_at`
field. A catalog read error still returns an error. Downloading the same
version again can record a new confirmation while the catalog remains
unreadable. Importing an already stored version preserves its existing
catalog and model rows. Successful summary, stats and
sessions responses carry `price_catalog` in the JSON envelope, which can
report `unavailable` if the catalog facts cannot identify the content.
Stale reports add `price_catalog_stale` to `warnings` and show a notice in the
non-interactive text report. These reads and freshness checks use local
state. Only an explicit online `price update` contacts models.dev.
AgentDeck schedules no catalog checks or updates.

### Bundled catalog

`make prices-regen` generates the bundled artifact offline from the fixed
snapshot and versioned official rules. The artifact carries snapshot
provenance and a separate content-derived catalog version.
`make check-prices-reproducible` verifies its exact bytes.

When refreshing the pinned snapshot, keep a copy of the previous
`internal/usage/model-prices.json` and run `go run -mod=vendor ./tools/genprices`
with `--previous-bundle <path>` alongside the new `--snapshot` and
`--retrieved-at` values. The check covers both the previous primary catalog
and its compiled fallback. Pin newly removed models in the fallback input
with every base rate they had, their aliases and `source_url`, and retain
existing fallback rows while they are still needed. A model of the new snapshot
may change its rates. The check rejects a model or alias left to the compiled
fallback if any rate it was billed changes or disappears, in any speed mode or
context; a standard context tier cannot be kept there. A kind without a price
may gain one. It compares amounts through the catalog that bills calls. To correct a fallback rate, regenerate
without `--previous-bundle`. Generation rejects two models of one table that
share a price key or an alias.

A removed dated ID uses the modern undated model when that base remains in
the new snapshot. That base satisfies the refresh check for the dated ID,
whose rate may change. When the base also leaves the snapshot, an exact
fallback row or the undated fallback row can keep the dated ID priced.
With both fallback rows present, the exact one applies. Update the default
snapshot and retrieval time, then run `make check-prices-reproducible`.

The newer of the user activation timestamp and the compiled snapshot’s
retrieval time determines the current catalog. A later manual activation
selects that user snapshot again. Reimporting the same content refreshes its
activation timestamp while keeping its original retrieval provenance. Both
models.dev snapshots supply whole model entries, with the current snapshot
first, then the alternate. The remaining order is older bundled rows,
LiteLLM rows in the database, and the compiled fallback. The price list,
status and reports use these layers before the first scan. Desktop caches
also check the compiled catalog version before reuse.

`price list [model] [--provider <vendor>]` displays local rates in USD per
million tokens. `--at` selects the date for official tariffs and component
overrides. Active exact overrides appear in the complete list, including
overrides for dated IDs and aliases. An exact label with an identity entry
adds notes to text and optional `identities` to the JSON envelope. Notes
include the entry's intervals and may accompany target rates at the query
time, independent of whether a particular call would qualify for an
interval. `price status` reports catalog provenance and
`data.model_identities` with the table summary. `price history` continues
to report catalog provenance. An existing official import can supply dated rules
using `price override --file`. Imported rule sets use rule validity bases
supported by both rc.1 and rc.2. The built-in policies are evaluated in memory.

## Session Search

Session scanning reads Codex, Claude, and Antigravity source logs read-only and
stores only:

- session metadata, client, project, model, and timestamps;
- user-visible prompts;
- final user-visible assistant replies;
- normalized searchable text and FTS5 snippets.

For Antigravity, only user-visible text of `USER_INPUT` and `PLANNER_RESPONSE`
records enters the full-text index; `thinking`, `SYSTEM_MESSAGE`,
`EPHEMERAL_MESSAGE`, tool arguments, results, and commands are excluded, and
session text stays in `sessions.sqlite3`, never in the core database. The
summary's local `file://` `workspace_uris` (empty or `localhost` authority, no
credentials, query, or fragment) and `project_id` give the project, and
`title`/`preview` are shown only once verified as user-visible, otherwise the
admitted log text or the existing title fallback is used. The logical session
key is `(antigravity, conversation_id)`, and `session list|search|show|exclude`
and `session exclude --kind client --value antigravity` treat it like any other
client.

Routine session scans use the same independent
[Antigravity proof rules](#usage-collection-and-attribution) as usage scans.
Explicit `session rebuild` reads the selected log as a first observation. It
can rebuild from a torn rewrite with recognizable records and leaves the
prior documents and cursor for a source it cannot read. Restoring such a
failed source clears its exchangeable proof. If the rebuild transaction cannot
verify its connection, any discovered Antigravity source or stored Antigravity
checkpoint, proof, or projection blocks the entire rebuild before deletion.
The command retains the previous index and failure records and reports
`source_proof_unverifiable`. An index with no such sources or rows can still
rebuild. Neither the rebuild nor recovery of a sibling log's missing steps
can establish a clean rewrite for the usage
index. Session scanning contributes no lines to the usage count.

Codex session identity accepts canonical `session_meta.payload.id` before legacy
`payload.session_id`, top-level `session_id`, and `sessionId`. Other payload IDs
are not session IDs. Established session identity applies before extracting
ID-less messages. A real `cwd` takes precedence over a `project` fallback. A
Claude source directory is used when neither exists; a Codex rollout directory
is a date and is never a project. Source cursors retain the
parser's identity and metadata provenance so append and full scans agree. The
parser-version upgrade reparses old source projections transactionally on the
next scan without modifying logs, usage data, or user exclusions.

Project grouping is one function (`session.ProjectGroup`) used by the counts,
the CLI list and show, the desktop rows, and the Widget summary. The first
matching rule wins:

1. A claude-mem observer directory is `claude-mem`, including the configured
   data directory's observer sessions and their Claude log-directory forms.
   Reads use the same local source configuration as classification. If that
   configuration is unreadable, the standard observer directories still match.
2. Every `<home>/Documents/Codex/<YYYY-MM-DD>/<name>` directory, and any
   directory below one, is `ChatGPT Work`. So is a directory below
   `<home>/Documents` whose own last component starts with
   `referenced-chatgpt-conversation-`. The same names anywhere else are
   ordinary directories.
3. A worktree belongs to its main repository, and a repository subdirectory to
   the nearest repository root. Known layouts are `.worktrees`,
   `.claude/worktrees`, `.t3/worktrees/<repository>/<name>`, and
   `.codex/worktrees/<name>/<repository>`. While indexing, directory probes
   stop at the home directory, protected paths, named worktree containers,
   and the applicable temporary or volume boundary. The home directory's own
   `.git` is never opened. The walk continues past absent, dangling or malformed
   markers. Permission and transient I/O errors stop that lookup and preserve
   any stored root. A valid worktree gitdir file names the main repository
   without opening the target. A submodule gitdir file keeps the submodule
   root. The discovered root is stored in `session_metadata.project_root` and
   outlives the directory. A working-directory change clears its local root
   and fixed-worktree evidence. Later scans retain an inherited root unless
   they find a closer repository root or confirm a worktree pointer whose
   marker is at or inside the stored root. Direct roots and confirmed
   worktree pointers stay fixed.
   Indexed fallback to an observed ancestor respects any closer discovered
   repository boundary. A path without an observed ancestor fallback keeps
   its existing path label.
   Working directories that are missing, reached through symbolic links, in
   privacy-protected folders (Desktop, Documents, Downloads, Library, Movies,
   Music, Pictures, compared without case), or on a guarded system path or
   other volume are grouped without probing their repository markers.
   macOS's own `/tmp`, `/var` and `/etc` links are resolved by name first.
   An arbitrary symbolic link and its physical target can appear as separate
   projects.
4. A Codex session known only from telemetry, without a directory, is
   `Codex background` while it is classified Auxiliary, and `Codex chats`
   otherwise.
5. A Claude session at `/` that only the SDK wrote and that holds only local
   commands is `Claude background`.
6. A system temporary directory is `Temporary folders`.
7. `/` and the home directory itself are `Home folder`.
8. Any other directory is its full path, shown by its last component. Two
   directories with the same name stay separate projects.
9. A session without a directory first inherits one from another copy of the
   session, its turn context, or its parent thread; otherwise it is
   `Codex chats` or `Claude chats`. No row is left without a project.

Only the label reaches the desktop wire, the Widget, the App Group, and
telemetry; the app translates the six generic labels. The local CLI's
`session list` and `session show` JSON keeps its published `project` and
`source_path` fields beside `project_label`. A portable backup that includes
sessions keeps the index's recorded `project` and `source_path` and drops every
resolved path. Grouping never uses the network.

A session title is read from Codex `session_index.jsonl` (`thread_name`, last
entry) or Claude `custom-title`, then `ai-title`, records. It is one line, has
control characters removed, and holds at most 80 characters. Titles appear only
in the local panel and `session list` and `session show`. They are not in the
App Group payload, portable backups, or telemetry, and an unreadable title
source leaves the title empty. A changed `session_index.jsonl` schedules a
session pass by itself, and only changed titles are written. A restored index
reads titles and repository roots again from the sources it finds.

It must not index system prompts, developer-only instructions, hidden
reasoning, tool arguments, tool results, credentials, authentication fields,
attachments, images, binaries, or shell environment data.

Users can exclude a project, path, session, or client. Exclusions apply during
incremental scan and rebuild. `purge-index` removes the session database without
changing source logs. The index is local, mode `0600`, and excluded from normal
portable backups unless `--include-sessions` is requested.
Purging also clears only the session watch checkpoint, so the next session watch
bootstraps the deleted index without invalidating usage or extension checkpoints.
Session IDs shared by any two of Codex, Claude, and Antigravity require `--client`.
`session show <id> --client <client> --activity` opens the selected source only
on demand and displays the same allowlisted tool name, timestamps, status, and
duration metadata. When the session has a classified signal row it also emits
one `SIGNALS` summary line containing the cost-based activity category (omitted
when `cost_basis` is `none`), tool-call count, files touched, and first-edit
latency; the line is absent when no signal row exists. It never persists
activity in `sessions.sqlite3` and never returns tool arguments, results,
command text, environment, or reasoning.

Session text collections are bounded for readable terminal use. `session list`
and the document and activity-detail collections in `session show` default to
page one with 20 rows in text mode. They accept positive `--page` and `--limit`
values plus `--all`; `--all` is mutually exclusive with explicit paging. Client
filters apply before pagination. Ordering remains deterministic: sessions use
descending last activity followed by client and session ID, documents retain
source order, and activity detail uses start time followed by stable call
identity. Session metadata is always shown even when its document page is empty.

Each text collection ends with `Showing <first>-<last> of <total>` and, when
more rows exist, a copyable command for the next page. `session show --activity`
first displays an aggregate over the complete selected session: total,
completed, failed, and incomplete calls; total and average known duration; and
deterministically sorted per-tool counts. Only the activity detail rows are
paged. Model-level activity remains available through
`usage stats --model <model> --activity`.

JSON without paging flags retains the complete existing data collections for
compatibility. Explicit paging applies the same query limits as text.
`data.pagination.sessions.total` in `session list` counts matching session
rows, including selected children. `data.pagination.search.total` in
`session search` counts matching documents. Show pages use their own
`documents`, `activity`, or `invocations` keys under `data.pagination`.
Each entry carries `page`, `limit`, `total`, `shown`, and `has_more`, plus
`next_page` when another page is available. Pagination metadata contains
only counts, positions and the continuation flag.

### Session Experience Contract

Each `session search` document carries its own normalized UTC `event_at`.
Search orders parseable instants newest first, then keeps missing or invalid
instants in stable source order; text renders parseable instants in the
process display zone and renders absent or invalid values as `—`.

`session scan` and `session rebuild` may report aggregate progress on stderr:
processed and total source-file counts, approved-document count, and skipped
source count. Progress never names a source or includes source content, stays
off stdout so JSON remains machine-readable, and `--quiet` suppresses it.
`session rebuild` keeps the indexed documents and metadata of a source it
cannot read, rebuilds the others, and reports partial coverage with source
warnings. Text `--quiet` still emits these warnings.

Non-interactive `session show` is a bounded, sectioned read view. It always
renders metadata and approved `DOCUMENTS`; `--activity` adds only the existing
safe activity aggregate and detail collection, and `--tokens` adds complete
normalized `usage` plus chronologically ordered invocation rows with their
token components, pricing completeness, warnings, and invocation pagination.
Each invocation exposes its pricing status and the amount calculated from its token components and rate. Partial totals are marked with `≈`. The JSON amount is `null` when the invocation has no calculable amount.
Explicit `--page`/`--limit` pagination is represented by the named collection
in JSON (`documents`, `activity`, or `invocations`); without explicit paging,
JSON retains the complete collection for compatibility.

`session show --interactive` is a read-only terminal view with independent
OVERVIEW, DOCUMENTS, ACTIVITY, and TOKENS pages. It requires text output and
TTY stdin/stdout, and is mutually exclusive with `--activity`, `--tokens`,
`--page`, `--limit`, and `--all`. It is a human interface, not a JSON or
desktop-wire surface.

`session --interactive` is the explicit indexed-session browser. It performs no
implicit scan, never displays source paths, and shows a copyable
`agentdeck session scan` hint when the index is empty. Up/Down/Home/End select,
PageUp/PageDown page, Enter opens the existing detail viewer, Escape returns
from detail to the list, Escape on the list exits, and `q` exits from either
level. The state lock is released before either interactive entry waits for
user input.

The v0.4.0 desktop-facing session DTO boundary is the normal versioned JSON
envelope and its `data`: session metadata and approved documents; optional
safe activity summary/detail; optional complete usage summary and normalized
invocations; named pagination; and envelope `warnings`/`partial` semantics.
Usage pricing and attribution warnings belong to `data.usage.warnings`; each
normalized invocation carries its own `data.invocations[].warnings`. Top-level
envelope `warnings` and `partial` remain command-level state and do not replace
either usage-level warning collection. Timestamps are UTC RFC 3339 strings,
token values are integers, and monetary values are decimal strings or
unavailable. A v0.5.0 desktop client can consume these bounded DTOs as its
session dependency, but its later wire-contract task must still define the
coherent desktop snapshot, wire version, and Go-owned redaction; it must not
parse text or interactive rendering.

### Codex Session Trees

The tree uses canonical `(client, session_id)` identity and typed parent
evidence from the same verified owner metadata. A normal user fork is its
own root. A typed `spawn`, `guardian`, or `review` node joins its root through
verified direct links. A legacy parent field, conflicting links, a missing
parent or a cycle cannot establish a root. The tree is resolved before
client, time, query and scope filters run, so a matching child can retain
its root when the root itself is outside the filter.

The interactive browser starts on collapsed roots. Right expands one level.
Left collapses the selected branch or moves to its direct parent. Enter
opens the selected node and Esc returns to its row and expansion state.
Overview shows role, parent and root. Tokens loads that node's tree usage
and pages through its own invocations. The browser counts selected roots.
An indexed All selection with zero verified roots and a relationship gap
uses `No session roots in this selection.` when no rescan is needed.

`session show --tokens` adds `data.session_tree` for Codex. The existing
`data.usage`, `data.usage.quota_valuation`, `data.invocations` and invocation
pagination cover the selected execution node. `usage sessions` adds the
same object to Codex elements of its existing flat `data` array. Row-level
tokens, money and first/last event times retain the own-usage basis. A real node
with usage only in its descendants or Guardian subtotal can appear with
zero measured own calls and empty own usage times. Text groups linked rows
and lists rows lacking a verified root under `UNLINKED SESSIONS · N`.

The `session_tree` object carries `role`, `parent_session_id`,
`root_session_id`, `depth`, `child_count`, `descendant_count`, `scope`,
`coverage` and `warnings`. Unknown IDs, depths and counts use `null`. Coverage
is `complete`, `partial` or `unavailable`. A known child with an unresolved
root reports `session_tree_unresolved`. A row with an unproven role reports
`role: "unknown"` and uses `session_tree_reindex_required` only while a readable
legacy source remains uncovered by a current role read. It otherwise reports
`session_tree_unresolved`, including when its legacy sources are gone, its
parsed rollouts lack role evidence, or a portable restore leaves only usage
history without a tree node. Known unreadable sources also report
`source_unreadable`. CLI node queries and independently proven usage remain
available, while browser and desktop root sets use verified roots only. The
reindex notice directs the user to `agentdeck session scan`.

Tree usage has three disjoint parts. `self` is the selected node's measured
executions, `descendants` is the own usage of its connected descendants, and
`guardian` is the unresolved-executor Guardian subtotal across the subtree.
`total` folds all three. Each available block carries `event_count`, integer
`tokens`, coverage, `catalog_base_cost`, `provider_cost`,
`known_catalog_base_cost`, `known_provider_cost` and `unpriced_components`.
Its `pricing.cost` and `pricing.api_equivalent` agree and retain the existing
decimal-string amount and completeness rules. Verified empty blocks report
zero. A block with a coverage gap retains its measured subtotal and uses `null`
when it cannot be measured. The optional `guardian` is omitted without an
applicable subtotal or gap, and is explicitly `null` for a gap-only bucket.
JSON consumers can use the server's `total` with or without this key.

A response conflict degrades only the blocks that include its occurrence,
plus the enclosing command's `partial` and `warnings`. Invocation paging
counts measured own calls. An empty page may still carry a tree warning.
The `usage.sessions` envelope preserves applicable coverage even when
`data` is `[]`. Non-Codex rows omit `session_tree`; envelope, pagination and
desktop wire versions retain their existing formats.

On upgrade from v0.9.0, the first usage and session scans reread present
Codex rollouts in full, including compressed files. The usage parser advances
from 10 to 16 and the Codex session parser from 6 to 7. Accepted native
`token_usage_record` rows do not increment `ignored_non_usage`. A legacy
delta is redundant when native responses provably cover its entire cumulative
interval. Partial overlap alone cannot establish a remainder. Reprocessing
corrects proven duplicates in place. Frozen deltas from sources deleted or
moved before the first upgraded scan can remain in totals.

Desktop bootstrap can reuse the session document deletion plan across source
batches. Each batch keeps its existing commit and publication boundaries.
A commit on another session database connection invalidates the cached rowids.

A build limited to core schema 40 cannot open the migrated core. Where
database formats permit access, older readers can count a Guardian subtotal
as the requester's own usage. Older writers can restore inherited copies,
mix parent and child usage or omit parent-only Guardian calls. Alternating
writers can alternate the published attribution. After switching back to
the current build, rescan both indexes. Temporarily unreadable sources keep
their previous results with partial coverage.

### Session Origin Classification

Sessions are classified `work`, `auxiliary`, or `unknown` so that background
maintenance sessions can be separated from the user's work without losing any
usage. Go owns classification and scope selection; clients consume versioned
DTOs. Classification never changes usage events, tokens, costs, or pricing, and
consumption totals (`usage summary`, prices, quota, and the consumption blocks
of `usage stats`) always remain `all`.

Automatic classification is rebuildable derived state. Readable sessions default
to `work` through an ordered, versioned rule set. Normal scans, rebuilds,
telemetry settlement and rule-version changes refresh derived classifications.
`unknown/origin_metadata_missing` indicates that no derived result is available
yet. Task children without confirmed purpose remain visible as Work.

The ordered rules need no configuration and do not depend on a plugin version
or database:

- `claude-mem-observer-path-v1` classifies Auxiliary when every indexed copy's
  normalized project lies in `<home>/.claude-mem/observer-sessions`, or in
  `observer-sessions` of a configured data directory. Without a recorded
  working directory, the Claude log directory name of that path is equivalent.
  Other directories of `~/.claude-mem` and same-named directories elsewhere
  stay Work.
- `claude-local-command-v2` classifies Auxiliary when every copy is a fully read
  Claude session at `/`, all of whose entry points are `sdk-cli`, that holds
  local-command records and neither a prompt nor a model call (`<synthetic>` is
  not a model call). A command a person types in an interactive session stays
  Work. A later prompt, model call or other entry point returns the session to
  Work on the next pass.
- `codex-guardian-review-v1` classifies Auxiliary when session metadata has
  `thread_source` `guardian_review` and `source.subagent.other` `guardian`.
  Other Codex subagents stay Work.
- `claude-mem-sdk-map-v1` uses the exact session mapping of an explicitly
  configured claude-mem adapter. It is optional: an unconfigured, unreadable or
  unsupported source adds no diagnostic to any session.
- `codex-otel-tui-background-v1` infers Auxiliary for admitted OTel-owned
  `codex-app-server/codex-tui` and `codex-app-server/T3_Code` conversations. A rollout-less TUI main session
  can also match this inference.
- `codex-otel-exec-work-v1` keeps admitted OTel-owned
  `codex_exec/codex_exec` conversations in Work, including ephemeral user
  sessions. Exec Memories activity can also appear in Work.
- `antigravity-brain-update-v1` classifies Auxiliary an Antigravity
  maintenance session whose summary is explicitly marked `BRAIN_UPDATE`, whose
  `root_conversation_id` equals the row's own session ID with no parent and
  depth zero or absent, and whose admitted log is published with it. A missing
  log, a damaged summary, copies that disagree, or a user input in the same log
  keep Work; a changed purpose retires the old result with the source
  generation. Project, title, and tool arguments do not participate.
- `default-work-v1` supplies Work when earlier evidence and diagnostics yield
  no other result. Defaults do not participate as explicit purpose evidence.

Classification targets and `Selection.Validate` share the known clients
`codex`, `claude`, and `antigravity`; an empty selection client still means
every client. An Antigravity child is Auxiliary only when
`parent_conversation_id`/`nesting_depth` link it to a parent step's
`invoke_subagent` with an automatic auxiliary purpose, or same-generation
native evidence shows system maintenance or a background run. A parent link
alone, or a missing user text, title, or agent name, keeps the unconfirmed-task
Work default.

Completed SSE usage from `codex-app-server/T3_Code` is admitted for
rollout-less threads under the same OTel ownership rules. A canonical
`rollout-….jsonl.zst` provides JSONL evidence. Restoring JSONL facts replaces
an OTel contribution only for an observation that the
[per-observation rules](#source-identity-formats-and-retention) prove to be the
same execution, in the publication transaction; the thread's OTel usage is
never withdrawn as a whole. A canonically named rollout in the current accepted inventory
blocks new OTel usage for its thread until its facts are published. This covers
a running or cancelled round and a read failure, and keeps usage that is
already counted. Retained usage without a checkpoint whose source no longer
exists does not delay ownership readiness. Retained usage of an existing source
that cannot be read and whose thread was never assessed does.

These Codex rules apply across admitted producer versions, including 0.165.0.
The old `codex-otel-background-v1` automatic evidence is retired on normal
reconciliation. User overrides retain their binding and priority. Late JSONL
that replaces the thread's last OTel contribution removes the OTel marker and
automatically refreshes the session's classification; while other OTel
contributions remain counted, the marker stays.
Numerical eligibility remains independent of purpose and preserves the
per-observation JSONL/OTel reconciliation. Family and completed SSE shape determine admission, with
a nonempty producer version of at most 256 bytes and no `/` separator.

`reason_code` remains a closed enum separate from `rule_version`.
`maintenance_origin` implies automatic Auxiliary. `default_work`,
`task_child_unconfirmed`, `conflicting_origin`, `origin_source_unavailable`,
`origin_rule_unsupported` and `origin_input_mismatch` imply Work for newly
classified sessions. Stale source-generation evidence is rejected before
auxiliary inference. Actual purpose conflicts retain their diagnostic while
keeping the session visible in Work. Coverage gaps still follow diagnostic
reasons, so a failed source read can produce partial coverage with a Work class.
Consumers display the effective/automatic fields and a generic reason label
for unfamiliar reason codes.

Schema 35 adds the `default_work` constraint value and source thread identity.
A read-only schema 34 open preserves valid legacy v1 results and their source
binding without migration. Writable migration and the next normal scan produce
the new defaults.

Source status exposes `builtin_rules` in priority order. Its Codex row reports
`background_sessions` for inferred TUI auxiliary sessions and
`otel_owned_sessions` for all numerically OTel-owned sessions. The rule version
names the TUI rule. claude-mem is a neutral optional source in every state,
including unavailable, unsupported and partial runs. Core, configuration and
receiver read failures retain partial diagnostics.

The session index stores content-free record facts per copy in
`session_metadata.record_facts`. A row written by an earlier release has none;
the first writable classification pass completes it and its start time from
its source. Ordinary sources are visited in chunks of about 4 MiB. Each
pass has a 30-second deadline. A compressed visit uses one open decoder
until its facts are decided or the pass deadline arrives. Without a valid
tail anchor, the decoder must reach the indexed cursor even when the facts
are already decided. The unread rest is kept in
`session_fact_progress` and the next pass continues there without any change to
the source. An unfinished pass leaves no watch checkpoint, so `watch` runs
again. Records over 8 MiB are streamed for short metadata fields with a
4 KiB per-value limit measured in source bytes, including escapes. Skipped
string contents are not checked for invalid escapes. Time, classification,
and missing working directories are evaluated independently. A Codex copy
keeps reading to find its own working directory. At EOF it can inherit the
same source fallback as normal indexing. Repairs leave the
scan cursor untouched and validate the open file generation and indexed
identity, cursor, and anchors before writing. A stale plan stays pending.
A source that fails to read remains pending for at most three attempts per
file generation. Compressed visits continue on one open decoder until the
internal deadline. Reaching that deadline with forward progress keeps the
checkpoint and consumes no read attempt. Three consecutive replay deadlines
at the same offset suspend repair for that generation.

A scan, rebuild, or fact repair keeps up to eight distinct previous start
times per source copy when it corrects the start of the same generation.
Continuity requires the same file identity, no shrink, and matching first
and last 4 KiB of the indexed range, measured in decoded bytes for compressed
sources. The tail digest includes its cursor. A missing or unmatched cursor
means an older writer last committed the source. Bounded fact repair revisits
those rows once and writes the current tail. A stale tail at the same cursor
can be replaced when the file's change time and other identity facts match
the indexed generation. Changing from a plain source to
a compressed representation with another inode starts a separate alias history.
An override matches any copy's current start or a retained alias. An unknown
start permits a limited session-ID binding and is retained as an alias
when corrected. Reconciliation can normalize a match to the earliest current
start while its digest and user revision still match. Normalization leaves
the aliases and user revision in place. Portable restore can reactivate a
non-limited binding using the same current starts and aliases. An untimed
record preserves an already known start.

A user override (`work` or `auxiliary`, never `unknown`) is stored in core,
takes precedence for `effective`, and preserves the automatic value and its
reason. Disabling or removing an adapter invalidates its automatic evidence but
never deletes overrides, source logs, or usage. Writes to overrides and the
saved default scope use compare-and-set on a confirmed revision with an
idempotent request ID; a conflict is never retried as an overwrite, and a core
read failure is never interpreted as revision 0 or no override.

Clearing an override commits its idempotent receipt before refreshing automatic
classification. An absent session index permits a core-only clear. Other index
open errors or refresh failures preserve the saved receipt, report
`classification_refresh_pending`, and recover on a later normal refresh.
Historical receipt fields retain `not_queried` semantics.

Scopes are `work` = work plus unknown, `auxiliary`, and `all`. Client,
project, and time filters and the scope apply before ordering, pagination,
top-N, and statistics. For a connected Codex node, scope membership follows
the effective classification of its root. Its own classification and
override stay visible on the node. Without a verified root, tree scope is
`unknown`. Other clients keep node-based scope membership.
`--session-scope work|auxiliary|all` is accepted by `session list`,
`session search`, `session --interactive`, and `usage signals`, and by
`usage stats` for its session, Activity, Workflow, and Tooling analysis
blocks only. Text defaults to `work`; JSON defaults to `all`, keeping existing
JSON collections. `--all` still means "no paging" and composes with the scope.
`session show` resolves an exact ID without scope filtering. Scope reads never
add a scan; `usage stats` and `usage signals` keep their existing scan
behavior, and `--no-scan` is unaffected by the scope.

Incomplete classification coverage is distinct from an unavailable selection.
When committed input is unreadable or stale, affected sessions remain unknown;
an otherwise readable selection stays available, while JSON sets `partial`
and adds the coverage reason codes to `warnings`. Text shows a separate
`PARTIAL` warning with the reasons and `agentdeck session origin-source status`
as the check command. The interactive browser keeps the warning below the scope
line, including empty selections and the scope menu; narrow widths retain
`PARTIAL` and fit the reasons before the check command. This applies to all
three scopes and does not turn an empty auxiliary selection into proof of
complete coverage.

Scope publications reuse the core/session read vector and verify it after
assembly. Classification, override, preference, evidence and telemetry changes
advance core serving revision through triggers; ordinary session dependencies
retain their revision triggers. Search text in `session_documents` is the sole
exception: its FTS5 content shadow table has no revision triggers. Every product
insert, update or delete of search text advances session serving revision in
the same transaction, exclusively through the session package. Direct SQL
writes bypassing that package are unsupported and may retain an old search
vector/publication until another covered write. Rollback exposes no new
revision. Scope changes reuse the existing per-session invalidation mechanism;
they do not introduce another scan or invalidation system.

`session classify` queries one session, sets (`--set work|auxiliary`) or
withdraws (`--clear`, client required, resolved from the core override without
reading the index) its override, lists effective overrides
(`session classify list`, default 20, maximum 200), and reads back an earlier
receipt (`session classify --request <id>`) without writing; `--id` addresses
an ID equal to a reserved subcommand. `session scope get|set` reads or saves
the desktop and Widget default scope and never changes CLI defaults.
`session origin-source set claude-mem --data-dir <absolute>` and
`disable claude-mem` manage the only external adapter; the built-in Codex
source cannot be set or disabled. `session origin-source status`
(`session.origin_source.status`) is read-only — no scan, no plugin database,
no listener, no writes — and returns exactly two sources in fixed order,
`claude-mem` then `codex-otel-background`, with its own closed status reason
enum. Only unreadable core, unreadable source configuration, or an unreadable
receiver configuration make it `partial`; it exits 0 except for input errors.

JSON additions are additive. Collections gain a top-level `session_selection`
(requested and effective scope, default source, availability, unknown count,
read vector, publication ID), and elements may gain an `origin` object.
List and search count `session_selection.unknown_count` by the selected
nodes' own effective classification before paging. Search reports the
number of distinct matching nodes in `session_selection.selected_session_count`.
Write errors are `origin_conflict`, `origin_identity_unavailable`,
`origin_write_failed`, and `origin_write_unknown` (exit 1; the last keeps the
request ID so the receipt can be read back). Desktop wire v1 gains an additive
`session_scope_view`, whose `recent[]` may carry `title` and whose optional
`projects[]` (`label`, `sessions`, `known_duration_ms`,
`missing_duration_count`) holds at most 12 projects, longest first, with
`projects_more` (`projects`, `sessions`) for the rest; their sessions add up to
`counts.sessions`. JSON-only `desktop session-scope` reads one explicit
scope, or every client and period with `--batch`, from committed state. The
App Group gains a bounded `session_scope_summary` without IDs, projects,
models, overrides, or paths; a snapshot without it leaves only the Widget's
session row unavailable. Classification/control DTOs and the App Group summary
never contain the configured data root, source paths, session content, or
credentials; existing session list/search/show content remains governed by
its own output contract.

The desktop scope view includes a verified root when any of its nodes passes
the scope, client and last-activity window. `counts.sessions` counts those
roots once. Each root takes its own canonical project and clipped duration
into the project group, including if only a descendant matched. The
displayed project counts plus `projects_more.sessions` add up to
`counts.sessions`. The same root set supplies
`origin_coverage.unknown_count` and `recent[]`. Recent entries carry the
root's own metadata and are ordered by the root's own `last_at` descending.
`--recent-limit` bounds the list independently of root and project counts.

The same-generation App Group `session_scope_summary.items[]` entry copies
`count` from `counts.sessions`. Work and All copy the unknown root count
when it is available and coverage is complete, and encode an explicit
`unknown_count: null` otherwise. An accepted Auxiliary entry encodes zero
unknown roots. Widget uses this bounded summary for its session count.

A session node matches a bounded time window when its own last activity
falls in `[start, end)` on the local calendar. A matching descendant can
therefore select a Codex root whose own last activity is outside the window.
Root durations use the known
milliseconds between `max(first, start)` and `min(last, end)`, and both
the average and project durations use the same clipped spans. Projects
sort by clipped duration. In the desktop legacy `sessions.periods` family,
total, median and project duration use the same clipped spans before
conversion to the existing whole-second fields. Unreadable timestamps or
a last timestamp before the first are missing durations. Selected sessions
with missing duration are counted and do not enter duration averages or
medians. Calendar boundaries retain DST transitions. An unbounded selection
uses complete spans. Individual timestamps and the displayed individual
session span remain complete. On the upgrade day, cached `sessions.periods`
may use the previous duration rules until the first scan republishes the
snapshot. The current desktop interface takes period durations from the live
scope view.

The desktop bootstrap response carries the bounded Widget batch for the
supported client/period combinations. The host reuses that batch when the
client or period changes; `desktop session-scope --batch` is the fallback,
and single-combination reads remain compatible. Each view is checked against
its own client, period, scope and publication identity before use. The batch
does not authorize extra polling or a new WidgetKit refresh budget, and the
Widget extension reads only the App Group snapshot, never the CLI or SQLite.

Portable backups keep the saved default scope and overrides but drop derived
classification, adapter runs, receipts, and the machine-local data root.
Restore marks overrides unmatched until the current source identity rebinds
them exactly; it never rebinds by path or bare ID. `session purge-index`
removes only derived session state; core defaults and overrides survive.

### Desktop Snapshot Contract

Model pricing rows can carry `mappings`, `unmapped_unpriced_calls`,
`unmapped_reasons` and `unpriced_reasons`. The bounded Widget pricing items
carry `mapped_identifiers` and may carry `unpriced_reasons`. A price-age
health row can carry four optional fields for re-evaluation: `basis_at`,
`age_basis`, `last_update_outcome` and `last_update_at`.

`agentdeck --format json desktop snapshot --wire-version 1 --recent-limit N`
is the v0.5.0 desktop refresh boundary. `N` defaults to `6` and must be from
`1` through `20`. The command accepts no positional arguments and rejects text
or NDJSON output. Unsupported wire versions return typed code
`unsupported_wire_version`; an out-of-range recent limit returns
`invalid_recent_limit`. Both are input errors with exit status `2` and the
normal JSON error envelope on stderr.

A successful invocation exits `0` and returns the normal output envelope with
`command: "desktop.snapshot"`. `data.wire_version` is independently versioned
from the top-level automation `schema_version`. The v1 data object contains one
coherent refresh result with:

- `generated_at` and `next_refresh_at` UTC RFC 3339 timestamps; v1 suggests a
  one-minute refresh interval but does not schedule or run a background task;
- `provider.available` and privacy-bounded routes containing only client,
  provider name, selected time, and whether the selected route used a wrapper;
- `usage.available`, the current local-day half-open range, bounded token/count
  totals, nullable complete and known costs, explicit `pricing_complete`, an
  unpriced-component count, and usage-level warnings; period totals may add
  `cache_write_1h_tokens`, the one-hour part of `cache_write_tokens`, omitted when
  zero or not reported;
- `sessions.available`, total indexed sessions, and at most `recent-limit`
  stable recent rows containing client, session ID, project label, model,
  and first/last times;
- `sessions.work_signals.activity`, `.workflow`, and `.tooling`, each an
  additive family with its own `available` flag and bounded `items[]` keyed by
  `period` and `client`; the producer emits the fixed `today`, `7d`, and `30d`
  by `all`, `codex`, `claude`, and `antigravity` positions (twelve), Activity uses the fixed four-kind
  order and bounded subcategories, Workflow uses the six nullable fields named
  by `usage signals`, and Tooling emits at most the five fixed non-empty kind
  rows plus its top MCP pair. A payload without `work_signals` decodes all three
  families as unavailable, while one missing family item does not invalidate
  captured sibling families;
- `health.available`, aggregate doctor status/counts, and safe check name,
  status, code, `count`, optional `supported_count`, and `recovery_command`.
  Schema-ahead checks carry the stored version in `count` and the binary's
  supported version in `supported_count`. The latter is additive at wire v1;
  older payloads omit it and Swift decodes it as nil. Upgrade prose is not a
  recovery command.

Wire v1 and App Group schema v1 stay at version 1 with Antigravity added
additively. Usage, sessions, pricing, work-signal, session-scope, and Widget
summary scopes use `all`, `codex`, `claude`, and `antigravity`; the
`desktop session-scope --batch` and Widget batch carry twelve same-generation
client-by-period selections. A payload without an `antigravity` scope is
unavailable for that client, not empty, while an explicit empty scope is
empty; All and the other clients keep their data. Provider projections stay
two-client. The subscription section's quota window `used_percent` is a number
or `null` (no `omitempty`); Codex and Claude readings remain numbers. Every
window carries an additive `shared` flag. An Antigravity window always carries
`remaining_amount` (a unitless non-negative integer or `null`), `pool_key`, and
`precision_pp`, each `null` when not evidenced, and its source is
`antigravity_statusline` or `antigravity_quota`. `selected_clients` additively
states the selected quota clients (`[]` when none, omitted when unknown);
Credits appear only as `credits_reported` and `credits_source`, never as a
balance. Unknown sources and
reasons degrade per field rather than failing the snapshot.

Every section always exists and owns an `available` flag. Failure to read one
local section does not discard the other sections: the command still exits
`0`, sets envelope `partial: true`, and adds a stable warning code from
`provider_unavailable`, `usage_unavailable`, `sessions_unavailable`, or
`health_unavailable`. A failed read-only database close adds
`state_close_failed` or `sessions_close_failed` without discarding the already
decoded section. Empty collections encode as `[]` or `{}`, never `null`.
The command performs no implicit usage/session scan, does not create a missing
state root or database, applies no migration, changes no permission, changes
no committed SQLite contents, and performs no network request. Reading an
existing WAL-mode core or session database may materialize owner-only `-wal`
and `-shm` sidecars inside the existing state root so the snapshot can observe
concurrent committed changes correctly.

Go constructs the snapshot through dedicated DTOs; it never serializes domain
objects directly. The contract excludes credentials and references, provider
or wrapper endpoints and headers, configuration contents, source paths, raw
session content, prompts, responses, tool arguments/results, machine identity,
and full project paths. Canonical complete and partial v1 envelopes live under
`desktop/fixtures/v1`; Go contract tests consume them, and the macOS foundation
must reuse those same files for Swift `Codable` decoding rather than copying
fixture values.

The host's private two-domain serving publication has a directional cache
compatibility rule. Current core schema 44 accepts only a stored schema 44
publication. Schema 43 also requires a same-schema publication because it
introduces coverage storage 2 in both databases. Core schema 42 accepts only a stored schema 42
publication, because schema 42 changes usage ownership. Core schema 41 can
recover a stored publication from schema 40 or 41. Current 40 accepts only 40. A stored schema of 39 or
earlier cannot be reused by 41. Compatibility still requires the same state
identity, database epochs and session schema, a matching local date and time
zone, and the supported format, wire, projection and compiled-pricing
fingerprints. A valid schema 40 publication recovered under 41 is stale and
keeps its original schema, coverage and generation date.

A build without a prepared session section leaves a verified, compatible
same-day cache with a prepared session section on disk in two cases. The
build covers only today's data, or core schema 41 is building a replacement
for a stored schema 40 publication. The caller still receives the new result
with its limited coverage. On a later launch, the helper can recover the
preserved cache if it still passes validation. During an ordinary full build
at the same schema, a new partial publication can replace the file. This disk
policy is separate from the app's ability to keep a displayable snapshot in
memory. If the cache cannot be reused, startup can display a read-only
projection of today's committed state when available, and normal publishing
can regenerate the cache. A future core schema is rejected. Valid v1 exports
and App Group snapshots continue to decode under their own protocols.

**In-app desktop updates (Sparkle 2).** Official release builds of the desktop
application use Sparkle 2's standard behavior to check for, download, verify,
and install newer stable releases and relaunch the app. Update network requests
require user consent from one of three sources: Sparkle's standard prompt on the
second launch, the automatic-check toggle in Settings, or the user explicitly
clicking "Check for Updates…". The first two consent to scheduled automatic
checks; the third consents only to that single check (and downloading the
referenced ZIP if the user chooses to install in Sparkle's standard window),
does not change the automatic-check setting, does not authorize future automatic
checks, and leaves an unanswered second-launch prompt to appear as usual.
Without such consent, no update request is issued. Production builds request
only `appcast.xml` from this repository's GitHub Releases and the final ZIP
referenced for that tag (release notes are embedded, with no external
release-notes request); system profiling is disabled, no AgentDeck state is
sent, and automatic download-and-install is off by default. Debug builds, local
builds, and ordinary automated tests include no updater. Sparkle's installer
replaces the running `.app` bundle in place, relaunches the app after an
interactive install, and may request macOS administrator authorization when
replacing an installation the current user cannot write to. The CLI provides no
`update` command, cross-core-schema upgrades do not perform automatic local
backups, and a successful app replacement does not imply that migrated data can
be downgraded. All other desktop data paths remain unchanged and read local
state exclusively through the embedded CLI.

### Desktop Application

The menu-bar attribution view uses the model pricing rows in its By model
hover. It shows mapping evidence and counts when present, with separate
reasons for unpriced calls outside the mappings. The medium Trust layout
adds mapped and, when nonzero, unpriced identifier counts to its coverage
label when mappings exist. The large Trust layout can show a pricing-basis
note with mapping groups and an unpriced remainder. The note follows its
line budget and summarizes omitted entries. Without mappings, the large
Trust layout can show reasons beside unpriced identifiers when supplied.
Catalog age appears in the menu-bar Health view. The Widget shows no
catalog-age warning.

v0.5.0 ships `AgentDeck.app`, a macOS 26 menu-bar application with an embedded
copy of this CLI as its only data source. It is a reading surface plus one
write action; it holds no state of its own that matters.

- **Boundary.** The app runs the embedded helper. The serving host uses the
  private v2 bootstrap stream. The v1 host decodes the versioned `scan` NDJSON
  stream before decoding `desktop snapshot`'s wire-v1 envelope. Waiting,
  source checking, processed import counts, and statistics are shown while the
  helper is still running. Valid serving publications may be delivered during
  a refresh. [Serving Publications and Optional Telemetry](#serving-publications-and-optional-telemetry)
  defines how the private terminal confirms refresh success and when the App
  shows the first-read failure surface. A refresh failure retains the latest
  displayable publication and the retry state. Closing the popover detaches only its presentation while the helper and
  worker continue; reopening observes current coordinator state without replaying
  every event. The app parses no text output, reads no
  database directly, opens no port, and makes no network request outside the
  Sparkle update requests defined under Desktop Snapshot Contract. The Go helper
  and the existing AgentDeck state stay authoritative; everything the app holds
  is a disposable projection of them.
- **Historical import.** During an active scan with a displayable publication,
  the menu bar shows background history status below the header while the
  publication's All scope is missing a 7-day or 30-day window. A complete
  publication includes both All windows even when their totals are zero.
  A client with no usage can still have unavailable periods after that
  publication and keeps its normal unavailable state. The status says AgentDeck can
  still be used and shows one file count when both domain totals are known.
  It stays visible while Today is selected. Selecting an unpublished
  historical window during that scan shows “Preparing this date window”
  and the period name alone. Published windows retain their date ranges.
  Usage, Breakdown, Attribution, and Sessions show “Data for this date window
  will appear when ready” without a tab warning when the pending window is the
  sole cause of the panel's missing data. In a today-only publication, a
  client without events today gets the same neutral state for the unpublished
  historical windows. The All scope's daily and quality availability and the
  publication's client subtotals still govern their respective panels.
  The Sessions scope controls remain visible. Independent failures keep their
  existing warnings. When the serving publication withholds a zero before
  usage source coverage completes, the active scan shows the same preparation
  state for Today and both historical windows. Amounts remain unavailable,
  Today retains its date, and the status is announced as preparation. This
  state requires the serving coverage header and no explicit usage-read
  failure. It ends when the scan stops or usable data is published.
  Quota follows its own availability rules. The file count stays together if
  the status wraps. The English status ends with “You can keep using AgentDeck.”
  The status disappears when those historical windows are available or the
  scan completes or fails. Existing refresh failure and retry controls still
  apply. A refresh over an available set of historical windows uses the
  header progress line.
- **File progress.** Loading counts and hover details show each domain's
  `committed + skipped`, capped at `total`. The background history status
  and the import portion of the header line use the domain with the lower
  completion ratio because both domains must finish. The private bootstrap
  stream reports the whole accepted inventory per domain from the start of
  import. A recoverable unreadable source adds to handled work without adding
  a commit. Source issues still describe coverage failures. Batch offsets
  accumulate across the inventory, and closing session reconciliation adds
  no file count. A successfully completed domain with a known total displays
  the full total, including with the v1 stream. If totals are unknown, the
  history status shows only the explanation.
- **Current usage scan.** Above the client filters, the app shows the positive
  `changes.malformed` count across all clients from a trustworthy terminal
  with usage `completed`. The paired helper and current app-owned invocation
  supply that terminal. The v2 bootstrap terminal uses its round ID to prevent
  repeat delivery. The v1 path uses the unique final both-domain result and
  the current invocation. A nonempty verified usage `source_issues` array
  adds the limited-coverage explanation. Empty or legitimately omitted usage
  issues mean no usage source issues were reported. Unknown coverage,
  untrusted or missing terminal, failed or incomplete usage, or a missing,
  invalid or zero count hides the notice. A recognized independent session
  failure can coexist with it when the terminal and exit agree. Retry remains
  a separate control. Any displayed date comes from the latest validated
  snapshot that the app can show, and a first failure without data has no
  snapshot date. The count does not affect the refresh verdict or the
  snapshot's facts, time or coverage.
- **Notice lifetime and copy.** A new full refresh observed by the app clears
  the old notice when work actually starts. An unobserved CLI-only round,
  quota-only activity, filters, queued requests and reopening the panel
  leave the current notice alone. Repeated or late results cannot replace it
  with an obsolete count. When the popover is presented, the completion
  announcement can include the status, scope, count and coverage once for
  that refresh, with a separate retry control. The app keeps this count in
  memory for the current round. Snapshots, preferences, Widget and system
  notifications do not carry the notice, and restart does not replay it.
  See the [menu-bar specimen](../../prototype/README.md#菜单栏本轮用量汇总) for
  the Chinese and English presentation.
- **Ownership and state path.** Each refresh obtains the guarded state directory
  from the embedded helper instead of deriving `$HOME/.agentdeck` or forcing that
  path through `--state-dir`. Failure is helper-unavailable, not a fallback to
  real state. Only an App whose helper owns and serves real state holds a shared
  ownership session through exit, rechecking the helper under the lock and on
  each round. An uninstalled/DerivedData App uses isolated state and holds no
  long-lived ownership lock. Debug App/Widget bundle IDs, App Group and preference
  domain are distinct from Release/Perf. Real simultaneous Debug/installed-App
  operation was explicitly user-waived for this topic; native/helper and stand-in
  evidence is not a claim of a real dual-App run.
- **Quota presentation.** Codex, Claude, and Antigravity share percentage and
  identity rules across the menu bar and Widget. See [Subscription Quota](#subscription-quota)
  and [macOS Widgets](#macos-widgets) for the size-specific Widget layouts.
  An unknown percentage keeps an empty track and `—`, and the raw
  `remaining_amount` is never shown. The menu-bar client filter shows the full
  names All, Codex, Claude, and Antigravity.
- **Quota refresh triggers.** The helper's `desktop quota-refresh` has four
  priorities, lowest first: `--local-only`; no flag (periodic); hidden
  `--legacy-manual`; `--manual`, and the explicit flags are mutually exclusive.
  Startup, wake, source-change and timed full refreshes and the 30-second
  quota check all run the periodic form and share one due decision. `⌘R`
  (`keyboardRefresh`, an independent keyboard command; the refresh button has
  no key equivalent), provider switches and every other non-button manual
  request run `--legacy-manual`: Codex and Claude keep their manual policy and
  Antigravity reads only local state. Only a person's pointer or VoiceOver
  activation of the header refresh button sends `--manual`, once per action;
  merging never upgrades a request to that priority, and the permission is
  consumed by one manual cycle. FSEvents for Antigravity watch the three native
  roots' summary databases and sidecars, the two admitted log names, and the CLI
  root's `settings.json` and `cache/onboarding.json`, plus the T3 ACP container
  and admitted ACP roots' summary databases, sidecars, two admitted log names,
  and discovery directory hierarchy (plus the nearest existing ancestor for
  creation). Native events check local sources and may trigger a local quota
  re-check; ACP file events, directory events, and container-only dropped events
  request source changes only and never trigger a direct local quota re-check,
  and any queued source-change full refresh follows the shared periodic quota
  gate.
- **Menu-bar surface.** Quota, usage, breakdown, attribution, and sessions share
  one header, a notice strip, and a footer with only the Health control at the
  right. The header's Provider button opens a search-first page in the same
  popover. The page pins the selected client's current Provider and
  connection method, searches Provider and credential names, and separates
  available groups from unavailable options and their reasons. Returning
  restores the prior panel, client, period, Health state, and scroll position.
  The popover is fixed at 420 points wide. Client and period filters govern
  the applicable panels. Successful-data age, full-refresh attempt, and Widget
  publication state remain independent: prior data stays visible while running
  or failed, and a Widget publication failure never marks current menu-bar data
  stale or badged.
  The header carries the age of the snapshot alone; past six hours it says it is
  the last one. A refresh over data already shown is a thin line under the title
  bar, drawn only once the helper has reported progress.
- **Menu-bar amounts.** An amount has three forms: `$19.58` when complete,
  `≈$19.58` when a part is unknown, `—` when nothing is known. No label names the
  kind of amount, and an unknown cost of zero is never `$0.00`. Client segments drop
  the cents from $100 up. The reason of an amount that is not complete is the
  header amount's explanation. Tokens are `K`/`M`/`B`; a share has at most one
  decimal and reads `<0.1%` instead of `0%`; coverage reads 100% only when no call
  is unpriced.
- **Menu-bar explanations.** One hover implementation serves the whole panel: it
  appears after one second of pointer or keyboard rest, disappears on leaving,
  scrolling, clicking or Escape, is drawn over the panel without moving anything
  or taking focus, stays inside the panel, and is exposed as the element's
  accessibility hint.
- **Menu-bar pages.** *Quota* has one card per client: name and plan, read time,
  windows with their bars, reset allowance, sign-in. A client's reset credits open
  beside the panel, or over it when neither side has room, in a window that never
  becomes key. *Usage* shows the period's bars (24 hours or the days), three
  figures, and the unfiltered rhythm: active days, weekly hours, 90 days coloured
  by tokens, longest run, late-night and weekend shares. *Breakdown* ranks models
  by tokens, splits tokens into input, output, cache read and cache write (its
  one-hour portion in the explanation when the helper reports it), and adds
  client subtotals. *Attribution* shows amounts: quality, providers, models,
  execution tiers when more than one tier occurs, and coverage with the unpriced
  models.
  Lists show four rows and open in place; a bar is never shorter than 1.5 % of its
  track. A stacked part keeps at least 5 points. A provider bar also reserves
  at least 2 points per positive part plus any gaps between parts.
  *Sessions* shows the scope control, three figures, the work signals, projects
  (six, then up to the helper's list) and the six most recent sessions. Session
  and project duration summaries count only time within the selected period.
  Each recent row and detail shows that session's full duration. A session's
  detail replaces only that list, scrolls only as far as its card needs, and
  returns to the row and position it was opened from; Escape closes the detail
  before the panel. A retained result is displayed only while its own window
  is valid. Re-reading the shown selection leaves the scope control usable;
  another selection's pending read or a failed read does not.
- **Work signals.** The three modules read the selected Client-by-Period wire
  items and render captured summary cards plus Activity, Workflow, and Tooling
  detail views. Each family independently retains the `Not captured yet` form only
  when that family is unavailable; an otherwise captured scope with no item renders
  an honest empty or em-dash state without hiding captured sibling families.
- **Older helpers.** Without the price projection the panel falls back to the
  period totals; without provider rows providers are summed from the quality rows;
  the one-hour explanation is shown when the helper supplies that count.
  Unknown session and project durations read `—`. App Group Widget snapshots
  keep the existing token dictionary and period totals. The optional one-hour
  count in the helper's period totals is read by the host for its explanation.
- **Health notices.** The strip carries only what needs the user: a failed
  refresh, a failed Widget publication, a schema-ahead state, unreadable data, a
  condition with a classified recovery, a failed check, and a domain that could not
  be read. Warnings without a recovery and data notes appear in Health and can
  mark its button. A normal scan (`lock_live`) and exempt LaunchServices
  warnings (`launchservices_conflict`, `launchservices_stale`, or
  `launchservices_unknown`) count as passed checks. Health lists issues first
  and folds passed checks behind one "N checks passed" row. Serving a persisted publication re-evaluates its lock
  and `installation` rows.
- **Schema-ahead presentation.** A health check with code `schema_ahead` adds
  one error notice opening Health, after offline/failing notices. It suppresses
  only `provider_unavailable` / `usage_unavailable`;
  independent warnings, including `sessions_unavailable`, remain. The
  health-count notice remains when another check did not pass. The bodies of
  unavailable panels and the read-only Provider page name the cause. Selection,
  confirmation, and retry cannot write while the signal is present. Health discloses localized
  upgrade prose and, when both numbers are present, the version pair, without a
  copy button;
  `hook_deliveries_dropped` discloses its count only. Missing numbers are not
  invented. Other recovery commands, including `agentdeck state migrate`, keep
  their copyable command treatment. The App badges the existing menu-bar item
  even in Icon-only mode; offline/failing accessible labels take precedence.
  A later snapshot without the code removes this treatment. Shared refresh-state
  badge semantics, tab availability marks and widget projection are unchanged;
  the widget retains its existing Data unavailable state.
- **The one write.** The Provider page accepts Codex and Claude only, protects
  the whole current Provider group, and uses each published option's readiness.
  Selecting an available target opens inline confirmation with the exact
  client, Provider, credential if present, and connection method. Confirming
  runs one switch through the existing CLI path. Closing the popover leaves
  the operation running, and reopening restores a pending operation or result
  with its client. Retry uses the saved target. The current route comes from the
  accepted refresh snapshot. A failed readback retains the previous route and
  an indeterminate receipt stays unconfirmed even after a matching readback.
  Every other surface is read-only.
- **Refresh scheduling.** Startup remains unconditional. Automatic local-data
  updates are event driven and have no refresh period: while on, a source-file
  change requests one finite update, and wake or re-enabling requests one finite
  reconciliation for changes no event reported; a burst of these during a
  running update merges into exactly one follow-up. Automatic updates are
  rate-limited: after a round ends in failure the next automatic round waits
  30 seconds, doubling after each further failure up to 15 minutes, and a fully
  successful round resets the wait; source-change updates also start at least
  30 seconds after the previous round began, still delivering the last change.
  While off, the App neither watches log files nor polls them. Manual,
  provider-switch, and Settings-commit requests remain available either way and
  are never delayed by these limits. Quota refresh keeps its own single-flight
  lane and schedule and never requests a data update.
- **Settings.** General Settings provides four core preferences: automatic local-data updates (stored
  under the former periodic-refresh preference: a stored value, including an
  explicit off, is kept; an absent value is on, matching the file watching
  earlier builds always ran), the menu-bar value
  (cost, tokens, or icon), the menu-bar scope (all clients, or follow the
  panel filter), and start at login; official release builds with the Sparkle
  updater also show an App Updates group in General Settings (automatic update
  checks, automatic download-and-install defaulting off, and manual "Check for
  Updates…", bound directly to Sparkle) and a matching menu-bar right-click
  entry. The login-item control renders what
  `SMAppService` reports, never what the toggle intended, so a refusal is
  visible rather than silently assumed. Quota Settings separately exposes
  reading, the base background probe interval, StatusLine consent, alerts, the
  alert thresholds, and reset notifications. Quota clients are three
  independent checkboxes (Codex and Claude selected by default, at least one
  kept), and StatusLine consent, busy state, restore and inline feedback are
  tracked per client for Claude and Antigravity from the helper's
  `statusline_clients` and `statusline_restores`; the app never reads
  `~/.gemini/antigravity-cli/settings.json` itself, and a switch shows success
  only after its read-back. The interval text explains that Antigravity's
  planned read needs a supported `agy` and otherwise stays local. The session
  origin sheet lists the same three clients, clears the target on a client
  change, and keeps in-flight revision/request receipts on their original
  target.
- **Localization.** English and Simplified Chinese ship together.
- **State.** The app creates no state root, applies no migration, and changes
  no committed SQLite contents. Uninstalling it leaves `~/.agentdeck` intact.

### macOS Widgets

The sandboxed WidgetKit extension registers six kinds and 17 kind/size
combinations. See the [user manual](cli-manual.md#macos-小组件) for configuration.

| Kind | System sizes | Configuration |
| --- | --- | --- |
| Magnitude, Composition | Small, Medium, Large | Client and period |
| Trust | Small, Medium, Large | Client; fixed to Today |
| Rhythm | Small, Medium, Large | Client; fixed to 30 days |
| Quota | Small, Medium, Large, Extra Large | Primary client; Large and Extra Large also use the second client |
| Client comparison (`com.kitdine.agentdeck.widget.clientComparison`) | Extra Large only | Today (`today`, default), 7 days (`7d`), or 30 days (`30d`); no client selector |

The four original usage kinds share `WidgetClient` (`all|codex|claude|antigravity`,
default All; Antigravity has only the `official` provider row where shown, and
zero cache write).
For an unsupported size, Quota prompts the user to choose a supported size.
Client comparison prompts the user to choose Extra Large. The four original usage widgets retain their
smaller-layout fallback at accessibility text sizes. Quota and Client comparison
keep the requested size; Client comparison may replace the trend chart with its
peak label at the largest accessibility text sizes.
The information-text target is 11 pt. Widgets reflow first. In tight Medium,
Large or Extra Large quota blocks, a 10 pt single-line tier is available when
the full received window set requires it.
The light and dark contrast target is 3:1 for fill against track and for the
track outline against its background. Progress and share fills use the actual
proportion. Exact zero shows `0%` with an empty outlined track; an unknown
percentage shows `—` with a dashed track. A positive fill below one physical pixel
gets a separate mark outside the track, and a positive percentage rounded to
`0%` also gets a `>0` label and an accessible positive-value description.
Quota retains its 75% and 90% color thresholds. Trust at Medium and Large
uses Today's priced and unpriced event counts to distinguish true zero
coverage from an empty denominator or unavailable pricing data.

**Quota.** Small shows the primary client and its tightest window. Medium
preserves every readable window the primary client actually reports, along with
each window's reset and the client's states; it reflows before reducing type.
Large stacks one or two blocks in slot order, with a "Selected clients"
header for two. Extra Large always allocates three client columns for a
readable snapshot, even when one client has no data. It puts the valid primary
first and a distinct valid second client next, then fills the remaining places
in Codex, Claude, Antigravity order. The selections only affect order.
An unrecognized saved choice is marked unavailable in its slot on Small,
Medium, or Large where used; Extra Large skips it and shows a warning. A
missing slot or legacy `none` does not trigger that warning. Medium, Large
and Extra Large lay out the full readable window set for each displayed
client without `+N` truncation. If the tightest layout still overflows, the
card clips the overflowing area and shows
`Quota windows exceed available space`. The window reading is used
percentage and the reset belongs to that window. The footer uses the
earliest known observation
among the displayed windows, falling back to the corresponding client's
observation for a window without its own time. Per-client states distinguish
reading off, not selected, invalidation, missing data, stale quota, unclear
quota ownership and retained windows after a probe failure. The footer reports
`Read time unknown` if a displayed window has neither observation time.
A published masked sign-in may be shown at all four sizes for a selected,
applicable client with reading on, an `identified` identity and
`freshness=current`. It drops out at `current_until`. After invalidation with
no readable windows, only a qualifying current sign-in from the new generation
can appear, with its association marked unconfirmed. Large and Extra Large
can also show the eligible plan.

Quota retains `com.kitdine.agentdeck.widget.quota`, `QuotaWidgetIntent`,
`client`, `secondClient`, and the real clients' saved raw values. New
configurations default to Codex and Claude. Both parameters' compiled choice
metadata advertises only Codex, Claude and Antigravity. If a placed legacy
Large card actually returns an unset or nil second slot and the public
configuration cannot identify the legacy source, the renderer keeps only the
primary column until the user actively saves a different real second client.
A missing primary still defaults to Codex on Small, Medium and Large; Extra
Large orders only the real values it receives before filling the remaining
places. A legacy `none` second slot also yields one column in Large, as does
a duplicate client, but these are distinct from a missing slot. A real value
already materialized by WidgetKit is honored as received; it is neither nil
nor proof of a user edit. Failure to read the entire intent is not evidence
of a nil slot.

**Client comparison.** Codex, Claude and Antigravity have fixed rows, with
token bars sharing the largest available total as their scale. Each row uses
its own unique, available client scope and selected-period totals from one
App Group publication. An absent or unavailable scope or period leaves that
row unavailable; an all-zero placeholder in `client_subtotals` does not
establish a real zero. A complete, valid `provider_cost` can show a genuine
zero. Incomplete pricing shows an approximate amount marked incomplete only
when `known_provider_cost` is credibly positive before formatting; otherwise
it shows `—` and no estimate. Coverage uses the same client's own
`priced_events / (priced_events + unpriced_events)` for the period: missing
pricing data means pricing unavailable, zero total events means `—` and
nothing to price, and zero priced with positive unpriced events means a true
`0%`. Coverage and amount have independent availability.

Today uses the publication day's hourly token buckets; 7 and 30 days use
consecutive civil-day token buckets ending on that same day. The producer's
local day in `usage.from` and `usage.to` anchors the series. Display after
midnight or in a different time zone does not move those buckets. Missing
series suppress only the trend and peak. Usage enters the aging band at 15
minutes from `generated_at` and is stale after more than six hours. The
comparison keeps its stale readings and last-update time. A file-read failure
keeps the comparison kind and selected period, with a message specific to
the failure and no reuse of old numbers.

**Publication and refresh.** The signed App and extension use
`N2FZ2FNRTU.group.com.kitdine.agentdeck`. The App atomically replaces the
redacted `desktop-snapshot-v1.json`; a Widget load reads and decodes that file
once through the shared 8 MiB bounded reader. The three comparison rows
therefore use the usage section from the same bytes, whether the host published
a full or startup snapshot or merged new quota into retained usage. A
quota-only merge does not advance the usage generation time. The extension
does not run the helper, access the databases, probe host presence or see
source paths. The shared quota window carries only key, safe label, minutes
and reason, nullable `used_percent`, reset and reason, `observed_at`, safe
source, and `shared`; it carries no `remaining_amount`, pool, precision or
Credits.

After a successful atomic commit the publisher requests reloads only for kinds
whose consumed semantics changed: for example, a session-summary-only change
affects Magnitude, quota changes affect Quota, and a change in the comparison's
client/period readouts can affect Client comparison. An unknown baseline
requests one reload of all six kinds; an empty semantic diff requests none
apart from delivery of a still-future eligible sign-in or plan deadline when
that client has no recorded delivery, or when the new deadline is later and
the previously delivered deadline has passed or is about to. Failed or
superseded writes do not request a reload for the attempted publication.
Timeline providers emit an entry at their invocation time and clamp the next
request to 3–5 minutes (four minutes for an absent or malformed hint or a
failed read). They add entries for comparison age transitions or expiries
of displayed quota sign-ins and plans.
WidgetKit controls actual callback timing.

The file stays at schema v1. Its existing usage fields remain compatible with
the earlier v1 usage field set. A current reader keeps available values in
older files: a missing client remains unavailable, missing hourly data removes
the Today trend, and missing day bounds can be recovered from a complete,
consistent 90-day series. Missing `session_scope_summary` leaves only the
session row unavailable.
Without `selected_clients`, quota access is based on the same client's actual
record. Missing files, unavailable containers, unreadable files and unsupported
schemas remain distinct read failures.

Automation covers the projection, configuration inputs and rendering in
isolation. After upgrading from v0.9.0-rc.4 to v0.10.0-rc.1, the operator
confirmed that the Quota Client menu included Antigravity, checked the
Medium and Large Trust explanations and both Extra Large layouts, and saw
no private content. This check did not establish how every saved selection
survives an upgrade or when WidgetKit will refresh a card.

## Subscription Quota

Quota reading is opt-in and gated by the client selection and the official
provider. Claude takes three sources: the local `.claude.json` cache
(`claude_local_cache`), `claude -p /usage` text (`claude_prose`), and opted-in
StatusLine captures. Reading the local file takes only its account and quota
cache objects, never credentials; a cache whose account differs from the signed-in
account is void. Files larger than 8 MiB, unreadable or malformed files, files with
neither object, and an environment that sets `CLAUDE_CONFIG_DIR` make the local
source unavailable.

Claude's shared session and all-model weekly lines accept an optional
progress segment between usage and reset time, respectively `1h 3m of 5h`
and `day 4 of 7` for example. Session progress requires hours and minutes
within five hours. Weekly progress accepts days 1 through 7. Either line
can omit progress. Progress affects neither the percentage nor the reset
time. An unrecognized shared line shape still yields `shape_invalid`.

- **Schedule.** The desktop checks the local file every 30 seconds; a change event
  for that file, debounced by one second, refreshes from the file only. Background
  `/usage` also requires a confirmed identity and no failure backoff, and runs when
  the cache is missing or void, or older than the effective interval, and at least
  that interval has passed since the last attempt; or when a window's reset has
  passed and at least two minutes have passed since the last attempt, for a reset
  later than that attempt or within 15 minutes of the reset. The effective interval
  starts at the configured interval, doubles after two consecutive runs without a
  material change up to 60 minutes, and returns to the configured interval after a
  material change or a reset. A manual refresh bypasses interval and backoff but not
  the gates or single flight. `/usage` times out after 25 seconds. After a
  successful run the file is read again: windows come from the cache when it is
  valid, has advanced and contains usable windows, otherwise from the text, which
  requires both shared window lines and accepts any `Current week (<model>)` line.
  A failed run follows the existing probe failure handling. While the local source is unavailable, `/usage`
  keeps its former cadence and identity comes from `auth status`.
- **Windows.** Keys are `five_hour`, `seven_day`, and `seven_day_model:<slug>` with
  the model's display name as label. Each window keeps its own source and
  observation time; the newer observation wins and only StatusLine may replace
  another source observed at the same time. The file and the text prune model
  windows they no longer list by their own rules, StatusLine never prunes, and the
  two shared windows are never pruned.
- **Identity and attribution.** Claude's sign-in is observed from the local file
  (`claude_local_config`), with `auth status` as the fallback when it names no
  comparable account. `attribution_confirmed` is true for Claude only when the
  identity is identified and current, at least one window is projected, and every
  projected window carries evidence of the same account; `identity.quota_association`
  is then `confirmed`, otherwise `unconfirmed` for an identified sign-in and null for
  any other. StatusLine captures keep the capture gate and also compare the account
  and key id read at capture: with a subscription baseline a differing capture is
  discarded, and one that cannot be compared is kept without evidence. Raw e-mail,
  names and account identifiers are never stored or logged.
- **Plan.** `claude_max` with `default_claude_max_5x` maps to `Max 5x`; other safe
  values are shown as they are and unsafe ones are not shown. A menu-bar card
  or a Large or Extra Large Quota block names the quota side's plan. When that
  side has none, without a conflict or an unsafe value, an applicable client
  whose reading is on and which has at least
  one window borrows the plan of its sign-in, only while the identity is current,
  `identity.quota_association` is `confirmed`, and that plan is one displayable
  value. An expired sign-in's plan is not written to the App Group.
- **Presentation.** A known source name appears in the hover and accessibility text
  of the menu bar's read time. Window percentages in the menu bar, the Widget and
  `agentdeck quota` text are whole when strictly within 0.05 of an integer and
  otherwise carry one decimal. Readers of this version ignore an unknown source and
  fall back per field for unknown reasons and states, so they never fail the whole
  snapshot; JSON consumers must tolerate unknown source, window-key and reason values.
- **`agentdeck quota`.** Reads the stored state and, when the reading and provider
  gates allow, the local file once; it merges stored windows only for a confirmed
  same account, runs no client command, and writes nothing. No reset-allowance line is
  printed when neither the remaining nor the total count is known.
- **Session measurement.** `quota sample start|finish|cancel --client <codex|claude>
  --session <id>` measures one known usage session against that client's windows
  (Antigravity measurements follow Antigravity quota below).
  An unknown session is `session_not_found` at exit 1; invalid input is exit 2. A
  start or finish that takes a reading probes under the quota refresh lock and
  requires enabled reading and the official provider. Each client keeps one active
  and one latest completed measurement in `quota_session_samples` (core schema 38).
  If the selected session has an active measurement, `start` can return it without
  probing. If it has no active measurement of its own, `finish` can return its
  retained completed measurement without probing, even while another session is
  active. Both paths reject replay and clear the client's measurements if the gate
  detects an authentication failure or a route change. `cancel` removes only the
  same session's active measurement and otherwise succeeds without a change. An
  action that needs a reading while another session is being measured is
  `measurement_conflict`. Other refusals are `measurement_missing`, `unsettled`,
  `probe_disabled`, `not_official` and `probe_failed`, at exit 1. `unsettled` and
  ordinary probe failures keep a still valid active measurement. An authentication
  failure, a confirmed account change or a confirmed non-official route removes the
  client's measurements, completed ones included; an account change seen by a finish
  is reported as `measurement_missing`. Deleting the session removes its
  measurements. Portable backups carry no measurement rows.
- **Valuation.** `session show --tokens` and the interactive Tokens page read stored
  measurements without probing or writing. JSON carries them in
  `data.usage.quota_valuation`: `version` 1, `status` (`missing`, `active` or
  `complete`), optional `started_at` and `finished_at`, `coverage` (`full`, `portion`
  or `unknown`) and `windows`. Windows are evaluated independently. `before` and
  `after` each appear when that endpoint has a usable reading; `observed_delta_pp`
  appears only when the two readings are comparable. `estimate` carries `currency`
  and `basis_amount`, the complete API-equivalent cost of the selected session's
  attributable calls in that window's pool between the endpoints, and divides it by
  the observed share: `lower` and `upper` when both readings have a known precision
  and the smallest possible share is above zero, otherwise one `amount` when a
  precision is unknown. An estimate is always conditional on the listed
  `assumptions`. A window without an estimate gives one `reason`:
  `measurement_missing`, `measurement_in_progress`, `window_missing`,
  `window_unverified`, `pool_unresolved`, `account_changed`, `reset_detected`,
  `other_local_usage`, `unsettled`, `mixed_billing`, `pricing_incomplete`,
  `currency_mismatch`, `no_reliable_delta` or `saturated`. A measurement stores
  neither its estimate nor its basis amount, and account digests are never output.
- **Claude samples.** A Claude probe runs `/usage` and reads the file again unless the
  run failed for a reason other than unreadable text. A valid cache that has advanced
  and has usable windows gives a structured endpoint at its own observation time,
  otherwise readable text gives the endpoint, and without either the probe fails. The ordinary cache is updated only for a
  structured endpoint of the baseline account, or for a text endpoint with that
  account confirmed before and after the run; when the account cannot be compared,
  or differs from the baseline, only the endpoint is stored. A text endpoint follows
  the earlier ordinary-cache write rules when neither the pre-probe nor the
  post-probe file read supplies a local account object. Two
  different non-empty account digests mean an account change, mixed endpoint sources
  are `window_unverified`, and a missing digest is account-unverified. Structured
  endpoints bound the valued interval by their observation times, and calls that
  cannot be ordered against an endpoint are excluded. Coverage is
  `unknown` if the endpoints cannot be ordered, the selected session has no calls or
  any of its calls lacks a timestamp. Otherwise, coverage is `portion` if any of its
  calls falls outside the ordered interval and `full` if all fall inside.
  A model window may show its observed change but has no valuation
  (`pool_unresolved`).

### Antigravity quota

Antigravity quota (Option B) reads stored projections, permitted static
settings, and opted-in StatusLine captures every day; the only commands it ever
runs are the version-gated official queries below. Reading must be on and
`antigravity` selected; `DefaultSettings` keeps reading off, selects Codex and
Claude, and uses a 5-minute interval, and `quota.interval` accepts only 5, 15,
or 30 minutes. AgentDeck provider selections play no part.

- **Native route gate.** From the CLI root's `settings.json` (`types.CliSetting`
  of `agy` 1.5.21) and version-verified non-credential `cache/onboarding.json`
  evidence, checked in order: `modelProvider == "gemini"` is
  `non_subscription`; a non-empty `gcp.project` or `gcp.location`, or verified
  enterprise or ADC routing, is `route_conflict`; an unknown non-empty
  `modelProvider` or an unreadable or undecidable configuration is
  `route_unknown`, which hides current figures and pauses active reads,
  capture, and measurement without deleting earlier personal records; an absent
  or empty `modelProvider` without conflict is the default personal OAuth route,
  and with no observation the client is `never_probed`. Only an official
  query's fast `Authentication required.` or a version-verified StatusLine
  sign-out establishes `signed_out`; a missing e-mail, incomplete onboarding, or
  an ordinary failure does not. A first block publishes `applicable: false`
  with `applicable_reason`, `failure: null`, and `quota_context: null`. A
  confirmed account change, sign-out, move to a non-personal route, or identity
  key reset with earlier personal figures publishes `applicable: true`,
  `quota_context {invalidated_at, reason}` (`context_changed`, `signed_out`,
  `non_subscription`, or `identity_key_reset`) and no windows; a sign-out with
  nothing earlier is `failure: signed_out`. Projections, refreshes, capture,
  sampling, alerts, and publication all use this gate.
- **StatusLine capture.** `desktop quota-statusline enable|disable --client
  antigravity --format json` manages a separate consent
  (`quota.statusline.antigravity`, default off), private prior record
  `usagehook-statusline-antigravity-prior.json`, fingerprint, and ownership;
  omitting `--client` still means Claude. Enabling needs reading on, the client
  selected, a permitted route, and the client write guard, and replaces only the
  `statusLine` value of `~/.gemini/antigravity-cli/settings.json` with
  `{"type":"command","command":"<AgentDeck> quota capture --client antigravity","enabled":true,"stack_with_default":true}`,
  keeping the previous raw value (or its absence), the default bar, and any
  chained command. Preview, write, compensation, and read-back hold the state
  root's `quota-refresh.lock`; busy and no-change calls return safe results.
  The fingerprint compares the content of the `statusLine` value, not its
  bytes: Antigravity rewrites its settings file with its own indentation and
  key order, and a registration whose content is unchanged stays managed.
  Disabling checks ownership, fingerprint, and write permission independently
  of the route and restores the previous value or removes an absent key, with
  `write_refused`, `disable_write_refused`, `config_changed`,
  `owner_mismatch`, or `restore_incomplete` as safe outcomes; turning reading
  off or deselecting the client applies the same restore to every affected
  client before committing. `desktop.quota-settings` (schema 1) adds
  `statusline_clients` (one row each for Claude and Antigravity) and
  `statusline_restores`, and keeps `settings.statusline` and
  `statusline_restore` for Claude. The hidden `quota capture --client
  antigravity` takes the entry wall time and boot-monotonic stamp, forwards the
  prior command's stdin and stdout byte for byte before opening SQLite, then
  within one 200 ms deadline opens only an existing core of the current schema
  (`store.OpenExistingCurrent`) and never upgrades an older one, rechecks
  schema, consent, selection, ownership, route,
  and generation, and commits with `BEGIN IMMEDIATE`; any race, lock, budget,
  or validation failure discards the capture and exits 0 with the forwarded
  bytes unchanged.
- **Windows and identity.** A versioned whitelist reads only
  `quota.<bucket>.{remaining_fraction,remaining_amount,reset_time,reset_in_seconds,disabled}`,
  the top-level `plan_tier`, `banked_resets`, and `email`, and the
  `conversation_id` used only for measurement binding; `context_window.*` never
  feeds quota. A finite `remaining_fraction` in `[0, 1]` becomes
  `used_percent = (1 - fraction) × 100`, anything else is `null`. A valid
  non-negative `remaining_amount` is kept only as a unitless JSON value and
  never drives percentages, tension, or valuation. A valid `reset_time` after
  the Unix epoch wins; a `reset_time` at or before the epoch is an unreported
  reset and the seconds beside it are not consulted. Without a valid
  `reset_time`, the observation time plus a positive `reset_in_seconds` is
  used, else `resets_at: null` with `not_reported`. A `disabled` bucket writes a
  same-generation tombstone that excludes the window from projection,
  attribution, sampling, and alerts and blocks earlier frames. Window keys are
  `agy:` plus the SHA-256 of the bucket ID. Span and label come from the four
  known bucket IDs named under Current production profile; any other bucket
  has the generic label and an unreported span. Pool and precision are not
  reported. `plan_tier` is stored with the identity a StatusLine frame
  confirms, or one that a reading carrying a comparable e-mail confirms. It may contain single spaces between tokens, for example
  `Google AI Pro`; this wider rule applies to Antigravity sources only, and a
  name that repeats part of the account address is rejected. `banked_resets`
  is `not_reported`. Windows merge by
  `client + generation + window_key` and observation time, with
  `antigravity_quota` winning a tie; unknown and disabled windows take no part
  in deltas, ordering, or alerts, and a window with no known span is stale
  against its earliest observation and `2 × quota.interval`. The e-mail is
  reduced in Go to an HMAC-SHA256 under the separate
  `quota-identity-antigravity.key`; raw values are never stored.
  `attribution_confirmed` requires a fresh identified identity, at least one
  window, and same-account evidence on every window, including windows omitted
  for space. A usage response names no account. While the identity of the
  current generation is `identified` with a comparable baseline under the
  installation's current key, a usage
  reading's windows, and those of a status-line frame without a comparable e-mail,
  keep that account: a different account starts a new
  generation and clears them, so they would otherwise lose attribution and
  plan after every read and regain them at the next status-line frame. Until
  that next frame a usage reading taken after an unobserved account change is
  shown under the earlier account. A reading with no such identity, or one
  that ends a signed-out state, stays unconfirmed. Samples and Credits never
  take this carried evidence. A confirmed account change, sign-out,
  non-personal route, or key change advances the client's generation in one
  transaction and clears windows, plan, Credits, alerts, identity links, and
  measurements; late or contradicting input is rejected.
- **Version and profile admission.** An active query runs only the official
  `agy` found by `exec.LookPath("agy")`, or, only on `exec.ErrNotFound`, the
  fixed `~/.local/bin/agy` after kernel-order link and `..` resolution and
  owner, group/other-write, sticky, and Darwin ACL checks; App Bundle and ACP
  paths are refused. The child gets an allowlisted environment (confirmed
  `HOME`, private `TMPDIR`, trusted `PATH`, safe locale) without
  `GEMINI_HOME`, `ANTIGRAVITY_*`, `AGY_*`, credential, proxy, or routing
  variables, no shell, and stdin at EOF. Capability is cached per trusted
  executable in the state root's private `quota-capability-antigravity.json`
  (0600, written atomically under `quota-refresh.lock`, never in the core
  database, settings, or backups), keyed by real path, dev, inode, size,
  mtime, ctime, mode, uid, and a digest of the build's version formats and
  response decoders. `agy --version` runs at most once per cycle,
  only when the cache is missing or invalid, the budget allows it, and the
  build has a version format plus a decoder the trigger may use (the usage
  decoder; a manual cycle also any legacy `/quota` shape). A parsed
  version of 1.5.22 or later is `usage`; an earlier version is
  `legacy_quota` only when a `/quota` shape is registered for that exact
  version, else `unsupported`; a failed, timed-out, or unparsable query is
  `unknown` and backs off with the existing doubling from one interval up to
  one hour. `unknown` is reused only before its backoff ends; `unsupported` and
  the other results persist until the executable's identity or the registered
  set changes. `usage` needs no entry for the exact version: its response is
  admitted by structure. A legacy `/quota` command still runs only when a
  shape is registered for that exact version, and none is. If the executable changed before launch, the query is
  abandoned and the cache invalidated.
- **Explicit manual read.** Only a person's `desktop quota-refresh --format json
  --manual`, or a pointer or VoiceOver activation of the menu-bar refresh
  button, may query. With the gate passing (a signed-out client may still be
  read manually to confirm a new sign-in), a `usage` capability runs
  `agy usage --json` once; a `legacy_quota`
  capability runs `agy -p "/quota" --output-format json` once; a failed
  `usage` never falls back to `/quota`. `agy -p "/credits" --output-format
  json` can run at most once more in the same deadline after the current quota
  query succeeds. It requires a registered Credits shape and either that
  result or a current same-generation same-account observation proving
  Credits apply. It publishes only `credits_reported` and
  `credits_source=antigravity_credits`. Without an admitted capability and
  shape no quota command runs and `gate_reasons.antigravity` is `probe_failed`;
  an executed response the decoder does not admit is `parse_failed`
  (`failure_detail=shape_invalid`). `Authentication required.` on either
  stream cancels and reaps the process group and commits `signed_out`. The
  usage response names no account, so while the client is signed out a manual
  read that returns at least one usable window ends the signed-out state and
  stores its figures as unconfirmed; a planned read does not query a
  signed-out client. A
  manual request while another Antigravity query is in flight is busy.
- **Shared periodic gating.** Only the flagless periodic `desktop
  quota-refresh` evaluates the planned read, and startup, wake, source-change,
  and timed full refreshes and the 30-second check share one due decision. It
  is due when reading is on and the client selected, the route gate passes and
  the current generation is not signed out, the delivery guard is calibrated,
  one interval has passed since `quota_envelopes_v2.usage_attempted_at`, the
  failure backoff has ended, and no eligible non-disabled window (StatusLine
  or stored usage) is newer than one interval. A due evaluation records the
  attempt first, so the next one waits a full interval, then may run the
  version query and at most one `agy usage --json` under the shared
  `quota.RefreshTimeout` budget and single flight; a periodic request finding
  a query in flight is skipped. A planned read never runs `agy -p`, queries
  Credits, settles a measurement endpoint, or creates a manual ticket, and it
  never runs for a legacy, unknown, or unsupported capability. Success
  publishes `antigravity_quota` windows and clears backoff; ordinary failure,
  timeout, and `parse_failed` keep same-generation windows with their age and
  back off; `signed_out` pauses planned reads until StatusLine or a manual
  read confirms a new sign-in. Manual and planned reads revalidate reading,
  client selection, the native route, and account generation before publishing.
  Publication discards late results for a superseded generation to preserve
  the current account's windows and attribution.
- **Legacy and local paths.** `--local-only`, `--legacy-manual` (⌘R, provider
  switches, other non-button manual requests), `watch`, and `quota sample`
  revalidate eligibility, stored readings, and age locally. FSEvents and
  session-log handlers process local changes. A queued source-change full
  refresh uses the shared periodic gate. Codex and Claude keep their existing
  manual policy under `--legacy-manual`. `agentdeck quota` reads only the stored
  projection and permitted static information in one read-only transaction,
  writes nothing, and runs no `agy`; its text shows `—` for an unknown
  percentage, `reset time not reported`, no raw amount, and a separate
  `Credits: reported  (via antigravity_credits)` line when applicable. Every
  refresh that includes Antigravity calibrates its delivery guard
  (`quota-delivery-antigravity.lock`, `.pending`, the
  `user.agentdeck.quota-delivery-antigravity-lock` xattr, and
  `quota-delivery-antigravity.epoch`) from the committed SQLite generation.
  Alert envelopes carry per-client `data.state_root_ids`; the single
  `state_root_id` binds Claude only, an Antigravity alert without its own
  proof is filtered, `qa2` alert IDs bind the Antigravity generation, and
  windows that are disabled, of unknown percentage, or without a reset raise no
  alert.
- **Current production profile.** A shipped build admits the official usage
  read by response structure, the same way Codex and Claude readings are
  admitted, and registers no response shape per `agy` version. `agy --version`
  is read once per executable and cached: its whole output must be
  `MAJOR.MINOR.PATCH`, and it only decides whether the `usage` subcommand
  exists, because an `agy` older than 1.5.22 would read `usage` as a prompt and
  start a session. From 1.5.22 on, the planned read and an explicit manual
  read run `agy usage --json` and accept the response only when `status` is
  `SUCCESS`, the command is `usage`, `num_turns` is `0`, bucket ids are unique
  and every bucket carries a `remaining_fraction` between 0 and 1. Any other
  response returns `parse_failed`; a failed command returns `probe_failed`. An `agy` update therefore needs no new
  AgentDeck release. The buckets `gemini-5h`, `gemini-weekly`, `3p-5h` and
  `3p-weekly` are named `Gemini` and `Claude and GPT` with spans of 300 and
  10080 minutes in both the usage read and StatusLine captures; another bucket
  keeps the generic name and an unreported span. Usage buckets are ordered by
  bucket ID, the order StatusLine lists them in. Keys in the usage response
  must be distinct under Unicode simple case folding. A reset time at or before the
  Unix epoch, or zero seconds remaining, is an unreported reset. The usage
  response carries no account and no plan, so it confirms no identity by
  itself. No `/quota` or `/credits` shape is registered: an `agy` older than
  1.5.22 is not queried and Credits are never queried. Structure was checked
  against `agy` 1.5.25 and 1.5.26; synthetic fixtures are never registered as
  native evidence. A test process that injects no registry runs no `agy`.
- **Measurement.** `quota sample start|finish|cancel --client antigravity
  --session <id>` never runs a command and never consumes readings cached
  before registration. One active (`pending_start`, `active`, or
  `pending_finish`) and one latest completed record live in
  `quota_antigravity_samples`. `start` without an active record stores
  `pending_start` and exits 0 (`Waiting for a start reading`); `finish` on a
  settled `active` stores `pending_finish` (`Waiting for a finish reading`);
  replays return the stored state, and `finish` without an own active record
  replays the latest completion. `finish` on `pending_start` or unsettled usage
  is `unsettled`; another active session is `measurement_conflict`; nothing to
  replay is `measurement_missing`, also `The sampled account changed` after a
  confirmed account change; reading off or not selected is `probe_disabled`;
  a non-personal, unknown, or signed-out route is `not_official`; all exit 1.
  `cancel` clears only the matching waiting or active record and exits 0 with
  `data.status=missing`. A waiting endpoint settles from a StatusLine capture
  whose `conversation_id` equals the session and whose entry time is not
  earlier than registration (ordered by boot-monotonic time, or by independent
  evidence across boots), or from an explicit manual read started after
  registration and bound to that endpoint; planned, background, and read-only
  paths never settle one. Settlement needs the original token and generation
  and at least one eligible window. A confirmed account conflict rejects the
  endpoint. With comparable account evidence missing, an otherwise eligible
  endpoint can settle and carries `account_unverified` into valuation.
  A finish also needs settled usage and a last call before the endpoint start.
- **Antigravity valuation.** `quota_valuation` adds `pending_start`
  (`coverage=unknown`, `windows=[]`) and `pending_finish` (`before` only,
  `measurement_in_progress`). StatusLine endpoints are exact points; manual
  endpoints are the closed interval between query start and completion. Sources
  read `Antigravity status line` and `Antigravity /quota` (the latter also for
  `agy usage --json`). Mixed sources are `window_unverified` with
  `assumptions: []`, a missing pair is `window_missing`, an unevidenced pool is
  `pool_unresolved`, differing digests are `account_changed`, and a missing
  digest keeps the `account_unverified` assumption (the hard missing-account
  refusal stays Codex-only). Only the same generation's comparable window, a
  resolved pool, complete pricing, and a reliable positive change give a
  conditional API-equivalent estimate.
- **Operator gates.** Real-client acceptance is recorded separately. G1 is
  an acceptance check after installation and no longer withholds the usage
  read, which ships admitted by structure; G2 to G4 each block only their own
  capability while open. G1 official queries (version
  format and redacted usage JSON shape, no prompt or new session, one query per
  manual action plus conditional Credits, at most one usage per due interval
  over at least two intervals, stop on reading off or deselect, fast sign-out,
  legacy manual fallback and periodic degradation); G2 native StatusLine
  (consent, default bar and original stdout, failure passthrough, version
  fields, restore); G3 WidgetKit (the four Quota sizes, slot combinations,
  legacy `none` and duplicates, unselected or off, missing values, clipping,
  both languages, type size, reading order, and the
  [Quota host acceptance](#macos-widgets) checks); G4 sign-in isolation
  (account switch, sign-out, API-key route, late observations, no App Group
  or timeline backfill). Gates record
  only versions, redacted structure, state, and reproducible conditions.
  Automated tests and agents never run a real `agy`, including `agy usage` and
  `agy --version`.

## Extension Management

Codex and Claude native configuration remains authoritative. AgentDeck adapters
discover plugins, MCP servers, and skills without inventing a replacement
manifest format.

A canonical extension ID is:

```text
<client>:<kind>:<scope>:<native-id>
```

Examples are `codex:mcp:user:github` and
`claude:plugin:user:claude-mem`.

The core inventory stores identity, kind, scope, source path, version when
available, enabled state, capability flags, diagnostics, configuration
fingerprint, and management state. It does not copy extension content.

Discovery and diagnosis are read-only. `adopt` explicitly records which native
entry AgentDeck may manage. `enable` and `disable` are permitted only when the
native adapter exposes an unambiguous toggle and the configuration fingerprint
still matches. Skills without a native enable/disable mechanism are reported
as `read-only`. `release` removes AgentDeck management state without modifying
or deleting the extension.

Skill discovery follows valid directory symlinks for an ordinary skill, a
child of `.system`, and the `.system` directory itself. The logical extension
ID is derived from its native namespace rather than the resolved target path.
Target content changes or target switches update the live fingerprint and
managed drift deterministically. A dangling link or cycle fails discovery
before inventory replacement, preserving the previous inventory row, managed
state, and adopted fingerprint. Recovery resumes discovery with adoption still
intact. Other hidden skill directories remain excluded. Watch fingerprinting
records broken or cyclic links without recursively traversing a cycle.

The Antigravity adapter uses the same canonical IDs (`antigravity:<kind>:<scope>:<native-id>`)
and kinds `plugin`, `skill`, and `mcp`. The user scope reads only the verified
plugin, skill, and MCP sections of `~/.gemini/config/{plugins/,skills/,mcp_config.json,config.json,skills.json,plugins.json}`
and `~/.gemini/antigravity/mcp_config.json`. The project scope checks
`.agents/`, `.agent/`, `_agents/`, and `_agent/` in an admitted project root, in
that order, with the same file set, deduplicating by the first matching layer
and keeping conflict diagnostics. Within one layer, a plugin or skill directory
and a configuration entry with the same ID are one item that takes its state
from the entry, and entries with the same ID and the same content are one item;
the two user MCP files are one layer. Entries of one layer that differ, and the
same ID in different project layers, keep `duplicate_id`. `GEMINI.md`, `AGENTS.md`, `.agents/rules/*`,
and `hooks.json` are native instructions or lifecycle configuration, not
extension kinds, and the standalone Gemini CLI and ACP paths are excluded (this
ACP exclusion applies to extension inventory only, while usage and session
sources admit the ACP allowlist).
Without a verified native toggle every item is `read-only`. `extension list
--client antigravity` filters, `scan` and `doctor` include every supported
client, and `show` takes the full ID. Scanning starts no extension or MCP
server and copies no content, secret, or command.

Phase one performs no extension installation, update, uninstall, marketplace
mutation, or dependency resolution.

## Foreground Watch

There is no daemon or LaunchAgent. `agentdeck watch` is a foreground process
that performs incremental usage, session, and extension scans at a configurable
interval and exits when the process is stopped. With `--format ndjson`, it emits
versioned change events for future GUI consumption. Events identify the changed
domain and scan result but never include native configuration content or session
text. Watch covers all admitted Antigravity roots (the three native roots and
enumerated T3 ACP instance roots) through the same native source discovery and
admission as scans, never starts a quota command, and bounds retries for stable
root-level problems so `watch` reports `source_unreadable` without rescanning
until the problem state changes.

Watch persists only source metadata fingerprints. On process restart it reads
those fingerprints through the core database's read-only path. Apart from the
[upgrade of older state](#transactions-recovery-and-concurrency) before the
first round, it opens write databases only after a source changed. When no
source changed, watch does not
write SQLite or refresh extension inventory timestamps. If another process owns
a scan write lock, it skips that interval instead of blocking provider or query
commands.

Watch `changes` uses the same logical unit for additions, updates, and removals.
Usage reports logical usage events or records; session reports currently visible
documents; extension reports inventory entries. Removing one duplicate source
while another source owns or takes over the same logical data emits zero
changes. Removing the final source emits the number of logical records or
documents that actually disappear, never the number of removed source paths.
Session document sequences are compared deterministically by approved kind and
text rather than array position or source path. Inserting or deleting one
document at any position emits one logical change, replacing one document emits
one update, and repeated text does not turn a single edit into shifted updates.
Before exact sequence differencing, identical prefixes and suffixes are removed
so unchanged and isolated-edit scans process only the changed document window.

## Backup and Device Migration

`agentdeck backup create` produces one passphrase-encrypted `.adb` bundle. The
bundle is an age-encrypted tar stream created with the maintained
`filippo.io/age` library and its scrypt recipient format rather than a custom
cipher.
Backup creation never replaces an existing destination; callers must select a
new path when the requested `.adb` already exists.
Passphrases are read without terminal echo when stdin is a terminal and as one
line from stdin for non-interactive automation. They are never accepted as
command-line arguments or environment variables.

The encrypted archive contains:

```text
manifest.json
agentdeck.sqlite3
credentials.json
sessions.sqlite3        # only with --include-sessions
```

SQLite snapshots are created through the online backup API, never by copying a
live database or WAL files. The private copies clear local Antigravity proof
values in both stores where present, checkpoint the WAL and compact the
database before packaging. Restore sanitizes both included databases in
private staging before exposing them to scanning. Proof cleanup during export
affects only the private copies. The CLI opens the source core database for
writing before taking the snapshot, so a newer CLI can migrate it before
backup. The included databases keep portable indexed facts and protected-prefix
checkpoints. Exchanging proof at the destination
requires new eligible publications. The manifest records backup schema,
AgentDeck version, creation time, source platform, database schema versions,
included components, and SHA-256 for each listed component. Credential plaintext exists only in
the encrypted stream and memory, not in a temporary plaintext file.
`credentials.json` is derived exclusively from current `provider_credentials`
rows joined to their `credential_secrets` rows. A provider with zero
credentials or a credential without ciphertext contributes no secret. The
machine-bound `credential.key` file is never included in a portable backup.
The legacy provider-level credential column is never used as a fallback
ownership source.

A raw state-directory copy is usable only with the same stable machine identity.
Cross-machine transfer uses portable backup/restore so credential values are
authenticated inside the age stream and re-encrypted for the target machine.

Normal backups exclude the rebuildable session database. They never include
original client JSONL, authentication files, attachments, environment data, or
internal rollback backups.
Installation receipts, ownership locks, cleanup records and cleanup helper
copies are likewise excluded; restoring portable data does not claim ownership.

Portable backups also exclude the machine-local derived
`project-attribution.enabled` negative-gate marker. Its absence immediately
after restore is valid. A later provider switch attempts the same best-effort
refresh; only a successful refresh reconstructs it from current selection
state, and refresh failure does not fail the completed switch.

`backup list` reports only local `.adb` file metadata. `backup inspect` requires
the passphrase and authenticates the encrypted stream, manifest, entry allowlist,
and recorded hashes before returning archive metadata.

Phase-one restore accepts only an absent or empty state root. It streams and
validates the complete archive, stages only database entries in a private
temporary directory, and keeps the decrypted credential entry in memory. It
refuses unknown schemas, creates a new target-machine credential key, replaces
snapshot ciphertext with target-machine AES-GCM ciphertext in one transaction,
and commits database and key files with owner-only permissions.
An existing empty root is committed at mode `0700`; a failed restore restores
its original mode and reports a failed permission rollback. A failed restore
removes only state and key material created by that restore.

With `--include-sessions`, the source session database is opened read-only
at the literal path under the selected state directory. A name containing
`%41` cannot redirect that read to a directory containing `A` instead.
An absent session database is left absent.

A build limited to core schema 40 cannot open a schema 41 core database
or restore an archive containing one. A build limited to schema 41 likewise
cannot open or restore schema 42. `backup inspect` can still succeed.
Check `data.database_schemas` before restoring.
A build limited to schema 43 cannot open or restore schema 44. The separate
session database retains its own schema version. Migration 43 requires
coverage storage 2 in both databases for a serving publication. An older
session schema number alone cannot protect a newer core state root from an
older session writer.
Before any new-version App, CLI, or background process first opens the state
database, run `agentdeck backup create ./pre-upgrade.adb` with the current
older CLI. Check the archive with
`agentdeck --format json backup inspect ./pre-upgrade.adb`. For a 40-to-41
upgrade, confirm that `data.database_schemas["agentdeck.sqlite3"]` is 40;
for a 41-to-42 upgrade, confirm that it is 41.
Follow the [manual's backup steps](cli-manual.md#升级前备份与退回) with the
older CLI that normally opens the data and the same `--state-dir` if you
specify one. If the state path contains `%`, omit `--include-sessions` when
backing up the core with v0.9.0. It can read sessions from `runA` instead
of `run%41`, which the core schema check cannot detect.

An in-place upgrade keeps the existing session index and needs no rebuild.
After restoring a core-only archive, reapply any `session exclude` rules and
run `agentdeck session rebuild` to index the original logs. Old session
checkpoints and content no longer available in the logs cannot be recovered.

Use compatible writers for the same state root. Prefer a build that still
supports the current core schema. If an older build is required, restore the selected
pre-upgrade backup into a separate empty state directory with the matching
older build. Compare what it restored with the current state before switching.
Check additions, changes, and deletions made while the backup was running and
afterward. The manifest creation time alone is insufficient. Editing the
stored schema number cannot perform a downgrade.

Restore does not modify Codex or Claude configuration. The user explicitly
runs `agentdeck provider use` after checking the restored providers.

Quota state is machine-local. The exported private copy and the restore target
both clear `quota_windows_v2`, `quota_envelopes_v2`, `quota_identities`,
`quota_alert_notices_v2`, `quota_session_samples`, `quota_antigravity_samples`,
and the older quota tables when present, and delete every `quota.statusline*`
setting, including `quota.statusline.antigravity`; reading and client
selection preferences remain. Identity keys, raw identity or probe data,
StatusLine management and rollback records, fingerprints, delivery guards and
epochs, the App Group, and `quota-capability-antigravity.json` never enter an
archive. `origin_overrides` restore for `codex`, `claude`, and `antigravity`
with the existing key, revision, and binding checks. Restore copies no native
Antigravity session file and never writes Antigravity `settings.json`; the
target rebuilds from its own native sources and fresh consent.

## Transactions, Recovery, and Concurrency

SQLite-only mutations use short transactions. Filesystem mutations use an
operation journal with these states:

```text
prepared -> external_written -> completed
        \-> failed
```

For `provider.use`, `prepared` persists the target configuration path, its
pre-write fingerprint, and the redacted backup path before the client file is
changed. If recording `external_written` fails, failure recording is attempted;
after a process restart `provider recover` compares the persisted fingerprint
with the real client file and distinguishes an interruption before the write
from one after the write. Because the backup is intentionally redacted and
cannot recreate a bearer credential, recovery diagnoses an external write
rather than claiming to restore the client file automatically. Failed and
`external_written` operations remain visible to doctor with explicit recovery
guidance. Doctor uses the same read-only fingerprint classifier as recovery and
reports transition/failure codes without changing the operation journal.

Provider and credential creation, rotation, and deletion mutate credential
metadata and ciphertext together in short SQLite transactions. Provider removal
uses foreign-key cascades for live credential metadata and ciphertext while
selection snapshots retain historical attribution. These operations no longer
use external-secret operation journals. The `provider.use` journal remains
because native client configuration is still external filesystem state.

The database uses WAL. One state root permits only one migration, provider
switch, extension mutation, restore, or rebuild at a time. Reads may run while
short scan transactions commit. `session exclude` and `session purge-index`
wait for the scan lock before taking the state lock, so exclusion cannot
revoke a proof while a concurrent scan borrows it. Each lock wait is bounded
to five seconds and is cancellable. Locks time out with `state_busy`; processes
are never killed to acquire a lock. After a core open fails to acquire its state
lock, a bounded, source-read-only schema probe may establish a committed future
version. That definite condition takes precedence as `schema_ahead`; a supported,
missing, malformed, changing or otherwise inconclusive source preserves the
original lock error. The probe includes committed WAL data via a private copy
without creating or modifying source database sidecars, honors cancellation,
and is not added to successful opens.

A core open that holds the state lock checks the stored version before it
writes. For a store in WAL mode with no rollback journal content it reads the
version through a hard link to the main file and a copy of the log, in a child
process that takes no file locks and keeps the log index in memory, and does
not copy the main file; this path is used on macOS only. The read is discarded and repeated when the main file
changed meanwhile, the log was replaced, or the log restarted while it was
copied, for about a second, and then fails closed. Commits by handles opened
earlier that only extend the log do not fail the open. A
rollback journal with content, a missing system SQLite shell, or any answer
other than one version row is decided on a private copy of the files.

Migrations are defined explicitly and applied in order. A command upgrades
known older state once it is certain to write, and before it writes. The core
and the session database are upgraded together, the core first, each in its own
transaction; an interrupted upgrade is finished by the next command that writes
or the next start of `watch`. If the session database is damaged or too new,
an older core is not upgraded either. A request that is refused, repeated or
already satisfied, a shell preference that does not change, and a query leave
older state as it is, and `backup create` archives it in the version it has.
Creating a missing core is a write, also for a query or `backup create`, so an
older session database that is there without a core is upgraded with it.
`state migrate` is also available to request migration directly. Doctor remains
read-only and never migrates. The v0.7.0 core schema is 35 (released v0.6.5
supported 30). The separately rebuildable session index has its own
column-based migration checks; 35 is not its schema version. Schemas newer than this binary supports are rejected as
`schema_ahead`, with their stored and supported versions and an upgrade hint.
Core schema 40 (`AntigravitySchemaVersion`) adds to
`quota_windows_v2` the `used_percent_known`, `remaining_amount`, `pool_key`,
`precision_pp`, and `disabled` columns, and to `quota_envelopes_v2`
`credits_observed_at` and `credits_account_evidence`, all non-default values
constrained to `antigravity`; it creates `quota_antigravity_samples` (slots
`active` and `latest`) with a trigger that deletes a session's samples when its
`usage_sessions` row is deleted. Older rows read with the defaults, and an
unknown reset is stored as `''` and read as no reset. The migration is one
transaction under the state-root lock, rolls back on failure, and is skipped
once version 40 is recorded; readers of schema 39 and earlier substitute
constants or `NULL` in the same snapshot. Version 40 and later binaries refuse
a newer core through a read-only probe before opening that database for writes
or creating its sidecars, while a released schema 39 binary opening schema 40 may first set WAL mode
before returning `schema_ahead`.

Core schema 41 (`AntigravityProofSchemaVersion`) adds a
nullable `antigravity_proof` BLOB to `usage_source_files` in the same
state-locked transaction as the version update. Existing rows stay NULL and
retain their local prefix protection. The migration does not backfill proof,
scan old logs, rewrite indexed facts, or rotate the core epoch. The session
index adds the same nullable column to `session_sources` through its own
column migration and remains session schema 1. On read-only legacy access,
absent proof columns are projected as NULL. Core 41 requires the valid column;
a proof column in a core schema below 41 is not accepted.

Core schema 42 (`SourceRowIdentitySchemaVersion`, the current version) adds the
source identity columns, usage correction evidence and pending usage replays
described under [Source Identity, Formats, and
Retention](#source-identity-formats-and-retention), and removes the
whole-thread telemetry retraction trigger, whose role per-observation
settlement takes over, in one state-locked transaction with the version
update. It reads no source file or `HOME` and replays no source.
Go and Swift support core 42 with the directional
[serving compatibility](#desktop-snapshot-contract) described above. A
portable backup keeps counted facts, confirmed mappings, detached history and
waiting candidates. Creating and restoring an archive verify their references
and client consistency and clear each waiting candidate's local read proof.
Restore neither reads sources nor schedules a re-read, so a restored candidate
stays waiting until the restoring machine obtains valid local evidence.

Keep the state root, its parent directories and its database files stable
from the first path lookup until all physical connections, including idle
pooled connections, have closed and cleanup has finished. Close the app,
workers and other readers and writers before moving, replacing or redirecting
these paths. A path change reversed between checks can escape detection.
Normal SQLite side-file rotation and external-log replacement remain supported.
Migration or rebuild failure preserves the last usable database. The v6-to-v7 provider selection
backfill associates a selection only with a completed `provider.use` whose
started/updated time window contains `selected_at`. A selection inside any
failed or incomplete `provider.use` window is discarded instead of becoming an
authoritative `operation_id = NULL` fallback. Only a historical selection that
belongs to no `provider.use` window retains that compatibility fallback. The
backfill enforces at most one selection per completed operation before provider
IDs can become `NULL` on definition deletion.

Schema v8 adds base endpoint, normalized multiplier, and canonical logical
reference to every credential. Its transaction determines Codex ownership from
credential client bindings, removes a final `/v1` for Codex-bound credentials,
preserves it for Claude-only credentials, lowercases the provider and credential
components of `<provider>-<credential>-ref`, and rewrites valid multipliers to
the canonical 12-decimal representation. The logical-reference unique index is
created only after every row is backfilled, so canonical collisions fail the
whole migration without leaving a partial schema.

Schema v9 creates `credential_secrets` and the derived-key metadata used by the
machine-bound encrypted store. It never reads or migrates Keychain values. This
is an unreleased development transition: existing local development state is
reset out of band with explicit user approval, and AgentDeck adds no migration
or reset CLI. Known older database schemas may still migrate their non-secret
metadata, but no credential is ready until it receives a new encrypted secret.
Installation and source upgrades never delete the state root automatically.

## Output and Errors

Human-readable text is the default. Each collection, detail, empty result,
mutation, doctor report, and usage report has an explicit renderer; internal Go
DTO reflection is not a user-facing contract. Optional costs print their decimal
value or `unavailable`, never pointer representations. `--quiet` suppresses only
successful non-essential text mutation output. JSON and errors are unaffected.
JSON is the stable automation and GUI contract. Watch uses NDJSON.

Watch event schema 1 also supports `scan_pending` with
`reason=source_identity_pending`, `skipped=false`, and the number of domain
changes already committed. Readable sessions are classified before this event.
The incomplete domain keeps its previous checkpoint and retries on the next
poll while other domains continue. Recovery emits `scan_completed` and advances
the checkpoint. Text output names the pending state and automatic retry.
A source that cannot be read gives `scan_pending` with
`reason=source_unreadable` while a retry is needed. When the scan skipped only
remembered unreadable sources, the event is `scan_completed` with the same
reason, and the next poll waits for a source change. A known source that a
directory link hides or shows again is such a change. A poll after
`scan_pending`, or at the start of a watch while a retry is recorded, always
scans.
Session checkpoints include the active classification rules, so an upgrade can
refresh classifications even when source files are unchanged.


Normal JSON uses:

```json
{
  "schema_version": 1,
  "command": "usage.summary",
  "generated_at": "2026-07-13T12:00:00Z",
  "data": {},
  "warnings": [],
  "partial": false
}
```

Token counts are integers, money is a decimal string, timestamps are UTC RFC
3339, and enums and IDs are stable strings. JSON contains no color codes,
progress animation, localized field names, or sensitive fields.

Stable JSON fixtures enumerate every Cobra leaf command and verify real success
and error envelopes, including complete command paths, data field names, empty
arrays, typed error codes, and exit codes. NDJSON fixtures compare actual watch
event serialization and pin the event field allowlist without recording session
text, native configuration, paths, or credentials.

Exit codes are:

```text
0  success, including explicitly returned non-fatal warnings
1  runtime, state, database, or filesystem failure
2  invalid command syntax or user input
```

Every JSON failure carries one of these stable `error.code` values. Exit `1`
means the command was valid but could not complete; exit `2` is reserved for
invalid syntax or input. `runtime_error` is the documented residual for a
failure that has no more specific classification.

| `error.code` | Meaning | Exit |
| --- | --- | ---: |
| `provider_not_found` | The named provider definition does not exist. | 1 |
| `credential_not_found` | The named provider credential does not exist. | 1 |
| `backup_not_found` | The requested backup archive does not exist. | 1 |
| `backup_unreadable` | The requested backup archive cannot be opened. | 1 |
| `session_not_found` | The requested session is absent or missing from the session index. | 1 |
| `extension_not_found` | The requested extension does not exist. | 1 |
| `extension_read_only` | The extension adapter cannot perform the requested mutation. | 1 |
| `invalid_backup` | A backup cannot be authenticated or does not satisfy the archive contract. | 1 |
| `restore_target_not_empty` | A portable restore target is not empty. | 1 |
| `backup_exists` | Backup creation would overwrite an existing destination. | 1 |
| `credential_key_missing` | The local credential key is absent. | 1 |
| `credential_key_permissions` | Credential key permissions are not private enough. | 1 |
| `credential_key_machine_mismatch` | The credential key belongs to another machine identity. | 1 |
| `credential_key_version_unsupported` | The credential key version is unsupported. | 1 |
| `credential_ciphertext_invalid` | Stored credential ciphertext is invalid or cannot be authenticated. | 1 |
| `machine_identity_unavailable` | The stable local machine identity cannot be obtained. | 1 |
| `state_busy` | Another process holds a classified core-state or scan lock; the resource remains explicit when known. | 1 |
| `extension_sync_incomplete` | Extension inventory committed, but its scan fingerprint update failed; diagnosis is required before retry. | 1 |
| `extension_inventory_unreadable` | Extension inventory cannot be diagnosed from an unreadable or malformed core database. | 1 |
| `schema_ahead` | The database schema version is newer than this binary supports. | 1 |
| `state_ownership_refused` | The process cannot access the real state root or write real-account managed client configuration: it is not the installed program, or, with reason `ownership_busy`, another AgentDeck program holds the lock, or, with reason `ownership_lock_unavailable`, the ownership lock file cannot be used. | 1 |
| `install_claim_refused` | Installation ownership claim, registration or conditional cleanup was refused. | 1 |
| `unsupported_wire_version` | A desktop request uses an unsupported wire version. | 2 |
| `invalid_recent_limit` | A desktop request uses an invalid recent-item limit. | 2 |
| `invalid_argument` | Command syntax, flags, or another user input is invalid. | 2 |
| `runtime_error` | The failure is not classified by a more specific code. | 1 |

Ownership errors use the existing failure envelope on stderr.
`state_ownership_refused` has path-free
`details: {"resource":"state_root","reason":"<reason>"}`, with resource
`client_config` instead for a refused client-configuration write.
`install_claim_refused` has `details: {"reason":"<reason>"}`. Reasons include
`receipt_missing`, `receipt_invalid`, `receipt_other_executable`,
`executable_unresolved`, `real_root_unresolved`, `state_path_unresolved`,
`ownership_busy` and `ownership_lock_unavailable` for access, and `not_current_formula_keg`, `owned_by_other`,
`owner_running` for public claim. Cleanup can also report receipt
missing/invalid. Neither error reveals the other owner's executable path.
Successful `install.claim` data is
`{"channel":"homebrew_formula","takeover":false}` (or `true` when requested).

Non-owners receive at most one notice per process, only for text output with a
TTY stderr and without `--quiet`, before command output:

```text
note: not the installed AgentDeck (<reason>); using isolated state ~/.agentdeck-dev
```

With an explicit isolated directory the suffix is `using state <directory>`.
The notice never enters stdout, JSON or NDJSON. Existing version identity stays
exactly five fields/lines; installation identity is diagnosed by doctor, not
added to `version`. Ownership-refused Hook/statusline calls remain silent with
exit `0` and write no refusal record. `hook-refusals.json` remains reserved for
the existing `schema_ahead` diagnostic, never for installation refusal.

Not-found messages are human-readable and never render database, driver,
filesystem-path, or errno text. Provider, credential, session, and extension
messages retain only the caller-supplied identifier allowed by that command;
backup messages identify the archive by kind and omit the supplied path.

Malformed individual JSONL records are skipped and counted. An explicit scan
with an unreadable source reads the other sources, retains that source's prior
committed data, and exits `0` with `partial: true` and source warnings. A summary whose
automatic scan fails may return the last committed data with `partial: true`
and `scan_incomplete`. Database corruption, unknown schema, or failed migration
returns no potentially misleading summary.

Text and JSON must explicitly report estimated attribution, historical data,
unknown models, unpriced components, and incomplete scans.

### Error-Code Compatibility

The release that first ships the schema-version-signal behavior adds this
narrowing, without assigning a product release version in this specification:

| Condition | `v0.4.x` and `v0.5.0` | Release shipping schema-version-signal |
| --- | --- | --- |
| Core database schema exceeds binary support | `runtime_error` | `schema_ahead` |

The ordinary command refusal remains exit `1`; its message carries the version
pair and names upgrading AgentDeck. Consumers must match `schema_ahead` rather
than the old generic code for this condition. This does not change the separate
success envelopes of doctor and desktop snapshot or the Hook's silent fail-open
contract. Metadata-damage paths are not reclassified as future-version errors.

`v0.5.0` narrows `runtime_error`. Five conditions that a `v0.4.x` consumer
received as `runtime_error` now return a specific stable code:

| Condition | `v0.4.x` | `v0.5.0` |
| --- | --- | --- |
| The named provider definition does not exist | `runtime_error` | `provider_not_found` |
| The named provider credential does not exist | `runtime_error` | `credential_not_found` |
| The requested backup archive does not exist | `runtime_error` | `backup_not_found` |
| The requested backup archive cannot be opened | `runtime_error` | `backup_unreadable` |
| The requested session is absent or missing from the session index | `runtime_error` | `session_not_found` |

Exit codes do not change: every row was exit `1` and remains exit `1`.
`extension_not_found` is not part of this change. It was already stable in
`v0.4.x`, and it is the shape the five new codes follow. `runtime_error` is not
removed either: it keeps its documented meaning as the residual for a failure
with no more specific classification, and it still covers the passphrase-input
failure `backup inspect` can report before it reaches an archive at all.

**A consumer matching `runtime_error` to detect a missing provider, credential,
archive, or session stops matching at `v0.5.0`** and must match the specific code
instead. That is the break: the value a working `v0.4.x` integration depends on
is no longer the value it receives. Under the release-position rules above,
renaming a stable typed error code is MINOR, which `v0.5.0` is.

The messages change with the codes. A not-found failure no longer renders
`database/sql` sentinel text, driver text, filesystem paths, or errno strings. It
names only the identifier the caller supplied, and a backup message identifies
the archive by kind without echoing the path.

### Time Representation

Instants cross one boundary and only one: they are stored and transported in
UTC, and rendered in the machine's zone only when the audience is a person.

Storage is UTC RFC 3339 with nanoseconds, normalized at the boundary where a
value enters AgentDeck rather than wherever it is later read — a client log
timestamp is parsed and converted on ingest, and every generated timestamp is
taken in UTC. Range queries compare UTC-formatted arguments against those
stored values, so no comparison depends on the offset a source happened to
write. Schema v10 already migrated `usage_events.event_at` and recomputed
session bounds under this rule; it holds for every table, not only that one.

JSON and NDJSON keep the stored UTC instant unchanged. They are the automation
and GUI contract, and an envelope whose timestamps shifted with the host that
produced it could not be compared, cached, or replayed across machines.

Human-readable text renders instants in the machine's zone, to the second;
sub-second precision is retained in JSON and dropped in text, where it is never
actionable. Every text output that shows an instant names the zone it used:
grid columns carry it in the header cell, detail fields carry it after the
value, and usage reports keep the zone name they already print in their header.
An output that shows no instant gains nothing. A value that cannot be parsed as
an instant is rendered unchanged rather than failing the command, because a
read command must not fail over presentation.

The zone is the machine's, resolved once per process, with no per-invocation
override; `TZ` selects it the way it selects any program's local zone. Command
*inputs* are unaffected: `usage stats --from/--to` continue to name local dates,
which is what makes "yesterday" mean the user's yesterday.

This is a presentation contract. It changes no stored value, requires no
migration, and leaves every JSON field byte-identical to what the same state
produced before.

## Doctor

`agentdeck doctor` is read-only. It checks state permissions, database schema,
pending operations, stale locks, credential references, provider/client
configuration drift, complete price provenance (including the original snapshot hash,
canonical URL, and SHA-256), distinct unpriced models, source readability,
usage cursors, incomplete exact runs, session FTS availability, extension
fingerprints, duplicate IDs, and missing paths.

Quick and full `doctor` can report `price_freshness` when usable catalog
facts identify the current catalog. An unknown or stale age makes that
check a warning with code `price_catalog_age_unknown` or
`price_catalog_stale`. A current or unverified age within the threshold can
still carry a failed-update explanation without changing the check's
`ok` status. A separate price read error can coexist with this row if the
catalog facts remain recognizable. Unknown age uses the precise reason
`price_catalog_time_missing` or `price_catalog_time_in_future`. Stale age
uses `price_catalog_stale` or `price_catalog_unconfirmed` according to its
basis, unless a visible failed attempt supplies `price_update_failed`.
The last-attempt fields also let Health show a failure alongside an
unknown-age reason.

A check's `recovery_command` holds only a command line that runs as pasted.
Doctor fills in the object it knows and quotes names for the shell. A lost
credential value gives `agentdeck credential update <provider> --credential
<name> --rotate`. Configuration drift and a missing or stale project
attribution gate give `agentdeck provider use <name> --client <client>`, with
the recorded credential and `--via`, for the first client whose recorded
selection can be written again; that needs a readable client configuration
file, the provider, a usable credential and, for `--via`, its wrapper. Where
doctor cannot name such a command, including a provider with no credential
(its endpoint and clients are not known) and a gate that cannot be inspected,
the check has no `recovery_command`: text output gives a `next:` sentence and
desktop Health shows localized guidance chosen by `code`, without a command or
a copy button. One command may clear only part of a counted check; the next
diagnosis names the rest.

`installation` is the first check, before `state`. An installed owner reports
`ok` with its channel in `reason`; a non-owner reports `warning`,
`code: not_installed` and the identity reason, with formula recovery
`agentdeck install claim` when applicable. These checks reuse existing check
fields and disclose no installation path in JSON.

On a normal installed-owner report, `managed_command_owner` checks absolute
AgentDeck-managed Hook/statusline commands against the current executable.
Mismatch produces `warning`, `managed_command_owner_mismatch`, the affected
client and its re-setup command. PATH-based commands report `path_resolved`:
doctor cannot reproduce the client's runtime PATH, so this is not proof of
which executable the client will run. Non-owner and short-circuit reports do
not run this check.

When quota reading, the Antigravity client, and its StatusLine consent are all
on, `antigravity_capture` reports whether Antigravity's settings still hold the
registration recorded for this state root. A missing or different registration
drops every capture without a reading, and is `warning`,
`antigravity_capture_inactive`, with the StatusLine re-enable command. The
check is absent while capture is off.

`claude_quota_delivery` and `antigravity_quota_delivery` are present while
quota reading is on and that client is selected, once the client's quota
delivery guard has been set up. A guard whose lock file or
binding no longer matches refuses every commit of that client's readings, and
is `warning`, `quota_delivery_unavailable`, with the manual refresh command.
Scheduled refreshes keep refusing such a guard. A refresh the person asks for,
`desktop quota-refresh --manual` or the App's explicit refresh control, removes
that client's guard files and binding once, sets the guard up again and
publishes the committed generation; a guard that is usable is left as it is,
and nothing is removed unless the cycle still holds the refresh lock on the
state root it opened. The guard is reached only when that client is refreshed
in the cycle, so Claude's is not rebuilt while Claude is not on the `official`
provider; its check and recovery command stay until Claude is back on
`official` and refreshed manually. `--legacy-manual`, `--local-only` and scheduled refreshes do not
rebuild.

The quota delivery guard's binding and the Antigravity StatusLine record name
the lock file and the state root by inode. A device number recorded with them
is not compared, because the same volume can report another one after a
restart; a different inode is refused as before.

A source identity is `<device>:<inode>`. The state root carries the device
number its volume had when the root was first prepared for writing, in the
extended attribute `user.agentdeck.source-device`; the record is never
replaced. While that volume reports another number, identities of files on it
are written with the recorded one, so stored identities and everything derived
from them stay equal to their files across a restart. A volume that then
reports the recorded number is written with the state root volume's current
one. Read-only commands use an existing record and do not create it. Files on
other volumes keep the number their volume reports. A state root copied
without the attribute records the current number again. A state root copied
with the attribute to another volume, or a source volume that reports the
recorded number while the state root's volume reports another, has its sources
read again once.

The check also covers the Antigravity StatusLine command, verified as the
structured `quota capture --client antigravity` argv of this installation.
`reason` lists the affected clients deduplicated in the fixed order
`claude,codex,antigravity`. Text `next` keeps
`<Claude / Codex / Claude and Codex> hooks point to another AgentDeck program and are ignored.`
for existing clients alone, reads
`Antigravity status-line command points to another AgentDeck installation and is ignored.`
for Antigravity alone, and for a mix reads
`<Claude / Codex / Claude and Codex> managed commands point to another AgentDeck program and are ignored.`
followed by the Antigravity sentence and
`For Antigravity, use agentdeck desktop quota-statusline enable --client antigravity --format json.`
JSON `recovery_command` and text `recovery:` give only the first command:
`agentdeck usage hook setup --client all` for both Hooks, the single client's
Hook setup for one, `agentdeck desktop quota-statusline enable --format json`
for a Claude StatusLine, and otherwise the Antigravity command. Desktop Health
accepts the reasons `antigravity`, `claude,antigravity`, `codex,antigravity`,
and `claude,codex,antigravity`. These command examples use the default state
directory. With an explicit `--state-dir`, doctor puts the same resolved
absolute directory in copyable recovery and diagnostic commands. It gives
manual guidance for installation ownership, for repair that would rebind a
managed client route, and when it cannot quote the directory safely. The
project-attribution gate and provider-configuration drift checks also give
manual switching guidance with an explicit directory. A provider switch
changes the client configuration under the current HOME. Confirm that this
is the intended client, then pass the same `--state-dir` when switching.
Passing `--state-dir` does not authorize writes to a protected client
configuration. When doctor withholds a command, the explanation appears in
text output. JSON retains the diagnostic code and any existing `prereq_…`
value in `manual_prerequisite`.
Antigravity adds no check name of its own; its
source coverage appears through the existing usage, session, and extension
diagnostics, and doctor never probes quota or takes over client configuration.

If real-state access is refused, quick/full doctor never inspects the refused
directory or hands it to later diagnostics. It emits only `installation` and
`state` (`error`, `state_ownership_refused`, refusal reason), in a successful
envelope with `partial: true`, `warnings: ["checks_skipped"]`, exit `0`.
Text ends with `checks_skipped: the requested state directory was refused; no
other diagnostics ran`. Missing isolated state retains the existing
`state_missing`/readable-core-required partial-report behavior.

Doctor must remain usable before an upgrade migration has run. It reads the
stored schema version before domain queries, reports `schema_outdated` with the
stored version in `count` and the supported version in optional
`supported_count`, and runs only checks whose tables and columns
exist at that version. A table introduced by a later schema, including
`usage_tool_calls` in schema v13, is reported as not yet applicable rather than
queried. Doctor never migrates, creates, chmods, or otherwise repairs state; its
schema warning gives an explicit current-version state command as the recovery
path. A schema newer than the binary reports a `database` check with code
`schema_ahead`, the stored and supported versions, and upgrade recovery prose.
It has no `recovery_command`. Existing `unknown_schema` paths remain reserved
for missing or malformed schema metadata, not a future version. Raw SQL errors
caused only by a known older schema must never escape from quick or full doctor
output.

Missing-state and failed-open short circuits mark the envelope `partial: true`
and add `checks_skipped` to envelope warnings. Text output names the skipped
checks; schema-ahead text also names the upgrade recovery. A successfully
rendered doctor report still exits `0`, even when its findings are unhealthy;
this is distinct from an ordinary command's schema-ahead error envelope.

Quick and full mode share the schema-state matrix. For a binary supporting
schema 35, schema 12 reports a `schema_outdated` schema check with `count: 12`,
`supported_count: 35` and recovery command `agentdeck state migrate`. A complete
supported schema reports an `ok` schema check with `count: 35`; its optional
`supported_count` is omitted. A database claiming the supported version but
missing `usage_tool_calls` reports `schema_incompatible`. A future schema, for
example 99, reports a `database` check with code `schema_ahead`, `count: 99`,
`supported_count: 35`, and no recovery command, in a partial report. These
numbers describe stored/binary support, not product release versions. Text and
JSON never expose raw SQL, SQLite query text, or driver errors. A successful
explicit migration has normal text output and JSON `migrated: true`, and
upgrades both the stored version and required tables.

A refused Hook delivery can leave `<state>/hook-refusals.json`. This one bounded
object has exactly `schema_version` (1), `code` (`schema_ahead`), `stored`,
`supported`, `first_at`, `last_at`, and `count`. It contains no session ID, path
or client payload, is written at mode 0600 by replacing a temporary sibling,
and is excluded from portable backups. The owner ignores absent, unreadable,
malformed or incompatible records and limits reads to 2 KiB. Writes are
best-effort without a state lock; concurrent replacement can lose increments,
so the count and recorded span are diagnostic rather than an exact ledger.

Before opening the database, doctor reads this diagnostic after its lock check.
Only while the recorded `stored` exceeds this binary's supported version, it
emits `hook_deliveries` as a warning with code `hook_deliveries_dropped` and
`count`; it contributes normally to health problem counts and has no recovery
command. Any successful read-write core open, whether from a Hook or another
command, attempts to clear the file only after final open/lock-release success.
Failed opens retain it, and deletion failure does not fail an otherwise usable
open. Read-only callers never clear, chmod or repair it. Upgrading a binary so
that it supports the recorded version suppresses the warning without deleting
the record: successful-open clearing and version-based presentation suppression
are different events, not two deletion triggers.

### LaunchServices registration diagnosis

On the normal completed doctor path, quick and full mode append one
`launchservices` check with resource `launchservices_registration`. Existing
state/database/extension early returns, partial envelopes, `checks_skipped`,
check order and exit semantics remain unchanged. Diagnostic warnings still use
the existing success envelope and exit `0`; no new command or flag is added.

The diagnostic distinguishes the installed host application from its Widget
extension. Host enumeration uses public NSWorkspace application URLs with a
readable Finder positive control. Widget enumeration uses targeted PlugInKit
matches for `com.kitdine.agentdeck.widget`; the host API is never an extension
absence test. Canonical bundles are `/Applications/AgentDeck.app` and its nested
`Contents/PlugIns/AgentDeckWidget.appex`. This is the
`returned_host_urls_and_targeted_widget_matches` scope, not an exhaustive
LaunchServices database scan or proof of which bundle the OS selected.

| Code and reason | Check status | Meaning |
| --- | --- | --- |
| `launchservices_consistent` | `ok` | Both sources are complete, nonempty, include readable canonical bundles and contain only matching live copies. Consistency is limited to the returned-source scope. |
| `launchservices_conflict` | `warning` | A completely read source includes a live copy whose version or build differs from that source's canonical bundle. An incomplete read of the other source does not hide it. This is a possible registration conflict, not Widget failure causality. |
| `launchservices_stale` | `warning` | Complete evidence includes a returned path that is missing, without a differing live build. This is observed stale evidence, not an exhaustive inventory. |
| `launchservices_unknown` | `ok` | A required source, control or metadata read is incomplete or inconclusive, including a timeout, and no completely read source shows a conflict. This is not a problem and proves nothing. Positive observations remain visible. |
| `launchservices_not_applicable` | `ok` | Unsupported platform or genuinely absent canonical host; this makes no OS-health claim. |

A conflict in a completely read source is reported even when the other
source is incomplete. Otherwise unknown takes precedence over conflict, then
stale, then consistent. Empty
Widget results, a missing canonical Widget, timeout, cancellation, failed
control, unsupported enumeration, unrecognized output, denied reads, malformed
metadata and reached limits cannot establish consistency. Only genuine
host-not-exist permits `gui_host_absent`; denied or invalid host metadata remains
unknown. Non-Darwin reports `unsupported_platform` without native probing.
Compare both nonempty version and build strings against each source's canonical
bundle with its expected identifier. Normalize absolute paths and resolve live
symlinks, deduplicate identities and sort entries lexically in every state,
including non-applicability. Aliases or multiple same-build copies alone are not
version conflicts. Missing returned paths remain stale observations.

Optional local doctor JSON `registration_details` contains `applicable`,
optional `applicability_reason`, `scope`, `complete`, `host` and `widget`.
Each source has `source`, `complete`, optional `reason` and `entries` (an array,
including when empty). Source names are `host_application_urls` and
`widget_pluginkit`. Entries contain `path`, `canonical`, `state` and optional
`version`/`build`; states are `canonical`, `matching_build`, `different_build`,
`missing`, `unreadable_metadata` and `invalid_metadata`. Stable source reasons
are `timeout`, `cancelled`, `control_failed`, `enumeration_failed`,
`unknown_format`, `output_limit`, `entry_limit`, `empty_result`,
`unreadable_metadata`, `invalid_metadata` and `canonical_missing`. The first
source failure is retained. Raw probe stdout/stderr and OS error prose do not
reach output; none of these fields are persisted.

Quick/full acquisition shares a total monotonic budget of 500 ms / 1.5 s,
including applicability, child startup, metadata, cancellation, wait and reap;
children do not receive independent fresh budgets. All potentially blocking
native path/metadata operations run in owned terminable children, with time
reserved inside the budget for cancellation and wait. Reaching 64 unique entries
per source is incomplete. Combined stdout/stderr and metadata each have a
256 KiB cap per source, totaling at most 512 KiB including detection bytes.
Unknown formats, overflow and expiry yield unknown evidence. Every started
child is waited and owned work is joined. OS scheduling is not a hard real-time
guarantee; observed overshoot is a failed timing observation, never excluded
from the budget. Existing complete-refresh performance targets remain unchanged.

Text presents scope/completeness, source reasons, quoted entries, manual next
steps and the diagnostic limitation. Paths/version/build use escaped data;
terminal controls cannot become commands. One warning check contributes one
warning regardless of entry count. Conflict/stale advice requires confirming
which copy is obsolete, protecting the canonical app and Widget and quitting
obsolete copies normally before manually unregistering or removing only the
verified obsolete registration by its exact path. Unknown advice asks the user
to inspect the canonical bundles and incomplete source and rerun
`agentdeck doctor --full`. If the initial check used an explicit `--state-dir`,
the command includes the same resolved absolute directory. If the directory
cannot be safely quoted, the text asks the user to pass the same `--state-dir`
when running the full check. No generated unregister command, wildcard,
reset, daemon restart, database rebuild or elevation is supplied. A later diagnosis
confirms observed registrations only; the Widget must be checked separately.

The desktop wire-v1 health DTO retains its existing safe fields and counts and
recognizes the new resource and five reasons. It excludes registration paths,
versions/builds, source details and raw output. This check sets no recovery,
count or action metadata and enables no copyable action. Consistent and
not-applicable and unknown preserve `ok`; conflict and stale preserve warnings,
shown as described in Health notices. Future unknown tokens only disable actions.
No GUI layout or automatic recovery is introduced. Diagnosis does not certify
WidgetTimeline operation, collision causality or actual system recovery.

### Health recovery and extension inventory

The Health row **Price catalog age** uses the price-age reason and
last-update fields. A recognized price-age reason with resource
`price_catalog`, action `update_prices` and the exact recovery command
`agentdeck price update` enables **Copy update command**. Copying puts the
command on the clipboard. After a successful update, a subsequent health
snapshot can reflect the new confirmation. An existing publication can
still show its previous values if readable replacement facts or a
successful refresh are unavailable.

A lock refusal retains `error.code: state_busy` and exit `1`. Text names
`resource: state` or `resource: scan` when known, gives a wait-and-retry
step, and labels `agentdeck doctor` as `diagnose:`. JSON error details carry
`resource`, `reason`, `action_kind`, and `recovery_command`; a live owner
uses `lock_live` / `retry` with no recovery command. An unclassified caller
uses `resource: unknown`. Neither output exposes lock tokens or suggests
deleting a live or uncertain lock.
If a detached scan worker cannot expose its socket because `scan.lock` remains
held, the foreground scan reports that lock's classified `state_busy` details
instead of an unclassified worker-startup timeout. This fallback inspects the
lock read-only after the socket wait; it does not acquire or remove it.

A new lock is published atomically from the same directory only after its
owner record is complete. An interruption before publication leaves no new
lock at the final name. Empty or incomplete locks left by older writers or
power loss stay in place until an operator confirms no owner remains and
performs manual recovery.

`agentdeck doctor` reports `state_lock` and `scan_lock` independently and
in that order. `lock_live` is a retry warning; `lock_legacy` is a warning
with manual prerequisite `prereq_legacy_lock_removal` only after ownership
confirmation; `lock_owner_unknown` has no action command. A modern
`lock_reclaimable` observation is informational `ok` because normal
acquisition reclaims it. Age alone never authorizes removal. A definite
future-schema probe takes `schema_ahead` precedence over concurrent
`state_busy`; an inconclusive probe preserves the lock error. Doctor is
read-only even while both locks exist.

`agentdeck extension doctor` also uses read-only state access. It does not
acquire `state.lock`, migrate the database, or synchronize inventory. Its
JSON retains `missing_paths` for compatibility and adds
`discovery_status`, `stale_inventory`, `native_unavailable`,
`fingerprint_sync_incomplete`, `reason`, `action_kind`,
`recovery_command`, and `manual_prerequisite`. When live discovery fails,
discovery-dependent collections are null rather than empty, and no stored ID
is called stale. Missing state reports `extension_state_missing`; unreadable
inventory exits `1` with `extension_inventory_unreadable` and a manual
prerequisite, without a scan command.
Its text output explains the prerequisite in bounded English prose; JSON keeps
the stable `prereq_extension_inventory_unreadable` key. An extension row whose
native fingerprint is unavailable cannot be adopted until its source is
restored and a subsequent scan records a fingerprint.

The aggregate `extensions` row presents the highest-priority reason while
extension doctor retains the per-condition collections. A persisted identity
absent from successful live discovery yields `extension_stale_inventory`,
`action_kind: synchronize_inventory`, and
`recovery_command: agentdeck extension scan`. That command updates only
AgentDeck's derived extension inventory and scan fingerprint, never Codex or
Claude configuration, plugin manifests, or installed extensions. Duplicate
IDs, managed drift, management anomalies, and native unavailability have
cause-specific prerequisites. Discovery failure withholds the scan
recommendation. A read-only command is labeled `diagnose:`, never repair.

`agentdeck extension scan` replaces the inventory only after successful
discovery. A following doctor or desktop refresh confirms recovery. If its
fingerprint update fails after inventory commit, exit `1` carries
`extension_sync_incomplete`, reason
`extension_fingerprint_update_failed`, action `diagnose`, null recovery
command, and `inventory_committed: true`. Text labels
`agentdeck extension doctor` as diagnosis and never claims rollback. A
later successful scan clears the incomplete-sync marker.

Desktop wire version 1 adds `resource`, `reason`, `action_kind`,
`diagnostic_command`, and `manual_prerequisite` to health checks while
retaining recovery and count fields. Missing additive fields decode safely;
an unknown resource, reason or action only makes the action unavailable, and the
producer's status and counts stand. `desktop/fixtures/v1/health-vocabulary.json`,
exported from Go, holds every value the checks emit. The menu bar
only copies classified commands or localized safety prose. A notice clears
only after a later accepted snapshot proves the condition cleared.

`--full` additionally performs full SQLite integrity checks and traverses all
indexed sources. Its `unpriced_models` warning counts distinct models the
catalog has no price for. Usage whose client recorded no model name is not
such a model: `--full` reports it apart as the informational check
`model_not_recorded` with the event count, status `ok` and no recovery
command. Antigravity responses before mid-November 2026 carry no model name
in the transcript. Responses whose conversation database cannot supply a
name remain here. Neither mode accesses the network, prints credentials, or
prints session text.
Credential readiness checks enumerate every applicable named credential and
client binding rather than stopping after the first credential.
Quick diagnostics check credential-key existence, exact `0600` permissions,
derived key ID, supported algorithm/key versions, nonce shape, and secret-row
ownership without decrypting values. `doctor --full` additionally authenticates
every credential ciphertext without printing plaintext. Missing key material,
machine mismatch, unsupported format, and AEAD authentication failure report
`credential_key_missing`, `credential_key_machine_mismatch`,
`credential_key_version_unsupported`, or `credential_ciphertext_invalid` and
never trigger automatic key replacement.
Pending `provider.use` checks distinguish external-write transition failure,
selection completion failure, and a prepared journal whose client file
fingerprint proves that the external write already occurred.

There is no generic `doctor --fix` in phase one. An older compatible core
schema reports `schema_outdated` and directs users to explicit `state migrate`;
a current-version database with a missing required table reports
`schema_incompatible` without an invented recovery command. Recovery uses explicit
commands such as `provider recover`, `usage rebuild`, `session rebuild`, or
`extension release`.

## Security and Privacy

- Open Codex and Claude session sources read-only.
- Use parameterized SQL and structured TOML/JSON parsing.
- Validate source identities and configuration fingerprints before mutation.
- Persist credential values only as authenticated ciphertext in SQLite or
  inside the passphrase-encrypted portable backup stream; never persist
  plaintext.
- Keep the machine-bound credential seed private at mode `0600`, never include
  it in portable backups, and never regenerate it while ciphertext exists.
- Never place prompts or responses in the usage database.
- Keep indexed visible conversation text isolated in `sessions.sqlite3`.
- Redact credentials from rollback backups and diagnostics.
- Do not expose network ports or change host networking.
- Permit network access only for an explicit price update or the Sparkle 2
  desktop updates defined for official release builds (requiring user consent
  via Sparkle's second-launch prompt, the automatic-check toggle in Settings, or
  an explicit manual "Check for Updates…" action; requesting only the
  repository's release `appcast.xml` and referenced final ZIP, with system
  profiling disabled, no AgentDeck state sent, and automatic
  download-and-install off by default; or, in isolated acceptance-only builds,
  the acceptance script's loopback feed and test archive).
- Use synthetic logs, temporary homes, and fake credentials in tests.

## Performance and Platform Constraints

The first implementation begins with a pure-Go SQLite spike. The selected
driver must support FTS5, online backup, WAL, transactional migrations, and
macOS arm64/amd64 builds. A stripped arm64 binary has a target ceiling of 25
MiB. Failure to meet a mandatory capability causes a driver change before
business implementation expands.

With no process running, AgentDeck has zero idle resource use. Watch avoids
database writes when inputs are unchanged. Core packages avoid macOS-only types;
stable machine identity and process/config paths are platform adapters.

## Legacy Transition

The Python and Bash implementation served as a behavioral reference and fixture
source during Go development. After equivalent Go commands passed their tests
and independent review, the superseded repository-local entrypoints and legacy
fixtures were removed. Their historical specifications and plans remain as the
durable record. AgentDeck does not provide compatibility aliases.

Development and cleanup must not delete, overwrite, or reinstall existing
scripts under the user's `~/.local/bin/`. AgentDeck does not automatically
import the legacy `providers.json`, usage database, or real client settings.

## Acceptance Criteria

1. One `agentdeck` binary exposes every phase-one command and stable JSON.
2. macOS arm64 and amd64 builds pass with FTS5 and SQLite online backup.
3. Provider switching preserves unrelated native settings and recovers from an
   interrupted external write.
4. Credential plaintext never appears in databases, output, rollback backups,
   logs, or process arguments; SQLite stores only machine-bound authenticated
   ciphertext.
5. Usage import is incremental and idempotent across append, rewrite,
   truncate, replacement, and archive move, except for the
   [Codex log truncation case](#source-identity-formats-and-retention)
   when a scan falls between truncation and append.
6. Multipliers change only final money, never tokens or catalog base cost.
7. Claude five-minute and one-hour cache writes are independently priced.
8. Wrapper resume creates a new exact run; unwrapped fallback remains visibly
   estimated; unattributable history uses multiplier `1`.
9. Price catalog versions are filtered, validated, hashed, retained,
   and shown with their source provenance.
10. Unknown models and missing components retain tokens and remain unpriced.
11. Session search indexes only approved visible conversation fields and can be
    excluded, rebuilt, or purged without touching source logs.
12. Extension adapters preserve native formats and mutate only explicitly
    adopted entries with supported capabilities.
13. Encrypted backup round-trips core state and credentials into an empty state
    root; sessions are included only on request.
14. Unknown schemas, failed migrations, interrupted transactions, permission
    failures, and concurrent writers preserve the last usable state.
15. Tests and command output contain no real credentials, prompts, tool data,
    hidden reasoning, or attachments.
16. No daemon, GUI, provider usage API, extension installation, or custom model
    price enters phase one.
17. Text and JSON version commands report one build identity, and injected
    release metadata is also recorded in newly created backup manifests.
18. User-local install refuses implicit replacement; uninstall removes only an
    unchanged binary proven by its ownership manifest and preserves all user
    state.
19. Release verification covers development defaults, injected metadata,
    isolated install, forced upgrade, tamper refusal, and cleanup without
    writing to the real user home.
20. Provider creation and credential rotation accept no-echo terminal input and
    one-line non-interactive stdin without exposing credential values.
21. Source installation detects or explicitly selects fish, zsh, or bash,
    installs its generated completion, and activates it through one managed rc
    block without changing unrelated shell configuration.
22. Version 2 uninstall validates the binary, completion, and managed block
    before removing any artifact, while version 1 manifests remain compatible.
23. Usability tests run against temporary homes, synthetic machine identities,
    isolated encrypted credential stores, and real shell processes without
    modifying real user key files or rc files.
24. Make builds report tag-derived version, full commit, branch, actual UTC
    build time, and Go runtime; forced upgrades validate and display both binary
    identities and hashes before replacement.
25. Provider add creates a missing provider or adds a missing named credential
    to an existing provider, while an identical existing credential is a
    no-prompt successful no-op.
26. Credential endpoint, multiplier, and client bindings are credential-owned;
    completed selections snapshot the selected credential's values.
27. Credential references always use `<provider>-<credential>-ref`, never a
    caller-supplied storage name or client component.
28. Codex-bound endpoint input accepts either the base or a final `/v1`, stores
    one canonical base, and writes exactly one `/v1` to Codex configuration.
29. Endpoint validation rejects userinfo, query strings, and fragments before
    provider or credential persistence.
30. Provider definition JSON exposes aggregate clients and credential count;
    credential detail appears only in credential resources and the plural
    provider-status collection.
31. Portable backup includes only credentials owned by current credential rows;
    providers with zero credentials and retained orphan secrets add nothing.
32. Schema v8 transactionally canonicalizes logical references, endpoints, and
    multiplier precision before enforcing logical-reference uniqueness.
33. Collection-shaped text results outside the usage report family use the
    shared `+`, `-`, and `|` ASCII grid with per-row separators and
    terminal-display-width alignment. Usage reports use their dedicated
    responsive primitives; prose empty states, labeled details, JSON, and
    NDJSON remain unchanged.
34. Text provider status reports credential shorthand in independent `CODEX
    ACTIVE` and `CLAUDE ACTIVE` columns, using `-` for inactive or built-in
    official credentials, while JSON retains the `active` collection.
35. Schema v9 stores one AES-256-GCM ciphertext row per credential and commits
    metadata, rotation, and deletion atomically without external-secret
    compensation.
36. The lazily created `0600` credential key combines a random 256-bit seed with
    stable machine identity through HKDF-SHA256 and is excluded from portable
    backups.
37. Missing, mismatched, permissive, unknown-version, or authentication-failing
    key material fails closed without overwriting ciphertext or exposing secret
    material.
38. Portable restore generates a target-machine key and re-encrypts credentials;
    install and upgrade paths never reset state automatically.
39. Historical pricing fills only absent compatible model/components from the
    current catalog and never replaces a component available at event time.
40. Provider current/status expose credential shorthand and selection time
    without reading or decrypting credential values.
41. Price status/history/list/update/override have dedicated text tables; JSON
    and verbose text retain complete provenance.
42. Usage summary local-calendar shortcuts preserve the all-history default.
43. Usage stats uses the event-time index, one event range scan, and one
    aggregation pass to produce the stable balanced report and JSON contract.
44. Codex usage admits verified local responses under their execution
    threads, reconciles native and legacy representations, and counts verified
    requester-only Guardian responses once.
45. Schema v11 parser-version invalidation automatically rebuilds legacy usage
    sources while preserving source-atomic rollback and exact byte-range run
    attribution.
46. Schema v12 persists Codex cumulative snapshots per source/session; parser
    rebuilds and mutations restart the baseline, while append scans and process
    restarts continue component-wise deltas without archive-copy duplication.
47. Usage stats preserves token components and nullable cost completeness,
    reports model/session cache-hit semantics, and deterministically lists
    unpriced models and missing components without excluding them from non-cost
    analytics.
48. Schema v13/parser v3 stores only allowlisted source-owned tool metadata,
    deduplicates archives by stable logical call identity, and follows the same
    stable-key ownership transfer and missing-source retention as usage events.
49. Text lists all models and at most ten cache sessions while JSON returns all;
    model and session activity detail exposes no arguments, results, command
    text, environment, or reasoning.
50. Project attribution is emitted only for a current completed `--via`
    selection whose endpoint still matches a wrapper declared `headroom`.
    Outside `agentdeck run`, attribution requires a user-installed shell helper
    or user-written settings; GUI app launches are not attributed by AgentDeck.

51. `shell env` is the supported fail-open resolver, while hidden `shell-init`
    remains callable and byte-compatible for released startup-file consumers.
52. Shell setup, status, and remove share one in-use-shell, idempotence,
    ownership, conflict, and multi-target lifecycle contract; package
    installation and uninstallation do not run it.
53. Interactive text `provider use --via` may configure startup files only
    under the documented opt-in conditions and never rolls back a completed
    provider switch when shell setup fails.
54. The project-attribution marker is a `0600` machine-local negative gate,
    not eligibility truth, and is excluded from portable backups.
55. A release position change is MINOR when it adds, removes, or renames a
    command, subcommand, or flag; migrates the
    `agentdeck.sqlite3` or `sessions.sqlite3` schema; changes stdout text,
    JSON, NDJSON, or exit-code semantics; changes a user-visible number for
    unchanged input; adds, removes, or renames a stable typed error code;
    ships persisted data an earlier release cannot read; or
    rewrites rather than clarifies a promised behavior in this document.
    PATCH covers everything else, including reworded error-message text that
    keeps its typed code and exit code, and must remain safe to downgrade
    from: schema, persisted formats, and the stdout contract stay
    byte-compatible. This document's own `version:` is independent of the
    release version; either may advance without the other.

**Credential key compatibility.** The key-file format remains version 1. Sealed
credential rows support versions 1 and 2: version 1 compares its legacy
`hex(sha256(key)[:16])` ID, while version 2 derives its persisted 16-byte ID
from bytes 32..48 of the unchanged HKDF stream whose bytes 0..32 remain the
AES key. New seals and ordinary rewrites use version 2; existing version-1
ciphertext remains readable and is never rewritten automatically. Unsupported
sealed versions fail closed as `credential_key_version_unsupported`, and a
version-2 row is unreadable by `v0.2.x` until rewritten by a compatible build.

### v0.7.0 upgrade compatibility

The selected v0.7.0 behavior combines bounded scan/serving snapshots, recovered
Codex work signals, auxiliary-session classification, version-tolerant OTel
admission, and installed-state ownership. Pricing redesign and OpenCode product
support are outside this release. Existing command and desktop wire versions
remain unchanged; additive fields and ownership refusals follow their contracts
above. Accepted native and distribution limitations remain in the owning records.

During normal telemetry settlement, previously unsupported `capture_only`
observations newly admitted by the current producer rules are reconsidered in
batches of at most 2,000. Observations with a conversation enter ordinary pending
ownership settlement; missing-conversation observations remain capture-only.
Schema 35 clears cached session-origin classifications and invalidates their
derived projections. Before the next normal scan reclassifies them, existing
sessions can report `unknown`; saved preferences and overrides are preserved.
Observation keys, counts and timestamps are retained. Re-admission does not
bypass JSONL ownership or count both sources for the same conversation.

Upgrading from a pre-receipt installation requires the chosen installation
channel to register ownership before normal access to installed state. The Cask
postflight performs registration; an unregistered non-owner otherwise follows
the isolated development-root and client-write refusal rules. Preserve the
same-path Cask/local-App replacement limitations described above. Downgrading a
binary does not downgrade a migrated database: use a compatible binary or a
verified pre-upgrade recovery backup, never delete user state to clear refusal.

## Changelog

Every entry is a change to the contract this document defines, not a record of
implementation work. Add a row and raise the version whenever behavior promised
here changes; do not create a dated copy of this file.

| Version | Date | Contract change |
| --- | --- | --- |
| 60 | 2026-12-31 | Defines the App-only bootstrap terminal publication outcome, receipt replay, refresh confirmation, and the first-read retry surface for a completed round with an unknown publication and no valid display data. |
| 59 | 2026-12-30 | Splits the full race suite for manual release preflight into six arm64 macOS shards, with at most three running concurrently. |
| 58 | 2026-12-29 | Holds unexplained cumulative usage for review when one scan detects both Codex log truncation and an append. If another program truncates the live log and a scan precedes the next append, an unchanged Codex counter can cause a silent overcount that later scans and rebuilds do not correct. |
| 57 | 2026-12-29 | Admits `usage hook event` by the marks of its caller: events with a Cursor mark are ignored for both clients, and a Claude event requires `CLAUDECODE=1`. An ignored event exits `0` without output, state access, or a refusal record, and establishes no Hook boundary, so attribution uses its existing fallbacks. The installed Hook command is unchanged. |
| 56 | 2026-12-25 | Counts independently verified Claude compact calls once per session and request, preserves previously counted usage through source removal and compact record rewrites, and defines the first-scan history replay and existing JSON counts. The Claude request index migration preserves prior usage and requires a binary that supports the upgraded database. |
| 55 | 2026-12-24 | Reconciles versioned-client-adapters (core schema 42): usage sources record client, kind and recognized format; formats carry their own revisions per domain; structurally unrecognized sources report `source_format_unrecognized` without losing counted facts; counted usage is never withdrawn and rewritten-away records are detached; attribution is scoped by client; per-observation JSONL/OTel replacement supersedes whole-thread retraction: per-observation settlement distinguishes independent admission, equivalent replacement, terminal suppression, and unresolved overlap, and a thread keeps its OTel marker while other OTel contributions remain; `usage rebuild` reports unrecognized sources with both the rebuild failure and the source warning; the schema 42 upgrade backfills source client from database evidence without rereading sources. |
| 54 | 2026-12-20 | Adopts Sparkle 2 standard behavior for in-app stable updates in official release builds of the desktop app: replaces the no-update-discovery rule with consent-gated appcast/ZIP update requests, no system profiling or AgentDeck state transmission, default-off automatic download-and-install, no updater in Debug/local/test builds, no CLI `update` command, no automatic cross-schema backup or data-downgrade guarantee, tag-derived `CFBundleVersion`, per-stable-release `appcast.xml` with EdDSA ZIP signing and highest-stable-only `latest`, Cask `auto_updates true`, and distinct Homebrew `postflight` versus in-app Sparkle replacement/receipt semantics. |
| 53 | 2026-12-17 | Records the observed WidgetKit behavior and the limits of the in-place upgrade check. |
| 52 | 2026-12-16 | Clarifies Codex replay, interval deduplication and downgrade limits, repeated home paths, atomic lock publication, Claude quota progress, literal session backup paths and Linux build scope. |
| 51 | 2026-12-15 | Documents model identity evidence and how it appears in invocation details, usage reports, the menu bar and Trust Widgets. Defines catalog-age confirmation, update attempts, health and publication behavior. |
| 50 | 2026-12-15 | Adds core schema 41 and the independent session proof column, allows a verified clean Antigravity rewrite to protect a later torn append across the two indexes, preserves local checkpoints through migration and portable backup, and documents proof refusal, read accounting, state-path stability, downgrade, directional serving recovery, and the menu bar's current-round skipped-record count. |
| 49 | 2026-12-11 | Defines six macOS Widget kinds and 17 kind/size combinations: four Quota sizes with a three-client Extra Large, and an independent Extra Large Client comparison. Preserves readable quota windows and legacy settings, defines the missing-second-client Large fallback, and distinguishes zero, missing data, partial amounts and pricing coverage in a single v1 publication. Records the typography, progress tracks, age and per-kind reload rules; real WidgetKit host acceptance remains at RC. |
| 48 | 2026-12-10 | Counts Codex rollout responses by verified execution, reconciles native and legacy representations and Guardian requester subtotals, and publishes typed session trees with additive CLI JSON and explicit coverage. Scope follows the verified root for linked Codex nodes. Usage statistics, desktop project and recent selections, and the Widget summary use verified root counts where specified. |
| 47 | 2026-12-09 | Admits T3 ACP Antigravity instance roots (`.t3/userdata/providers/antigravity/<instance>/antigravity-acp`) as usage and session sources under bounded enumeration (256 entries, 64 roots), the transcript/summary/completion allowlist, root-family `app_data_dir` and failure isolation, complete-enumeration deletion invariants, fixed container-level and irreversible instance-level root record keys that keep instance directory names out of derived storage and outputs, and bounded `watch` retries for stable root-level problems. ACP calls use the same `official` / `personal_subscription` pricing without reading T3 auth config; ACP FSEvents request source refreshes only and never direct local quota re-checks; extension inventory, quota probing, StatusLine, executable discovery, and portable backups remain unchanged. The `usage scan` and `usage rebuild` counts `replaced`, `removed`, `unsupported`, and `native_conflicts` are defined as the scan already counts them, including that a source with an Antigravity conflict keeps the call stored first, writes no usage checkpoint, and is read again on every scan; `unsupported` is no longer described as the sum of the usage categories. |
| 46 | 2026-12-08 | Antigravity's official usage read is admitted by response structure instead of a per-version shape registry: `agy --version` only decides whether the `usage` subcommand exists, a signed-out client recovers on a manual read that returns a usable window, the four known buckets carry names and spans, and an epoch reset is unreported. `plan_tier` is stored from StatusLine and may hold single spaces for Antigravity sources. A LaunchServices conflict in a completely read source is reported even when the other source is incomplete. `doctor --full` reports usage without a model name as the informational `model_not_recorded` instead of an unpriced model, and two user-specified aliases price Antigravity agent names. The Cask uninstall script no longer unregisters the Widget during a Homebrew upgrade, reinstall or install of an installed Cask. An Antigravity usage reading keeps the account proven for its generation instead of losing attribution after every read; this replaces the rule that a reading without a comparable account never borrows one. |
| 45 | 2026-12-07 | A locked core open of a WAL-mode store reads the stored version through a hard link and a copy of the log in a lock-free child process instead of copying the main file, and log growth alone no longer fails it. The Antigravity StatusLine fingerprint compares content, not bytes. Antigravity usage is attributed to the built-in `official` provider on the `personal_subscription` channel unless a call proves an API key, replacing the unattributed route and the `unknown` channel. Antigravity records take visible text from `content` when `text` is absent, and a torn line whose step the full log still holds is recovered. Within one Antigravity extension layer a directory and its configuration entry, and entries with the same content, are one item. The quota delivery binding and the Antigravity StatusLine record identify their file and state root by inode alone, because a volume's device number can differ after a restart. `doctor` adds `antigravity_capture`, `claude_quota_delivery` and `antigravity_quota_delivery`. Source identities use the device number recorded on the state root, so a restart that changes the volume's number no longer makes every source look replaced. |
| 44 | 2026-12-06 | An Antigravity log line that is complete but not valid JSON is skipped, typically a record written without its head; whatever it carried is not counted, the surrounding records are kept, and `usage scan` counts it as `malformed`. A full read of a log with such a line and no recognized record stays unreadable, as does a log file with such a line that no longer begins with the content published from that same file, and a log with a line over the per-record bound. Previously one such line made the whole log unreadable on every scan. |
| 43 | 2026-12-04 | Reconciles antigravity-support (core schema 40): `antigravity` joins usage, pricing, sessions and origin classification, extensions, diagnostics, backup, quota, desktop wire v1, and the Widget, while provider, credential, run, shell, and attribution Hooks stay Codex and Claude. Adds the three admitted native roots and summary/log rules, step-keyed deduplication, tier-stripping price lookup and per-call billing evidence, `antigravity-brain-update-v1`, the Antigravity extension layers, per-client StatusLine consent, capture, and `managed_command_owner` recovery, the native route gate, version and profile admission for the explicit manual read and the shared periodic planned `agy usage --json` read, local-only legacy paths, persistent waiting measurements and their valuation states, schema 40 columns and `quota_antigravity_samples`, portable quota cleanup, twelve client-by-period scopes, nullable quota percentages, and the Large quota Widget's second client. The shipped profile registry is empty until G1, so shipped builds run no `agy` command. |
| 42 | 2026-12-01 | Adds the session measurement and valuation contract delivered by subscription-quota-conversion (core schema 38), which the CLI manual already described and this document had omitted. No behavior change. |
| 41 | 2026-11-30 | Menu-bar panel for v0.8.0: three amount forms, one hover explanation, the content of the five pages, reset credits beside the panel, a session detail that replaces only the recent list, a notice strip limited to what needs the user, and the presentation of older helpers. |
| 40 | 2026-11-30 | Sets models.dev as the current catalog, with LiteLLM fallback, dated rules, and explicit component overrides. Price imports atomically activate the selected immutable snapshot. Price estimates use per-request context and confirmed route multipliers. Missing cache-write TTL uses five-minute pricing. `pricing.cost` and the affected model names carry the completeness contract to CLI and desktop wire v1. Parser 10 enriches Codex facts as sources change. Core schema is 39. |
| 39 | 2026-11-30 | Classifies claude-mem observer, local-command-only Claude and Codex guardian-review sessions as Auxiliary through built-in rules without configuration; claude-mem mapping becomes a neutral optional source. Adds content-free session record facts with bounded completion of earlier index rows, keeps session starts from untimed records, bounds telemetry status and stored records without usage, and keeps running scans and other registered builds out of the notice strip. `launchservices_unknown` becomes an `ok` check, and the health notice counts the rows Health shows as not passed. Sessions are grouped into projects by one function that joins worktrees and repository subdirectories to their repository, and no session is left without a project; `session list`, `session show`, and the desktop scope view add local titles, `project_label`, `projects[]`, and `projects_more`. Portable backups drop titles. Period aggregates use only the portion of each selected session inside the calendar window, and individual spans remain complete. |
| 38 | 2026-11-29 | Reconciles claude-local-quota (core schema 39): Claude quota reads the non-credential account and quota cache fields of the local `.claude.json` first and schedules background `claude -p /usage` by cache age and recent resets; per-window sources and observation times, `claude_local_cache` and `claude_local_config` source values, `seven_day_model:<slug>` window keys; Claude `attribution_confirmed` and three-valued `identity.quota_association`; `agentdeck quota` merges the local cache in memory without probing or writing and prints no reset-allowance line when neither count is readable; explicit Claude samples may take local endpoints and write the ordinary cache only for the baseline account, with the earlier rules when no local account object is read; unified Codex and Claude quota card and Widget layout, and one window percentage format in the menu bar, the Widget and `agentdeck quota` text. Credentials, the OAuth usage API and account endpoints stay out of scope. |
| 37 | 2026-11-16 | Reconciles the v0.7.0 five-member contract, including scan/serving snapshots and version-tolerant OTel behavior whose earlier document revisions had no changelog rows. Clarifies core schema 35 versus the separate session index, automatic writable-open migration, Codex-only parser-8 replay, bounded OTel re-admission and pre-receipt installation registration. Pricing redesign and OpenCode support remain excluded; historical rows and accepted limits are preserved. Publication is a separate release boundary. |
| 36 | 2026-11-16 | Reconciles installed-state-ownership: single path/channel receipt, isolated non-owner state and client-write guard, lock-bound access/handoff, formula claim/renewal, local installer conditional cleanup, Homebrew-owned Cask lifecycle and bounded same-path busy registration. Adds the two ownership error codes and doctor checks while preserving installed normal access, version/wire and schema-ahead contracts. Installation metadata is not portable state; Cask/PlugInKit limitations and the explicit A5 real dual-App waiver remain stated. This is a MINOR behavior change, with no release version assigned here. |
| 34 | 2026-11-13 | Reconciles auxiliary-session-classification (core schema 34): work/auxiliary/unknown session classification from two maintenance rules with a closed `reason_code` enum; `--session-scope` on session list/search/interactive, `usage signals`, and the `usage stats` analysis blocks (text default `work`, JSON default `all`); `session classify`, `session scope get|set`, and `session origin-source set|disable|status`; CAS/idempotent override writes with `origin_*` error codes; additive `session_selection`, element `origin`, desktop wire-v1 `session_scope_view`, `desktop session-scope`, and the App Group `session_scope_summary`; portable backup keeps only defaults and overrides and restores overrides unmatched. Usage, tokens, costs, and consumption totals are unchanged. |
| 31 | 2026-10-04 | Reconciles the delivered v0.6.5 LaunchServices doctor addition: bounded separate host/Widget sources, conservative five-state classification, deterministic local evidence and manual safety guidance, with a path-free desktop health projection. The approved exception permits the new doctor/health checks, codes, optional details and consequent warning counts; other commands, exits, database formats and existing-check semantics remain unchanged. Complete-refresh targets are unchanged; accepted performance limits and unverified Widget causality/recovery remain explicit in the topic record. |
| 30 | 2026-09-26 | Reconciles the v0.6.0 contract over its five retained integrated areas: schema/Hook failure visibility, bounded snapshot performance, subscription quota and reset reporting, desktop/Widget refresh, and cause-specific health recovery. Future-schema ordinary command refusal uses `schema_ahead` at exit 1; desktop wire v1 adds subscription and health metadata without replacing existing sections; quota remains opt-in and distinguishes unavailable values from zero; refresh keeps coherent snapshots and bounded Widget reads; lock and extension recovery preserve read-only doctor and safe action semantics. Manual VoiceOver for health recovery is user-waived and untested, and other recorded native/performance exceptions remain explicit. Cost transparency is outside v0.6.0 with no replacement version assigned. |
| 29 | 2026-09-08 | Reconciles schema-version-signal: narrows future core-schema refusal to `schema_ahead` at unchanged ordinary-error exit 1; defines lock-failure probe precedence, stored/supported version pairs and additive `supported_count` at desktop wire v1; makes doctor short-circuit reports partial with `checks_skipped`; documents the bounded silent Hook refusal diagnostic, successful-read-write-open clearing versus upgrade suppression, and App-side schema attribution. No product release version is assigned. |
| 28 | 2026-09-01 | Closes the `v0.5.0` contract across its five selected lines. The desktop wire contract (version 25) and Work Signals (version 27) already have their own rows; this entry adds the version-level statement and the three lines that had none. **Compatibility break:** `runtime_error` is narrowed — the provider, credential, backup-absent, backup-unreadable, and session not-found conditions a `v0.4.x` consumer received as `runtime_error` now return `provider_not_found`, `credential_not_found`, `backup_not_found`, `backup_unreadable`, and `session_not_found` at unchanged exit codes, and not-found messages no longer carry `database/sql`, driver, path, or errno text; see Error-Code Compatibility. `runtime_error` remains as the documented residual. **Switch effectiveness:** one client-neutral Hook delivery operation persists every accepted Codex or Claude delivery before any route effect, route quality is derived at read time from the event, the positioned route, and the prior effective state rather than read back from storage, and only Claude's `no key -> first key` transition applies to a running session while rotation and removal retain the prior route until restart. **Attribution precision:** a determinable effective route resolves as `exact`, every event carries exactly one of six reasons — `exact_run`, `effective_route`, `ambiguous_route`, `timeline_snapshot`, `before_adoption`, `coverage_gap` — `usage summary` exposes all six initialized keys in JSON, and `unattributed_catalog_base_cost` reports the calculable catalog base for `before_adoption` and `coverage_gap` separately from real provider spend, which no unattributed event may enter. **Desktop application:** `v0.5.0` ships the signed menu-bar application, its settings window, and the WidgetKit extension against the unchanged wire version 1; everything the version added to that wire is additive. |
| 27 | 2026-08-31 | Reconciles delivered Work Signals behavior: schema v20 extraction and schema v21 classification with parser-version backfill; the narrowed transient-read/persisted-reduction privacy boundary; default `usage stats` sections, `usage signals`, and the `session show --activity` summary; and additive wire-v1 keyed Activity, Workflow, and Tooling families consumed by the captured desktop surface. |
| 26 | 2026-08-16 | Records the `v0.4.1` patch, which shipped on 2026-08-13 without a row. Codex `cache_write_input_tokens` is captured into a `cache_write_tokens` column and already-indexed Codex sources are re-scanned on upgrade, so Codex cache-write token volumes that previously reported zero now report their real values and any total derived from them changes for existing data. The cache-write semantics themselves are unchanged: a cache write remains a token volume rather than a second hit-rate percentage, and pricing still uses the documented five-minute cache-write default. |
| 25 | 2026-08-13 | Adds the v0.5.0 `desktop snapshot` wire v1 contract: JSON-only request flags, coherent Go-owned provider/usage/session/health response, privacy redaction, per-section availability, partial warning semantics, stable input error codes, read-only/no-network behavior, shared Go/Swift canonical fixtures, and opt-in privacy-bounded stable-release update-check connectivity. |
| 24 | 2026-08-10 | Establishes the v0.4.0 version contract across the completed session-experience and usage-report-presentation lines: session search/show gains bounded, additive document, activity, usage, invocation, pagination, and interactive-viewer surfaces; usage reports use responsive text presentation without changing JSON values, pricing, or attribution; the session parser/index format change requires rebuildable-index migration and an exact-commit technical preflight citing isolated-real-state validation before the user selects RC, stable release, or no publication; invocation-level pricing reads event-time prices without rewriting stored usage or historical price rows. The bounded session DTO is the v0.5.0 desktop dependency and unblocks `desktop-wire-contract`, which still owns the later coherent snapshot, wire version, and Go-owned redaction contract. |
| 23 | 2026-08-04 | Adds managed `usage hook setup|status|remove` lifecycle commands for Codex and Claude session-route boundaries: setup/removal touch only AgentDeck-owned JSON entries, status exposes absent/configured/modified/invalid and observable trust limits, and handlers are silent, bounded, fail-open. Attribution resolves in a fixed order — exact run binding, then the most recent lifecycle boundary at or before the event, then the session-start fallback — so a Hook-configured client splits its own resumed sessions and `run` is no longer required to re-attribute one; `run` remains a supported low-level exact-attribution launcher, and an overlapping managed run downgrades both runs to estimated rather than being refused. Schema v17 adds `usage_session_routes` and drops the single-active-run index. Sealed credential key version 2 derives its key ID without changing existing AES key bytes, retains version-1 reads, and makes new ciphertext unsafe to downgrade to `v0.2.x`. Claude cache-creation totals with positive total and two zero TTL buckets now use the disclosed default five-minute rate; affected historical cost/coverage numbers change without rewriting stored events. `codex-auto-review` billing remains unresolved and stays an unpriced Backlog item rather than receiving an inferred price or mapping. |
| 22 | 2026-08-02 | Defines version number semantics for the `0.x` line: MAJOR stays `0` until an explicit stability declaration; MINOR triggers cover command/flag/typed-error-code changes, schema migration, stdout/JSON/NDJSON/exit-code semantic changes, user-visible number changes for unchanged input, unsafe-to-downgrade persisted formats, and rewritten (not merely clarified) promised behavior; PATCH covers everything else and must stay safe to downgrade from; error-message wording is PATCH while typed error codes are MINOR; this document's own `version:` is independent of the release version; releases touching persisted data, the pricing read path, or external-client configuration ship at least one `-rc.N` validated against real local data first. |
| 21 | 2026-07-30 | Shell attribution gains the supported `shell env` resolver, hidden `shell-init` compatibility guarantees, presence-guarded managed blocks, reusable setup/status/remove lifecycle, in-use-shell targeting, interactive switch-time setup, corrected route-change advisories, and the machine-local portable-backup-excluded negative gate. |
| 20 | 2026-07-29 | Project attribution is opt-in and Headroom-wrapper-scoped. Eligible launches derive the cleaned full-path identity used by session indexing, expose only its safely encoded basename, and use client-specific environment transport without persisting the value. Codex owns only the `X-Headroom-Project` to `HEADROOM_PROJECT` mapping while preserving unrelated mappings. Outside `agentdeck run`, users must install the emitted shell helper or write settings themselves; AgentDeck does not attribute GUI app launches, and wrappers not declared `headroom` never receive AgentDeck-generated attribution headers. |
| 19 | 2026-07-28 | Every successful Codex provider switch reports a stderr advisory to start a new session or restart the running one, because AgentDeck updates the configuration file but cannot update configuration already loaded by a running client. The note deliberately differs from Claude's live-settings and conflicting-credential advisories, remains informational, and is suppressed by `--quiet`. |
| 18 | 2026-07-28 | The RC formula relies on the documented uninstall/install channel switch instead of Homebrew's `conflicts_with` DSL. Homebrew 6 loads the referenced stable formula while resolving that declaration, but direct formula installation trusts only the requested RC formula, so a user who correctly removed stable could still be blocked by tap trust. Omitting the declaration avoids broad tap trust without weakening the explicit no-coexistence rule. |
| 17 | 2026-07-28 | Homebrew distribution gains an opt-in `agentdeck-rc` formula in the existing tap. Stable users remain on `agentdeck`; strict `vX.Y.Z-rc.N` tags render, install-test, and propose only `Formula/agentdeck-rc.rb`, while other prereleases remain GitHub-only. Because both channels install the same binary and completion paths, switching is an explicit uninstall/install operation; subsequent RCs use normal `brew update` and `brew upgrade`. |
| 16 | 2026-07-27 | Time representation is one boundary: instants are stored and transported in UTC RFC 3339 with nanoseconds, normalized where a value enters AgentDeck, and rendered in the machine's zone only in human-readable text, to the second, with every text output naming the zone it used. JSON and NDJSON keep the stored UTC instant, because an envelope whose timestamps shift with the producing host cannot be compared across machines. Command inputs are unchanged: `usage stats --from/--to` still name local dates. No stored value changes and no migration is required. |
| 15 | 2026-07-26 | Any provider, including the built-in `official`, may carry an optional wrapper URL, and `provider use --via` routes one switch through it. The wrapper overrides the endpoint field alone, so a proxy in front of a relay still writes and forwards that relay's own credential, and subscription traffic through a proxy stays attributed to `official` at multiplier `1` instead of splitting into a second provider name. The URL is provider-owned rather than credential-owned because a wrapper instance is configured with one upstream address, and is not per client because one instance serves both client protocols on one address, always normalized like a Codex-bound credential endpoint regardless of which clients the provider actually serves. The route is chosen per switch rather than stored as an attachment, so inserting or removing a proxy changes no stored configuration and a configured wrapper never silently routes a switch that did not ask for it; the selection snapshot records which route was written. The built-in `official` provider becomes selectable for Claude as well as Codex. Owned client fields are enumerated per client, with everything else carried through unchanged. A Claude switch reports a running-session restart advisory and any conflicting credential source it does not own, rather than deleting fields it never wrote. |
| 14 | 2026-07-23 | Record that equivalent-estimate disclosure travels with the binary rather than the database: price rows move with a portable backup while the marker, basis, and note come from the running binary's compiled gap-fill, so a binary without that entry renders the price undisclosed. Accepted cost of deriving the metadata instead of storing it. The price-list estimate marker occupies its own column so the model column stays a copy-pasteable identifier. |
| 13 | 2026-07-23 | The bundled catalog's own effective date is the stable fallback date rather than the earliest date among its models, so a curated early-dated entry cannot lower the catalog's precedence and hand shared models back to a previously installed bundled catalog on upgrade. Model rows keep their own effective dates. An equivalent estimate is disclosed only for prices served by the catalog compiled into the running binary, and its `verified_by` may name a project role because it attests to a derivation rather than an observed vendor rate. |
| 12 | 2026-07-23 | Curated gap-fill may carry an explicitly marked equivalent estimate for a real released subscription-only model that has no published API rate. The estimate must name its vendor-priced basis model and explain that it is not an actual subscription invoice; only `price list` exposes the marker and basis, and fresher upstream pricing automatically removes it. Absent, unreleased, or unidentified models remain unpriced. |
| 11 | 2026-07-23 | Bundled price catalog becomes a generated, reproducible build artifact rebuilt from a pinned LiteLLM commit and never hand-edited, with a content-derived `catalog_version` so a price change cannot ship under a reused version and silently keep stale prices on installed copies, and a stable fallback effective date so a fresh install prices pre-build usage. Adds a curated gap-fill input for models upstream never prices: merged over the generated catalog so regeneration cannot drop it, held in the `bundled` layer so future upstream pricing automatically wins, and gated on a real vendor rate-card URL plus a named human verifier — an unconfirmed rate stays unpriced. |
| 10 | 2026-07-22 | Long scans report progress on stderr with a one-second delay, honor `--quiet`, emit no ANSI escapes off-TTY, and name a parser-version-triggered re-read. `usage stats` and `usage summary` gain `--no-scan` and keep scanning synchronously by default. Record two upstream measurement limits: Claude Code `ai-title` calls carry no usage object, and a first-party `/status` estimate may disagree with the catalog during introductory pricing. |
| 9 | 2026-07-21 | Release and distribution contract: tag-annotation notes extraction, completion-aware Homebrew formula rendering, isolated brew verification, and automated tap pull requests for stable tags only. |
| 8 | 2026-07-21 | Usage stats runtime provider dimension: derived per-client `providers` array, `--provider` global filter over an open value set, `unknown` as an explicit unattributed bucket, and the PROVIDERS text ranking. |
| 7 | 2026-07-20 | Usage output readability and analytics: shared ASCII grid for collection output, split session token components, nullable complete versus known partial cost, deterministic unpriced-model reporting, and Claude-only dot/hyphen model matching. |
| 6 | 2026-07-17 | Active-log-safe usage rebuild: per-source atomic replacement, preserved run bindings, partial warnings without advancing the watch checkpoint, and same-metadata snapshot revalidation. |
| 5 | 2026-07-17 | Automatic price updates: LiteLLM `main` commit resolution through the GitHub API, pinned raw catalog download, immutable commit and content-hash provenance, and bounded retry. |
| 4 | 2026-07-16 | Machine-bound encrypted credential storage: schema v9 `credential_secrets`, AES-256-GCM with reference-bound associated data, HKDF machine binding, and fail-closed key handling. Replaces the macOS Keychain adapter. |
| 3 | 2026-07-16 | Credential-owned provider configuration and the unified ASCII list-table output contract. |
| 2 | 2026-07-14 | Local session search: separate purgeable session database, extraction allowlists, and source-level incremental scan. |
| 1 | 2026-07-13 | Initial contract: provider and credential management, usage collection and attribution, price catalog, extensions, backup, output envelopes, and doctor. |

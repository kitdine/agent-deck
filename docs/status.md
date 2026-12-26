---
status: active
created: 2026-08-25
updated: 2026-12-26
---

# AgentDeck Project Status

This file is the concise authority for the current release and cross-topic
execution status. Topic-internal document/task cells, rounds, findings, and
evidence remain in each topic's `tasks.md` and `reviews/`. Active version
membership is decided by the applicable `vX-Y-Z-contract` topic; the Version
column below is its current execution-status projection. Later version direction
is recorded on the Beads version-planning issues; the retired roadmap is
provenance only.

## Current State

The [v0.11.0 contract](topics/v0-11-0-contract/tasks.md) is in assembly.
[PR #164](https://github.com/kitdine/agent-deck/pull/164) brought Claude
compaction accounting, its incremental ingestion prerequisites and telemetry
settlement changes to `main` at `874a9963` (core schema 44). The
[assembly record](topics/v0-11-0-contract/reviews/assemble.md) identifies
the reviewed commits. The remaining ingestion work, the T4 performance
baseline and final release checks are still open.

Stable [v0.10.0](https://github.com/kitdine/agent-deck/releases/tag/v0.10.0)
and v0.10.0-rc.1 shipped from the same main commit,
`c7a310e4636169c55389940b7aa070daa67fdb96`.
The release includes T3 Code Antigravity sources (PR #133),
Codex session trees (PR #134), macOS Widget readability and Client
comparison (PR #135), Antigravity log recovery and core schema 41
(PR #147), and pricing identity and catalog freshness (PR #148).
The [version contract](archive/topics/v0-10-0-contract/tasks.md#联合验收结果)
records the checks, substitutions, exclusions and remaining evidence gaps.

The [ACP source](archive/topics/antigravity-t3-acp-source/tasks.md),
[session tree](archive/topics/codex-session-tree-attribution/tasks.md),
[Antigravity recovery](archive/topics/antigravity-torn-proof/tasks.md)
and [pricing](archive/topics/codex-auto-review-pricing/tasks.md) topics
retired on 2026-12-16. On 2026-12-17 the operator confirmed the Quota
Client menu included Antigravity after upgrading from v0.9.0-rc.4 to
v0.10.0-rc.1, checked Medium and Large Trust explanations and both
Extra Large layouts, and saw no private content. The [Widget readability
topic](archive/topics/macos-widget-readability/tasks.md) closed on 2026-12-19
at the operator's request. The version contract was archived the same day.
The cross-surface pricing check had partial coverage. Two synthetic Codex
record sequences exceeded the expected total, and it remains unknown
whether production logs contain those sequences.

On 2026-12-14 the operator discontinued the separate Widget intent
diagnostics proposal. PR #138 was also dropped by operator decision.

PR #130 also carries CI check reuse, Go race sharding and Linux build
and test compatibility. AgentDeck releases continue to target macOS.

`v0.9.0` was published as stable on 2026-12-09 from
`72bf95eaf228271392bf61d181b409753831aeee`, the commit released as `v0.9.0-rc.4`.
It ships the `v0.8.0` members below together with Antigravity support (PRs #116,
#118, #120–#123) and menu-bar Provider switching (PR #115). v0.9.0 was planned on
Beads `ad-v090-iteration` without a version-contract topic. The operator reported
on 2026-12-09 that every manual acceptance check passed. Defects found during
v0.9.0 and still open are labelled `v0.10.0` in Beads.

- `antigravity-support` is retired to the
  [archive](archive/topics/antigravity-support/tasks.md).
- `menubar-provider-switch-ux` is retired to the
  [archive](archive/topics/menubar-provider-switch-ux/tasks.md) with its gaps stated:
  its design reviews were run but recorded only in Beads, two F4 items closed
  without re-review, Task 2 (PR #115) had no cold independent review record, and
  its matrix was never updated at delivery.
- The Lane A records [rc2-field-defects](archive/fixes/rc2-field-defects.md) and
  [rc3-field-defects](archive/fixes/rc3-field-defects.md) are retired. rc3 retired by
  operator decision on its last review, Round 12, which is FAIL: R12-F1 and R12-F2
  are not fixed by operator decision, no re-review followed, and its completion
  gate stays NOT_VERIFIED.

`v0.8.0` ended on 2026-12-01 at `v0.8.0-rc.2` by operator decision: no stable
release and no further repair in that version. Its members are integrated into
`main`; a later version ships them.

| Member | Main delivery | Open closure items |
| --- | --- | --- |
| `cost-transparency` | PRs #91, #97 and #100 | None in the topic matrix |
| `subscription-quota-conversion` | PR #91 | None in the topic matrix |
| `claude-local-quota` | PR #92 | G6 and G7 passed. Installed large Quota desktop rendering and timeline callback verified on `v0.8.0-rc.2` build 27. Beads `ad-claude-quota-real-acceptance` records the acceptance. |

Defect repairs delivered with it: PRs #93, #94, #95, #96 and #98. Defects found in
`v0.8.0-rc.2` are deferred in Beads as `ad-bug-reset-flyout-zero-height` and
`ad-bug-scan-intermittent-busy`. The archived
[version contract](archive/topics/v0-8-0-contract/tasks.md) records the assembly.

### v0.7.0 integration

The five selected v0.7.0 members are integrated into main. The
[version contract](topics/v0-7-0-contract/tasks.md) owns the selection and final
acceptance. Pricing/subscription estimates and OpenCode product support were
excluded by the 2026-11-15 membership decision.

| Member | Main delivery | Evidence |
| --- | --- | --- |
| Codex work-signal compatibility and recovery | [PR #58](https://github.com/kitdine/agent-deck/pull/58), b450704b | Fix gate VERIFIED 5/5 |
| Scan performance and waiting behavior | [PR #61](https://github.com/kitdine/agent-deck/pull/61), 6fff208a | Integration gate VERIFIED 4/4 |
| Auxiliary-session classification | [PR #64](https://github.com/kitdine/agent-deck/pull/64), e3ff72eb | Integration gate VERIFIED 4/4 |
| Version-tolerant OTel metering | [PR #66](https://github.com/kitdine/agent-deck/pull/66), c270d473 | Integration gate VERIFIED 4/4 |
| Installed-state ownership | [PR #67](https://github.com/kitdine/agent-deck/pull/67), b53f26b6 | Integration gate VERIFIED 4/4, including main CI and real Homebrew acceptance |

The contract branch also contains independently reviewed release-validation
corrections for crash-recovery inventory attempts (0041ac0) and performance
fixture state-root binding (3a1a9d5). Their main delivery will accompany the
final contract PR. Aggregate acceptance review has passed with its recorded
coverage limits. The four integrated feature topics are retained in the
[archive](archive/README.md); the version contract remains active through its
closure and delivery boundary. This section was written before the v0.7.0
publication on 2026-11-17.

Acceptance retains the explicit A5 real dual-App waiver, documented Homebrew
cask lifecycle limits, inferred TUI purpose and pending unresolved session-only
watch identity. The separate native test-readiness observation remains tracked
in Beads as ad-bug-native-ownership-query-test-readiness. Current measurements
and their pilot/environment limits are recorded in the
[assembly record](topics/v0-7-0-contract/reviews/assemble.md).

Earlier integration narratives and their original scope statements remain in
the owning review records and the
[previous status revision](https://github.com/kitdine/agent-deck/blob/b53f26b6f626ea9d587ae11822ee24ade89248ab/docs/status.md).

### Release

- **Latest stable:** [`v0.9.0`](https://github.com/kitdine/agent-deck/releases/tag/v0.9.0),
  commit `72bf95eaf228271392bf61d181b409753831aeee`, published 2026-12-09, App/Widget
  build `32`, the same commit and build as `v0.9.0-rc.4`. Same-SHA
  [Preflight 48152454947](https://github.com/kitdine/agent-deck/actions/runs/48152454947)
  and [Release run 48238043760](https://github.com/kitdine/agent-deck/actions/runs/48238043760).
  Stable tap Formula PR #64 and Cask PR #65 are merged. CEv1 release unit `v0.9.0`
  records isolated real state, preflight and distribution; local installation of
  the stable Cask is recorded separately.
- **Prereleases of v0.9.0:** `v0.9.0-rc.1` (`fa3031dc`, build 28), `rc.2`
  (`3f5530da`, build 30), `rc.3` (`e3648492`, build 31) and `rc.4` (`72bf95ea`,
  build 32), published 2026-12-06 to 2026-12-09.
- **Previous stable:** [`v0.7.5`](https://github.com/kitdine/agent-deck/releases/tag/v0.7.5),
  commit `2408fc96f0fc575f3cb849f6842abbd2badf2ce8`, published 2026-11-28, App/Widget
  build `25`. [Preflight 46110644053](https://github.com/kitdine/agent-deck/actions/runs/46110644053)
  and [Release run 46115545421](https://github.com/kitdine/agent-deck/actions/runs/46115545421).
  `v0.7.0` was published 2026-11-17 from `4ac56db32e13c4e925b648c620ba76fc588a7781`.
- **Last prerelease of v0.8.0:** [`v0.8.0-rc.2`](https://github.com/kitdine/agent-deck/releases/tag/v0.8.0-rc.2),
  commit `ba4252879b1c00f00cc36d21367e5919cfb10da2`, published 2026-12-01, App/Widget
  build `27`. [Preflight 46652088804](https://github.com/kitdine/agent-deck/actions/runs/46652088804)
  and [Release run 46674961789](https://github.com/kitdine/agent-deck/actions/runs/46674961789).
  Its CEv1 release unit passed 4/4. `v0.8.0-rc.1` came from
  `fce1f5205551ff64ba13e67cc4f7985496720ca3`.

The entries below are the earlier release records as written at the time; their
"latest" wording is historical.

- **Latest stable — published and normally installed; Release gate VERIFIED 8/8:**
  [`v0.6.5`](https://github.com/kitdine/agent-deck/releases/tag/v0.6.5),
  commit `819bd4365aef59242a6a38034c379931548d4671`, tree
  `c8f69335498ef71e5dfca9e08db571edef1dd8cc`, App/Widget build `23`.
  The operator selected stable promotion after accepting RC2 on 2026-10-08.
  The annotated stable tag preserves the complete release notes and points at
  exactly the accepted RC2 source; later main commits contain RC2 closeout documents.
- Same-SHA [preflight 37751426827](https://github.com/kitdine/agent-deck/actions/runs/37751426827),
  its verified manifest and private isolated-real-state evidence are reused.
  [Release run 37767321047](https://github.com/kitdine/agent-deck/actions/runs/37767321047)
  passed all four jobs: stable CLI publication, Formula installation/completions,
  universal desktop signing/notarization/stapling/Gatekeeper and desktop publication,
  and normal stable Cask installation, App-owned Widget registration and uninstall.
  GitHub marks this non-draft, non-prerelease release as latest; all six assets
  are published. Unchanged product L4 was not rerun for the channel change.
- Stable-only tap [Formula PR #46](https://github.com/kitdine/homebrew-tap/pull/46)
  and [Cask PR #47](https://github.com/kitdine/homebrew-tap/pull/47) merged as
  `f2468d7321ccf339dfd5067cb044993a69d9b4bd` and
  `c3c2008227cb32a0940b5a0f3c022139fb10dd92`. Actual merge parents preserve the
  reviewed heads; both objects have valid GitHub signatures, meaningful bodies
  and Codex trailers. Delivered metadata matches the rendered templates and
  published digests; the RC channels remain available.
- After a private SQLite/key/client-input recovery backup, normal official Cask
  migration removed `agentdeck-app-rc` without `--zap` and installed
  `kitdine/tap/agentdeck-app 0.6.5` at `/Applications/AgentDeck.app`.
  App, Widget, helper and default `/usr/local/bin/agentdeck` agree with the
  tag/source/build. All three executables are universal and match the published
  ZIP byte for byte. Strict signatures, notarization ticket, stapling, Gatekeeper,
  intents and one exact App-owned Widget registration passed; the App started normally.
- Protected key/auth/client inputs, provider/credential tables and exclusions
  are unchanged. All `112317` prior event identities/token histories are preserved;
  both database integrity checks pass. Normal startup ingestion added eleven
  events at the final guard capture. Whole-database hash immutability is not claimed.
  Homebrew completed installation, then returned an unrelated automatic-cleanup
  warning when it could not read `/usr/local/bin/1password-mcp`; the installed
  AgentDeck checks above passed. The private recovery backup is retained.
- The stable Release gate is **VERIFIED 8/8**, including real local installation;
  missing, invalidated and unresolved sets are empty. The installed-state evidence
  records actual binary identities, environment and data guards and rolls up to
  the exact stable release target. Existing RC2 operator acceptance is reused
  only for unchanged source behavior; no new stable visual/timeline acceptance
  is inferred. Long-scan performance remains deferred under
  [issue #43](https://github.com/kitdine/agent-deck/issues/43).

- **Latest prerelease — published, normally installed and operator accepted:**
  [`v0.6.5-rc.2`](https://github.com/kitdine/agent-deck/releases/tag/v0.6.5-rc.2),
  commit `819bd4365aef59242a6a38034c379931548d4671`, App/Widget build `23`.
  Exact-SHA [preflight 37751426827](https://github.com/kitdine/agent-deck/actions/runs/37751426827)
  passed both jobs, L4 and the verified manifest; fresh private real-state validation
  passed five commands with unchanged copied logical content and protected inputs.
- [Release run 37754880201](https://github.com/kitdine/agent-deck/actions/runs/37754880201)
  passed all four jobs and published all six assets. Reviewed RC-only tap
  [Formula PR #44](https://github.com/kitdine/homebrew-tap/pull/44) and
  [Cask PR #45](https://github.com/kitdine/homebrew-tap/pull/45) merged;
  their actual merge objects have valid signatures, bodies and Codex trailers.
- Normal official RC Cask upgrade installed `/Applications/AgentDeck.app` after
  a private SQLite/key/client-input recovery backup. App, Widget, helper and linked
  CLI identities agree with the tag/commit/build; all three binaries are universal.
  Strict signatures, stapling, Gatekeeper, configuration intents and one exact
  App-owned Widget registration passed. Protected credentials, providers,
  key/client configuration and exclusions are unchanged; all `112197` prior
  event identities/token histories are preserved, both database integrity checks
  pass, and normal runtime ingestion added four events at the final guard capture.
  Whole-database hash immutability is not claimed.
- After installation, the operator explicitly answered **“居中 刷新正常”** to
  the RC2/build23 centering and normal-refresh acceptance question. The exact-tag
  Release gate is **VERIFIED 7/7**, with missing, invalidated and unresolved sets
  empty. The [fix carrier](archive/fixes/widget-quota-centering.md) preserves all
  failed observations and review dispositions; its product Bug is closed and
  unassigned. `awaiting_commit` means pending commit and was corrected after the
  already delivered repair was wrongly left there for release/install waiting.
  Long-scan performance remains deferred for the next version.

- **Previous prerelease — publication/installation verified; its original operator gate remains unverified:**
  [`v0.6.5-rc.1`](https://github.com/kitdine/agent-deck/releases/tag/v0.6.5-rc.1),
  commit `5e6d162366f1b82f3056de594c707c33d4a1aee2`, App/Widget build `22`.
  All six published assets and the installed embedded helper's exact tag/SHA
  are verified. Signing, notarization ticket, stapling and Gatekeeper passed.
  Exact-SHA [preflight 37655090184](https://github.com/kitdine/agent-deck/actions/runs/37655090184)
  and isolated-real-state evidence are reused.
- The original Release run's publication, desktop and Formula jobs succeeded;
  its Cask attempts stalled and were cancelled. Follow-up isolated diagnostics
  proved the normal first-download confirmation blocked first launch.
  [PR #49](https://github.com/kitdine/agent-deck/pull/49) delivered
  scoped confirmation handling after signature/Gatekeeper verification and removed
  temporary diagnostics. [Published RC Cask run 37697811490](https://github.com/kitdine/agent-deck/actions/runs/37697811490)
  then passed the exact annotated tag/preflight gates and complete Cask acceptance.
  Cancelled and failed diagnostic attempts retain their original outcomes.
- RC-only tap [Formula PR #42](https://github.com/kitdine/homebrew-tap/pull/42)
  and [Cask PR #43](https://github.com/kitdine/homebrew-tap/pull/43) merged.
  Normal local channel migration installed `kitdine/tap/agentdeck-app-rc` at
  `/Applications/AgentDeck.app`; App-owned first-launch registration has one
  exact installed Widget path. A private recovery backup precedes installation.
  An unused one-file acceptance tap was backed up and normally retired to resolve
  duplicate Cask names. Account/provider/credential, key/client configuration,
  exclusions and existing usage-history guards passed; both databases have
  integrity `ok`, core schema `30`. Normal startup scan/quota refresh appended
  usage and updated caches, so whole-database hash immutability is not claimed.
- The exact-tag Release gate has six verified required criteria. It remains
  **NOT_VERIFIED** solely for operator `widget-acceptance`; registration,
  signing and installation checks do not provide visible/timeline acceptance.

- **Previous stable — published; project coordination closed with known issues:**
  [`v0.6.0`](https://github.com/kitdine/agent-deck/releases/tag/v0.6.0),
  commit `a5e969d7ad60cfaaee7fec13cbe1704d4cdb2c52`, tree
  `1e72b162f52fc5da4f7e2be6f01d3c5f4619f4ac`, published 2026-09-30.
  [Release run 36670496654](https://github.com/kitdine/agent-deck/actions/runs/36670496654)
  passed release, Homebrew, desktop and Cask jobs and published all six assets.
  It reuses exact-SHA [preflight 36577488245](https://github.com/kitdine/agent-deck/actions/runs/36577488245)
  and the verified isolated-real-state evidence; no unchanged L4 suite was rerun.
- Homebrew formal-channel PR [#40](https://github.com/kitdine/homebrew-tap/pull/40)
  and [#41](https://github.com/kitdine/homebrew-tap/pull/41) merged as
  `7e08abc36b1414cff4dd345cde5af320e66a405d` and
  `cf768ed85cd4ed6049ea3b94867c0a60140e2be4`. Normal local migration, without
  `--zap`, removed `agentdeck-app-rc` and installed `agentdeck-app 0.6.0`.
  App/helper/CLI identities agree; signatures, notarization ticket and
  Gatekeeper pass. The database and credential key hashes were unchanged
  before launch, and local data backups remain available.
- Normal Cask installation did **not** register the nested Widget. PlugInKit
  returned no matches after launch; `chronod` refused configured timeline
  reloads as an unknown/bad extension. The earlier direct-ZIP update included
  manual registration and did not verify this normal installation path.
  `ad-bug-cask-widget-registration-missing` carried the next-release follow-up,
  now delivered and verified on the normal `v0.6.5-rc.1` installation path.
  Manual registration restored the installed-path record as a workaround only.
- The recorded technical CEv1 gate for `urn:ce:agent-deck:work-unit:v0-6-0` at
  `urn:ce:agent-deck:state:v0-6-0:main:a5e969d7ad60cfaaee7fec13cbe1704d4cdb2c52`:
  remains **FAILED** on normal-Cask `local-install`. Isolated state, same-SHA preflight and
  artifact publication remain valid. The earlier direct-ZIP/manual-registration
  installation PASS is superseded and is not relabelled PASS. On 2026-09-30,
  the operator directed that the already published v0.6.0 be closed with known
  defects transferred to the next release. Release/project coordination is closed on
  that explicit disposition. The technical evidence boundary remains failed,
  not VERIFIED or technically complete; this does not reopen published work
  or dispatch a v0.6.0 repair instead of the selected next-version fix.
- **Previous v0.6.0 prerelease:** [`v0.6.0-rc.5`](https://github.com/kitdine/agent-deck/releases/tag/v0.6.0-rc.5)
  uses the same `a5e969d7` source. Its recorded local recovery after isolating
  development registrations and reinstalling the official ZIP is distinct
  from normal Cask installation proof.
- **Earlier v0.6.0 prerelease:** [`v0.6.0-rc.1`](https://github.com/kitdine/agent-deck/releases/tag/v0.6.0-rc.1)
  at main commit `033cae825f20c3643cb3fe151c2d6e083210a8c9`, tree
  `68a6f75065008052e9ab4133119bb76f5eb3f3b1`, published 2026-09-28.
  [Preflight run 36381152185](https://github.com/kitdine/agent-deck/actions/runs/36381152185)
  and [release run 36382246912](https://github.com/kitdine/agent-deck/actions/runs/36382246912)
  succeeded; the release has six CLI and desktop assets. The RC formula and
  Cask updates reached the Homebrew tap through PR #30 and PR #31. On the local
  macOS host, the RC Cask replaced the stable Cask without `--zap`; the App,
  embedded helper and linked CLI report the release commit, the notarized App
  passes Gatekeeper, and it launched. Those were the RC1 checkpoint facts;
  stable publication and the current installation blocker are above.
- **Prior v0.5.0 prerelease:** [`v0.5.0-rc.6`](https://github.com/kitdine/agent-deck/releases/tag/v0.5.0-rc.6)
  at commit `acb8384073f59a3cb07b06ad4cebc670e0d9419d`, tree `9ab5d243`,
  published 2026-09-04. [Release run 33857667232](https://github.com/kitdine/agent-deck/actions/runs/33857667232)
  succeeded on all four jobs and published all six CLI and desktop artifacts.
  It is the exact commit promoted to stable `v0.5.0`; only tag-derived version
  and build identities differ.
- The `v0.5.0` CEv1 Release boundary is `VERIFIED` for tree
  `9ab5d243ba5054853cd927b2bb9087a275f1703c`: both required criteria carry a
  current `pass` record — the aggregate isolated-real-state L4 gate, and
  [exact-SHA preflight run 33856799256](https://github.com/kitdine/agent-deck/actions/runs/33856799256)
  with both jobs successful.
- **`rc.5` exists because `rc.4` published cleanly and then failed in use.**
  The first three candidates each failed one step further along a publication
  path that had never run end to end: `rc.1` could not sign, `rc.2` was refused
  by Gatekeeper, `rc.3` collided two asset names. `rc.4` published all six
  artifacts and moved the failures one stage later still — into what a real
  install does with what was published, which found eight defects. Five are
  fixed in `rc.5`: the DMG shipped an unstapled bundle, the Cask exclusion guard
  refused and left a Caskroom receipt anyway, a leftover `state.lock` locked the
  CLI out permanently, determinable attribution was reported as inferred, and
  Claude startup sessions lost their route. Each carries a reviewed record under
  [`archive/fixes/`](archive/fixes/).
- **The notarization ticket now survives the Cask install, measured rather than
  inferred.** The stapled ticket for an app bundle is `Contents/CodeResources`,
  1800 bytes with the `s8ch` magic. Both published artifacts were checked, not
  only the one the Cask installs: it is present in the `rc.5` DMG's inner
  bundle, in the bundle unpacked from the published ZIP, and in the copy
  Homebrew placed in `/Applications`, and absent at that path in `rc.4`'s inner
  bundle. The DMG and ZIP checksums both match
  `AgentDeck_v0.5.0-rc.5_desktop_checksums.txt` and `xcrun stapler validate`
  passes on both. Ticket presence is a filesystem fact, so it depends on
  neither network state nor the Gatekeeper assessment cache. The `rc.4` baseline
  was reproduced live on the same machine first: its installed copy reported no
  stapled ticket while `spctl` still accepted it, because the machine was
  online. With Wi-Fi off and three Apple endpoints proven unreachable over real
  HTTP, the upgraded app launched and stayed running with no Gatekeeper alert.
  **That launch alone does not attribute the result to the ticket** — this
  machine had already assessed the signature online during the install, so a
  cache-free differential would need a machine that has never seen it. The
  acceptance record is `docs/archive/fixes/staple-offline-first-launch.md` on
  `ad-verify-staple-offline-first-launch`. The notarization acceptance remains
  measured, and its record reached `PASS` at Round 5 with all six required
  completion criteria recorded `pass`; that round's partial independence is
  stated in the record itself.
- The `rc.5` scan-performance fix was confirmed on the real store, read-only:
  `usage summary --no-scan` completed in 2.28s over 96,874 events against the
  fix record's 2.4s and a pre-fix 9m18s.
- **The attribution fix is confirmed for Codex; Claude remains fail-closed
  pending better evidence.**
  Whole-history counts are the predicted shape — 58,758 `exact` /
  18,009 `estimated` / 20,193 `unattributed`, every one of the last from
  `before_adoption`, with `coverage_gap` at 0 — but that is an event count
  over all time and answers for no surface anyone sees. The surface the
  `attribution-determinability` record names is the menu bar's `today` panel,
  which shares by **cost**, not by event count. Measured 2026-09-02 20:32 PDT
  it reads 33.90% determinable, and split by client the two halves are
  nothing alike: Codex is 100.00% determinable (590 of 590 events), Claude is
  1.16% (22 of 803). Those 22 are the first `claude|startup` route this store
  has ever held, written at 2026-09-03T03:26:37Z by an `rc.5` interactive
  Claude Code session. Its task-owned acceptance is now recorded in
  [`claude-startup-route-live.md`](archive/fixes/claude-startup-route-live.md): every
  invocation present in its timestamped acceptance snapshot reads determinable,
  and the desktop 7d determinable bucket matches that snapshot's session events,
  tokens, and cost. The sample remains one qualifying startup; the record
  reached `PASS` at Round 2 with all six required completion criteria recorded
  `pass`.
  Of 47 route-less Claude sessions in that snapshot, 46 are claude-mem
  `observer-sessions/` SDK sessions with one event each; the other two started
  before `rc.5` was installed and hold 675 events. Those events remain
  `inferred` in the released `rc.5` behavior under the reviewed fail-closed
  contract. The Lane A repair on `ad-bug-claude-no-route-quality`, which derives
  a process boundary from transcript timestamps, is committed at `be7da8b`
  after Re-review Round 7; two further Lane A repairs followed it on `main` —
  `5ff2e80` removes the unmanaged `ANTHROPIC_API_KEY` from Claude redacted
  backups, and `29039f9` admits `clear` and `fork` session starts and
  brand-new-project transcripts without weakening root containment. All three
  shipped in `v0.5.0-rc.6` and in the exact-SHA stable `v0.5.0` promotion.
- The Cask exclusion guard was not exercised live, because reproducing it means
  installing the conflicting CLI-only formula; it rests on the real
  `brew install --cask` regression that passed in this commit's L4 aggregate.
- The published release notes were written before the release ran and therefore
  understate what is now verified. They are left as tagged, because the release
  body is published from the tag annotation and editing one without the other
  splits the record in two.
- Two of the eight `rc.4` findings remain carried rather than fixed: actionable
  recovery guidance for `state_busy`, and the schema-version signal — the
  defect whose repair requires deciding new user-visible behaviour, which is
  why it is a topic rather than a fix.
- **Previous stable:** [`v0.5.0`](https://github.com/kitdine/agent-deck/releases/tag/v0.5.0)
  at commit `acb8384073f59a3cb07b06ad4cebc670e0d9419d`, tree `9ab5d243`,
  published 2026-09-04. [Release run 33889905280](https://github.com/kitdine/agent-deck/actions/runs/33889905280)
  passed all four jobs: same-SHA release gating and CLI publication, stable
  formula installation, Developer ID signing/notarization/stapling and desktop
  publication, and stable Cask installation. Six assets are published. Tap PR
  [#28](https://github.com/kitdine/homebrew-tap/pull/28) for `agentdeck` merged
  as `eae1b6c`; tap PR [#29](https://github.com/kitdine/homebrew-tap/pull/29)
  for `agentdeck-app` merged as `ca54bc8`. The generated formula and Cask hashes
  match the published assets. `main` protection now requires pull requests for
  administrators too and rejects force-pushes and branch deletion.
- **Earlier stable:** [`v0.4.1`](https://github.com/kitdine/agent-deck/releases/tag/v0.4.1)
  at commit `3b709a8fb09494a8d8fdd37ee154e3baedbce9ea`, published 2026-08-13.
  It is a patch on `v0.4.0`: Codex `cache_write_input_tokens` is backfilled into
  a new `cache_write_tokens` column and already-indexed Codex sources are
  re-scanned, so historical cache-write figures change on upgrade rather than
  staying at the migration default of zero.
- The [stable Release workflow](https://github.com/kitdine/agent-deck/actions/runs/31677864670)
  passed same-SHA preflight enforcement, version-specific artifact verification,
  GitHub publication, and Homebrew verification. The non-draft,
  non-prerelease release contains Darwin arm64 and amd64 archives plus checksums.
- [Homebrew tap PR #18](https://github.com/kitdine/homebrew-tap/pull/18)
  merged the reviewed stable `Formula/agentdeck.rb` update. The workflow verified
  `brew install`, `brew test`, and bash, zsh, and fish completions.
- Beads coordination was blocked by schema skew and is **recovered** as of
  2026-08-16. The accidentally published `bd` v1.2.1 had migrated the database
  from schema v53 to v65; the cursor was rolled back per the upstream runbook
  and `bd` now runs without an override, with all thirty issues intact. Work
  leases, `bd heartbeat`, and `bd reclaim` do not exist in the installed
  v1.2.2 and are frozen in `.agent-instructions/beads.md` pending an upstream
  release. The path migration and document-level dispatch are complete as of
  2026-08-17: 24 document tasks exist across the four topics, every open issue
  cites topic paths, and no open issue carries a stale claim. Eleven closed
  issues still cite the old paths and are left as written, because a closed
  dispatch record states where the work actually pointed while it ran.
- Exact-SHA [release preflight run 31676882544](https://github.com/kitdine/agent-deck/actions/runs/31676882544)
  succeeded for the `v0.4.1` commit. **No CEv1 Release boundary was recorded for
  `v0.4.1`**; the newest one is `v0.4.0`, `VERIFIED` for Git tree
  `4cf71848342b9b3ddf4d0739ae67b293f568d306`. `v0.4.1`'s tree is
  `6b2a7279e36adcc3048d9b98431a1bc8e77f983c` and has no boundary of its own.
- The previous stable, [`v0.4.0`](https://github.com/kitdine/agent-deck/releases/tag/v0.4.0)
  at commit `6b7663b51f22903445798dd7db637cbcaab1a422`, completed
  terminal-presentation remediation's five tasks including manual visual
  acceptance of `session show --activity`, Usage interactive, and Session
  interactive surfaces. Those records are historical and indexed by
  [the archive](archive/README.md#2026-08-12-retirement-terminal-presentation-remediation).

Install the stable Homebrew channel with:

```bash
brew install kitdine/tap/agentdeck
agentdeck version
```

### Active Development

**Workflow-instruction optimization: Codex acceptance complete.** The seven
approved instruction revisions passed independent advisory inspection and
representative Codex runtime acceptance. The [archived assessment](archive/workflow-instruction-optimization.md)
records scope, content identity, measured costs, retained components and limits.
Claude acceptance is deferred by the operator and does not block this closeout.
The operator elected to stop before new CEv1 recording; no new VERIFIED gate is
claimed. The separately delivered Beads observer Fix keeps its existing review,
real-client acceptance and immutable gates. Further instruction changes require
one complete per-document proposal and approval.

Historical integrated version scope: **v0.6.0**, re-selected on 2026-09-05 and narrowed on
2026-09-26. Its five areas and their boundaries are recorded in
[the roadmap](archive/roadmap.md#v060--trusted-usage-and-subscription-visibility), with
Beads coordination under `ad-v060-iteration`: schema/Hook visibility, desktop
refresh, snapshot performance, health recovery, and
Codex/Claude subscription accounts, quota, reset information and reminders.
Structured session search is excluded. Released version membership is preserved in
[the v0.6.0 contract](archive/topics/v0-6-0-contract/tasks.md), delivered through PR #2.
Main contains five assembled areas: schema-version-signal,
snapshot-performance, subscription-quota, desktop-refresh and health-recovery.
Health recovery was integrated through PR #9 at main `3f29e26`; its exact
source topic gate is VERIFIED 5/5 and merge-result integration gate VERIFIED
2/2. The final Codex review on source `d040bd1` found no further issues, and
PR-head and merged-main CI passed. Manual VoiceOver acceptance was user-waived
and remains untested; installed real-client observation remains SIMULATED.
Cost transparency is now an unassigned planning candidate outside v0.6.0.
All five selected areas are integrated. Aggregate `assemble` passed Round 8
review and its actual PR #11 merge-result CEv1 gate is VERIFIED 4/4 at main
`c9cd12c`; merged-main `verify` and `desktop` CI passed. Version-contract Task 2
passed Review Round 1 and was delivered through PR #13; the contract Topic gate
is VERIFIED 3/3 at its main result. The bounded privacy-scan repair reached main
through PR #14, and its merge-result gate is VERIFIED 4/4. Stable `v0.6.0` and
its Homebrew channels are published. The operator closed this release with
known defects assigned to the next release; failed installation evidence is
retained without reopening delivered contract Tasks. Review and merge details are in the
[integration record](archive/topics/v0-6-0-contract/reviews/assemble.md).

Completed defect-repair iteration: the operator selected `v0.6.5`.
The nineteen-member intake is historical: eighteen repairs and one bounded
administrative disposition have been delivered/accounted for in main. The
[contract ledger](archive/topics/v0-6-5-contract/tasks.md#current-member-dispositions)
owns their actual assembly/evidence state; three unimplemented feature candidates
and retained version-planning records remain separate. The delivered membership is kept by that
version's contract ledger; Beads carries the planning records and priorities, and
the archived [roadmap](archive/roadmap.md#v065--concentrated-defect-repair) is the
historical source of that intake. Aggregate review, final contract and release readiness
remain separate; no historical technical failure is converted into acceptance PASS.

The current [v0.7.0 contract](topics/v0-7-0-contract/tasks.md), tracked by
`ad-v070-iteration`, contains five approved and integrated members. Aggregate
acceptance review has passed, and contract closure is next. The 2026-11-15 membership
decision excludes pricing/subscription estimates and OpenCode product support.

| Topic | Version | Status | Purpose |
| --- | --- | --- | --- |
| [v0.6.5 Contract](archive/topics/v0-6-5-contract/tasks.md) | `v0.6.5` | Contract delivered in PR #47; all three tasks and document reviewed, exact-merge gates passed, coordination closed and topic retired. Stable publication and normal local installation are complete, with the recorded Release gate VERIFIED 8/8. The operator accepted RC2 Widget centering and normal refresh for the unchanged stable source; other historical native/performance limits remain. | Nineteen-member accounting and final contract, preserving native/performance limits. |
| [`v0.5.0` Contract Closure](topics/v0-5-0-contract/tasks.md) | `v0.5.0` | Released — contract complete, independently reviewed, and committed at `a547362`; `cli-design.md` is at version 28 and both contract Tasks are 2/2 implemented and reviewed. Six release candidates culminated in `v0.5.0-rc.6`, and stable `v0.5.0` published the exact `acb8384` commit. The schema-version-signal documents and decomposition are now committed; this contract directory remains live pending its separately scoped retirement. No v0.5.0 product work remains. | Version-wide specification raise and documentation reconciliation after every selected topic's tasks pass review. |
| [Schema Version Signal](topics/schema-version-signal/tasks.md) | `v0.6.0` | First assembly batch — 4/4 documents and 6/6 tasks reviewed and delivered; source `58df42d`. This integration carries the product, stable contracts and worktree-status governance correction. Task 5 manual text-size/layout and VoiceOver/interaction acceptance remain user-waived, not tested. See the [integration record](archive/topics/v0-6-0-contract/reviews/assemble.md); retirement and release remain separate. | Stable schema-ahead reporting across doctor, CLI, desktop and Hook delivery, with actionable recovery and preserved independent session availability. |
| [Snapshot Performance](topics/snapshot-performance/tasks.md) | `v0.6.0` | Second assembly batch — integrated through PR #4 at main `4dd10f4`; 6/6 documents and 3/3 tasks remain reviewed and delivered. Cold-import and unchanged-refresh CPU targets, the final 20-sample campaign, V01-V19 completeness and manual/native checks retain their explicit accepted-exception status; they are not reported as technical passes. Retirement and release remain separate. | One shared scan runtime, reusable snapshot computation and truthful CLI/menu-bar progress with preserved failure and scope semantics. |
| [Subscription Quota](topics/subscription-quota/tasks.md) | `v0.6.0` | Third assembly batch — integrated through PR #5 at current main `7f84749`; seven Tasks remain reviewed and delivered, and the merge-result integration gate is VERIFIED 2/2. The fail-closed hosted-XCTest HOME boundary remains part of the delivered result; deferred P2 carriers are planning dispositions, not technical resolutions. Retirement and release remain separate. | Codex and Claude account discovery, bounded quota/reset snapshots, menu-bar and Settings presentation, reminders and truthful unavailable-field handling. |
| [Desktop Refresh](topics/desktop-refresh/tasks.md) | `v0.6.0` | Fourth assembly batch — integrated through PR #6 at main `4bc0756` with merge-result gate VERIFIED 2/2. Real timing, installed Widget callbacks/intents, sleep/wake and accessibility/gallery observations remain BLOCKED with no waiver; retirement and release remain separate. | Completion-driven app refresh, bounded Widget loading, truthful aging/failure/recovery presentation, semantic targeted reload and 3–5 minute Widget timeline requests. |
| [Health Recovery](topics/health-recovery/tasks.md) | `v0.6.0` | Fifth assembly batch — integrated through PR #9 at main `3f29e26` with source topic gate VERIFIED 5/5 and merge-result gate VERIFIED 2/2. Final Codex review and PR/main CI passed. Manual VoiceOver is user-waived and untested, not a technical PASS; installed real-client observation remains SIMULATED. Retirement and release remain separate. | Cause-specific lock and extension health diagnosis, safe recovery actions, additive desktop wire and bilingual menu-bar presentation. |

#### Retired into `v0.5.0`

These five topics reached their terminal reviewed state, were retired by the
`v0-5-0-contract` closure task on 2026-09-01, and now live under
[`archive/topics/`](archive/topics/) with every document marked
`status: historical`. They remain `v0.5.0` members: retirement moves the
documents, not the version membership.

| Topic | Version | Status | Purpose |
| --- | --- | --- | --- |
| [Native macOS Desktop App](archive/topics/desktop-app/tasks.md) | `v0.5.0` | Retired 2026-09-01 into `v0.5.0`; documents are historical under `archive/topics/`. Delivered — 6/6 tasks reviewed and committed; the immutable commit-tree CEv1 Task and Plan gates are VERIFIED at `0aefed1`; version-wide contract closure and any release action remain separate | macOS 26 menu-bar app, settings window, WidgetKit extension, unified desktop distribution, Cask, and direct-download delivery. |
| [Work Signals](archive/topics/work-signals/tasks.md) | `v0.5.0` | Retired 2026-09-01 into `v0.5.0`; documents are historical under `archive/topics/`. Complete — prototype task 0 and implementation tasks 1–6 are independently reviewed and committed. Final Task 6 is signed commit `a83ae2b` / tree `45094755`; its immutable Task gate is VERIFIED 5/5, and the `work-signals` Topic gate is VERIFIED 4/4 by rolling up all five Document gates and Tasks 0–6. Superseded Review failures remain immutable evidence; actual VoiceOver/TCC/system accessibility automation remains explicitly not run and not required. Push and the separate `v0.5.0` contract closure are not part of this checkpoint | Activity classification, workflow metrics, and tool-call attribution on two first-class surfaces: the menu-bar `Sessions` panel's three captured modules and `agentdeck usage signals`. |
| [Usage Attribution Precision](archive/topics/usage-attribution-precision/tasks.md) | `v0.5.0` | Retired 2026-09-01 into `v0.5.0`; documents are historical under `archive/topics/`. Complete — 3/3 tasks reviewed and committed at `9035b80` / tree `d3ffe3ac`; immutable Task and Topic CEv1 gates VERIFIED; stable `v0.5.0` is published; release blockers held: no determinable event is downgraded to `inferred`, and no unattributed event enters provider spend | Effective-session attribution semantics, determinability-based quality, and an unattributed boundary that never enters a real-spend total. |
| [CLI Error Classification](archive/topics/cli-error-classification/tasks.md) | `v0.5.0` | Retired 2026-09-01 into `v0.5.0`; documents are historical under `archive/topics/`. Complete — 2/2 tasks reviewed and committed; immutable Task and Topic CEv1 gates VERIFIED at `574a7ad` / tree `6d26f205`; stable `v0.5.0` is published | Stable not-found codes, and no storage text in a documented JSON contract. Breaks the documented `runtime_error` value; announced in this version's notes. |
| [Switch Effectiveness Boundary](archive/topics/switch-effectiveness-boundary/tasks.md) | `v0.5.0` | Retired 2026-09-01 into `v0.5.0`; documents are historical under `archive/topics/`. Complete — all three design documents PASS; implementation tasks 1–3 PASS; `real-session-acceptance` waived by the operator 2026-08-26 (not executed, no review record); all 3 code-bearing tasks reviewed | Every accepted Codex or Claude Hook delivery uses one observation/transaction pipeline; effective-route effects remain event-specific, including Claude's sole live `no key -> first key` transition. |

**`v0.5.0` contains exactly the rows marked `v0.5.0` above**, in both the active
and the retired table, plus the contract closure that reconciles them. The count
is deliberately not written here: it was
stated as a number twice and was wrong both times, once when a topic was
selected into the version and once when a topic's task count changed. The rows
are the list. The authoritative scope statement is
[`topics/v0-5-0-contract/tasks.md`](topics/v0-5-0-contract/tasks.md); per-task
state lives in each topic's own `tasks.md`, which is the only status authority
for that topic. A topic carries no version number of its own — membership is
decided here and in the contract topic, so a reschedule changes those two places
and nothing else.

The desktop topic's six documents were re-opened on 2026-08-18: a reviewable
prototype at the contract dimensions exposed structural defects that nineteen
rounds of prose review had passed, and acting on them changed the content of every
document, which unticks every `Review` cell because evidence binds to a content
state rather than to a file name. Three consequences are version-scope decisions
and are recorded as such — the desktop update check is withdrawn (see Withdrawn
Candidates), the three work-signal modules get their own topic, and the former
`presentation-period-scoping` producer slice is merged into
`menubar-experience` so the wire and the surface form one reviewable task.
Everything else
about that re-open — which defects, what survives unchanged, the dependency order
the set is re-reviewed in, and every round and finding — belongs to the topic and
lives in [`archive/topics/desktop-app/tasks.md`](archive/topics/desktop-app/tasks.md) and
[`archive/topics/desktop-app/reviews/`](archive/topics/desktop-app/reviews/).

Two corrections were made on 2026-08-20, both cross-topic and both recorded here
because they change version membership and process, not because they narrate a
round.

**Work signals are back in `v0.5.0`.** The 2026-08-18 re-open recorded the three
modules as moved to the Backlog and as "refused" by the desktop boundary. That
cut a committed feature out of the version without asking, and the stated ground
— that no field exists behind them — was only partly true: `internal/activity`
already extracts tool calls and `usage_tool_calls` has persisted them since
schema v13. The capability is restored as its own topic,
[`work-signals`](archive/topics/work-signals/tasks.md), which supplies the data, turns
the panel's pending cards into real ones, and adds `agentdeck usage signals` so
the numbers are checkable from a terminal rather than visible only in a GUI. `menubar-experience` is unaffected: it
ships the three modules in their `Not captured yet` form, which stays a valid
state because the new wire families are additive.

**`desktop-app` defers document review to one closing pass.** By user
instruction, that topic runs no document review rounds while its tasks are being
implemented: changes are written directly into the process record that owns them.
Review is deferred, not cancelled — after every implementation task is done, the
whole set is reconciled against the final prototype and the shipped
implementation and reviewed once, scoped as a bullet on that topic's task 6. The
reason and the consequences are stated in
[`archive/topics/desktop-app/tasks.md`](archive/topics/desktop-app/tasks.md). As of 2026-08-23
the set is reconciled and submitted; the closing round has not run.

This is specific to `desktop-app`, whose documents were being re-reviewed against
an implementation that is still moving.

**`work-signals` reviews its five documents together, in one round, under one
verdict.** That too is by user instruction, and for a different reason: reviewing
documents that constrain each other one at a time does not converge. Its first
design pass ran fourteen single-document rounds before being discarded, six of
them repairing damage the order itself had caused. Whether this becomes the
project's general process is decided after that topic, not by it. Task review is
unaffected in both topics.

## Known Residual Risk

- The first app scan after upgrading took 929 seconds on the operator's
  Mac. Scan performance and parser redesign are tracked in
  `ad-ingest-redesign` with no target release.
- Plaintext credential values and derived key bytes are not reliably zeroed
  after use. Go's copying garbage collector and immutable `string` values make a
  complete wipe guarantee unavailable; this remains an accepted residual risk.
- The first upgraded Codex scan can correct proven duplicate usage
  in sources still readable at their original paths. Frozen amounts
  from sources deleted or moved beforehand may remain.
- Different paths to the same home directory can duplicate source
  registrations and repeat malformed-line counts.
- Core schema 41 requires a compatible writer. A downgrade to a
  schema 40 build requires the matching pre-upgrade backup.

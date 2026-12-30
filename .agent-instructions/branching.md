# Branch Model and Integration

Read this file for branch, merge, version-assembly, or release-line decisions.
It defines project integration policy, not authorization to execute Git actions.
`AGENTS.md` and [Project Rules](project-rules.md) retain scope, commit, signing,
push, and history-rewrite boundaries. The shared workflow Skill owns phase
execution, review presentation, and completion receipts.

## What a topic is

A feature topic owns one coherent behavior change and has no version segment in
its name. A version-contract topic owns active membership; [Project Status](../docs/status.md)
projects it. [Beads](beads.md) owns live issue intake, deferral, and
version-planning direction.
Changing intended membership does not by itself change feature content, branch
identity, or evidence validity.

## Branches

| Branch | Purpose | Lifecycle |
| --- | --- | --- |
| `feature/<topic>` | The topic's implementation and code-bound records | Create or remove only under explicit authorization; retain while unassembled work or required history still depends on it |
| `main` | Released content and authorized version assembly | Permanent integration line |
| `release/vX.Y.x` | Patches to an existing release line | Create from the appropriate release tag when authorized; retain for its patch lifecycle |

A reviewed feature is not automatically selected for release or authorized to
merge. Resolve the actual working and target branches before a branch operation.
Do not move existing dirty work or create a branch merely to enforce a diagram.

Branch protection and PR requirements are remote configuration. Verify them when
the operation depends on them; do not infer current protection from the old
v0.5.0 transition note. Creating protection rules or changing branch strategy
requires explicit authorization, just like branch creation itself.

Workflow files own their current triggers and artifact checks. Consult
`.github/workflows/ci.yml`, `release-preflight.yml`, and `release.yml` for actual
behavior rather than assuming branch names alone enforce release policy.

## Topic workspace entry

For an ordinary feature topic, `进入工作：<topic>` or `Enter work: <topic>`
resolves `feature/<topic>` and reuses its existing registered worktree. If
neither exists, create both from the resolved local `main` commit. If only the
branch exists, attach a worktree to it.

The default new-worktree location is
`<canonical-main>/.worktrees/<topic>`, inside the session's writable project
root. An explicitly authorized location overrides the default only when the
client is already running with that location inside its writable execution root.
Reuse an existing valid location instead of moving it. Record the creation base
and any known unpushed or divergent baseline.
Do not fetch, pull, merge, reset, or push merely to make entry appear synchronized;
a materially different base requires an explicit selection.

Do not report workspace entry ready when the selected path is outside the current
execution root. Normal filesystem permissions, shell `cd`, and a command working
directory do not establish sandbox write access. Start or rebind the client at
that path before entry if an external location is explicitly required.

If the branch is already checked out in the current shared directory, reuse it.
Relocation requires explicit authorization and a check that no uncommitted work
would be moved or lost. Another session using that worktree is coordination
context, not an exclusive lock or a reason to invent a duplicate checkout.

### CodeGraph preparation

The canonical main workspace opts this repository into CodeGraph workspace
preparation by containing its own `.codegraph/` directory. When that opt-in is
present, topic workspace entry must prepare a separate index for the selected
worktree:

- If `<topic-worktree>/.codegraph/` is absent, run
  `codegraph init <topic-worktree>` after the worktree path and branch have been
  verified.
- If the worktree index already exists, run at most one
  `codegraph sync <topic-worktree>` for the workspace-entry content state.
- Never copy or symlink the canonical main index into a topic worktree.
- Never initialize indexes for inactive worktrees merely because they exist.
- Treat the index as derived local state; do not stage or commit it.

This preparation is an idempotent local workspace-binding action authorized by
`进入工作` / `Enter work`. A missing CLI or failed index operation does not make
an otherwise valid worktree unusable: report the degraded capability once and
continue with Toolchain's scoped source-inspection fallback. Do not claim
CodeGraph-backed results until the selected worktree's own index succeeds.

Record no second workspace registry in CodeGraph. The verified workflow binding
and live worktree path remain authoritative.

Topic entry does not require implementation readiness and does not claim a task.
Resolve the next design or implementation subject from the topic's actual state.
Conversely, a topic-scoped Development command does not create a missing
branch/worktree or workspace binding. If no valid workspace exists, stop before
task claim or product work and return `进入工作：<topic>` as the prerequisite.
After entry, topic design documents, task matrices, implementation, and topic
review records belong to the topic branch. Existing topic history committed on
`main` is inherited without rewriting it. `main` holds the integrated baseline
for project governance, stable indexes, and project status. Authorized
governance changes are prepared in the selected worktree and delivered through
the applicable PR/integration boundary; canonical ownership is not an instruction
to edit or commit another checkout during a topic task.

Use [Status ownership across worktrees](../docs/documentation-workflow.md#status-ownership-across-worktrees)
for status synchronization. Topic task progress creates neither a `main` status
commit nor a duplicate global-status change in the feature branch.

A worktree may be shared by multiple agents. Workspace placement grants neither
task ownership nor exclusive write access. Coordinate overlapping edits and Git
operations using the applicable task and delivery authorities, and bind reviews
and verification to the actual content state.

## Serial Lane A Fix workspace entry

`进入工作：fix / <slug>` or `Enter work: fix / <slug>` selects
`fix/<slug>`, not `feature/fix`. Use a lowercase kebab-case slug matched to
the existing Bug and fix record. Entry does not settle its Lane or claim it;
product work requires the Bug's explicit stage authority and confirmed Lane.
A Lane B topic uses ordinary topic entry instead.

### Slot, source and binding

The default serial slot is `<canonical-main>/.worktrees/fix`. Its physical
identity is `agent-deck.fix-slot`; each issue's workflow binding has
`workspace_id: agent-deck.fix.<slug>`, `scope: fix / <slug>`, branch
`fix/<slug>`, the actual slot path, common Git repository identity, creation
base and this section as `policy_source`. The slot identity is descriptive,
not a second registry or a task lease. Do not use one generic workflow ID for
different issues. Retain creation provenance on reentry and record the actual
current HEAD/content state separately; reentry does not change the branch base.

Normal current-iteration fixes start from the verified current `main` head and
PRs target `main`. Record the exact selected ref/commit and any cached remote
uncertainty. Published-release maintenance is a separate, explicitly scoped
route: resolve the oldest affected supported release and its existing release
line, start from that line's verified head and target it by PR, then propagate
the repair to main under the integration rules. The historical v0.6.x line was
created from peeled v0.6.0 `a5e969d7ad60cfaaee7fec13cbe1704d4cdb2c52`;
that provenance does not force new iteration work onto the release line.
Entry may create the authorized issue branch and slot, but does not create a
release line without explicit authority. Do not fetch, pull, merge, reset or
push as entry side effects; refresh stale refs only under separate authority.

If `fix/<slug>` already has a registered worktree, reuse that valid location;
do not force a duplicate checkout or relocate old work into the slot. Apply the
same root-containment, ownership and frozen-review rules there. An external
location requires the client to be opened/rebound at a writable root containing
it. If only the branch exists, attach/reuse the designated slot without changing
that branch's history. If both are absent, create them at the verified selected
base. An occupied non-worktree path, unrelated checkout, mismatched repository
or conflicting slot binding is a named blocker; do not delete or repurpose it.

### Entry and issue boundaries

Before any checkout or binding mutation, inspect the live worktree inventory,
slot branch/HEAD, current binding and tracked/untracked changes, then resolve
the exact Bug and relevant active-owner/handoff context through Beads. The actor
name alone cannot distinguish sessions. A missing handoff or conflicting active
session blocks reuse; neither an expired-looking timestamp nor a clean tree
authorizes taking over another actor's checkout.

- Same issue/branch: reuse a compatible binding and existing edits without
  moving or discarding them. Identify edit ownership before product changes;
  dirty content is part of the observed state, not proof of task ownership.
- Different issue: switch only at a clean tracked/untracked boundary after the
  previous repair has completed review, findings, authorized delivery and
  integration/disposition, with no outstanding slot owner or mutable work.
  Explicit suspension/handoff can release an unfinished issue only when its
  exact committed state, pending work and return route are preserved and the
  operator authorizes selecting the other issue. Ordinary entry cannot bypass
  an unfinished boundary. Do not stash, force-switch, reset or clean to pass it.
- Existing branch collision: a branch checked out elsewhere follows reuse above;
  an incompatible binding/path is reported, not overwritten. Never reset an
  existing issue branch to a newer base merely because the selected line moved.
- Late review findings: preserve the next issue's work and ownership. Return to
  the original branch only through its entry command and a clean, released slot;
  verify the reviewed commit/content and rebind its issue identity. A finding
  against an older state requires reassessment against the current issue branch.
  Do not repair it in the next issue's branch or silently checkout detached HEAD.

An authorized entry command permits the safe issue checkout and local binding
writes required above; it grants no delivery or destructive authority. Perform
binding replacement only after the checkout succeeds and the actual path,
branch, common repository and writable-root containment are verified. A partial
failure leaves entry incomplete: preserve the successful operation, report the
missing step and never emit WORKSPACE_READY for a stale binding.

Prepare only this selected workspace's CodeGraph index under the topic-entry
rules. After an issue-branch change, synchronize the slot's own index once before
querying it; never copy another worktree's index. Then emit the shared workflow's
current-token workspace-ready declaration and derive the next Design/Implement
subject from the actual Bug/fix state. Subsequent issue commands carry the
unfenced marker `WORKFLOW_WORKSPACE: agent-deck.fix.<slug>`. An Implementation command
does not create, switch or repair a missing binding; return the corresponding
entry command as its prerequisite.

Exit leaves the checkout, branch and binding intact. Record unfinished work and
release/transfer ownership only through supported Beads handoff. A task closing
does not remove the slot, branch or index; cleanup needs separate authorization.
Hold the checkout frozen through local independent and GitHub review, repair and
verified merge/disposition. Reviewers bind to immutable content and cold context;
the policy creates neither a reviewer process nor delegation authority.

## Merging is a contract topic action

Completing feature work does not merge it. The version-contract topic selects
what to assemble and records that work under its existing `assemble` task.
A typical contract topic also has its contract/documentation closure task:

```text
docs/topics/vX-Y-Z-contract/tasks.md
  assemble
  vX-Y-Z-contract
```

Select whole coherent feature topics. If a feature must ship in independent
slices, resolve that decomposition before assembly rather than silently merging
half of a reviewed topic. Update active membership in the contract topic and its
status projection; do not maintain another membership list in another document.

### Excluding and deferring topics

| Situation | Treatment |
| --- | --- |
| Unmerged topic is not selected | Leave it out of the assembly list and preserve its branch |
| Another topic is promoted first | Change the authorized assembly selection; do not rewrite the deferred topic merely for ordering |
| Already merged work must be excluded | Prepare an explicit removal/revert and later reintroduction plan; do not reset published history or assume exclusion is cost-free |

A revert preserves ancestry but changes effective content. Later reintroduction
may require reverting the revert or new commits; that needs its own scope and
review. Do not claim that a revert makes future delivery impossible, or that
ancestry alone proves the reverted behavior is present.

Plan synchronization of a deferred branch when upstream changes affect its
contracts or assembly readiness. Execute only authorized branch operations,
not a periodic merge solely because time elapsed.

## Merge direction

Distinguish the operation's purpose:

| Operation | Direction |
| --- | --- |
| Propagate a supported-release fix | Oldest affected release line → `main` → applicable feature lines |
| Refresh a feature's integration base | `main` → `feature/<topic>` |
| Assemble a selected feature | `feature/<topic>` → `main`, under the version-contract task |

Do not merge a newer development line into an older release line as a shortcut
for backporting a fix. Start a shared fix at the oldest affected supported line
when applicable, then propagate it with preserved ancestry and explicit scope.
A special backport or alternative history strategy requires an explicit decision.

## Prohibited operations

The default project policy prohibits cross-line rebase, squash, and cherry-pick
because they discard or replace the ancestry used for traceability. Do not use
them to simplify integration without an explicitly authorized policy exception
and the applicable history-rewrite authority.

```bash
git tag --contains <commit>
git log --ancestry-path <commit>..<release-tag>
```

These queries establish ancestry, not semantic equivalence or whether later
commits reverted a feature. Verify effective content separately where required.
Evidence reuse depends on the observed content and assessments, not the merge
strategy's name.

## Pull request delivery

This sequence applies to every pull request into `main`. Traditional work
authorizes each delivery action separately. Multi-agent orchestration uses
the standing grants in `AGENTS.md`. Feature topics follow
[Merging is a contract topic action](#merging-is-a-contract-topic-action)
and the explicit user authorization rule in `AGENTS.md`.

Open one PR into `main` per version-contract member, including its acceptance
fixes, review records, documentation, and archival. Give each independent
`main` defect its own PR and archive the fix record in that PR.

1. Open a PR, including a draft, only after independent review passes and the
   head contains current `origin/main`. A feature PR also requires
   version-contract selection or explicit user authorization to merge that
   topic into `main`. Require a `VERIFIED` evidence gate before opening.
   Permit early opening only for a declared required criterion that specifically
   depends on a GitHub `pull_request` event and cannot be verified locally or via
   `workflow_dispatch`, or for a criterion the user explicitly authorizes
   leaving outstanding when opening the PR. Require passing evidence for every
   other required criterion and a branch otherwise ready for delivery. Keep
   the gate open until all required evidence is in place.
   Do not open a PR, including a draft, to obtain ordinary CI results. After
   independent review passes, run task-level full-package and `-race` checks
   locally. Use `workflow_dispatch` on `ci.yml` as needed for required evidence
   that cannot be obtained locally, such as Linux results or native App and
   extension tests when the task or environment does not permit the necessary
   local builds or test runs. Open the PR directly when the applicable evidence
   makes the gate `VERIFIED`.
   Fetch before opening, before waiting on CI, and before merging. At each
   step the head must contain current `origin/main`. Update a branch that
   this delivery created by rebasing onto `origin/main`, but only when the
   remote tip equals this delivery's last push and no other Beads actor holds a
   claim on the branch. Run `git verify-commit` on every rewritten commit and
   stop unless each one verifies (`%G?` is `G`); only then push with
   `--force-with-lease`. Otherwise update the branch by merging `origin/main`
   into it. CI that ran on a stale base is not evidence; do not wait on it.
   A base update creates a new content state: classify it under Merge
   classification, send any conflict resolution to review, and re-query the
   evidence gate before merge.
   See [Project Rules](project-rules.md) for reusing a passing CI run from an
   already-open PR on the exact commit with the same suite.
2. When the required checks are green, wait for a GitHub review conclusion
   on the current head. ChatGPT Dot normally runs automatically and posts
   under the repository owner's account (for example, "Dot review" or
   "Schumi independent review"). If an automatic review does not appear or a
   new head needs another trigger, you may use `@codex review`. Treat review
   comments as findings, repair them, and wait for the conclusion on the new head.
   Silence or zero unresolved threads does not satisfy the review gate.
3. If the GitHub review cannot run, report it and do not merge. Skip it only
   when the user explicitly exempts that PR, and record the decision.
4. Require a `VERIFIED` evidence gate for the current head before merging.
   Merge with a merge commit (`gh pr merge --merge`). Do not change the
   repository's merge settings. Confirm the merge, then fetch. Fast-forward
   the canonical `main` checkout only when it is clean and no other session
   is using it.

Cross-line rebase stays prohibited under Prohibited operations; updating a
topic or fix branch onto the line it targets is not cross-line.

## Merge classification

Classify the actual references and resulting content, not the topic's position
in an assembly list. Fast-forwardability follows ancestry; it is not restricted
to the first topic assembled.

```bash
git merge-base --is-ancestor <target-ref> <source-ref>
git merge-base --is-ancestor <source-ref> <target-ref>
```

| Class | Content and review treatment | Evidence treatment |
| --- | --- | --- |
| Already integrated / no-op | Record the actual ancestry result; create no artificial merge or review round solely for a no-op | Reuse applicable evidence; still resolve any independently required containing-unit boundary |
| Fast-forward | Target advances to the source's existing tree; do not assume the source was reviewed merely because the move is fast-forwardable | Reuse only evidence valid for that exact target; resolve missing evidence without automatically rerunning all checks |
| Three-way, no textual conflict | Review the integration interactions under project policy; no textual conflict is not proof of behavioral compatibility | Evaluate the result's integration criteria and reuse unaffected child evidence |
| Three-way, with conflict resolution | Review the resolution and affected interactions; route new design decisions through their authorized design/review boundary | Bind evidence to the final result and record the relevant parent identities and impact assessments |

Inspect the actual result tree instead of declaring that every merge necessarily
creates different content. A three-way operation still follows its integration
review policy even when some or all result content already has reusable evidence.

## Integration review scope

Review newly introduced interactions and conflict resolutions. Reuse valid
parent reviews; do not reopen unchanged, already covered behavior merely because
it participated in a merge. Conversely, a historical parent PASS does not waive
review of behavior whose assumptions the integration changed.

Use changed-file overlap as a locator, not the complete scope definition. Include
consumers of changed interfaces, configuration/data-contract interactions, and
hand-written resolutions even when Git reports no same-file conflict.

```bash
merge_base=$(git merge-base <source-ref> <target-ref>)
git diff --name-only "$merge_base" <source-ref>
git diff --name-only "$merge_base" <target-ref>
git diff --diff-filter=U --name-only
```

Name the reviewed interactions and excluded unchanged subjects, with pointers to
the evidence covering those exclusions. Do not declare an entire integration safe
solely from an empty textual-conflict list or a successful merge command.

## Where integration work is recorded

Version assembly uses the version-contract topic's `assemble` task and record:

```text
docs/topics/vX-Y-Z-contract/reviews/assemble.md
```

Append rounds for that subject without replacing another record's history.
Feature-base synchronization remains scoped to the affected feature and its
authorized integration record; do not record an unrelated branch operation as
though it were an assembly into the current release.

## Review record shape

Use the shared Skill's full Review/Re-review format and
[Review Records](review-records.md). Add integration metadata within that format:

- Target/source reference names and their pre-operation commit/tree identities.
- Actual result commit/tree or scoped uncommitted candidate identity.
- Operation class: no-op, fast-forward, clean three-way, or conflict resolution.
- Changed interfaces, consuming paths, conflict resolutions, and covered exclusions.

A fast-forward has old/new ref states, not a newly created two-parent merge commit.
Record actual parents for a merge commit rather than inventing parents for every
operation. Preserve record-local round numbering and original review history.

## Integration evidence

Follow [Evidence](evidence.md) and the shared profile; do not add schema or relation
kinds as part of integration. Resolve the applicable integration WorkUnit from
the project hierarchy rather than overwriting a task WorkUnit's identity or kind.

Create or resolve ContentState records for the relevant parents and result.
For the Neo4j gate, supply `namespace`, `work_unit_id`, and `target_content_state`;
these last two values are stable node IDs. The Git tree is content metadata,
not a replacement for the target ContentState ID.

Use canonical Change, Evidence, and ImpactAssessment records and the profile's
permitted relationships for lineage. Do not invent a generic parent edge merely
because every relationship shares the `CEv1Relation` storage type.

Historical observations remain facts about their original states. Their reuse
for an integration target is a separate judgment: assess candidate impacts,
preserve valid dependencies, and reject invalidated or unresolved evidence.
A merge neither invalidates everything automatically nor guarantees that all
parent evidence remains applicable.

For a different target state, use supported target-bound roll-up evidence after
scope-aware assessment; retain child observations in their original states.
Do not relabel old evidence or rerun every child check merely to reach a new gate.
An integration VERIFIED result establishes its required integration criteria,
not feature completeness, release authorization, or full release readiness.

## Contract changes and consumer responsibility

The side changing a contract must enumerate and update consumers that exist in
its relevant supported context. Integration is not a way to hide a consumer
omitted from an approved task's scope.

Before assembling a deferred feature, assess the current target contracts and
adapt affected consumers under the proper task/design authority. Do not require
an earlier release to have anticipated unknown future values, or silently turn
merge authorization into permission for a new product decision.

## Where documents live

Retain the distinction between canonical coordination documents and code-bound
records, while recording the actual branch and content identity for each claim:

| Document | Location responsibility |
| --- | --- |
| `AGENTS.md`, `.agent-instructions/*` | `main` holds the integrated baseline; prepare explicitly authorized rule changes in the selected worktree for PR/integration |
| Stable index, project status | Integrated project view on `main`; update under their own topology, integration, or planning scope, not for each feature task |
| Topic requirements, UX, architecture, decomposition | Belong to the topic branch after topic entry; existing history on `main` is inherited without rewriting it |
| Task/integration review of branch code | Stored with or explicitly bound to that code's reviewed state |
| Document review | Bound to the reviewed document and any dependent specimen, not to an unrelated branch's latest round |
| Shipped behavior in specifications/manuals | Reconciled with the implementation being delivered |

A path existing on two branches is not permission to combine their current state
or round history. Identify which branch/state a review, matrix, or handoff refers
to. Topic documents grant neither implementation authority nor release membership
by themselves.

## Patching a released version

1. Resolve the oldest affected supported release and the exact tag/base commit.
2. Create or select the authorized `release/vX.Y.x` line; do not branch from newer
   `main` content merely for convenience.
3. Follow the confirmed bug lane. Lane A uses its fix record and independent
   review; a new contract decision follows the appropriate topic progression.
4. Resolve the required evidence, authorize delivery, and run the existing
   commit/push/preflight/tag/publication checkpoints for that exact candidate.
5. Plan and execute authorized forward propagation to `main` and affected feature
   lines, classifying each operation and retaining outstanding handoff work.
6. Retain or remove the patch branch only under its authorized lifecycle.

## Releasing

Normal assembled-version tags are created from the authorized `main` candidate;
supported-release patch tags may be created from the authorized release line.
Do not move a patch onto `main` merely to satisfy an inaccurate "all tags on main"
rule. In either case, identify the exact commit and its required preflight and
release evidence before publishing.

Feature selection belongs to the version-contract assembly decision. Review PASS
or CEv1 VERIFIED does not authorize a tag, release channel, push, or publication.
The actual workflow files and Project Rules define their required checks and
separate authorization boundaries.

## Auditing a version

Use commit ancestry, effective content, scoped review records, and evidence
together:

```bash
git log --oneline <previous-tag>..<release-tag>
git tag --contains <commit>
```

Locate the feature/fix records, the contract topic's assembly and closure records,
and the release evidence through their current or archived pointers. Bind each
claim to its actual reviewed content; resolve the ContentState ID before querying
CEv1 rather than passing a tree hash as though it were that ID.

Check reversions or later changes when the question is whether behavior ships,
not merely whether an original commit is an ancestor. Do not infer a missing
feature from an absent working-tree document without checking its branch/archive.

## Archival

[Documentation Workflow](../docs/documentation-workflow.md) owns retirement and
archive-index rules. Retire each subject only when its required lifecycle boundary
is satisfied; do not impose a competing blanket requirement that every feature
and version-contract topic retire simultaneously.

Keep integration records with their owning contract/topic record and preserve
pointers to feature records that retired earlier. If integration introduced
approved behavior not described by a source topic, record its ownership,
contract, review, and evidence so it remains discoverable in the version audit.

Historical branch-model rationale and the v0.5.0 transition assumptions remain
available in commit `36e4b0e87f0ac0eda603e022afd52db26517a043`, file
`.agent-instructions/branching.md`; they are not current remote configuration.

Creating/deleting branches, merging, rewriting history, pushing, tagging,
publishing, or changing branch protection retains its explicit authorization
boundary. This document does not execute or authorize those actions by itself.

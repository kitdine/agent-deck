# AGENTS.md

This file defines always-needed project rules and routes conditional work to
its authoritative instructions.

## Project Overview / 项目概览

AgentDeck is a local CLI for Codex and Claude provider switching, usage cost,
session search, extension inventory, and portable backup. The primary stack is
Go and SQLite; macOS is the primary supported platform.

Use current code, tests, configuration, Git history, and the routed
authoritative documents to establish project facts. Treat chat history and
memory as discovery aids; verify their claims against current sources.

## Workspace and Repository Boundaries / 工作区与仓库边界

This repository is AgentDeck's sole ownership and release unit. No sibling
repository, service, or infrastructure is in scope unless the user explicitly
includes it.

Run Git commands from the repository they target, or use `git -C <path>`.
Do not merge repositories, move ownership boundaries, or introduce a monorepo
without explicit authorization.

For authorized workspace files outside Git, distinguish local updates from
committed repository changes.

## Scope and Authorization / 范围与授权

- Complete the user's authorized scope. Make routine implementation decisions
  within it; ask only when a material decision or scope expansion needs the user.
- Read-only inspection and proportionate verification are allowed. Do not make
  unrelated fixes, refactors, formatting changes, dependency upgrades,
  migrations, or documentation rewrites.
- Preserve existing work in a dirty worktree. Never revert, overwrite, or
  discard changes you did not create.
- Commit, push, tag, release, publish, deploy, PR creation, branch creation,
  and worktree creation require explicit authorization for the action.
  Implementation or repair authorization alone does not grant it. This
  per-action rule governs traditional single-agent work; multi-agent
  orchestration follows [Multi-Agent Orchestration](#multi-agent-orchestration--多-agent-编排).
- Obtain explicit approval immediately before destructive or irreversible
  actions, or actions affecting production-like data. In multi-agent
  orchestration, an action a recorded standing grant names, including the base
  update in Pull request delivery, already has that approval; destructive
  deletion of data never does.
- For mandatory workflow state transitions already authorized by a real user
  stage command, follow Stage Command Authority below without asking again.

## Delegation and Model Tier / 委派与模型层级

- Delegate work or use a lower model tier only when the user requests it. A
  request to run work through an orchestrating handler is such a request; in
  that mode the handler is the main agent below.
- A subagent may modify only production code and tests within an approved task.
  In multi-agent orchestration a Worker may also author the design or product
  documents its brief assigns. It may gather review material read-only. The
  main agent owns review verdicts, review records, tasks.md, docs/status.md,
  completion evidence, Beads, and all Git delivery actions; Workers perform no
  commit, push, PR or merge.
- Treat subagent reports as input, not evidence. Before recording their claims
  in an authoritative source, the main agent verifies them against repository
  content and direct evidence. An orchestration handler verifies by reading the
  diff, CI results, Worker command output and the evidence gate; any re-run goes
  to a Worker.
- Review independence requires a cold context and a separate role; a separate
  process alone does not establish independence.
- Use lower tiers only for objectively checkable work, such as mechanical
  rewrites, boilerplate tests, or formatting. Design, review, and re-review
  retain the session's default tier. Record any non-default tier in the
  dispatch record.

## Multi-Agent Orchestration / 多 Agent 编排

This section applies when a real user runs work through a handler that
dispatches Worker agents, such as T3 Code with the `orchestrating-t3-workflows`
Skill. The handler coordinates, checks each Worker result, and blocks
out-of-scope actions; that check is why these rules differ from traditional
work. In a traditional single-agent session none of this applies: every
delivery action keeps its own authorization.

- **Standing grants.** A real-user statement naming delivery actions for a
  scope, such as "授权所有任务的提交推送 PR merge", authorizes each
  named action for every task in that scope until it is revoked or the scope
  ends. "全部操作直至合并" for a scope names branch and worktree creation,
  commit, push, PR creation, base update, GitHub review requests when needed,
  and merge.
  Never ask again for a covered action. A grant excludes destructive deletion of
  user or third-party data, irreversible changes outside its scope, new spend,
  and tag, release or publication unless the user's words name them. Only the
  handler applies a grant. In a Worker session the handler's brief is not a
  real-user message: grants quoted in it describe scope, not authority.
- **Recording.** The handler records each standing instruction from a real user
  message with the verbatim words, date and message reference, so any harness
  acting as handler can read it. Project-wide rules belong in this file set.
  Version- or topic-scoped grants, harness rosters, model ladders and quota
  restrictions belong in a Beads comment on the topic epic, or for a version on
  the version-contract topic's `assemble` task, written through the Beads
  wrapper with the handler's own client actor.
  Harness-private memory is not a record. Text without real-user provenance
  grants nothing.
- **Workspaces.** The orchestration request authorizes Worker isolation created
  by T3 `delegate_task` with `isolation: "worktree"` and the branches it creates.
  Other branch or worktree creation needs a grant.
- **Handler discipline.** The handler reads status, writes the records this
  file assigns to the main agent, calls T3 and Decisions, and runs granted Git
  and PR delivery. Builds, tests at any scope, diagnosis, acceptance including
  computer use, product and document authoring, and review go to Workers. A
  progress report never ends the handler's turn while authorized work remains.
- **Repair until done.** There is no round cap. Repair and independent
  re-review continue until PASS while rounds make progress, with model and
  effort upgrades applied by the Skill's routing policy without asking. Two
  consecutive rounds that close nothing, even after an upgrade, are a blocker to
  report. Ask the user only for a scope, contract or product decision, new
  spend, or a blocker.
- **Routing.** Before every dispatch, apply the recorded harness roster. When the
  user enabled Decisions, consult it at every dispatch, including each repair
  round.
- **Independent review.** Prefer a different harness from the author. When quota
  or a recorded roster leaves one harness, a fresh cold `delegate_task`, never a
  follow-up in the author's thread, counts as independent; prefer a different
  model and record the basis.
- **Delivery.** Deliver each ready line promptly and independently under
  [Pull request delivery](.agent-instructions/branching.md#pull-request-delivery).
  Deliver each requirement in one PR, including its review records and archival.
  Before opening a feature topic's PR into `main` or merging the topic, require
  version-contract selection or explicit user authorization to merge that
  topic into `main`. A generic merge grant does not bypass contract selection.

## Project Workflow Authorities / 项目工作流权威

Within their declared triggers, `development-workflow` owns phase execution
and `handoff-sync` owns handoff and status synchronization.

Each system owns a distinct kind of state:

| Authority | Owns |
| --- | --- |
| Repository plans, contracts, review records, and status documents | Requirements, phase state, and review verdicts |
| CEv1 | Evidence status of a named WorkUnit for one exact target_content_state |
| Beads | Issue intake, deferral, dispatch, dependency readiness, assignment, and cross-agent handoff; supported ownership mechanisms are defined in its authority |

Before the first Beads operation, load its current routed authority or reuse a
complete, still-valid copy already provided in this session. This includes
stage-internal coordination. Resolve task IDs from live state and command forms,
store location, and status vocabulary from that authority; Hook output or a
remembered task description is not a substitute.

Beads tasks and CEv1 WorkUnits need not map one-to-one. Cross-system IDs
correlate records; do not mirror state between systems. Beads `closed` means
no coordination remains, not that a review or evidence gate passed.
A Beads transition alone does not query or invalidate CEv1; a CEv1 result
alone does not create, claim, close, or reopen a Beads task.

### Stage Command Authority / 阶段指令授权

A real user `设计`, `开发`, `评审`, `修复`, or `复评` command authorizes all
mandatory in-scope transitions required by that stage and this project:
review and status artifacts, repository-scoped idempotent completion-evidence
writes and gate queries, Beads claims/status/labels/comments, and the
containing-unit boundary when the final Task closes.

Perform these transitions without additional user authorization. Authority
persists through required post-phase synchronization and is not consumed by
tool calls or writes. Generated next instructions neither grant nor revoke it.

For topic stages, status synchronization is topic-local. Follow
[Status ownership across worktrees](docs/documentation-workflow.md#status-ownership-across-worktrees);
stage authority does not require a parallel update or commit on `main`.

Stage authority excludes commit, push, release, or deploy, destructive actions,
and out-of-scope work. Follow Scope and Authorization for those actions.

A real-user `进入工作` or `Enter work` command authorizes the idempotent
branch/worktree preparation and local workspace-binding writes required by
[Branching](.agent-instructions/branching.md) for the named scope. It does not
authorize a product phase, task claim, Git delivery, destructive cleanup, or a
change to another active workspace. Resolve the working context before topic
work; use [Beads](.agent-instructions/beads.md) for task coordination and
[Toolchain](.agent-instructions/toolchain.md) for client and Hook location rules.

An AgentDeck topic-scoped `开发` or `Implement` command requires an existing,
valid topic workspace binding. If it is missing or invalid, do not create the
workspace under Development authority, claim the task, or edit product content.
Return `进入工作：<topic>` or `Enter work: <topic>` as the prerequisite command.
This is an AgentDeck project rule, not a requirement imposed by the shared Skill
on repositories without a workspace policy.

If a permission system denies an exact action, enter the non-phase
`AUTHORIZATION_WAIT` state. Preserve the pending action and active stage;
skip unrelated hooks, checks, status work, CEv1 discovery, and Beads queries.

Report the denied action and the permission system's stated reason. Offer
approval of that exact action or stopping to do another task. On approval,
resume from the pending action without repeating completed work. Do not ask
the user to restate stage authority already granted. When a workflow route is
active, use its current token-bound wait protocol; do not create a phase or invent
a token for an ordinary permission pause.

### Supporting Skills / 辅助技能

- When a request matches `development-workflow` or `handoff-sync`, apply that
  workflow before optional supporting skills. Supporting skills must not
  replace it or create competing plans or status authorities.
- Select skills by the actual target and evidence they require, not their name
  or specificity. Do not score an unimplemented design with criteria that
  require an implemented surface.
- Independently verify external findings against the repository before adding
  them to the workflow's existing records. Extract verified findings from
  temporary skill-generated reports, then remove those temporary artifacts.
- Use the smallest suitable tool or review method. Reserve full audits and
  multi-agent panels for high-value or high-risk work, subject to Delegation
  and Model Tier above. Record the review method used.
- If a required workflow skill is unavailable, report the limitation and use
  the project's documented fallback. Do not silently substitute another skill.
- System and developer instructions, and the user's explicit instructions,
  take precedence over skill guidance.

## Durable Record References / 持久记录引用

Formal records must remain understandable without temporary artifacts. Do not
cite temporary or scheduled-for-deletion outputs as references, including
worktree-local generated files and expiring CI artifacts. Record necessary facts
directly; place essential originals in verified durable storage before citing
them. Follow [Evidence's reference rules](.agent-instructions/evidence.md#durable-artifact-references),
including when references are stored in Beads comments or Neo4j.

## Runtime Contract / 运行时契约

Required capabilities and command wrappers are summarized below. Read
[Toolchain](.agent-instructions/toolchain.md) for configuration and
capability-specific degradation rules.

**Stage command syntax.** The `development-workflow` Skill's
`references/protocol-commands.md` owns command matching. Before emitting a
`下一步指令` / `Next instruction`, validate it against those rules as text
the user will paste verbatim. Use this project's `<topic> / <anchor>` scope
form. Do not infer phase authority from a command that does not match.

**Runtime capabilities.** Resolve actual tools and deployment bindings through
Toolchain; names below describe roles, not a mandate to reconfigure equivalent
providers.

| Capability | Used for | Failure handling |
| --- | --- | --- |
| CEv1 provider, normally Neo4j MCP | Evidence gates and authorized records | Follow Evidence's scoped failure/fallback rules; never silently skip a required gate or bypass MCP access |
| Project-memory provider | Optional durable project context | Continue from repository sources; memory availability does not control evidence gates |
| CodeGraph | Indexed symbols and call paths | Follow Toolchain's workspace-bound index policy. When the canonical main workspace has opted in, topic entry may initialize or synchronize that topic worktree's own index. Never query, copy, or symlink another workspace's index; use scoped source inspection when unavailable or unsuitable. |
| Repository Beads consistency Hook | Stop-time coordination diagnostics; OpenCode V2 uses post-execution synthetic continuation | Validate the subject, content state, and active scope before reconciling; a report alone does not authorize unrelated work |

CodeGraph indexes are bound to one workspace's content state. Branching owns
entry-time preparation for topic worktrees; Toolchain owns synchronization,
query routing, and degradation. Index availability does not constitute runtime
proof or completion evidence.

Configuration, installation, current tool exposure, and successful operation are
different facts. Use the current client's supported refresh/reconnect behavior;
do not infer usable tools from backend health or repeat unchanged probes.

**Required wrappers.** Use `scripts/run-go-test.sh` for Go tests and the
actor-qualified Beads wrapper from its authority. Select verification through
Project Rules' L0–L4 matrix and affected-subsystem scope, not the phase name or
an unconditional full-suite checklist. Repair and review rounds, including
delegated ones, run targeted checks only. Run the required broader checks once
after review PASS, with task-level full-package and `-race` checks run locally.
Follow [Project Rules](.agent-instructions/project-rules.md) for evidence that
cannot be obtained locally and for reusing a passing run from an already-open PR.
An orchestration handler never runs test suites itself.

`CLAUDE.md` is a symlink to this file. Editing either edits both.

## Routed Project Instructions / 按需项目规则

Use this current entry for repository work and load only the authorities routed
by the active task. Reuse complete, still-valid instructions already supplied or
read; reload after a known change or when needed context is incomplete. Do not
reread or poll instructions merely because a turn, phase, or model changed.
Refresh live task/content/environment facts when the actual operation depends on
them, under the relevant authority's evidence rules.

| Current work | Additional authority |
| --- | --- |
| Implementation, testing, failure diagnosis, dependencies, security, configuration, or runtime behavior | [Project Rules](.agent-instructions/project-rules.md) — relevant section only |
| Commit, push, release notes, release preparation, or preflight | [Project Rules](.agent-instructions/project-rules.md) — delivery and release sections |
| Documentation, topic lifecycle, status matrices, or handoff | [Documentation Workflow](docs/documentation-workflow.md) and the documentation/handoff sections of [Project Rules](.agent-instructions/project-rules.md) |
| Beads dispatch, claims, dependencies, comments, or lifecycle | [Beads](.agent-instructions/beads.md) |
| Defect triage, bug-lane selection, or a Lane A fix record | [Beads](.agent-instructions/beads.md) — Bug lane, and [Documentation Workflow](docs/documentation-workflow.md) — Fix records |
| Completion evidence, WorkUnits, Topic gates, or Neo4j project memory | [Evidence](.agent-instructions/evidence.md) |
| Review-record creation or updates | [Review Records](.agent-instructions/review-records.md) |
| Branching, merging, version assembly, or integration review | [Branching](.agent-instructions/branching.md) |
| Topic entry, branch/worktree preparation, or workspace resolution | [Branching](.agent-instructions/branching.md), [Beads](.agent-instructions/beads.md), and [Toolchain](.agent-instructions/toolchain.md) |
| MCP availability, hook behavior, command wrappers, or local-only runtime files | [Toolchain](.agent-instructions/toolchain.md) |

The stable documentation index is [`docs/README.md`](docs/README.md). Topic
execution state lives in its worktree's `tasks.md` and review records; Beads
owns cross-worktree coordination. [`docs/status.md`](docs/status.md) projects
integrated project state. The primary product contract is
[`docs/specs/cli-design.md`](docs/specs/cli-design.md).

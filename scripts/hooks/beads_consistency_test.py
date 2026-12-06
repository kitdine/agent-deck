from __future__ import annotations

import importlib.util
import io
import json
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock


SCRIPT = Path(__file__).with_name("beads-consistency.py")
ROOT = SCRIPT.parents[2]
SPEC = importlib.util.spec_from_file_location("beads_consistency", SCRIPT)
assert SPEC is not None and SPEC.loader is not None
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)


class ProjectWorkspacePolicyTest(unittest.TestCase):
    def test_opencode_actor_is_client_bound_not_model_or_hook_identity(self) -> None:
        beads = (ROOT / ".agent-instructions/beads.md").read_text(encoding="utf-8")
        toolchain = (ROOT / ".agent-instructions/toolchain.md").read_text(encoding="utf-8")
        self.assertIn("| OpenCode, with any model/provider | `opencode` |", beads)
        self.assertIn('env BEADS_ACTOR=opencode "$beads_cli" list --status in_review --json', beads)
        self.assertIn("not `codex`", beads)
        self.assertIn("not `claude-code`", beads)
        self.assertIn("That internal audit identity is not an agent task-owner", beads)
        self.assertIn("Do not rename or transfer existing", beads)
        self.assertIn("OpenCode uses `BEADS_ACTOR=opencode`", toolchain)

    def test_development_requires_project_entry_without_global_skill_mandate(self) -> None:
        agents = (ROOT / "AGENTS.md").read_text(encoding="utf-8")
        branching = (ROOT / ".agent-instructions/branching.md").read_text(
            encoding="utf-8"
        )
        for text in (agents, branching):
            self.assertIn("进入工作：<topic>", text)
            self.assertIn("task claim", text)
        self.assertIn("AgentDeck project rule", agents)
        self.assertIn("shared Skill", agents)


class SessionScopeTest(unittest.TestCase):
    def setUp(self) -> None:
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        (self.root / ".agent-instructions").mkdir()
        (self.root / ".agent-instructions/beads.md").write_text("test contract\n")
        self.enterContext(mock.patch.dict(MODULE.os.environ, {
            "AGENTDECK_BEADS_HOOK_STATE_DIR": str(self.root / "state")
        }))
        self.enterContext(mock.patch.object(MODULE, "repo_root", return_value=self.root))

    def event(self, kind: str, *, session: str = "a", runtime: str = "codex",
              turn: str = "1", prompt: str = "") -> tuple[int, str, str]:
        data = {"hook_event_name": kind, "session_id": session, "turn_id": turn, "prompt": prompt}
        stdout, stderr = io.StringIO(), io.StringIO()
        with (
            mock.patch.object(sys, "argv", [str(SCRIPT), "--runtime", runtime]),
            mock.patch.object(sys, "stdin", io.StringIO(json.dumps(data))),
            mock.patch.object(sys, "stdout", stdout),
            mock.patch.object(sys, "stderr", stderr),
        ):
            code = MODULE.main()
        return code, stdout.getvalue(), stderr.getvalue()

    def select(self, **kwargs: str) -> None:
        with mock.patch.object(MODULE, "selected_scope", return_value={"topic": "current", "subject": "tasks.md"}):
            self.event("UserPromptSubmit", prompt="评审：current / tasks.md", **kwargs)

    def test_current_scope_reports_in_all_runtimes(self) -> None:
        for runtime in ("codex", "claude", "opencode"):
            with self.subTest(runtime=runtime):
                self.select(runtime=runtime)
                with mock.patch.object(MODULE, "findings", return_value=["current mismatch"]) as scan:
                    code, out, err = self.event("Stop", runtime=runtime)
                scan.assert_called_once()
                self.assertEqual(scan.call_args.kwargs['scope'], {"topic": "current", "subject": "tasks.md"})
                if runtime == "codex":
                    self.assertEqual(code, 2)
                    self.assertIn("current mismatch", err)
                else:
                    self.assertEqual(json.loads(out)['decision'], "block")

    def test_workspace_binding_redirects_prompt_and_stop_scan(self) -> None:
        workspace = self.root / "workspace"
        (workspace / ".agent-instructions").mkdir(parents=True)
        (workspace / ".agent-instructions/beads.md").write_text("workspace\n")
        scope = {"topic": "current", "subject": "tasks.md"}
        with (
            mock.patch.object(MODULE, "selected_workspace_root", return_value=workspace),
            mock.patch.object(MODULE, "selected_scope", return_value=scope),
            mock.patch.object(MODULE, "repository_identity", return_value="repo"),
        ):
            self.event(
                "UserPromptSubmit",
                prompt="评审：current / tasks.md\nWORKFLOW_WORKSPACE: current",
            )
        with (
            mock.patch.object(MODULE, "repository_identity", return_value="repo"),
            mock.patch.object(MODULE, "findings", return_value=["current mismatch"]) as scan,
        ):
            self.assertEqual(self.event("Stop")[0], 2)
        self.assertEqual(scan.call_args.args[0], workspace.resolve())

    def test_other_session_runtime_and_old_turn_cannot_borrow_scope(self) -> None:
        self.select()
        with mock.patch.object(MODULE, "findings") as scan:
            self.event("Stop", session="b")
            self.event("Stop", runtime="claude")
            self.event("Stop", runtime="opencode")
            self.event("Stop", turn="old")
            scan.assert_not_called()

    def test_unmatched_new_task_clears_old_scope(self) -> None:
        self.select()
        with mock.patch.object(MODULE, "selected_scope", return_value=None):
            self.event("UserPromptSubmit", turn="2", prompt="Explain a different problem")
        with mock.patch.object(MODULE, "findings") as scan:
            self.event("Stop", turn="2")
            scan.assert_not_called()

    def test_continue_preserves_scope_with_new_turn(self) -> None:
        self.select()
        self.event("UserPromptSubmit", turn="2", prompt="继续")
        with mock.patch.object(MODULE, "findings", return_value=["still missing"]):
            self.assertEqual(self.event("Stop", turn="2")[0], 2)

    def test_identical_content_is_reported_once_but_changed_content_is_new(self) -> None:
        self.select()
        with mock.patch.object(MODULE, "findings", return_value=["missing dispatch"]):
            self.assertEqual(self.event("Stop")[0], 2)
            self.assertEqual(self.event("Stop"), (0, "", ""))
            path = self.root / "docs/topics/current/tasks.md"
            path.parent.mkdir(parents=True)
            path.write_text("changed content\n")
            self.assertEqual(self.event("Stop")[0], 2)

    def test_unrelated_dirty_file_does_not_change_fingerprint(self) -> None:
        scope = {"topic": "current", "subject": "tasks.md"}
        before = MODULE.report_fingerprint(self.root, scope, ["missing"])
        path = self.root / "docs/topics/other/tasks.md"
        path.parent.mkdir(parents=True)
        path.write_text("unrelated\n")
        self.assertEqual(before, MODULE.report_fingerprint(self.root, scope, ["missing"]))

    def test_unknown_router_is_nonblocking(self) -> None:
        with mock.patch.dict(MODULE.os.environ, {"AGENTDECK_WORKFLOW_HOOK": str(self.root / "missing.py")}):
            self.assertIsNone(MODULE.selected_scope("评审：current / tasks.md", "codex"))

    def test_workspace_root_comes_from_shared_router_binding(self) -> None:
        workspace = self.root / "bound"
        (workspace / ".agent-instructions").mkdir(parents=True)
        (workspace / ".agent-instructions/beads.md").write_text("bound\n")
        router = self.root / "workflow_router.py"
        router.write_text(
            "def workspace_binding_for_prompt(prompt, event_root):\n"
            f"    return ({{'workspace_path': {str(workspace)!r}}}, None)\n"
        )
        with mock.patch.dict(
            MODULE.os.environ, {"AGENTDECK_WORKFLOW_HOOK": str(router)}
        ):
            self.assertEqual(
                MODULE.selected_workspace_root(
                    "评审：current / tasks.md\nWORKFLOW_WORKSPACE: current",
                    "codex",
                    self.root,
                ),
                workspace,
            )

    def test_invalid_persisted_scope_cannot_escape_repository(self) -> None:
        for scope in ({"topic": "../other", "subject": "tasks.md"},
                      {"topic": "current", "subject": "../../secret.md"},
                      {"topic": "fix", "subject": ""}, {"topic": "current"}):
            self.assertFalse(MODULE.valid_scope(scope))

    def test_session_identity_includes_repository(self) -> None:
        event = {"session_id": "same"}
        self.assertNotEqual(MODULE.session_state_path(self.root / "one", event, "codex"),
                            MODULE.session_state_path(self.root / "two", event, "codex"))

    def test_turn_identity_uses_runtime_field_precedence(self) -> None:
        event = {"turn_id": "turn", "prompt_id": "prompt"}
        self.assertEqual(MODULE.event_turn(event, "codex"), "turn")
        self.assertEqual(MODULE.event_turn(event, "claude"), "prompt")
        self.assertEqual(MODULE.event_turn(event, "opencode"), "prompt")
        self.assertIsNone(MODULE.event_turn({"turn_id": 123}, "codex"))

    def test_explicit_audit_is_nonblocking_without_session_state(self) -> None:
        output = io.StringIO()
        with (
            mock.patch.object(sys, "argv", [str(SCRIPT), "--runtime", "codex", "--audit"]),
            mock.patch.object(sys, "stdout", output),
            mock.patch.object(MODULE, "findings", return_value=["outside current work"]),
        ):
            self.assertEqual(MODULE.main(), 0)
        self.assertEqual(json.loads(output.getvalue()), {"notes": ["outside current work"]})

    def test_fixed_then_reintroduced_mismatch_is_reported_again(self) -> None:
        self.select()
        with mock.patch.object(MODULE, "findings", side_effect=[["missing"], [], ["missing"]]):
            self.assertEqual(self.event("Stop")[0], 2)
            self.assertEqual(self.event("Stop")[0], 0)
            self.assertEqual(self.event("Stop")[0], 2)

    def test_subject_scope_excludes_other_tasks_in_same_topic(self) -> None:
        scope = {"topic": "current", "subject": "alpha"}
        self.assertTrue(MODULE.in_scope("docs/topics/current/reviews/alpha.md", scope))
        self.assertFalse(MODULE.in_scope("docs/topics/current/reviews/beta.md", scope))
        self.assertFalse(MODULE.in_scope("docs/topics/other/reviews/alpha.md", scope))

    def test_opencode_uses_installed_parser_without_executing_phase_hook(self) -> None:
        parser = self.root / ".agentdeck/hooks/development-workflow/workflow_hook.py"
        parser.parent.mkdir(parents=True)
        parser.write_text(
            "INVOCATION_PREFIXES = ()\n"
            "COMMAND_ROUTES = {'评审': 'REVIEW'}\n"
            "def route_prompt(prompt):\n"
            "    return 'REVIEW' if prompt.startswith('评审：') else None\n"
        )
        with (
            mock.patch.object(Path, "home", return_value=self.root),
            mock.patch.dict(MODULE.os.environ),
        ):
            MODULE.os.environ.pop("AGENTDECK_WORKFLOW_HOOK", None)
            self.assertEqual(MODULE.selected_scope("评审：current / tasks.md", "opencode"),
                             {"topic": "current", "subject": "tasks.md"})
            self.assertIsNone(MODULE.selected_scope("Explain hooks", "opencode"))


class ReviewTaskOwnershipTest(unittest.TestCase):
    def setUp(self) -> None:
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        for topic in ("alpha", "beta"):
            base = self.root / "docs/topics" / topic
            (base / "reviews").mkdir(parents=True)
            (base / "tasks.md").write_text("| 1 | `build` | [x] | [ ] |\n")
            (base / "reviews/build.md").write_text("Verdict: PASS\nCompletion gate: VERIFIED\n")

    def task(self, topic: str, *, structured: bool = True) -> dict:
        task = {"id": f"{topic}-build", "title": "任务：build",
                "description": f"Implement docs/topics/{topic}/tasks.md; dependency: docs/topics/alpha/architecture.md."}
        if structured:
            task['dependencies'] = [{"id": f"{topic}-decomposition", "title": f"文档：{topic} / tasks.md", "dependency_type": "blocks"}]
        return task

    def diagnose(self, tasks: list[dict], *, scope: bool = True) -> list[str]:
        def query(args, deadline):
            return tasks if args == ['list', '--status', 'in_review'] else []
        with (
            mock.patch.object(MODULE, 'changed_paths', return_value=['docs/topics/alpha/reviews/build.md']),
            mock.patch.object(MODULE, 'bd_json', side_effect=query),
        ):
            return MODULE.findings(self.root, 123.0, scope={'topic':'alpha', 'subject':'build'} if scope else None)

    def test_cross_topic_references_cannot_override_unique_structured_owner(self) -> None:
        alpha, beta = self.task('alpha'), self.task('beta')
        for tasks in ([alpha, beta], [beta, alpha]):
            for scope in (True, False):
                notes = self.diagnose(tasks, scope=scope)
                self.assertEqual(len(notes), 1)
                self.assertIn('alpha-build (alpha)', notes[0])
                self.assertNotIn('beta-build', notes[0])

    def test_description_only_reproducer_has_no_proven_owner(self) -> None:
        alpha, beta = self.task('alpha', structured=False), self.task('beta', structured=False)
        for tasks in ([alpha, beta], [beta, alpha]):
            self.assertEqual(self.diagnose(tasks), [])

    def test_multiple_decomposition_owners_and_duplicate_subjects_are_ambiguous(self) -> None:
        alpha = self.task('alpha')
        alpha['dependencies'] += self.task('beta')['dependencies']
        self.assertEqual(self.diagnose([alpha]), [])
        first, second = self.task('alpha'), self.task('alpha')
        second['id'] = 'another-alpha-build'
        for tasks in ([first, second], [second, first]):
            self.assertEqual(self.diagnose(tasks), [])

    def test_decomposition_must_actually_contain_the_task_anchor(self) -> None:
        (self.root/'docs/topics/alpha/tasks.md').write_text('| 1 | `different` | [ ] | [ ] |\n')
        self.assertEqual(self.diagnose([self.task('alpha')]), [])

    def test_list_candidate_loads_its_own_structured_detail(self) -> None:
        candidate = self.task('alpha', structured=False)
        with mock.patch.object(MODULE, 'bd_json', return_value=[self.task('alpha')]) as query:
            self.assertEqual(MODULE.implementation_subject(self.root, candidate, 123.0), ('alpha', 'build'))
        query.assert_called_once_with(['show', 'alpha-build'], 123.0)

    def test_wrong_detail_or_unavailable_provider_does_not_invent_ownership(self) -> None:
        for response in (None, [], [self.task('beta')], [self.task('alpha'), self.task('beta')]):
            with mock.patch.object(MODULE, 'bd_json', return_value=response):
                self.assertIsNone(MODULE.implementation_subject(self.root, self.task('alpha', structured=False), 123.0))


class BeadsConsistencyHookTest(unittest.TestCase):
    def test_stop_without_session_scope_does_not_scan_repository(self) -> None:
        event = {"hook_event_name": "Stop", "session_id": "unrelated-session"}
        with (
            tempfile.TemporaryDirectory() as directory,
            mock.patch.dict(MODULE.os.environ, {"AGENTDECK_BEADS_HOOK_STATE_DIR": directory}),
            mock.patch.object(sys, "argv", [str(SCRIPT), "--runtime", "codex"]),
            mock.patch.object(sys, "stdin", io.StringIO(json.dumps(event))),
            mock.patch.object(MODULE, "repo_root", return_value=Path(directory)),
            mock.patch.object(MODULE, "findings", return_value=[]) as scan,
        ):
            self.assertEqual(MODULE.main(), 0)
            scan.assert_not_called()

    def test_missing_decomposition_tasks_are_scoped_to_selected_topic(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for topic in ("current", "other"):
                plan = root / "docs" / "topics" / topic / "tasks.md"
                plan.parent.mkdir(parents=True)
                plan.write_text("| tasks.md | [x] | [x] |\n| 1 | `build` | [ ] | [ ] |\n")
            with (
                mock.patch.object(MODULE, "changed_paths", return_value=[]),
                mock.patch.object(MODULE, "bd_json", return_value=[]),
            ):
                notes = MODULE.findings(root, 123.0, scope={"topic": "current", "subject": "tasks.md"})
            self.assertEqual(len(notes), 1)
            self.assertIn("current passed", notes[0])
            self.assertNotIn("other", notes[0])

    def test_authorization_wait_skips_all_heavy_consistency_work(self) -> None:
        event = {
            "hook_event_name": "Stop",
            "last_assistant_message": (
                "Waiting for one exact approval.\n"
                "WORKFLOW_AUTHORIZATION_WAIT: ce-write phase-token"
            ),
        }
        with (
            mock.patch.object(sys, "argv", [str(SCRIPT), "--runtime", "codex"]),
            mock.patch.object(sys, "stdin", io.StringIO(json.dumps(event))),
            mock.patch.object(MODULE, "repo_root") as repo_root,
            mock.patch.object(MODULE, "findings") as findings,
        ):
            self.assertEqual(MODULE.main(), 0)

        repo_root.assert_not_called()
        findings.assert_not_called()

    def test_project_contract_grants_stage_internal_state_transitions(self) -> None:
        agents = SCRIPT.parents[2] / "AGENTS.md"
        normalized = " ".join(agents.read_text(encoding="utf-8").split())

        for contract in (
            "Stage Command Authority",
            "review and status artifacts",
            "completion-evidence",
            "Beads",
            "without additional user authorization",
            "commit, push, release, or deploy",
        ):
            self.assertIn(contract, normalized)

    def test_remaining_timeout_is_bounded_by_command_and_hook_budgets(self) -> None:
        with mock.patch.object(MODULE.time, "monotonic", return_value=100.0):
            self.assertEqual(MODULE.remaining_timeout(120.0), 8.0)
            self.assertEqual(MODULE.remaining_timeout(103.5), 3.5)
            self.assertIsNone(MODULE.remaining_timeout(100.0))

    def test_exhausted_budget_skips_every_subprocess(self) -> None:
        with (
            mock.patch.object(MODULE.time, "monotonic", return_value=101.0),
            mock.patch.object(MODULE.subprocess, "run") as run,
        ):
            self.assertIsNone(MODULE.repo_root(100.0))
            self.assertIsNone(MODULE.bd_json(["list"], 100.0))
            self.assertEqual(MODULE.changed_paths(Path("/repo"), 100.0), [])
            run.assert_not_called()

    def test_dirty_tree_skips_irrelevant_awaiting_commit_query(self) -> None:
        root = Path("/repo")
        with (
            mock.patch.object(
                MODULE,
                "changed_paths",
                return_value=["docs/topics/example/requirements.md"],
            ),
            mock.patch.object(MODULE, "bd_json", return_value=[]) as bd_json,
        ):
            self.assertEqual(MODULE.findings(root, 123.0), [])

        # Assert the intent — the awaiting_commit query is the one a dirty tree
        # makes meaningless — rather than the total call count, which any
        # unrelated check that also queries Beads would break.
        queried = [call.args[0] for call in bd_json.call_args_list]
        self.assertIn(["list", "--status", "open"], queried)
        self.assertNotIn(["list", "--status", "awaiting_commit"], queried)

    def test_live_task_restating_a_retired_status_name_is_reported(self) -> None:
        root = Path("/repo")
        beads = [
            {
                "id": "ad-x-doc-req-design",
                "description": (
                    "Author requirements.md. Lifecycle: open -> drafting -> "
                    "in_review -> repairing -> in_review -> closed."
                ),
            }
        ]

        with (
            mock.patch.object(MODULE, "changed_paths", return_value=[]),
            mock.patch.object(MODULE.Path, "glob", return_value=[]),
            mock.patch.object(MODULE, "bd_json", return_value=beads),
        ):
            notes = MODULE.findings(root, 123.0)

        stale = [n for n in notes if "retired status name" in n]
        self.assertEqual(len(stale), 1)
        self.assertIn("ad-x-doc-req-design", stale[0])
        self.assertIn("`drafting`", stale[0])
        self.assertIn("`repairing`", stale[0])
        self.assertIn(".agent-instructions/beads.md", stale[0])

    def test_retired_status_scan_excludes_closed_tasks(self) -> None:
        root = Path("/repo")
        seen: list[list[str]] = []

        def bd_json(args: list[str], _deadline: float) -> list[dict[str, str]]:
            seen.append(args)
            return []

        with (
            mock.patch.object(MODULE, "changed_paths", return_value=[]),
            mock.patch.object(MODULE.Path, "glob", return_value=[]),
            mock.patch.object(MODULE, "bd_json", side_effect=bd_json),
        ):
            MODULE.findings(root, 123.0)

        # A closed task recorded what happened under the contract in force then;
        # rewriting it would falsify history, so it must never be scanned.
        scans = [a for a in seen if a[:2] == ["list", "--status"] and "in_review" in a[2]]
        self.assertTrue(scans)
        for args in scans:
            self.assertNotIn("closed", args[2].split(","))

    def test_current_lifecycle_vocabulary_is_not_flagged(self) -> None:
        root = Path("/repo")
        beads = [
            {
                "id": "ad-x-doc-req-design",
                "description": (
                    "Author requirements.md. The status lifecycle and its "
                    "transitions are defined in .agent-instructions/beads.md."
                ),
            }
        ]

        with (
            mock.patch.object(MODULE, "changed_paths", return_value=[]),
            mock.patch.object(MODULE.Path, "glob", return_value=[]),
            mock.patch.object(MODULE, "bd_json", return_value=beads),
        ):
            notes = MODULE.findings(root, 123.0)

        self.assertEqual([n for n in notes if "retired status name" in n], [])

    def test_matrix_rows_read_both_task_table_shapes(self) -> None:
        text = "\n".join(
            (
                "| Document | Draft | Review |",
                "| tasks.md | [x] | [x] |",
                "| `ux/` | n/a | n/a |",
                "| 1. `numbered-with-dot` | [x] | [ ] |",
                "| 2 | `numbered-own-cell` | [ ] | [ ] |",
            )
        )

        # The Documents matrix must never be read as a task row; its subject cell
        # carries no backticks, which is what separates the two tables.
        self.assertEqual(
            MODULE.matrix_rows(text),
            [("numbered-with-dot", "[x]", "[ ]"), ("numbered-own-cell", "[ ]", "[ ]")],
        )
        self.assertTrue(MODULE.decomposition_passed(text))

    def test_draft_decomposition_creates_no_dispatch_expectation(self) -> None:
        text = "| tasks.md | [x] | [ ] |\n| 1. `anchor` | [ ] | [ ] |"

        # Before PASS the matrix is a draft: anchors still get renamed, merged or
        # dropped, so demanding tasks for them would assert work that may not exist.
        self.assertFalse(MODULE.decomposition_passed(text))

    def test_head_text_returns_committed_content_and_empty_for_an_unrecorded_path(
        self,
    ) -> None:
        # The guard for `tasks.md` rests on this contract in both directions: an
        # unrecorded path must read as empty, or a topic created at stage 1 would
        # be reported, and a recorded one must read back its content, or a real
        # stage-8 draft would compare against nothing and always look changed. The
        # regressions below mock `head_text`, so without this test the mock's
        # assumed contract is bound to nothing.
        root = SCRIPT.parents[2]
        deadline = MODULE.time.monotonic() + MODULE.HOOK_BUDGET

        self.assertNotEqual(
            MODULE.head_text(root, ".agent-instructions/beads.md", deadline), ""
        )
        self.assertEqual(
            MODULE.head_text(root, "docs/topics/zzz-not-a-topic/tasks.md", deadline), ""
        )

        # An exhausted budget yields the same empty reading without spending a
        # subprocess, so a slow git can never be the reason a session cannot stop.
        with (
            mock.patch.object(MODULE.time, "monotonic", return_value=101.0),
            mock.patch.object(MODULE.subprocess, "run") as run,
        ):
            self.assertEqual(MODULE.head_text(root, "AGENTS.md", 100.0), "")
            run.assert_not_called()

    def test_documents_matrix_sync_does_not_claim_the_decomposition_task(self) -> None:
        # `tasks.md` is both a deliverable and the topic's status authority. Every
        # stage ticks the Documents matrix row it just drafted; only stage 8 writes
        # the Tasks matrix. Reporting the first asks an agent to claim
        # decomposition that has not started.
        root = Path("/repo")
        current = (
            "| Document | Draft | Review |\n"
            "| requirements.md | [x] | [x] |\n"
            "| ux/menubar.md | [x] | [ ] |\n"
            "| tasks.md | [ ] | [ ] |\n"
            "\n## Task breakdown\n\nNot yet decomposed.\n"
        )
        head = current.replace(
            "| ux/menubar.md | [x] | [ ] |", "| ux/menubar.md | [ ] | [ ] |"
        )

        def beads(args: list[str], _deadline: float) -> list[dict[str, str]]:
            if args == ["list", "--status", "open"]:
                return [{"id": "doc-tasks", "title": "文档：example / tasks.md"}]
            return []

        with (
            mock.patch.object(
                MODULE, "changed_paths", return_value=["docs/topics/example/tasks.md"]
            ),
            mock.patch.object(MODULE.Path, "read_text", return_value=current),
            mock.patch.object(MODULE, "head_text", return_value=head),
            mock.patch.object(MODULE.Path, "glob", return_value=[]),
            mock.patch.object(MODULE, "bd_json", side_effect=beads),
        ):
            self.assertEqual(MODULE.findings(root, 123.0), [])

    def test_tasks_matrix_drafting_still_claims_the_decomposition_task(self) -> None:
        root = Path("/repo")
        head = "| Document | Draft | Review |\n| tasks.md | [ ] | [ ] |\n"
        current = head + "| 1. `store-boundaries` | [ ] | [ ] |\n"

        def beads(args: list[str], _deadline: float) -> list[dict[str, str]]:
            if args == ["list", "--status", "open"]:
                return [{"id": "doc-tasks", "title": "文档：example / tasks.md"}]
            return []

        with (
            mock.patch.object(
                MODULE, "changed_paths", return_value=["docs/topics/example/tasks.md"]
            ),
            mock.patch.object(MODULE.Path, "read_text", return_value=current),
            mock.patch.object(MODULE, "head_text", return_value=head),
            mock.patch.object(MODULE.Path, "glob", return_value=[]),
            mock.patch.object(MODULE, "bd_json", side_effect=beads),
        ):
            notes = MODULE.findings(root, 123.0)

        self.assertEqual(len(notes), 1)
        self.assertIn("doc-tasks", notes[0])
        self.assertIn("is still `open`", notes[0])

    def test_an_untracked_tasks_file_holding_no_task_rows_is_not_reported(self) -> None:
        # A topic created at stage 1 has a `tasks.md` with a Documents matrix and
        # nothing else, and no committed version to compare against.
        root = Path("/repo")
        current = "| Document | Draft | Review |\n| requirements.md | [x] | [ ] |\n"

        def beads(args: list[str], _deadline: float) -> list[dict[str, str]]:
            if args == ["list", "--status", "open"]:
                return [{"id": "doc-tasks", "title": "文档：example / tasks.md"}]
            return []

        with (
            mock.patch.object(
                MODULE, "changed_paths", return_value=["docs/topics/example/tasks.md"]
            ),
            mock.patch.object(MODULE.Path, "read_text", return_value=current),
            mock.patch.object(MODULE, "head_text", return_value=""),
            mock.patch.object(MODULE.Path, "glob", return_value=[]),
            mock.patch.object(MODULE, "bd_json", side_effect=beads),
        ):
            self.assertEqual(MODULE.findings(root, 123.0), [])

    def test_every_other_document_still_reports_on_a_path_match(self) -> None:
        # The exception is `tasks.md` alone; drafting any other document is still
        # the `in_progress` state and a path match is still the whole trigger.
        root = Path("/repo")

        def beads(args: list[str], _deadline: float) -> list[dict[str, str]]:
            if args == ["list", "--status", "open"]:
                return [{"id": "doc-req", "title": "文档：example / requirements.md"}]
            return []

        with (
            mock.patch.object(
                MODULE,
                "changed_paths",
                return_value=["docs/topics/example/requirements.md"],
            ),
            mock.patch.object(MODULE.Path, "glob", return_value=[]),
            mock.patch.object(MODULE, "bd_json", side_effect=beads),
        ):
            notes = MODULE.findings(root, 123.0)

        self.assertEqual(len(notes), 1)
        self.assertIn("doc-req", notes[0])

    def test_missing_development_task_is_reported_after_pass(self) -> None:
        root = Path("/repo")
        plan = mock.MagicMock()
        plan.read_text.return_value = (
            "| tasks.md | [x] | [x] |\n"
            "| 1. `delivered` | [x] | [x] |\n"
            "| 2. `pending` | [ ] | [ ] |"
        )
        plan.parent.name = "example"

        with (
            mock.patch.object(MODULE, "changed_paths", return_value=[]),
            mock.patch.object(MODULE.Path, "glob", return_value=[plan]),
            mock.patch.object(MODULE, "bd_json", return_value=[]),
        ):
            notes = MODULE.findings(root, 123.0)

        # `delivered` is already reviewed, so it needs no dispatch object; only the
        # anchor that still has work left does.
        joined = "\n".join(notes)
        self.assertIn("`pending` has no Beads task", joined)
        self.assertNotIn("`delivered`", joined)

    def test_existing_development_task_is_not_reported(self) -> None:
        root = Path("/repo")
        plan = mock.MagicMock()
        plan.read_text.return_value = "| tasks.md | [x] | [x] |\n| 1. `pending` | [ ] | [ ] |"
        plan.parent.name = "example"

        with (
            mock.patch.object(MODULE, "changed_paths", return_value=[]),
            mock.patch.object(MODULE.Path, "glob", return_value=[plan]),
            mock.patch.object(
                MODULE, "bd_json", return_value=[{"id": "x", "title": "任务：pending"}]
            ),
        ):
            notes = MODULE.findings(root, 123.0)

        self.assertEqual([n for n in notes if "has no Beads task" in n], [])

    def test_latest_review_state_reads_the_latest_round_gate(self) -> None:
        review = mock.MagicMock()
        review.read_text.return_value = "\n".join(
            (
                "## Round 1",
                "- Completion gate: VERIFIED",
                "- Verdict: PASS",
                "## Round 2",
                "- Completion gate: BLOCKED",
                "- Verdict: PASS",
            )
        )

        self.assertEqual(MODULE.latest_review_state(review), ("PASS", "BLOCKED"))

    def test_pass_with_blocked_gate_may_remain_in_review(self) -> None:
        root = Path("/repo")

        def beads(args: list[str], _deadline: float) -> list[dict[str, str]]:
            if args == ["list", "--status", "in_review"]:
                return [{"id": "task-1", "title": "任务：anchor", "dependencies": [{"title": "文档：example / tasks.md", "dependency_type": "blocks"}]}]
            return []

        with (
            mock.patch.object(
                MODULE,
                "changed_paths",
                return_value=["docs/topics/example/reviews/anchor.md"],
            ),
            mock.patch.object(
                MODULE.Path,
                "read_text",
                return_value="- Completion gate: BLOCKED\n- Verdict: PASS\n| 1 | `anchor` | [x] | [ ] |\n",
            ),
            mock.patch.object(MODULE.Path, "glob", return_value=[]),
            mock.patch.object(MODULE, "bd_json", side_effect=beads),
        ):
            self.assertEqual(MODULE.findings(root, 123.0), [])

    def test_pass_requires_awaiting_commit_only_after_verified_gate(self) -> None:
        root = Path("/repo")

        def beads(args: list[str], _deadline: float) -> list[dict[str, str]]:
            if args == ["list", "--status", "in_review"]:
                return [{"id": "task-1", "title": "任务：anchor", "dependencies": [{"title": "文档：example / tasks.md", "dependency_type": "blocks"}]}]
            return []

        with (
            mock.patch.object(
                MODULE,
                "changed_paths",
                return_value=["docs/topics/example/reviews/anchor.md"],
            ),
            mock.patch.object(
                MODULE.Path,
                "read_text",
                return_value="- Completion gate: VERIFIED\n- Verdict: PASS\n| 1 | `anchor` | [x] | [ ] |\n",
            ),
            mock.patch.object(MODULE.Path, "glob", return_value=[]),
            mock.patch.object(MODULE, "bd_json", side_effect=beads),
        ):
            notes = MODULE.findings(root, 123.0)

        self.assertEqual(len(notes), 1)
        self.assertIn("completion gate is `VERIFIED`", notes[0])

    def test_pass_with_blocked_gate_rejects_awaiting_commit(self) -> None:
        root = Path("/repo")

        def beads(args: list[str], _deadline: float) -> list[dict[str, str]]:
            if args == ["list", "--status", "awaiting_commit"]:
                return [{"id": "task-1", "title": "任务：anchor", "dependencies": [{"title": "文档：example / tasks.md", "dependency_type": "blocks"}]}]
            return []

        with (
            mock.patch.object(
                MODULE,
                "changed_paths",
                return_value=["docs/topics/example/reviews/anchor.md"],
            ),
            mock.patch.object(
                MODULE.Path,
                "read_text",
                return_value="- Completion gate: BLOCKED\n- Verdict: PASS\n| 1 | `anchor` | [x] | [ ] |\n",
            ),
            mock.patch.object(MODULE.Path, "glob", return_value=[]),
            mock.patch.object(MODULE, "bd_json", side_effect=beads),
        ):
            notes = MODULE.findings(root, 123.0)

        self.assertEqual(len(notes), 1)
        self.assertIn("completion gate is `BLOCKED`", notes[0])
        self.assertIn("must remain `in_review`", notes[0])

    def test_stop_report_blocks_so_the_model_sees_it(self) -> None:
        output = MODULE.report_output(["example mismatch"])

        # `systemMessage` alone reaches the user, not the model. That is how the
        # check went unheard for six review rounds, so the model-visible field
        # is the assertion that matters here.
        self.assertEqual(output["decision"], "block")
        self.assertIn("example mismatch", output["reason"])
        self.assertIn("Beads owns dispatch only", output["reason"])
        self.assertNotIn("hookSpecificOutput", output)

    def test_report_does_not_block_twice_in_one_turn(self) -> None:
        output = MODULE.report_output(["example mismatch"], stop_hook_active=True)

        # The turn is already continuing because of this hook; blocking again
        # would loop with no way out.
        self.assertEqual(set(output), {"systemMessage"})
        self.assertNotIn("decision", output)

    def test_codex_stop_blocker_uses_the_stderr_transport(self) -> None:
        output = MODULE.report_output(["example mismatch"])
        stderr = io.StringIO()
        stdout = io.StringIO()

        with (
            mock.patch.object(MODULE.sys, "stderr", stderr),
            mock.patch.object(MODULE.sys, "stdout", stdout),
        ):
            code = MODULE.emit_output(output, "Stop", "codex")

        # Codex does not parse blocker JSON on Stop; sending it JSON is the same
        # as saying nothing.
        self.assertEqual(code, 2)
        self.assertIn("example mismatch", stderr.getvalue())
        self.assertEqual(stdout.getvalue(), "")

    def test_claude_stop_blocker_stays_on_the_json_transport(self) -> None:
        output = MODULE.report_output(["example mismatch"])
        stderr = io.StringIO()
        stdout = io.StringIO()

        with (
            mock.patch.object(MODULE.sys, "stderr", stderr),
            mock.patch.object(MODULE.sys, "stdout", stdout),
        ):
            code = MODULE.emit_output(output, "Stop", "claude")

        self.assertEqual(code, 0)
        self.assertEqual(stderr.getvalue(), "")
        self.assertEqual(json.loads(stdout.getvalue())["decision"], "block")

    def test_released_turn_never_uses_the_blocking_transport(self) -> None:
        output = MODULE.report_output(["example mismatch"], stop_hook_active=True)
        stderr = io.StringIO()
        stdout = io.StringIO()

        with (
            mock.patch.object(MODULE.sys, "stderr", stderr),
            mock.patch.object(MODULE.sys, "stdout", stdout),
        ):
            code = MODULE.emit_output(output, "Stop", "codex")

        self.assertEqual(code, 0)
        self.assertEqual(stderr.getvalue(), "")
        self.assertEqual(set(json.loads(stdout.getvalue())), {"systemMessage"})


class OwnerlessFindingsTest(unittest.TestCase):
    """`.agent-instructions/review-records.md` — findings must reach a carrier.

    The rule is structural: a review record retires with its topic, so every
    finding must be closed or carried before PASS. `A6-F1` is the regression
    for an existing SUPERSEDED disposition, not the reason the rule exists.
    """

    def record(self, body: str) -> Path:
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        path = Path(directory.name) / "r.md"
        path.write_text(body, encoding="utf-8")
        return path

    def test_bare_open_finding_is_ownerless(self):
        path = self.record(
            "## Round 1\n- Findings:\n"
            "  - [P1] **X1-F1** a defect\n    spanning two lines -> open\n"
            "- Verdict: PASS\n"
        )
        self.assertEqual(MODULE.ownerless_findings(path), ["X1-F1"])

    def test_beads_carrier_on_the_bullet_accounts_for_it(self):
        path = self.record(
            "## Round 1\n- Findings:\n"
            "  - [P1] **X1-F1** a defect -> `ad-bug-something`\n"
            "- Verdict: PASS\n"
        )
        self.assertEqual(MODULE.ownerless_findings(path), [])

    def test_retired_roadmap_backlog_is_not_a_carrier(self):
        # The roadmap was retired on 2026-12-06; only a Beads issue carries a
        # finding, so a Backlog disposition leaves it ownerless.
        path = self.record(
            "## Round 1\n- Findings:\n"
            "  - [P1] **X1-F1** a defect -> roadmap.md Backlog: pricing tiers\n"
            "- Verdict: PASS\n"
        )
        self.assertEqual(MODULE.ownerless_findings(path), ["X1-F1"])

    def test_later_round_naming_the_id_closes_it(self):
        path = self.record(
            "## Round 1\n- Findings:\n  - [P1] **Y1-F1** a defect -> open\n"
            "- Verdict: REOPEN\n"
            "## Round 2\n- Y1-F1 closed: repaired in candidate.\n"
            "- Verdict: PASS\n"
        )
        self.assertEqual(MODULE.ownerless_findings(path), [])

    def test_closure_word_applies_only_to_the_id_it_follows(self):
        path = self.record(
            "## Round 1\n- Findings:\n"
            "  - [P1] **X1-F1** first defect -> open\n"
            "  - [P1] **X1-F2** second defect -> open\n"
            "- Verdict: REOPEN\n"
            "## Repair — Round 1\n"
            "- Verdict: REOPEN — X1-F1 closed; X1-F2 moved to follow-up.\n"
            "## Round 2\n- Verdict: PASS\n"
        )
        self.assertEqual(MODULE.ownerless_findings(path), ["X1-F2"])

    def test_archived_superseded_disposition_counts_as_closed(self):
        path = (
            SCRIPT.parents[2]
            / "docs/archive/topics/switch-effectiveness-boundary/reviews/architecture.md"
        )
        self.assertNotIn("A6-F1", MODULE.ownerless_findings(path))

    def test_prefix_group_closure_accounts_for_each_named_finding(self):
        path = self.record(
            "## Round 1\n- Findings:\n"
            "  - [P1] **X1-F1** first defect -> open\n"
            "  - [P1] **X1-F2** second defect -> open\n"
            "- Verdict: REOPEN\n"
            "## Round 2\n"
            "- Both findings are closed: X1-F1 changed one path, and X1-F2 changed another.\n"
            "- Verdict: PASS\n"
        )
        self.assertEqual(MODULE.ownerless_findings(path), [])

    def test_suffix_group_closure_accounts_for_each_named_finding(self):
        path = self.record(
            "## Round 1\n- Findings:\n"
            "  - [P1] **X1-F1** first defect -> open\n"
            "  - [P1] **X1-F2** second defect -> open\n"
            "- Verdict: REOPEN\n"
            "## Round 2\n- X1-F1、X1-F2 均已关闭。\n- Verdict: PASS\n"
        )
        self.assertEqual(MODULE.ownerless_findings(path), [])

    def test_real_prefix_group_record_introduces_no_ownerless_findings(self):
        path = (
            SCRIPT.parents[2]
            / "docs/archive/topics/desktop-app/reviews/desktop-app-contract.md"
        )
        self.assertNotIn("CD1-F1", MODULE.ownerless_findings(path))
        self.assertNotIn("CD1-F2", MODULE.ownerless_findings(path))
        self.assertNotIn("CD1-F3", MODULE.ownerless_findings(path))

    def test_cross_record_see_clause_does_not_introduce_a_finding(self):
        path = self.record(
            "## Round 1\n"
            "- [P1] R1-F1 local defect -> open. See A1-F1 for the other record.\n"
            "- Verdict: REOPEN\n"
            "## Round 2\n- R1-F1 closed: repaired locally.\n- Verdict: PASS\n"
        )
        self.assertEqual(MODULE.ownerless_findings(path), [])

    def test_reference_ids_do_not_make_a_passing_record_ownerless(self):
        path = self.record(
            "# Fix record\n"
            "Example syntax: X1-F1 closed; X1-F2 moved to follow-up.\n"
            "## Review — Round 1\n"
            "- [P1] R1-F1 parser compatibility -> open\n"
            "- Evidence references CD1-F1, R9-F2, A1-F1, and H3-F1.\n"
            "- Verdict: REOPEN\n"
            "## Repair — Round 1\n- R1-F1 closed: clause parsing repaired.\n"
            "- Reference IDs X1-F2, CD1-F1, R9-F2, A1-F1, and H3-F1 are closed as examples.\n"
            "## Review — Round 2\n- Verdict: PASS\n"
        )
        self.assertEqual(MODULE.ownerless_findings(path), [])

    def test_missing_file_is_not_an_error(self):
        self.assertEqual(MODULE.ownerless_findings(Path("/nonexistent/x.md")), [])


class SkillReportInteropTest(unittest.TestCase):
    def state(self, body):
        return MODULE.latest_review_state(mock.Mock(read_text=mock.Mock(return_value=body)))

    def test_skill_reports_read_gate_after_verdict_and_across_nested_heading(self):
        for verdict, gate in (("✅ Verdict: PASS", "Completion gate: VERIFIED"),
                              ("✅ **结论**：**PASS**", "完成门禁：VERIFIED")):
            with self.subTest(verdict=verdict):
                self.assertEqual(self.state(
                    "## Round 1\n## 📋 Review\n📊 Score: 9/10\n" + verdict +
                    "\n### 📝 Summary\n" + gate + "\n"), ("PASS", "VERIFIED"))

    def test_latest_localized_or_incomplete_round_never_reuses_old_pass(self):
        previous = "## Round 1\nVerdict: PASS\nCompletion gate: VERIFIED\n"
        self.assertEqual(self.state(previous +
            "## Round 2\n## 📋 复评\n✅ 结论: FAIL\n完成门禁: BLOCKED\n"),
            ("FAIL", "BLOCKED"))
        self.assertEqual(self.state(previous + "## Round 2\nWork pending.\n"), (None, None))

    def test_metadata_before_report_title_is_in_the_same_round(self):
        self.assertEqual(self.state("## Review — Round 2\nCompletion gate: VERIFIED\n"
                                    "## 📋 Review\n✅ Verdict: PASS\n"), ("PASS", "VERIFIED"))

    def test_quoted_examples_do_not_supply_verdict_or_round(self):
        self.assertEqual(self.state("## Round 1\nVerdict: FAIL\nCompletion gate: BLOCKED\n"
            "```markdown\n## Round 99\nVerdict: PASS\nCompletion gate: VERIFIED\n```\n"),
            ("FAIL", "BLOCKED"))

    def test_conflicting_fields_fail_closed(self):
        self.assertEqual(self.state("## Round 1\nVerdict: PASS\n结论: FAIL\n"
                                    "Completion gate: VERIFIED\n"), (None, None))

    def test_finding_prefixes_cannot_cancel_each_other(self):
        body = "DW-R11-F1 CLOSED: repaired.\nXY-R11-F1 open: still broken.\n"
        self.assertEqual(MODULE.ownerless_findings(
            mock.Mock(read_text=mock.Mock(return_value=body))), ["XY-R11-F1"])

class HookBatchRegressionTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)

    def test_untracked_directory_documents_are_visible_with_literal_paths(self):
        import subprocess
        subprocess.run(['git', 'init', '-q', str(self.root)], check=True)
        document = 'docs/topics/example/ux/new 中文 -> view.md'
        path = self.root / document
        path.parent.mkdir(parents=True)
        path.write_text('new document\n')
        with mock.patch.object(MODULE, 'bd_json', return_value=[{
            'id': 'new-document', 'title': '文档：example / ux/new 中文 -> view.md'
        }]):
            notes = MODULE.findings(self.root, MODULE.time.monotonic() + 15,
                                    scope={'topic': 'example', 'subject': ''})
        self.assertTrue(any(document in n and 'new-document' in n for n in notes), notes)

    def test_ordinary_verbs_and_quoted_retired_names_are_not_lifecycle_claims(self):
        for description in [
            'Could not tell drafting a document from repairing a review.',
            'The checker wrongly reports the quoted words `drafting` and `repairing`.',
            'Historical lifecycle: open -> drafting -> repairing -> closed.',
        ]:
            with self.subTest(description=description), \
                 mock.patch.object(MODULE, 'changed_paths', return_value=['unrelated']), \
                 mock.patch.object(MODULE, 'bd_json', return_value=[{'id': 'bug', 'description': description}]):
                notes = MODULE.findings(self.root, 123.0)
            self.assertFalse(any('retired status' in n for n in notes), notes)

    def test_document_gate_requires_current_latest_round_blob(self):
        import hashlib
        doc = self.root / 'docs/topics/example/ux/view.md'
        review = self.root / 'docs/topics/example/reviews/ux-view.md'
        doc.parent.mkdir(parents=True)
        review.parent.mkdir()
        original = b'original reviewed document\n'
        doc.write_bytes(original)
        blob = hashlib.sha1(b'blob ' + str(len(original)).encode() + b'\0' + original).hexdigest()
        def query(args, deadline):
            if args == ['list', '--status', 'in_review']:
                return [{'id': 'doc-task', 'title': '文档：example / ux/view.md'}]
            return []
        scenarios = [
            (original, f'文档 blob `{blob}`', True),
            (original, f'Git blob {blob}', True),
            (original, f'**document blob** ``{blob}``', True),
            (original, f'`ux/view.md` blob `{blob}`', True),
            (original, f'Example: `Git blob {blob}`', False),
            (original, f'Example: ``Git blob `{blob}` ``', False),
            (original, f'Example: `Git blob\n{blob}`', False),
            (original, f'Example: `Git blob {blob}\n    `', False),
            (original, f'Example: `Git blob {blob}\n\t`', False),
            (original, f'`文档 blob` `{blob}`', False),
            (original, f'`ux/view.md blob {blob}`', False),
            (original, f'Example: `Git blob {"a" * 40}`\nGit blob `{blob}`', True),
            (b'reworked after PASS\n', f'文档 blob `{blob}`', False),
            (original, '', False),
            (original, f'文档 blob `{blob[:8]}`', False),
        ]
        for content, identity, expect in scenarios:
            doc.write_bytes(content)
            review.write_text(f'## Round 1\n文档 blob `{blob}`\nVerdict: PASS\nCompletion gate: VERIFIED\n'
                              f'## Round 2\n{identity}\nVerdict: PASS\nCompletion gate: VERIFIED\n')
            with self.subTest(identity=identity, content=content), \
                 mock.patch.object(MODULE, 'changed_paths', return_value=[str(review.relative_to(self.root)), str(doc.relative_to(self.root))]), \
                 mock.patch.object(MODULE, 'bd_json', side_effect=query):
                notes = MODULE.findings(self.root, 123.0)
                self.assertEqual(any('awaiting_commit' in n for n in notes), expect, notes)

    def test_current_blob_and_verdict_share_re_review_round_boundaries(self):
        import hashlib
        document = 'docs/topics/example/tasks.md'
        review = 'docs/topics/example/reviews/tasks.md'
        doc = self.root / document
        record = self.root / review
        doc.parent.mkdir(parents=True)
        record.parent.mkdir()
        data = b'current document\n'
        doc.write_bytes(data)
        blob = hashlib.sha1(b'blob ' + str(len(data)).encode() + b'\0' + data).hexdigest()
        old = f'## Round 1\ndocument blob `{blob}`\nVerdict: PASS\nCompletion gate: VERIFIED\n'
        for heading in ['## Re-review — Round 2', '## ✅ Round 2', '## 复评 — 第2轮']:
            with self.subTest(heading=heading):
                record.write_text(old + heading + '\nVerdict: PASS\nCompletion gate: VERIFIED\n')
                self.assertEqual(MODULE.latest_review_state(record), ('PASS', 'VERIFIED'))
                self.assertFalse(MODULE.current_document_review(self.root, document, review, []))
                record.write_text(old + heading + f'\ndocument blob `{blob}`\nVerdict: PASS\nCompletion gate: VERIFIED\n')
                self.assertTrue(MODULE.current_document_review(self.root, document, review, []))

    def test_nul_status_keeps_rename_destination_and_newline_filename(self):
        output = 'R  docs/topics/a/new -> name.md\0docs/topics/a/old.md\0?? docs/topics/a/line\nbreak.md\0'
        with mock.patch.object(MODULE.subprocess, 'run', return_value=mock.Mock(returncode=0, stdout=output)):
            paths = MODULE.changed_paths(self.root, MODULE.time.monotonic() + 5)
        self.assertEqual(paths, ['docs/topics/a/new -> name.md', 'docs/topics/a/line\nbreak.md'])

    def test_current_lifecycle_declarations_still_report_both_arrow_forms(self):
        for text in ['Lifecycle: open -> drafting -> in_review -> repairing -> closed.',
                     '生命周期：open → drafting → repairing → closed。']:
            self.assertEqual(MODULE.retired_lifecycle_terms(text), ['drafting', 'repairing'])

    def test_quoted_fenced_and_negated_lifecycles_remain_nonblocking(self):
        for text in ["'Old contract. Lifecycle: open -> drafting -> closed.'",
                     '"Old contract. Lifecycle: open -> drafting -> closed. End quote."',
                     '`Old contract. Lifecycle: open -> drafting -> closed.`',
                     'Report: "Old contract. Lifecycle: open -> drafting -> closed."',
                     '```text\nLifecycle: open -> drafting -> closed\n```',
                     '~~~text\n生命周期：open → repairing → closed\n~~~',
                     '"Lifecycle: open -> drafting -> closed."',
                     '> Lifecycle: open -> drafting -> closed.',
                     'Do not use lifecycle: open -> drafting -> closed.',
                     'Historical lifecycle: open -> drafting -> closed.']:
            with self.subTest(text=text):
                self.assertEqual(MODULE.retired_lifecycle_terms(text), [])

    def test_unrelated_qualification_does_not_hide_lifecycle_declaration(self):
        for text in ['Lifecycle: open -> drafting -> closed. Do not skip review.',
                     'Author requirements.md. Lifecycle: open -> drafting -> closed.',
                     'This repairs an obsolete checker. Lifecycle: open -> drafting -> closed.']:
            with self.subTest(text=text):
                self.assertEqual(MODULE.retired_lifecycle_terms(text), ['drafting'])

    def test_invalid_filename_bytes_do_not_crash_status_reader(self):
        import os, subprocess
        run = subprocess.run
        def raw_git_output(args, **kwargs):
            # APFS rejects non-UTF8 filenames. Emit the same raw porcelain
            # bytes from an isolated child to exercise real subprocess decode.
            return run([sys.executable, '-c',
                        "import sys; sys.stdout.buffer.write(b'?? bad-\\xff.md\\x00')"], **kwargs)
        with mock.patch.object(MODULE.subprocess, 'run', side_effect=raw_git_output):
            self.assertIn(os.fsdecode(b'bad-\xff.md'), MODULE.changed_paths(self.root, MODULE.time.monotonic() + 5))

    def test_emphasized_lifecycle_labels_are_still_declarations(self):
        for text in ['- **Lifecycle:** open -> drafting -> closed',
                     '__生命周期__：open → repairing → closed',
                     '- *Lifecycle:* open -> drafting -> closed',
                     '_生命周期_：open → repairing → closed',
                     '+ Lifecycle: open -> drafting -> closed',
                     '1. Lifecycle: open -> drafting -> closed',
                     '***Lifecycle:*** open -> drafting -> closed',
                     '- **Lifecycle: open -> drafting -> closed**',
                     '_生命周期：open → repairing → closed_']:
            with self.subTest(text=text):
                self.assertTrue(MODULE.retired_lifecycle_terms(text))

    def test_path_qualified_document_identity_and_unrelated_prototype_edit(self):
        import hashlib
        document = 'docs/topics/example/requirements.md'
        review = 'docs/topics/example/reviews/requirements.md'
        path = self.root / document
        path.parent.mkdir(parents=True)
        path.write_bytes(b'doc\n')
        record = self.root / review
        record.parent.mkdir()
        blob = hashlib.sha1(b'blob 4\0doc\n').hexdigest()
        def query(args, deadline):
            return [{'id': 'doc-task', 'title': '文档：example / requirements.md'}] if args == ['list', '--status', 'in_review'] else []
        for label in [f'`{document}` blob `{blob}`', f'文档 blob `{blob}`']:
            record.write_text(f'## Round 1\nReviewed state: {label}\nVerdict: PASS\nCompletion gate: VERIFIED\n')
            with self.subTest(label=label), \
                 mock.patch.object(MODULE, 'changed_paths', return_value=[review, 'prototype/unrelated.txt']), \
                 mock.patch.object(MODULE, 'bd_json', side_effect=query):
                notes = MODULE.findings(self.root, 123.0)
            self.assertTrue(any('awaiting_commit' in note for note in notes), notes)

    def test_only_bound_specimen_paths_invalidate_document_review(self):
        import hashlib
        document = 'docs/topics/example/requirements.md'
        review = 'docs/topics/example/reviews/requirements.md'
        path = self.root / document
        path.parent.mkdir(parents=True)
        path.write_bytes(b'doc\n')
        record = self.root / review
        record.parent.mkdir()
        blob = hashlib.sha1(b'blob 4\0doc\n').hexdigest()
        source = self.root / 'prototype/src/view.js'
        source.parent.mkdir(parents=True)
        source.write_bytes(b'current')
        source_hash = hashlib.sha256(b'current').hexdigest()
        for identity, changed, expected in [
            ('', ['prototype/unrelated.txt'], True),
            ('prototype manifest SHA-256 abc', ['prototype/src/view.js'], False),
            ('prototype/my view.js SHA-256 abc', ['prototype/my view.js'], False),
            (f'prototype/src/view.js SHA256 {source_hash}', ['prototype/unrelated.txt'], True),
            (f'prototype/src/view.js SHA256 {source_hash}', ['prototype/src/view.js'], False),
            ('prototype=abc', ['prototype/src/view.js'], False),
            ('prototype/src/view.js SHA256 ' + '0' * 64, [], False),
            ('prototype/src/view.js SHA256 abc', [], False),
            ('prototype/src/view.js SHA256', [], False),
            (f'prototype/src/view.js SHA256 {source_hash}.', [], True),
        ]:
            record.write_text(f'## Round 1\n文档 blob {blob}\n{identity}\nVerdict: PASS\nCompletion gate: VERIFIED\n')
            with self.subTest(identity=identity, changed=changed):
                self.assertEqual(MODULE.current_document_review(self.root, document, review, changed), expected)

    def test_document_blob_labels_are_bounded_and_accept_topic_relative_paths(self):
        import hashlib
        document = 'docs/topics/example/ux/view.md'
        review = 'docs/topics/example/reviews/ux-view.md'
        path = self.root / document
        path.parent.mkdir(parents=True)
        path.write_bytes(b'doc\n')
        record = self.root / review
        record.parent.mkdir()
        blob = hashlib.sha1(b'blob 4\0doc\n').hexdigest()
        for label, expected in [('other/' + document, False), ('ux/view.md', True),
                                (document, True), ('Git', True), ('view.md', False)]:
            record.write_text(f'## Round 1\n{label} blob {blob}\n')
            with self.subTest(label=label):
                self.assertEqual(MODULE.current_document_review(self.root, document, review, []), expected)

    def test_bound_topic_manifest_and_entries_invalidate_review(self):
        import hashlib
        document = 'docs/topics/example/ux/view.md'
        review = 'docs/topics/example/reviews/ux-view.md'
        manifest = 'docs/topics/example/ux/prototype/view/manifest.json'
        specimen = 'docs/topics/example/ux/prototype/view/view.png'
        source = 'prototype/src/view.js'
        data = b'[manifest](prototype/view/manifest.json)\n'
        path = self.root / document
        path.parent.mkdir(parents=True)
        path.write_bytes(data)
        record = self.root / review
        record.parent.mkdir()
        mp = self.root / manifest
        mp.parent.mkdir(parents=True)
        for entry in [specimen, source]:
            target = self.root / entry
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(b'bound')
        entry_hash = hashlib.sha256(b'bound').hexdigest()
        mp.write_text(json.dumps({'files': [{'path': specimen, 'sha256': entry_hash}, {'path': source, 'sha256': entry_hash}]}))
        blob = hashlib.sha1(b'blob ' + str(len(data)).encode() + b'\0' + data).hexdigest()
        digest = hashlib.sha256(mp.read_bytes()).hexdigest()
        record.write_text(f'## Round 1\n{document} blob {blob}\nprototype manifest SHA-256 {digest}\n')
        for changed, expected in [([], True), ([manifest], False), ([specimen], False),
                                  ([source], False), (['prototype/unrelated.js'], True),
                                  (['docs/topics/other/ux/prototype/view.png'], True)]:
            with self.subTest(changed=changed):
                self.assertEqual(MODULE.current_document_review(self.root, document, review, changed), expected)
        for entry in [specimen, source]:
            (self.root / entry).write_bytes(b'committed change')
            self.assertFalse(MODULE.current_document_review(self.root, document, review, []))
            (self.root / entry).write_bytes(b'bound')
        mp.write_text('{}')
        self.assertFalse(MODULE.current_document_review(self.root, document, review, []))

    def test_legacy_manifest_sources_and_relative_specimens(self):
        import hashlib
        document = 'docs/topics/example/ux/view.md'
        review = 'docs/topics/example/reviews/ux-view.md'
        manifest = 'docs/topics/example/ux/prototype/view/manifest.json'
        path = self.root / document
        path.parent.mkdir(parents=True)
        path.write_bytes(b'[manifest](prototype/view/manifest.json)\n')
        mp = self.root / manifest
        mp.parent.mkdir(parents=True)
        entry_hash = hashlib.sha256(b'bound').hexdigest()
        bound = ['prototype/src/view.js', str(Path(manifest).parent / 'checks.json'), str(Path(manifest).parent / 'screen.png')]
        for entry in bound:
            target = self.root / entry
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(b'bound')
        mp.write_text(json.dumps({'source': {'prototype/src/view.js': entry_hash, 'checks.json': entry_hash},
                                  'specimens': [{'file': 'screen.png', 'sha256': entry_hash}]}))
        record = self.root / review
        record.parent.mkdir()
        data = path.read_bytes()
        blob = hashlib.sha1(b'blob ' + str(len(data)).encode() + b'\0' + data).hexdigest()
        digest = hashlib.sha256(mp.read_bytes()).hexdigest()
        for label in ['prototype', 'Specimen']:
            record.write_text(f'## Round 1\nGit blob {blob}\n{label} manifest SHA-256: {digest}\n')
            for changed, expected in [([], True), ([manifest], False), (['prototype/src/view.js'], False),
                                      (['docs/topics/example/ux/prototype/view/checks.json'], False),
                                      (['docs/topics/example/ux/prototype/view/screen.png'], False),
                                      (['prototype/unrelated.js'], True)]:
                with self.subTest(label=label, changed=changed):
                    self.assertEqual(MODULE.current_document_review(self.root, document, review, changed), expected)

        for entry in bound:
            (self.root / entry).write_bytes(b'committed change')
            self.assertFalse(MODULE.current_document_review(self.root, document, review, []))
            (self.root / entry).write_bytes(b'bound')

        for malformed in [{'source': {}, 'specimens': [{'file': ''}]},
                          {'source': {'': 'hash'}, 'specimens': []}]:
            mp.write_text(json.dumps(malformed))
            digest = hashlib.sha256(mp.read_bytes()).hexdigest()
            record.write_text(f'## Round 1\nGit blob {blob}\nprototype manifest SHA-256 {digest}\n')
            with self.subTest(malformed=malformed):
                self.assertFalse(MODULE.current_document_review(self.root, document, review, []))

    def test_contractions_do_not_quote_intervening_declarations(self):
        self.assertEqual(MODULE.retired_lifecycle_terms("Don't skip. Lifecycle: open -> drafting -> closed. It's required."), ['drafting'])
        self.assertEqual(MODULE.retired_lifecycle_terms("'Old. Lifecycle: open -> drafting -> closed. It's history.'"), [])
        self.assertEqual(MODULE.retired_lifecycle_terms("‘It’s history. Lifecycle: open -> drafting -> closed.’"), [])
        self.assertEqual(MODULE.retired_lifecycle_terms("Don’t skip. Lifecycle: open -> drafting -> closed. It’s required."), ['drafting'])

    def test_index_candidate_must_match_reviewed_worktree_bytes(self):
        import hashlib, subprocess
        def git(*args):
            return subprocess.run(['git', '-C', str(self.root), '--literal-pathspecs', *args], check=True, capture_output=True)
        git('init', '-q')
        document = 'docs/topics/example/ux/view.md'
        review = 'docs/topics/example/reviews/ux-view.md'
        manifest = 'docs/topics/example/ux/prototype/view/manifest.json'
        specimen = 'docs/topics/example/ux/prototype/view/screen.png'
        source = 'prototype/src/[view]*.js'
        files = {document: b'[manifest](prototype/view/manifest.json)\n', source: b'source', specimen: b'specimen'}
        files[manifest] = json.dumps({'files': [{'path': p.replace('prototype/src/', 'prototype/./src/'), 'sha256': hashlib.sha256(files[p]).hexdigest()} for p in [source, specimen]]}).encode()
        blob = hashlib.sha1(b'blob ' + str(len(files[document])).encode() + b'\0' + files[document]).hexdigest()
        files[review] = f'## Round 1\nGit blob {blob}\nprototype manifest SHA-256 {hashlib.sha256(files[manifest]).hexdigest()}\nVerdict: PASS\nCompletion gate: VERIFIED\n'.encode()
        for path, data in files.items():
            target = self.root / path
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data)
        def current():
            return MODULE.current_document_review(self.root, document, review, MODULE.changed_paths(self.root, MODULE.time.monotonic() + 5))
        git('add', '.')
        self.assertTrue(current(), 'matching staged additions are valid')
        git('-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.test', '-c', 'commit.gpgsign=false', 'commit', '-qm', 'fixture')
        for path, data in files.items():
            with self.subTest(path=path):
                (self.root / path).write_bytes(b'unreviewed index')
                git('add', '--', path)
                (self.root / path).write_bytes(data)
                self.assertFalse(current(), 'MM index bytes are unreviewed')
                git('reset', '-q', 'HEAD', '--', path)
                self.assertTrue(current())
                git('rm', '--cached', '-q', '--', path)
                self.assertFalse(current(), 'staged deletion is not reviewed content')
                git('reset', '-q', 'HEAD', '--', path)

    def test_index_raw_bytes_are_not_clean_converted(self):
        import hashlib, subprocess
        def git(*args):
            return subprocess.run(['git', '-C', str(self.root), *args], check=True, capture_output=True)
        git('init', '-q')
        (self.root / '.gitattributes').write_text('*.md text\n')
        document = 'docs/topics/example/requirements.md'
        review = 'docs/topics/example/reviews/requirements.md'
        data = b'reviewed\r\n'
        target = self.root / document
        target.parent.mkdir(parents=True)
        target.write_bytes(data)
        record = self.root / review
        record.parent.mkdir()
        blob = hashlib.sha1(b'blob ' + str(len(data)).encode() + b'\0' + data).hexdigest()
        record.write_bytes(f'## Round 1\r\nGit blob {blob}\r\nVerdict: PASS\r\nCompletion gate: VERIFIED\r\n'.encode())
        git('add', '.')
        self.assertNotEqual(git('cat-file', 'blob', ':' + document).stdout, data)
        changed = MODULE.changed_paths(self.root, MODULE.time.monotonic() + 5)
        self.assertFalse(MODULE.current_document_review(self.root, document, review, changed))

    def test_hidden_index_old_document_rejects_new_review(self):
        import hashlib, subprocess
        def git(*args):
            return subprocess.run(['git', '-C', str(self.root), *args], check=True, capture_output=True)
        git('init', '-q')
        document = 'docs/topics/example/requirements.md'
        review = 'docs/topics/example/reviews/requirements.md'
        target = self.root / document
        target.parent.mkdir(parents=True)
        target.write_bytes(b'old')
        git('add', '.')
        git('-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.test', '-c', 'commit.gpgsign=false', 'commit', '-qm', 'fixture')
        record = self.root / review
        record.parent.mkdir()
        data = b'new reviewed'
        blob = hashlib.sha1(b'blob ' + str(len(data)).encode() + b'\0' + data).hexdigest()
        record.write_text(f'## Round 1\nGit blob {blob}\nVerdict: PASS\nCompletion gate: VERIFIED\n')
        git('add', review)
        for flag in ['assume-unchanged', 'skip-worktree']:
            with self.subTest(flag=flag):
                target.write_bytes(b'old')
                git('update-index', '--' + flag, document)
                target.write_bytes(data)
                changed = MODULE.changed_paths(self.root, MODULE.time.monotonic() + 5)
                self.assertNotIn(document, changed)
                self.assertFalse(MODULE.current_document_review(self.root, document, review, changed))
                git('update-index', '--no-' + flag, document)

    def test_markdown_heading_and_checklist_lifecycle(self):
        for prefix in ['### ', '- [ ] ', '- [x] ']:
            with self.subTest(prefix=prefix):
                self.assertEqual(MODULE.retired_lifecycle_terms(prefix + 'Lifecycle: open -> drafting -> closed'), ['drafting'])
                self.assertEqual(MODULE.retired_lifecycle_terms(prefix + 'Historical lifecycle: open -> drafting -> closed'), [])

    def test_manifest_reviewed_document_is_not_dirty_specimen(self):
        import hashlib
        document = 'docs/topics/example/requirements.md'
        review = 'docs/topics/example/reviews/requirements.md'
        target = self.root / document
        target.parent.mkdir(parents=True)
        data = b'[manifest](prototype/manifest.json)\n'
        target.write_bytes(data)
        manifest = target.parent / 'prototype/manifest.json'
        manifest.parent.mkdir()
        manifest.write_text(json.dumps({'source': {document: hashlib.sha256(data).hexdigest()}, 'specimens': []}))
        record = self.root / review
        record.parent.mkdir()
        blob = hashlib.sha1(b'blob ' + str(len(data)).encode() + b'\0' + data).hexdigest()
        record.write_text(f'## Round 1\nGit blob {blob}\nprototype manifest SHA-256 {hashlib.sha256(manifest.read_bytes()).hexdigest()}\n')
        self.assertTrue(MODULE.current_document_review(self.root, document, review, [document, review]))
        target.write_bytes(data + b'changed')
        self.assertFalse(MODULE.current_document_review(self.root, document, review, [document, review]))

    def test_scoped_entry_final_blob_uses_final_identity(self):
        import hashlib
        document = 'docs/topics/example/tasks.md'
        review = 'docs/topics/example/reviews/tasks.md'
        target = self.root / document
        target.parent.mkdir(parents=True)
        data = b'final approved'
        target.write_bytes(data)
        blob = hashlib.sha1(b'blob ' + str(len(data)).encode() + b'\0' + data).hexdigest()
        record = self.root / review
        record.parent.mkdir()
        record.write_text(f'## Round 1\n入口文档 blob {"a" * 40}；仅同步审批状态后的最终 blob {blob}。\n')
        self.assertTrue(MODULE.current_document_review(self.root, document, review, [document, review]))
        for identity, expected in [
            (f'入口文档 blob `{"a" * 40}`；仅同步审批状态后的最终 blob `{blob}`。', True),
            (f'`入口文档 blob {"a" * 40}；仅同步审批状态后的最终 blob {blob}`', False),
            (f'入口文档 blob {"a" * 40}；`仅同步审批状态后的最终 blob {blob}`', False),
        ]:
            with self.subTest(identity=identity):
                record.write_text(f'## Round 1\n{identity}\n')
                self.assertEqual(MODULE.current_document_review(self.root, document, review, []), expected)
        record.write_text(f'## Round 1\n另一个 docs/topics/other/tasks.md 入口文档 blob {"a" * 40}；仅同步审批状态后的最终 blob {blob}。\n')
        self.assertFalse(MODULE.current_document_review(self.root, document, review, [document, review]))
        target.write_bytes(b'stale')
        self.assertFalse(MODULE.current_document_review(self.root, document, review, [document, review]))

    def test_scoped_fingerprint_preserves_decoded_filename_bytes(self):
        import os
        scope = {'topic': 'example', 'subject': 'ux/' + os.fsdecode(b'bad-\xff.md')}
        first = MODULE.report_fingerprint(self.root, scope, ['fixture'])
        self.assertEqual(len(first), 64)
        self.assertEqual(first, MODULE.report_fingerprint(self.root, scope, ['fixture']))


if __name__ == "__main__":
    unittest.main()

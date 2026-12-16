import copy
import io
import json
import os
import signal
import tempfile
import unittest
from pathlib import Path
from unittest import mock
from urllib.error import HTTPError

import reuse_pr_checks as REUSE


class ReusePRChecksTest(unittest.TestCase):
    def setUp(self):
        self.first, self.head, self.tip, self.tested, self.tree = (s * 40 for s in "abcde")
        self.repo = "owner/repo"
        self.env = {
            "GITHUB_EVENT_NAME": "push",
            "GITHUB_REF": "refs/heads/main",
            "GITHUB_SHA": self.tip,
            "PUSH_BEFORE": self.first,
            "GITHUB_REPOSITORY": self.repo,
            "GITHUB_SERVER_URL": "https://github.com",
        }
        self.workflow = "ci.yml"
        repo_identity = {"full_name": self.repo}
        self.latest = {
            "id": 21, "run_number": 2, "run_attempt": 1, "status": "completed",
            "conclusion": "success", "head_sha": self.head, "event": "pull_request",
            "path": ".github/workflows/ci.yml", "repository": repo_identity,
            "head_repository": repo_identity,
        }
        self.jobs = [
            {"id": i, "name": job, "status": "completed", "conclusion": "success",
             "run_attempt": 1, "run_id": 21, "head_sha": self.head}
            for i, job in enumerate(("go_checks", *(f"Linux race / Shard {n}" for n in range(8)), "desktop"), 100)
        ]
        self.cask = dict(self.latest, id=31, path=".github/workflows/cask-real-brew.yml")
        self.cask_job = dict(self.jobs[0], id=200, name="cask-real-brew", run_id=31)
        self.git_values = {
            ("rev-list", "--parents", "-n", "1", self.tip): f"{self.tip} {self.first} {self.head}",
            ("merge-base", "--is-ancestor", self.first, self.head): "",
            ("rev-parse", f"{self.tip}^{{tree}}"): self.tree,
            ("rev-parse", f"{self.head}^{{tree}}"): self.tree,
        }
        self.api = mock.Mock(spec=REUSE.GitHub)
        self.api.checkout_sha.return_value = self.tested
        self.results = {
            ("/actions/workflows/ci.yml/runs", "workflow_runs"): [self.latest],
            ("/actions/workflows/cask-real-brew.yml/runs", "workflow_runs"): [self.cask],
            ("/actions/runs/21/attempts/1/jobs", "jobs"): self.jobs,
            ("/actions/runs/31/attempts/1/jobs", "jobs"): [self.cask_job],
        }
        self.api.records.side_effect = lambda path, key, **_: self.results[path, key]
        self.details = {"/actions/runs/21": self.latest,
                        "/actions/runs/31": self.cask,
                        f"/git/commits/{self.tested}": {"tree": {"sha": self.tree}}}
        self.api.get.side_effect = self.details.__getitem__

    def decide(self):
        return REUSE.decision(self.env, self.workflow, self.api, lambda *args: self.git_values[args])

    def assert_full_run(self, reason):
        reusable, message = self.decide()
        self.assertFalse(reusable, message)
        self.assertIn(reason, message)

    def test_all_conditions_hold(self):
        for workflow in ("ci.yml", "cask-real-brew.yml"):
            with self.subTest(workflow=workflow):
                self.workflow = workflow
                self.api.reset_mock()
                reusable, message = self.decide()
                self.assertTrue(reusable, message)
                self.assertIn(self.head, message)
                for source, run in (("ci.yml", 21), ("cask-real-brew.yml", 31)):
                    self.assertIn(f"{source} [PR run {run}]", message)
                    self.assertIn(f"https://github.com/owner/repo/actions/runs/{run}/attempts/1", message)
                    self.api.records.assert_any_call(f"/actions/workflows/{source}/runs", "workflow_runs",
                                                     event="pull_request", head_sha=self.head)
                self.assertEqual(message.count("attempt 1"), 2)
                self.assertEqual(self.api.checkout_sha.call_count, 11)

    def test_independent_event_and_git_requirements(self):
        for field, value, reason in (
            ("GITHUB_EVENT_NAME", "pull_request", "event is not push"),
            ("GITHUB_REF", "refs/heads/release/v1", "ref is not"),
            ("PUSH_BEFORE", "1" * 40, "first parent"),
            ("PUSH_BEFORE", "invalid", "SHAs are unavailable"),
        ):
            with self.subTest(field=field, value=value), mock.patch.dict(self.env, {field: value}):
                self.assert_full_run(reason)
        parent_query = ("rev-list", "--parents", "-n", "1", self.tip)
        for parents in ("", f" {self.first}", f" {self.first} {self.head} {self.tested}"):
            with self.subTest(parents=parents), mock.patch.dict(self.git_values, {parent_query: self.tip + parents}):
                self.assert_full_run("not a two-parent merge")
        ancestry = ("merge-base", "--is-ancestor", self.first, self.head)
        with mock.patch.dict(self.git_values, {ancestry: None}):
            self.assert_full_run("not an ancestor")
        with mock.patch.dict(self.git_values, {("rev-parse", f"{self.tip}^{{tree}}"): self.tested}):
            self.assert_full_run("merge tree differs")
        self.api.records.assert_not_called()

    def test_run_must_match_workflow_event_head_and_repositories(self):
        for field, wrong in (
            ("path", ".github/workflows/cask-real-brew.yml"),
            ("event", "push"),
            ("head_sha", self.first),
            ("repository", {"full_name": "other/repo"}),
            ("head_repository", {"full_name": "other/repo"}),
        ):
            with self.subTest(field=field), mock.patch.dict(self.latest, {field: wrong}):
                self.assert_full_run("no matching pull_request")
        with mock.patch.dict(self.results, {("/actions/workflows/ci.yml/runs", "workflow_runs"): []}):
            self.assert_full_run("no matching pull_request")

    def test_latest_run_wins_over_older_success_in_either_order(self):
        older = dict(self.latest, id=20, run_number=1)
        key = ("/actions/workflows/ci.yml/runs", "workflow_runs")
        for runs in ([older, self.latest], [self.latest, older]):
            with self.subTest(order=[run["id"] for run in runs]), mock.patch.dict(self.results, {key: runs}):
                with mock.patch.dict(self.latest, {"conclusion": "failure"}):
                    self.assert_full_run("latest PR attempt did not succeed")
                with mock.patch.dict(self.latest, {"status": "in_progress"}):
                    self.assert_full_run("latest PR attempt is not completed")
        self.api.checkout_sha.assert_not_called()

    def test_rerun_uses_only_latest_attempt_jobs(self):
        self.latest["run_attempt"] = 2
        rerun_jobs = [dict(job, run_attempt=2) for job in self.jobs]
        self.results["/actions/runs/21/attempts/2/jobs", "jobs"] = rerun_jobs
        reusable, message = self.decide()
        self.assertTrue(reusable, message)
        self.assertIn("/attempts/2", message)
        self.assertIn("attempt 2", message)
        self.assertNotIn(mock.call("/actions/runs/21/attempts/1/jobs", "jobs"), self.api.records.call_args_list)
        rerun_jobs.pop()
        self.assert_full_run("desktop is missing")

    def test_rerun_started_during_lookup_falls_back(self):
        self.details["/actions/runs/21"] = dict(self.latest, run_attempt=2, status="queued")
        self.assert_full_run("attempt changed during lookup")

    def test_old_workflow_jobs_do_not_prove_the_linux_race_matrix(self):
        self.jobs[:] = [
            self.jobs[0],
            dict(self.jobs[1], name="Go race (0)"),
            dict(self.jobs[2], name="Go race (1)"),
            self.jobs[-1],
        ]
        for workflow in ("ci.yml", "cask-real-brew.yml"):
            with self.subTest(workflow=workflow):
                self.workflow = workflow
                self.assert_full_run("Linux race / Shard 0 is missing")

    def test_each_required_job_must_be_present_and_successful(self):
        key = ("/actions/runs/21/attempts/1/jobs", "jobs")
        for job in self.jobs:
            remaining = [other for other in self.jobs if other is not job]
            with (self.subTest(job=job["name"], conclusion="missing"),
                  mock.patch.dict(self.results, {key: remaining})):
                self.assert_full_run("is missing or ambiguous")
            for conclusion in ("skipped", "failure", "cancelled"):
                with self.subTest(job=job["name"], conclusion=conclusion):
                    with mock.patch.dict(job, {"conclusion": conclusion}):
                        self.assert_full_run(f"{job['name']} did not complete successfully")
        with mock.patch.dict(self.jobs[0], {"status": "in_progress"}):
            self.assert_full_run("go_checks did not complete successfully")
        for field, wrong in (("run_attempt", 2), ("run_id", 22), ("head_sha", self.first), ("id", -1)):
            with self.subTest(field=field), mock.patch.dict(self.jobs[0], {field: wrong}):
                self.assert_full_run("unexpected run identity")

    def test_each_job_must_have_checked_out_the_merge_tree(self):
        self.details[f"/git/commits/{self.first}"] = {"tree": {"sha": self.first}}
        for job in self.jobs:
            with self.subTest(job=job["name"]):
                self.api.checkout_sha.side_effect = lambda job_id: self.first if job_id == job["id"] else self.tested
                self.assert_full_run(f"{job['name']} checked out a different tree")

    def test_either_workflows_unsuccessful_latest_run_blocks_reuse_in_both(self):
        for workflow in ("ci.yml", "cask-real-brew.yml"):
            self.workflow = workflow
            for source, latest in (("ci.yml", self.latest), ("cask-real-brew.yml", self.cask)):
                key = (f"/actions/workflows/{source}/runs", "workflow_runs")
                older = dict(latest, id=latest["id"] - 1, run_number=1)
                for override, reason in (
                    ({"conclusion": "failure"}, "did not succeed"),
                    ({"conclusion": "cancelled"}, "did not succeed"),
                    ({"status": "in_progress"}, "is not completed"),
                    ({"status": "queued"}, "is not completed"),
                ):
                    with (self.subTest(workflow=workflow, source=source, override=override),
                          mock.patch.dict(self.results, {key: [older, latest]}),
                          mock.patch.dict(latest, override)):
                        self.assert_full_run(f"{source}: latest PR attempt {reason}")

    def test_cask_job_must_succeed_for_both_workflows(self):
        for workflow in ("ci.yml", "cask-real-brew.yml"):
            self.workflow = workflow
            with self.subTest(workflow=workflow), mock.patch.dict(self.cask_job, {"conclusion": "skipped"}):
                self.assert_full_run("cask-real-brew did not complete successfully")
            with self.subTest(workflow=workflow), mock.patch.dict(self.results, {
                ("/actions/runs/31/attempts/1/jobs", "jobs"): [],
            }):
                self.assert_full_run("cask-real-brew is missing or ambiguous")

    def test_missing_run_is_allowed_only_for_cask_source_in_ci(self):
        for workflow in ("ci.yml", "cask-real-brew.yml"):
            self.workflow = workflow
            for source in ("ci.yml", "cask-real-brew.yml"):
                key = (f"/actions/workflows/{source}/runs", "workflow_runs")
                with self.subTest(workflow=workflow, missing=source), mock.patch.dict(self.results, {key: []}):
                    if (workflow, source) == ("ci.yml", "cask-real-brew.yml"):
                        reusable, message = self.decide()
                        self.assertTrue(reusable, message)
                        self.assertIn("ci.yml [PR run 21]", message)
                        self.assertNotIn("cask-real-brew.yml", message)
                    else:
                        self.assert_full_run(f"{source}: no matching pull_request")

    def test_optional_cask_absence_does_not_cover_lookup_errors_or_mismatched_runs(self):
        self.workflow = "ci.yml"

        def failed_lookup(path, key, **_):
            if path == "/actions/workflows/cask-real-brew.yml/runs":
                raise TimeoutError()
            return self.results[path, key]

        with mock.patch.object(self.api, "records", side_effect=failed_lookup):
            self.assert_full_run("TimeoutError")
        with mock.patch.dict(self.cask, {"event": "push"}):
            self.assert_full_run("cask-real-brew.yml: no matching pull_request")

    def test_main_reports_full_run_with_exit_zero_on_api_errors(self):
        for failure, reason in (
            (TimeoutError(), "TimeoutError"),
            (lambda *_args, **_kwargs: signal.raise_signal(signal.SIGALRM), "lookup exceeded its time budget"),
            (HTTPError("", 403, "rate limit exceeded", {}, None), "HTTP 403"),
            (HTTPError("", 429, "rate limit exceeded", {}, None), "HTTP 429"),
            (json.JSONDecodeError("invalid JSON", "", 0), "JSONDecodeError"),
            (KeyError("missing field"), "KeyError"),
        ):
            with self.subTest(reason=reason), tempfile.TemporaryDirectory() as directory:
                output = Path(directory) / "output"
                summary = Path(directory) / "summary"
                env = dict(self.env, GITHUB_OUTPUT=str(output), GITHUB_STEP_SUMMARY=str(summary),
                           GITHUB_API_URL="https://api.github.com", GH_TOKEN="test")
                evaluate = REUSE.evaluate
                self.api.records.side_effect = failure
                with (mock.patch.dict(os.environ, env),
                      mock.patch.object(REUSE.sys, "argv", ["reuse_pr_checks.py", self.workflow]),
                      mock.patch.object(REUSE, "GitHub", return_value=self.api),
                      mock.patch.object(REUSE, "evaluate", side_effect=lambda e, w, api, _: evaluate(
                          e, w, api, lambda *args: self.git_values[args])),
                      mock.patch("sys.stdout", new_callable=io.StringIO) as stdout):
                    self.assertIsNone(REUSE.main())
                self.assertEqual(output.read_text(), "reusable=false\n")
                self.assertIn(reason, stdout.getvalue())
                self.assertEqual(summary.read_text(), stdout.getvalue())

    def test_latest_run_and_required_jobs_can_be_on_later_pages(self):
        fake = REUSE.GitHub("https://api.github.com", self.repo, "test")
        for key, path, first, second in (
            ("workflow_runs", "/actions/workflows/ci.yml/runs",
             [dict(self.latest, id=i, run_number=1, conclusion="failure") for i in range(200, 300)],
             [self.latest]),
            ("jobs", "/actions/runs/21/attempts/1/jobs",
             [dict(self.jobs[0], id=i, name=f"other-{i}") for i in range(200, 300)], self.jobs),
        ):
            with self.subTest(key=key):
                response = [{"total_count": len(first + second), key: page} for page in (first, second)]
                with mock.patch.object(fake, "get", side_effect=response) as get:
                    self.assertEqual(fake.records(path, key), first + second)
                    self.assertEqual(get.call_args_list, [mock.call(f"{path}?per_page=100&page={i}") for i in (1, 2)])

    def test_pagination_rejects_truncated_and_duplicate_results(self):
        fake = REUSE.GitHub("https://api.github.com", self.repo, "test")
        for rows in ([], [self.latest, copy.deepcopy(self.latest)]):
            with self.subTest(rows=len(rows)):
                with mock.patch.object(fake, "get", return_value={"total_count": 2, "workflow_runs": rows}):
                    with self.assertRaises(REUSE.FullRun):
                        fake.records("/runs", "workflow_runs")

    def test_checkout_log_requires_unique_observed_sha_and_bounds_download(self):
        fake = REUSE.GitHub("https://api.github.com", self.repo, "test")
        log = ("2026-12-13T02:29:45.3043740Z [command]/opt/homebrew/bin/git log -1 --format=%H\n"
               f"2026-12-13T02:29:45.3145510Z {self.tested}\n").encode()
        with mock.patch.object(fake, "read", return_value=log) as read:
            self.assertEqual(fake.checkout_sha(100), self.tested)
            read.assert_called_once_with("/actions/jobs/100/logs", 256 * 1024)
        for invalid in (b"", log + log, log.replace(b"git log", b"arbitrary")):
            with self.subTest(invalid=invalid), mock.patch.object(fake, "read", return_value=invalid):
                with self.assertRaisesRegex(REUSE.FullRun, "missing or ambiguous"):
                    fake.checkout_sha(100)


if __name__ == "__main__":
    unittest.main()

"""Decide whether a main push can reuse successful PR workflow attempts."""

import http.client
import json
import os
import re
import signal
import subprocess
import sys
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode
from urllib.request import Request, urlopen


REQUIRED_JOBS = {
    "ci.yml": ("go_checks", *(f"Linux race / Shard {i}" for i in range(8)), "desktop"),
    "cask-real-brew.yml": ("cask-real-brew",),
}
SHA = re.compile(r"[0-9a-f]{40}")
CHECKOUT_SHA = re.compile(
    rb"^[\dT:.Z-]+ \[command\][^\r\n]+/git log -1 --format=%H\r?\n"
    rb"[\dT:.Z-]+ ([0-9a-f]{40})\r?$",
    re.MULTILINE,
)


class FullRun(Exception):
    """The available evidence does not support reuse."""


def require(condition, reason):
    if not condition:
        raise FullRun(reason)


def git(*args):
    result = subprocess.run(["git", *args], capture_output=True, text=True, timeout=10)
    if args[0] == "merge-base" and result.returncode == 1:
        return None
    result.check_returncode()
    return result.stdout.strip()


class GitHub:
    def __init__(self, api_url, repo, token):
        self.url = f"{api_url}/repos/{repo}"
        self.token = token

    def read(self, path, limit=-1):
        request = Request(self.url + path, headers={
            "Accept": "application/vnd.github+json",
            "X-GitHub-Api-Version": "2022-11-28",
        })
        # The job-log endpoint redirects to a signed URL on another host.
        request.add_unredirected_header("Authorization", f"Bearer {self.token}")
        with urlopen(request, timeout=10) as response:
            return response.read(limit)

    def get(self, path):
        return json.loads(self.read(path))

    def records(self, path, key, **query):
        rows = []
        total = None
        for page in range(1, 11):
            params = urlencode(dict(query, per_page=100, page=page))
            result = self.get(f"{path}?{params}")
            count = result["total_count"]
            require(type(count) is int and 0 <= count < 1000, "API result count is invalid or capped")
            if total is None:
                total = count
            batch = result[key]
            require(isinstance(batch, list) and count == total, "API result changed during pagination")
            require(len(batch) == min(100, total - len(rows)), "API page is incomplete")
            rows.extend(batch)
            if len(rows) == total:
                require(len({row["id"] for row in rows}) == total, "API results contain duplicate IDs")
                return rows
        raise FullRun("API page limit exceeded")

    def checkout_sha(self, job_id):
        # Checkout runs first in each product job. Only read the log prefix.
        matches = CHECKOUT_SHA.findall(self.read(f"/actions/jobs/{job_id}/logs", 256 * 1024))
        require(len(matches) == 1, "PR checkout SHA is missing or ambiguous")
        return matches[0].decode("ascii")


def positive_int(value):
    return type(value) is int and value > 0


def evaluate(env, workflow, api, git_command=git):
    require(env.get("GITHUB_EVENT_NAME") == "push", "event is not push")
    require(env.get("GITHUB_REF") == "refs/heads/main", "ref is not refs/heads/main")
    before, sha = env.get("PUSH_BEFORE", ""), env.get("GITHUB_SHA", "")
    require(SHA.fullmatch(before) and SHA.fullmatch(sha), "push SHAs are unavailable")
    commit, *parents = git_command("rev-list", "--parents", "-n", "1", sha).split()
    require(commit == sha and len(parents) == 2, "push tip is not a two-parent merge")
    first, second = parents
    require(before == first, "push before SHA differs from the merge's first parent")
    # With a forward-only main and a PR targeting main, its earlier base is
    # an ancestor of P1, so P1 <= P2 makes the synthetic merge's tree P2's.
    # The checkout proof below also covers retargeted PRs or rewritten bases.
    require(git_command("merge-base", "--is-ancestor", first, second) is not None,
            "first parent is not an ancestor of the PR head")
    tree = git_command("rev-parse", f"{sha}^{{tree}}")
    require(tree == git_command("rev-parse", f"{second}^{{tree}}"),
            "merge tree differs from the PR head tree")

    trees = {second: tree}
    sources = []
    for source in REQUIRED_JOBS:
        optional = workflow == "ci.yml" and source == "cask-real-brew.yml"
        try:
            evidence = verify_run(env, source, second, tree, trees, api, optional=optional)
        except FullRun as error:
            raise FullRun(f"{source}: {error}") from error
        if evidence is not None:
            sources.append(evidence)
    return f"Reuse macOS checks for head {second} from " + "; ".join(sources) + "."


def verify_run(env, workflow, head, tree, trees, api, *, optional):
    repo = env["GITHUB_REPOSITORY"]
    path = f".github/workflows/{workflow}"

    def matches(run):
        return (run["path"] == path and run["event"] == "pull_request" and run["head_sha"] == head
                and (run["repository"] or {}).get("full_name") == repo
                and (run["head_repository"] or {}).get("full_name") == repo)

    runs = api.records(f"/actions/workflows/{workflow}/runs", "workflow_runs",
                       event="pull_request", head_sha=head)
    # Cask push and PR path filters agree. A Cask push still runs its own full
    # checks when there is no Cask PR run to reuse.
    if optional and not runs:
        return None
    matching = [run for run in runs if matches(run)]
    require(matching, "no matching pull_request workflow run from this repository")
    require(all(positive_int(run["run_number"]) for run in matching), "invalid workflow run number")
    latest = max(matching, key=lambda run: run["run_number"])
    run_id, attempt = latest["id"], latest["run_attempt"]
    require(positive_int(run_id) and positive_int(attempt), "invalid run or attempt ID")
    require(latest["status"] == "completed", "latest PR attempt is not completed")
    require(latest["conclusion"] == "success", "latest PR attempt did not succeed")
    run_path = f"/actions/runs/{run_id}"
    jobs = api.records(f"{run_path}/attempts/{attempt}/jobs", "jobs")
    for name in REQUIRED_JOBS[workflow]:
        named = [job for job in jobs if job["name"] == name]
        require(len(named) == 1, f"PR job {name} is missing or ambiguous in the latest attempt")
        job = named[0]
        require(positive_int(job["run_attempt"]) and job["run_attempt"] == attempt
                and job["run_id"] == run_id and job["head_sha"] == head and positive_int(job["id"]),
                f"PR job {name} has unexpected run identity")
        require(job["status"] == "completed" and job["conclusion"] == "success",
                f"PR job {name} did not complete successfully")
        tested = api.checkout_sha(job["id"])
        if tested not in trees:
            trees[tested] = api.get(f"/git/commits/{tested}")["tree"]["sha"]
        require(trees[tested] == tree, f"PR job {name} checked out a different tree")

    # A rerun may start while the attempt-specific jobs and checkout logs are read.
    current = api.get(run_path)
    require(matches(current) and current["id"] == run_id
            and positive_int(current["run_attempt"]) and current["run_attempt"] == attempt
            and current["status"] == "completed" and current["conclusion"] == "success",
            "latest PR attempt changed during lookup")
    link = f"{env['GITHUB_SERVER_URL']}/{repo}/actions/runs/{run_id}/attempts/{attempt}"
    return f"{workflow} [PR run {run_id}]({link}), attempt {attempt}"


def decision(env, workflow, api, git_command=git):
    try:
        return True, evaluate(env, workflow, api, git_command)
    except FullRun as error:
        reason = str(error)
    except HTTPError as error:
        reason = f"GitHub API HTTP {error.code}"
        error.close()
    except (URLError, OSError, http.client.HTTPException, subprocess.SubprocessError,
            ValueError, KeyError, TypeError, AttributeError) as error:
        reason = f"lookup failed ({type(error).__name__})"
    return False, f"Run full macOS checks. {reason}."


def main():
    env = os.environ
    repo = env["GITHUB_REPOSITORY"]
    api = GitHub(env["GITHUB_API_URL"], repo, env["GH_TOKEN"])

    def timed_out(_signum, _frame):
        raise FullRun("lookup exceeded its time budget")

    # Bound all API pages and streamed logs together, before the job timeout.
    previous = signal.signal(signal.SIGALRM, timed_out)
    signal.alarm(90)
    try:
        reusable, message = decision(env, sys.argv[1], api)
    finally:
        signal.alarm(0)
        signal.signal(signal.SIGALRM, previous)
    print(message, flush=True)
    with Path(env["GITHUB_STEP_SUMMARY"]).open("a") as summary:
        print(message, file=summary)
    with Path(env["GITHUB_OUTPUT"]).open("a") as output:
        print(f"reusable={str(reusable).lower()}", file=output)


if __name__ == "__main__":
    main()

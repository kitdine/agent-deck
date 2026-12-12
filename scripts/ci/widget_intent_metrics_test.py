"""Exercise the build check with private bundles and a stand-in for macOS plutil."""

import json
import os
from pathlib import Path
import plistlib
import subprocess
import tempfile
import unittest


CHECK = Path(__file__).resolve().parents[1] / "check-macos-widget-intents.sh"
ACTIONS = Path("Contents/Resources/Metadata.appintents/extract.actionsdata")
INFO = Path("Contents/Info.plist")
PRIVATE = "private-marker\n::error::$(touch leaked)"
PLUTIL = r"""
mock_plutil() {
  local file="${!#}"
  case "$1" in
    -extract)
      if [[ -f "$file.missing" ]]; then echo 'private-marker' >&2; return 1; fi
      if [[ -f "$file.wrong" ]]; then echo 'private-marker'; return; fi
      local intent=${2#actions.}
      echo "${intent%.identifier}"
      ;;
    -convert)
      if [[ -f "$file.error" ]]; then echo 'private-marker' >&2; return 1; fi
      cat "$file.json"
      ;;
    *) return 2 ;;
  esac
}
"""


def verified_metadata():
    clients = ["codex", "claude", "antigravity"]

    def parameter(name, title, enum, default):
        entries = ["LNValueTypeSpecificMetadataKeyDefaultValue", {"string": {"wrapper": default}}]
        if name != "period":
            entries.extend(["LNValueTypeMetadataKeyLinkEnumerationSupportedValues",
                            {"array": {"elements": [{"string": {"wrapper": v}} for v in clients]}}])
        return {"name": name, "title": {"key": title}, "isOptional": name != "period",
                "valueType": {"linkEnumeration": {"wrapper": {"identifier": enum}}},
                "typeSpecificMetadata": entries}

    def enumeration(name, values, titles):
        return {"identifier": name, "cases": [
            {"identifier": v, "displayRepresentation": {"title": {"key": t}}}
            for v, t in zip(values, titles)]}

    return {
        "actions": {
            "QuotaWidgetIntent": {"parameters": [
                parameter("client", "Client", "QuotaWidgetClient", "codex"),
                parameter("secondClient", "Second client", "QuotaWidgetSecondaryClient", "claude")]},
            "ClientComparisonWidgetIntent": {
                "systemProtocols": ["com.apple.link.systemProtocol.WidgetConfiguration"],
                "parameters": [parameter("period", "Period", "WidgetPeriod", "today")]},
        },
        "enums": [enumeration(name, clients, ["Codex", "Claude", "Antigravity"])
                  for name in ("QuotaWidgetClient", "QuotaWidgetSecondaryClient")] + [
                      enumeration("WidgetPeriod", ["today", "7d", "30d"], ["Today", "7 days", "30 days"])],
    }


class WidgetIntentMetricsTest(unittest.TestCase):
    def setUp(self):
        private = tempfile.TemporaryDirectory()
        self.addCleanup(private.cleanup)
        self.root = Path(private.name)
        # A non-isolated interpreter reading its program from stdin would
        # load this file instead of the standard library's json module.
        (self.root / "json.py").write_text("open('shadow-import', 'w').close()\n")
        self.script = self.root / "check.sh"
        self.script.write_text(PLUTIL + CHECK.read_text().replace("/usr/bin/plutil", "mock_plutil"))
        self.host = self.root / (PRIVATE + ".app")
        self.widget = self.host / "Contents/PlugIns/AgentDeckWidget.appex"
        for bundle in (self.host, self.widget):
            (bundle / ACTIONS).parent.mkdir(parents=True)
            (bundle / ACTIONS).with_suffix(".actionsdata.json").write_text(json.dumps(verified_metadata()))
        (self.host / INFO).write_bytes(plistlib.dumps({"CFBundleIdentifier": PRIVATE, "version": 99}))
        (self.host / ACTIONS).write_text(json.dumps({"version": 4, "generator": PRIVATE, PRIVATE: [True]}))
        (self.widget / INFO).write_bytes(plistlib.dumps({"CFBundleVersion": PRIVATE}, fmt=plistlib.FMT_BINARY))
        (self.widget / ACTIONS).write_bytes(plistlib.dumps({"version": 7, "generator": PRIVATE},
                                                         fmt=plistlib.FMT_BINARY))

    def check(self, success=True, event="pull_request", actions="true", expect_metrics=True):
        env = {"PATH": os.environ["PATH"], "HOME": str(self.root)}
        if actions is not None:
            env["GITHUB_ACTIONS"] = actions
        if event is not None:
            env["GITHUB_EVENT_NAME"] = event
        result = subprocess.run(["bash", self.script, self.host], cwd=self.root, capture_output=True, timeout=15,
                                env=env)
        self.assertFalse((self.root / "shadow-import").exists())
        self.assertFalse((self.root / "leaked").exists())
        self.assertFalse(any(token in result.stdout + result.stderr
                             for token in (b"private-marker", b"::", os.fsencode(self.root), b"generator")))
        if not success:
            self.assertEqual(result.returncode, 1)
            self.assertFalse(result.stdout)
            return result.stderr
        self.assertEqual(result.returncode, 0)
        self.assertFalse(result.stderr)
        if not expect_metrics:
            self.assertFalse(result.stdout)
            return
        lines = result.stdout.splitlines()
        self.assertEqual(len(lines), 4)
        return [json.loads(line) for line in lines]

    def test_order_and_privacy(self):
        rows = self.check()
        for row, (bundle, role, path, kind, fmt, nodes, depth, version) in zip(rows, (
                (self.host, "host", INFO, "info", "xml_plist", 3, 1, None),
                (self.host, "host", ACTIONS, "actions", "json", 5, 2, 4),
                (self.widget, "widget", INFO, "info", "binary_plist", 2, 1, None),
                (self.widget, "widget", ACTIONS, "actions", "binary_plist", 3, 1, 7))):
            expected = {"role": role, "kind": kind, "bytes": (bundle / path).stat().st_size, "format": fmt,
                        "nodes": nodes, "depth": depth}
            if version is not None:
                expected["format_version"] = version
            for key in ("bytes", "nodes", "depth", "format_version"):
                if key in expected:
                    self.assertIs(type(row[key]), int)
            self.assertEqual(row, expected)

    def test_non_integer_versions_and_unknown_format(self):
        (self.host / INFO).write_bytes(b"invalid private-marker")
        for value in (True, 1.0, "7", PRIVATE, -1, 2**63, None, [1], {"number": 2}):
            with self.subTest(value_type=type(value).__name__):
                (self.host / ACTIONS).write_text(json.dumps({"version": value}))
                rows = self.check()
                self.assertEqual(rows[0], {"role": "host", "kind": "info", "format": "unknown",
                                           "bytes": (self.host / INFO).stat().st_size})
                self.assertNotIn("format_version", rows[1])

    def test_plist_versions_and_nested_containers(self):
        (self.host / ACTIONS).write_bytes(plistlib.dumps({"formatVersion": 3, PRIVATE: [[{}]]}))
        (self.widget / ACTIONS).write_bytes(plistlib.dumps({"version": True}, fmt=plistlib.FMT_BINARY))
        rows = self.check()
        self.assertEqual(rows[1]["format_version"], 3)
        self.assertEqual(rows[1]["depth"], 3)
        self.assertNotIn("format_version", rows[3])

    def test_cyclic_binary_plist_omits_tree_statistics(self):
        cycle = []
        cycle.append(cycle)
        data = plistlib.dumps({PRIVATE: cycle}, fmt=plistlib.FMT_BINARY)
        (self.widget / INFO).write_bytes(data)
        self.assertEqual(self.check()[2], {"role": "widget", "kind": "info",
                                          "bytes": len(data), "format": "binary_plist"})

    def test_failures_are_private_and_never_partial(self):
        for role, bundle in (("host", self.host), ("widget", self.widget)):
            for suffix, message in (
                (".missing", "missing Widget configuration intent ClientPeriodWidgetIntent"),
                (".wrong", "unexpected Widget configuration identifier for ClientPeriodWidgetIntent"),
                (".error", "unexpected Quota or client comparison configuration metadata"),
            ):
                with self.subTest(role=role, failure=suffix):
                    marker = Path(str(bundle / ACTIONS) + suffix)
                    marker.touch()
                    try:
                        self.assertEqual(self.check(success=False), f"{role}: {message}\n".encode())
                    finally:
                        marker.unlink()
        converted = Path(str(self.widget / ACTIONS) + ".json")
        invalid = verified_metadata()
        invalid["enums"][0]["cases"].reverse()
        converted.write_text(json.dumps(invalid))
        self.check(success=False)
        converted.write_text(json.dumps({"actions": PRIVATE}))
        self.check(success=False)
        converted.write_text(json.dumps(verified_metadata()))
        (self.widget / INFO).unlink()
        self.check(success=False)

    def test_other_callers_keep_the_gate_without_collecting_metrics(self):
        (self.widget / INFO).unlink()
        for actions, event in (
            (None, None), (None, "pull_request"), ("false", "pull_request"), ("TRUE", "pull_request"),
            ("true", None), ("true", "push"), ("true", "workflow_dispatch"),
            ("true", "release"), ("true", "pull_request_target"),
        ):
            with self.subTest(actions=actions, event=event):
                self.check(event=event, actions=actions, expect_metrics=False)
                marker = Path(str(self.widget / ACTIONS) + ".missing")
                marker.touch()
                self.check(success=False, event=event, actions=actions, expect_metrics=False)
                marker.unlink()


if __name__ == "__main__":
    unittest.main()

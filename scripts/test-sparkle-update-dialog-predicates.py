#!/usr/bin/env python3
"""Exercise the actual Swift prompt predicates against synthetic AX attributes."""
import re
import subprocess
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SOURCE = ROOT / "apps/macos/AgentDeckUpdateAcceptanceTests/UpdateAcceptanceTests.swift"

FIXTURE = r'''
func runChecks() -> Int32 {
    var failures = 0
    func expect(_ condition: @autoclosure () -> Bool, _ description: String) {
        if !condition() {
            print("FAIL: " + description)
            failures += 1
        }
    }
    func ax(_ key: String, _ text: String) -> [String: String] {
        var attributes = ["label": "", "title": "", "value": ""]
        attributes[key] = text
        return attributes
    }

    for key in ["label", "title", "value"] {
        expect(AcceptanceSystemPrompt.pythonHeading.evaluate(with: ax(key, "Allow “Python” to find devices on\nlocal networks?")),
               "Python local-network heading in \(key)")
        expect(AcceptanceSystemPrompt.denyButton.evaluate(with: ax(key, "Don't Allow")), "deny button in \(key)")
        expect(AcceptanceSystemPrompt.denyButton.evaluate(with: ax(key, "Don’t Allow")), "curly deny button in \(key)")
    }
    expect(!AcceptanceSystemPrompt.pythonHeading.evaluate(with: ax("value", "Allow “Other” to find devices on local networks?")),
           "other app heading is refused")
    expect(!AcceptanceSystemPrompt.pythonHeading.evaluate(with: ax("value", "Allow “Python” to access your photos?")),
           "other Python permission is refused")
    expect(!AcceptanceSystemPrompt.denyButton.evaluate(with: ax("title", "Allow")), "permission-granting button is refused")

    let host = AcceptanceSystemPrompt.notifications
    expect(AcceptanceSystemPrompt.shouldInspect(host, pid: 10, visiblePIDs: [10]), "visible prompt agent is inspected")
    expect(!AcceptanceSystemPrompt.shouldInspect(host, pid: 20, visiblePIDs: [10]), "hidden prompt agent is ignored")
    expect(!AcceptanceSystemPrompt.shouldInspect("com.apple.finder", pid: 10, visiblePIDs: [10]), "visible Finder is ignored")
    expect(AcceptanceSystemPrompt.canDeny(host, headings: 1, buttons: 1, actionable: true), "exact known prompt can be denied")
    expect(!AcceptanceSystemPrompt.canDeny("com.apple.SecurityAgent", headings: 1, buttons: 1, actionable: true),
           "other prompt host cannot be dismissed")
    expect(!AcceptanceSystemPrompt.canDeny(host, headings: 0, buttons: 1, actionable: true), "unknown notification is refused")
    expect(!AcceptanceSystemPrompt.canDeny(host, headings: 1, buttons: 2, actionable: true), "ambiguous denial is refused")
    expect(!AcceptanceSystemPrompt.canDeny(host, headings: 1, buttons: 1, actionable: false), "inaccessible denial is refused")
    return failures == 0 ? 0 : 1
}
exit(runChecks())
'''

MUTATIONS = (
    ("N1-heading", "label MATCHES %@ OR title MATCHES %@ OR value MATCHES %@",
     "label MATCHES %@ OR label MATCHES %@ OR label MATCHES %@", "Python local-network heading in value"),
    ("N1-button", "label IN %@ OR title IN %@ OR value IN %@", "label IN %@ OR label IN %@ OR label IN %@", "deny button in title"),
    ("N1-host", "hosts.contains(bundleID) && visiblePIDs.contains(pid)", "visiblePIDs.contains(pid)", "visible Finder is ignored"),
    ("N1-visibility", "hosts.contains(bundleID) && visiblePIDs.contains(pid)", "hosts.contains(bundleID)", "hidden prompt agent is ignored"),
    ("N1-denial", "bundleID == notifications && headings == 1", "headings == 1", "other prompt host cannot be dismissed"),
)


def run(directory, source):
    main = directory / "main.swift"
    main.write_text("import Foundation\n" + source + FIXTURE, encoding="utf-8")
    output = directory / "predicates"
    compiled = subprocess.run(["xcrun", "swiftc", "-swift-version", "6", "-module-cache-path", str(directory / "cache"), str(main), "-o", str(output)],
                              capture_output=True, text=True, timeout=60)
    if compiled.returncode:
        raise RuntimeError(f"build failed: {compiled.stderr}")
    return subprocess.run([str(output)], capture_output=True, text=True, timeout=30)


def main():
    source = SOURCE.read_text(encoding="utf-8")
    match = re.search(r"^private enum AcceptanceSystemPrompt \{.*?^\}", source, re.MULTILINE | re.DOTALL)
    if not match:
        raise RuntimeError("AcceptanceSystemPrompt could not be read")
    if any(source.count("AcceptanceSystemPrompt." + name) != 1
           for name in ("shouldInspect", "pythonHeading", "denyButton", "canDeny")):
        raise RuntimeError("XCUITest must use every tested prompt decision")
    with tempfile.TemporaryDirectory() as temporary:
        directory = Path(temporary)
        result = run(directory, match[0])
        if result.returncode != 0:
            raise RuntimeError(f"unmodified predicate control failed: {result.stdout}{result.stderr}")
        print("ok - Swift prompt predicates against 20 synthetic AX assertions")
        for name, old, new, failure in MUTATIONS:
            if match[0].count(old) != 1:
                raise RuntimeError(f"{name}: stale mutation")
            result = run(directory, match[0].replace(old, new))
            expected = f"FAIL: {failure}"
            if result.returncode != 1 or expected not in result.stdout.splitlines():
                raise RuntimeError(f"{name}: expected an assertion failure, got {result.returncode}: {result.stdout}{result.stderr}")
            print(name)
            print(expected)
        print(f"ok - {len(MUTATIONS)} Swift predicate mutations caught after successful compilation")


if __name__ == "__main__":
    main()

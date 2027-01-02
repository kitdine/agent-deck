#!/usr/bin/env python3
"""Private macOS build and XCTest guards for the resident Helper suite."""

import copy
import ctypes
from datetime import datetime
import hashlib
import json
import os
from pathlib import Path
import plistlib
import pwd
import re
import secrets
import select
import shlex
import shutil
import stat
import struct
import subprocess
import sys
import threading
import time
import xml.etree.ElementTree as ET
from collections import Counter
from contextlib import contextmanager, nullcontext, suppress
from functools import wraps


SUITE = "AgentDeckSharedTests/ResidentHelperSessionTests"
TEST_SOURCE = Path("apps/macos/AgentDeckTests/ResidentHelperSessionTests.swift")
ROUTING_SUITE = "AgentDeckSharedTests/ResidentReadRoutingTests"
SUITE_SOURCES = {SUITE: TEST_SOURCE, ROUTING_SUITE: TEST_SOURCE.with_name("ResidentReadRoutingTests.swift")}
# Suites that need the App as their host. The private route builds no test host
# and never admits them; test-macos-app.sh runs them in its isolated App.
APP_SUITES = {"AgentDeckAppTests/" + name: Path(f"apps/macos/AgentDeckAppTests/{name}.swift")
              for name in ("ResidentAppDrainTests", "ResidentHandoffTests")}
HOSTED_SUITES = {"resident": SUITE, "routing": ROUTING_SUITE}
MAC = Path("apps/macos")
PROJECT = MAC / "AgentDeck.xcodeproj"
APP_PRODUCT = Path("build/DerivedData/Build/Products/Debug/AgentDeck.app")
FIXED_HELPER = Path("source/apps/macos/build/agentdeck")
INNER_HELPER = APP_PRODUCT / "Contents/Helpers/agentdeck"
CORE_SERVICES = Path("/System/Library/Frameworks/CoreServices.framework")
LS_TOOL = CORE_SERVICES / "Versions/Current/Frameworks/LaunchServices.framework/Versions/Current/Support/lsregister"
LS_NAMES = ("com.apple.lsd.mapdb", "com.apple.lsd.modifydb", "com.apple.coreservices.launchservicesd")
SAFE_ENV = {"PATH": "/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL": "C"}
EMBED_SCRIPT = '''set -eu
helper="${PROJECT_DIR}/build/agentdeck"
destination="${TARGET_BUILD_DIR}/${CONTENTS_FOLDER_PATH}/Helpers"
if [ ! -x "$helper" ]; then
  echo "Embedded AgentDeck helper is missing: $helper" >&2
  exit 1
fi
mkdir -p "$destination"
/usr/bin/install -m 0755 "$helper" "$destination/agentdeck"
'''
MACHO = {bytes.fromhex(value) for value in ("cffaedfe", "feedfacf", "cefaedfe", "feedface",
                                                   "cafebabe", "bebafeca", "cafebabf", "bfbafeca")}

# Sparkle 2.11.0, Package.swift at bef2743ccad93e1c04e70c44cd80252d90d2637f.
SPARKLE_URL = "https://github.com/sparkle-project/Sparkle/releases/download/2.11.0/Sparkle-for-Swift-Package-Manager.zip"
SPARKLE_SHA256 = "f5328479d1cc4474e22ee872b4bba05f1db736490aedf9edfa50cf07f98a6c15"
OFFLINE_PACKAGE = Path("SourcePackages/artifacts/sparkle/Sparkle/Sparkle.xcframework")
SPARKLE_SLICE = Path("macos-arm64_x86_64/Sparkle.framework")
SPARKLE = Path("Contents/Frameworks/Sparkle.framework")
SPARKLE_LINKS = {name: "Versions/Current/" + name for name in
                 ("Autoupdate", "Headers", "Modules", "PrivateHeaders", "Resources", "Sparkle", "Updater.app", "XPCServices")}
SPARKLE_LINKS["Versions/Current"] = "B"
SPARKLE_BUNDLES = {Path("Versions/B") / name for name in
                   ("Updater.app", "XPCServices/Downloader.xpc", "XPCServices/Installer.xpc")}
SPARKLE_ALIAS = Path("Updater.app")
SPARKLE_MACHO = {"Versions/B/Sparkle", "Versions/B/Autoupdate",
                 *(str(p / "Contents/MacOS" / p.stem) for p in SPARKLE_BUNDLES)}
SPARKLE_DSYMS = ("Sparkle.framework", "Autoupdate", "Updater.app", "Downloader.xpc", "Installer.xpc")
XCTEST_FRAMEWORKS = {
    **{name: "Frameworks" for name in ("XCTest", "Testing", "XCUIAutomation")},
    **{name: "PrivateFrameworks" for name in ("XCUnit", "XCTestCore", "XCTestSupport", "XCTAutomationSupport")},
}
XCTEST_LIBS = ("libXCTestSwiftSupport.dylib", "libXCTestBundleInject.dylib")


def require(condition, message):
    if not condition:
        raise ValueError(message)


def sha(path):
    fingerprint = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            fingerprint.update(block)
    return fingerprint.hexdigest()


def dump(path, value):
    path.write_text(json.dumps(value, indent=2, sort_keys=True) + "\n")


def load(path):
    return json.loads(path.read_text())


def canonical(path):
    return path.resolve(strict=True)


def root_identity(root):
    info = root.lstat()
    require(root.parent == Path("/private/tmp") and root.name.startswith("agentdeck-macos-xctest.")
            and canonical(root) == root and stat.S_ISDIR(info.st_mode) and info.st_uid == os.getuid()
            and stat.S_IMODE(info.st_mode) == 0o700, "invalid private XCTest root")
    return f"{info.st_dev}:{info.st_ino}"


def test_names(repo, suite=SUITE):
    sources = SUITE_SOURCES | APP_SUITES
    require(suite in sources, "unsupported resident XCTest class")
    source = repo / sources[suite]
    require(source.is_file() and not source.is_symlink(), "missing resident XCTest source")
    name = suite.split("/")[1]
    bodies = re.findall(r"^final class " + name + r": XCTestCase[^{]*\{(.*?)^\}", source.read_text(), re.M | re.S)
    require(len(bodies) == 1, "missing or ambiguous resident XCTest class")
    names = re.findall(r"^(?:    |\t)func (test[A-Za-z0-9_]+)\(\)", bodies[0], re.M)
    require(names and len(names) == len(set(names)), "empty or duplicate resident XCTest methods")
    if suite == SUITE:
        require(len(names) == 16 and "testEmbeddedHelperHandshakeAndMiss" in names,
                "the resident suite no longer has the expected 16 distinct methods")
    return set(names)


def selector(repo, selected, opted_in, suites=SUITE_SOURCES):
    require(opted_in in ("0", "1"), "invalid registration mode")
    parts = selected.split("/")
    suite = "/".join(parts[:2])
    require(len(parts) in (2, 3) and suite in suites, "unsupported resident XCTest selector")
    names = test_names(repo, suite)
    require(len(parts) == 2 or parts[2] in names, "unsupported resident XCTest method")
    require(opted_in == "0" or selected == SUITE, "registration requires the exact full resident suite")
    return suite, names if len(parts) == 2 else {parts[2]}


def source_files(repo, output=None):
    environment = dict(SAFE_ENV, GIT_CONFIG_GLOBAL="/dev/null", GIT_CONFIG_NOSYSTEM="1")
    data = subprocess.check_output(["/usr/bin/git", "--no-optional-locks", "-c", "core.fsmonitor=false",
                                    "-C", str(repo), "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
                                   env=environment)
    files = {}
    for name in sorted(set(data.split(b"\0")) - {b""}):
        relative = Path(os.fsdecode(name))
        source = repo / relative
        require(not relative.is_absolute() and ".." not in relative.parts and canonical(source.parent) == source.parent,
                f"unsafe source input {relative}")
        require(not relative.is_relative_to(MAC / "build"), f"unexpected generated input {relative}")
        mode = source.lstat().st_mode
        dest = output / relative if output else None
        if dest:
            dest.parent.mkdir(parents=True, exist_ok=True)
        if stat.S_ISLNK(mode):
            link = os.readlink(source)
            require(not Path(link).is_absolute() and canonical(source).is_relative_to(repo), f"external source link {relative}")
            files[str(relative)] = ["symlink", link]
            if dest:
                dest.symlink_to(link)
        else:
            require(stat.S_ISREG(mode), f"unsupported source input {relative}")
            if dest:
                shutil.copyfile(source, dest)
                dest.chmod(mode & 0o700)
            files[str(relative)] = [oct(stat.S_IMODE(mode)), sha(dest or source)]
    require(files, "empty source snapshot")
    return files


def xcode_project(pbx):
    return json.loads(subprocess.check_output(["/usr/bin/plutil", "-convert", "json", "-o", "-", str(pbx)],
                                              stderr=subprocess.PIPE))


def replace_once(text, old, new):
    require(text.count(old) == 1, f"unexpected private project match: {old}")
    return text.replace(old, new, 1)


def build_config(objects, target):
    config = objects[objects[target]["buildConfigurationList"]]
    return next(key for key in config["buildConfigurations"] if objects[key]["name"] == "Debug")


def make_scheme(directory, name, reference, testable=None):
    scheme = ET.Element("Scheme", LastUpgradeVersion="2600", version="1.7")
    action = ET.SubElement(scheme, "BuildAction", parallelizeBuildables="YES",
                           buildImplicitDependencies="YES" if testable is None else "NO", buildArchitectures="Automatic")
    entries = ET.SubElement(action, "BuildActionEntries")
    entry = ET.SubElement(entries, "BuildActionEntry", buildForTesting="YES" if testable is not None else "NO",
                          buildForRunning="NO" if testable is not None else "YES", buildForProfiling="NO",
                          buildForArchiving="NO", buildForAnalyzing="NO")
    entry.append(copy.deepcopy(reference))
    test_action = ET.SubElement(scheme, "TestAction", buildConfiguration="Debug",
                               selectedDebuggerIdentifier="Xcode.DebuggerFoundation.Debugger.LLDB",
                               selectedLauncherIdentifier="Xcode.DebuggerFoundation.Launcher.LLDB",
                               shouldUseLaunchSchemeArgsEnv="NO")
    children = ET.SubElement(test_action, "Testables")
    if testable is not None:
        children.append(copy.deepcopy(testable))
    ET.indent(scheme)
    ET.ElementTree(scheme).write(directory / f"{name}.xcscheme", encoding="UTF-8", xml_declaration=True)


def project_routing(source, project, objects, app_id):
    app = objects[app_id]
    url = "https://github.com/sparkle-project/Sparkle"
    version = "2.11.0"
    revision = "bef2743ccad93e1c04e70c44cd80252d90d2637f"
    refs = project.get("packageReferences", [])
    products = app.get("packageProductDependencies", [])
    require(not project["projectDirPath"] and not project["projectRoot"] and not project.get("projectReferences"),
            "unexpected macOS project routing: nonempty directory, root or project references")
    require(len(refs) == len(products) == 1, f"packageReferences={len(refs)} App products={len(products)}")
    ref, product = refs[0], products[0]
    require({key for key, obj in objects.items() if obj["isa"] in
             ("XCRemoteSwiftPackageReference", "XCLocalSwiftPackageReference", "XCSwiftPackageProductDependency")}
            == {ref, product} and objects[ref] == dict(isa="XCRemoteSwiftPackageReference", repositoryURL=url,
                                requirement=dict(kind="exactVersion", version=version)) and
            objects[product] == dict(isa="XCSwiftPackageProductDependency", package=ref, productName="Sparkle"),
            "expected only the exact Sparkle 2.11.0 remote product")
    links = [key for key, obj in objects.items() if "productRef" in obj]
    require(len(links) == 1 and objects[links[0]] == dict(isa="PBXBuildFile", productRef=product) and
            not any(obj.get("packageProductDependencies") for obj in objects.values() if obj is not app) and
            [(target, objects[phase]["isa"]) for target in project["targets"]
             for phase in objects[target]["buildPhases"] if links[0] in objects[phase].get("files", [])] ==
            [(app_id, "PBXFrameworksBuildPhase")],
            "Sparkle must link only to App Frameworks")
    workspace = source / PROJECT / "project.xcworkspace"
    lock = workspace / "xcshareddata/swiftpm/Package.resolved"
    try:
        require(canonical(lock) == lock, "unsafe Sparkle lock")
        resolved = load(lock)
    except (OSError, json.JSONDecodeError, UnicodeError) as error:
        raise ValueError("Sparkle lock missing or unreadable") from error
    require(isinstance(resolved, dict) and resolved.get("pins") == [
        dict(identity="sparkle", kind="remoteSourceControl", location=url, state=dict(revision=revision, version=version))
    ], "unexpected Sparkle Package.resolved pin")
    schemes = source / PROJECT / "xcshareddata/xcschemes"
    expected = {"AgentDeck.xcscheme", "AgentDeckUpdateAcceptance.xcscheme"}
    require({p.name for p in schemes.iterdir() if p.suffix.lower() == ".xcscheme"} == expected and
            all(canonical(schemes / name) == schemes / name and (schemes / name).is_file() for name in expected)
            and not any(p.suffix.lower() == ".xcscheme" for p in workspace.rglob("*")), "unexpected shared schemes")
    # The tracked pin already creates the workspace. Never follow or overwrite
    # an existing workspace definition in the private snapshot.
    try:
        with (workspace / "contents.xcworkspacedata").open("x") as stream:
            stream.write('<Workspace version="1.0"><FileRef location="self:"/></Workspace>')
    except FileExistsError as error:
        raise ValueError("workspace definition already exists") from error
    except OSError as error:
        raise ValueError("workspace definition unavailable") from error


def offline_sparkle(source, expected, project, objects, app):
    # Only the disposable standalone snapshot uses the binary target directly.
    # Reuse the two verified package IDs for the file reference and embed copy.
    ref, = project.pop("packageReferences")
    product, = app.pop("packageProductDependencies")
    link, = [obj for obj in objects.values() if obj.get("productRef") == product]
    embed, = [objects[key] for key in app["buildPhases"] if objects[key].get("name") == "Embed Frameworks"]
    require(embed["isa"] == "PBXCopyFilesBuildPhase" and embed["dstSubfolderSpec"] == "10"
            and not embed["dstPath"], "unexpected framework copy destination")
    objects[ref] = dict(isa="PBXFileReference", lastKnownFileType="wrapper.xcframework",
                        path=os.path.relpath(source.parent / OFFLINE_PACKAGE, source / MAC), sourceTree="SOURCE_ROOT")
    objects[project["mainGroup"]]["children"].append(ref)
    del link["productRef"]
    link["fileRef"] = ref
    objects[product] = dict(isa="PBXBuildFile", fileRef=ref, settings=dict(ATTRIBUTES=["RemoveHeadersOnCopy"]))
    embed["files"].append(product)
    pbx = source / PROJECT / "project.pbxproj"
    pbx.write_bytes(plistlib.dumps(expected))
    require(xcode_project(pbx) == expected, "unexpected offline framework projection")
    (source / PROJECT / "project.xcworkspace/xcshareddata/swiftpm/Package.resolved").unlink()


def configure_project(source, hosted=False):
    pbx = source / PROJECT / "project.pbxproj"
    before = pbx.read_text()
    expected = xcode_project(pbx)
    objects = expected["objects"]
    project = objects[expected["rootObject"]]
    targets = {objects[key]["name"]: key for key in project["targets"]}
    app_id, shared_id, test_id = (targets[name] for name in ("AgentDeck", "AgentDeckShared", "AgentDeckSharedTests"))
    app, shared, tests = (objects[key] for key in (app_id, shared_id, test_id))

    project_routing(source, project, objects, app_id)

    def deps(target):
        return [objects[key]["target"] for key in target["dependencies"]]

    require(app["productType"] == "com.apple.product-type.application" and
            shared["productType"] == "com.apple.product-type.framework" and
            tests["productType"] == "com.apple.product-type.bundle.unit-test" and
            deps(app) == [shared_id, targets["AgentDeckWidget"]] and not deps(shared) and deps(tests) == [shared_id],
            "unexpected App or SharedTests target closure")
    for config in objects[tests["buildConfigurationList"]]["buildConfigurations"]:
        settings = objects[config]["buildSettings"]
        require(not settings.get("TEST_HOST") and not settings.get("BUNDLE_LOADER"), "SharedTests has an App host")
    for target in (shared, tests):
        require(not any(objects[key]["isa"] == "PBXShellScriptBuildPhase" for key in target["buildPhases"]),
                "unexpected script in Shared or SharedTests")

    phases = app["buildPhases"]
    extension, = [key for key in phases if objects[key].get("name") == "Embed App Extensions"]
    helper, = [key for key in phases if objects[key]["isa"] == "PBXShellScriptBuildPhase"]
    phase = objects[helper]
    require(phase.get("name") == "Embed AgentDeck Helper" and phase.get("shellPath") == "/bin/sh" and
            phase.get("shellScript") == EMBED_SCRIPT and phase["inputPaths"] == ["$(PROJECT_DIR)/build/agentdeck"] and
            phase["outputPaths"] == ["$(TARGET_BUILD_DIR)/$(CONTENTS_FOLDER_PATH)/Helpers/agentdeck"],
            "the App Helper phase differs from the expected project copy phase")
    widget_dep, = [key for key in app["dependencies"] if objects[key]["target"] == targets["AgentDeckWidget"]]
    if hosted:
        for name, suffix in (("AgentDeck", ""), ("AgentDeckWidget", ".widget")):
            fields = objects[build_config(objects, targets[name])]["buildSettings"]
            require(fields["PRODUCT_BUNDLE_IDENTIFIER"] == DEBUG_ID + suffix and
                    fields["AGENTDECK_APP_GROUP"] == "$(AGENTDECK_DEVELOPMENT_TEAM).group." + DEBUG_ID,
                    "unexpected hosted Debug product")
        scheme = ET.parse(source / PROJECT / "xcshareddata/xcschemes/AgentDeck.xcscheme")
        entries = scheme.findall("./BuildAction/BuildActionEntries/BuildActionEntry")
        require(len(entries) == 1, f"AgentDeck scheme build entries={len(entries)} expected=1")
        entry = entries[0]
        enabled = scheme.findall("./TestAction/Testables/TestableReference")
        require(entry.get("buildForTesting") == "YES" and
                entry.find("BuildableReference").get("BlueprintIdentifier") == app_id and
                len(enabled) == 3 and all(item.get("skipped") == "NO" for item in enabled) and
                {item.find("BuildableReference").get("BlueprintIdentifier") for item in enabled} ==
                {targets[name] for name in HOSTED_TARGETS} and not scheme.findall(".//ExecutionAction"),
                f"unexpected AgentDeck scheme: testables={len(enabled)} expected=3")
        return dict(bundle=DEBUG_ID, group=DEBUG_GROUP, script=helper, private_pbx=sha(pbx))

    app["dependencies"].remove(widget_dep)
    phases.remove(extension)

    config = build_config(objects, app_id)
    settings = objects[config]["buildSettings"]
    debug_id = settings["PRODUCT_BUNDLE_IDENTIFIER"]
    debug_group = settings["AGENTDECK_APP_GROUP"]
    require(debug_id.endswith(".debug") and debug_group == "$(AGENTDECK_DEVELOPMENT_TEAM).group." + debug_id
            and "EXCLUDED_SOURCE_FILE_NAMES" not in settings, "unexpected App Debug identity settings")
    config_path = source / MAC / "Config/AgentDeck.xcconfig"
    team, = re.findall(r"^AGENTDECK_DEVELOPMENT_TEAM\s*=\s*([A-Z0-9]{10})\s*$", config_path.read_text(), re.M)
    bundle = debug_id + ".r" + secrets.token_hex(16)
    group = team + ".group." + bundle
    settings.update(PRODUCT_BUNDLE_IDENTIFIER=bundle, AGENTDECK_APP_GROUP=group,
                    EXCLUDED_SOURCE_FILE_NAMES="WidgetIntents.swift")
    after = replace_once(before, f"\t\t\t\t{extension} /* Embed App Extensions */,\n", "")
    after = replace_once(after, f"\t\t\t\t{widget_dep} /* PBXTargetDependency */,\n", "")
    start = after.index(f"\t\t{config} /* Debug */ = {{\n")
    end = after.index("\n\t\t};", start)
    block = replace_once(after[start:end], f'AGENTDECK_APP_GROUP = "{debug_group}";', f'AGENTDECK_APP_GROUP = "{group}";')
    block = replace_once(block, f"PRODUCT_BUNDLE_IDENTIFIER = {debug_id};",
                         f'PRODUCT_BUNDLE_IDENTIFIER = "{bundle}";\n\t\t\t\tEXCLUDED_SOURCE_FILE_NAMES = WidgetIntents.swift;')
    pbx.write_text(after[:start] + block + after[end:])
    require(xcode_project(pbx) == expected, "private project has unexpected changes")
    offline_sparkle(source, expected, project, objects, app)

    schemes = source / PROJECT / "xcshareddata/xcschemes"
    original_scheme = schemes / "AgentDeck.xcscheme"
    (schemes / "AgentDeckUpdateAcceptance.xcscheme").unlink()
    xml = ET.parse(original_scheme)
    reference, = xml.findall("./BuildAction/BuildActionEntries/BuildActionEntry/BuildableReference")
    require(reference.attrib["BlueprintIdentifier"] == app_id, "unexpected App scheme")
    testable, = [item for item in xml.findall("./TestAction/Testables/TestableReference")
                 if item.find("BuildableReference").attrib["BlueprintIdentifier"] == test_id]
    original_scheme.unlink()
    make_scheme(schemes, "ResidentAppBuild", reference)
    make_scheme(schemes, "ResidentSharedTests", testable.find("BuildableReference"), testable)
    return dict(bundle=bundle, group=group, debug_id=debug_id, script=helper, private_pbx=sha(pbx))


def quote(path):
    return json.dumps(str(path))


def paths(*items):
    result = []
    for item in items:
        name = str(item)
        result.append(name)
        if name.startswith("/private/"):
            result.append(name.removeprefix("/private"))
    return list(dict.fromkeys(result))


def subpath(*items):
    return " ".join(f"(subpath {quote(name)})" for name in paths(*items))


def literals(*items):
    return " ".join(f"(literal {quote(name)})" for name in paths(*items))


def mac_temporary(kind):
    name = subprocess.check_output(["/usr/bin/getconf", kind], text=True, env=SAFE_ENV).strip().rstrip("/")
    require(re.fullmatch(r"/(?:private/)?var/folders/[a-z0-9_]+/[a-z0-9_]+/[TC]", name), "unexpected Darwin temporary path")
    return Path("/private" + name.removeprefix("/private"))


def private_exec(root, allowed, *, fixture=None):
    scope = f"(require-any {subpath(root)})"
    if not allowed and fixture is None:
        return f"(deny process-exec {scope})"
    locations = fixture if fixture is not None else f"(require-any {literals(*allowed)})"
    exceptions = f"(require-all (vnode-type REGULAR-FILE) {locations})"
    return f"(deny process-exec (require-all {scope} (require-not {exceptions})))"


def base_policy(root, real_home):
    # The original resident XCTest outer policies cover these paths and services.
    protected = [real_home / item for item in (".agentdeck", ".agentdeck-dev", ".codex", ".claude",
        "Library/Application Support/AgentDeck", "Library/Keychains", "Library/Containers/com.kitdine.agentdeck")]
    protected += [Path("/Library/Keychains"), Path("/Applications/AgentDeck.app"), root / "hidden-canary"]
    rules = ["(version 1)", "(allow default)"]
    rules += [f"(deny file-read* file-write* {subpath(path)} (with errno 2))" for path in protected]
    group_prefix = re.escape(str(real_home)) + "/Library/Group Containers/[^/]+[.]group[.]com[.]kitdine[.]agentdeck(/|[.]|$)"
    rules.append(f"(deny file-read* file-write* (regex #{quote(group_prefix)}) (with errno 2))")
    rules += [f"(deny process-exec {literals(path)})"
              for path in ("/usr/bin/osascript", "/usr/bin/pluginkit", "/usr/bin/security", "/usr/bin/open")]
    rules += ['(deny mach-lookup (global-name "com.apple.securityd"))',
              '(deny mach-lookup (global-name "com.apple.securityd.xpc"))',
              '(deny mach-lookup (global-name "com.apple.secd"))']
    return rules


def registration_rules(registered):
    executable = '(regex #"/lsregister(/|$)")'
    if registered:
        executable = f"(require-all {executable} (require-not (require-any {literals(LS_TOOL, canonical(LS_TOOL))})))"
    service_scope = '(global-name-regex #"^com[.]apple[.](lsd|launchservicesd|coreservices[.]launchservicesd|LaunchServices)([.]|$)")'
    if registered:
        exceptions = " ".join(f"(global-name {quote(name)})" for name in LS_NAMES)
        service_scope = f"(require-all {service_scope} (require-not (require-any {exceptions})))"
    rules = [f"(deny process-exec {executable})", f"(deny mach-lookup {service_scope})"]
    if not registered:
        programs = (
            CORE_SERVICES / "Frameworks/LaunchServices.framework/Support/lsregister",
            CORE_SERVICES / "Versions/A/Frameworks/LaunchServices.framework/Versions/A/Support/lsregister",
        )
        rules += [f"(deny process-exec {literals(program)})" for program in programs]
        rules += [f"(deny mach-lookup (global-name {quote(name)}))" for name in
                  ("com.apple.lsd.mapdb", "com.apple.coreservices.launchservicesd")]
    return rules


def package_command(root, log, tool, *args, url=None, timeout=120):
    require(tool in ("/usr/bin/curl", "/usr/bin/unzip"), "unexpected package preparation tool")
    directory = root / "SourcePackages"
    rules = base_policy(root, Path(pwd.getpwuid(os.getuid()).pw_dir).resolve()) + registration_rules(False)
    rules += [f"(deny process-exec (require-not (literal {quote(tool)})))",
              f"(deny file-write* (require-not (subpath {quote(directory)})))"]
    if tool == "/usr/bin/unzip":
        rules.append("(deny network*)")
    command = ["/usr/bin/sandbox-exec", "-p", "\n".join(rules), tool, *args]
    # A GitHub release redirect carries a signed query. Keep it out of argv
    # and evidence, including curl's redirect_url output.
    log.write((shlex.join(command) + "\n").encode())
    result = subprocess.run(command, input=f'url = "{url}"\n'.encode() if url else b"",
                            capture_output=True, timeout=timeout, cwd=directory,
                            env=dict(SAFE_ENV, HOME=str(root / "home"), CFFIXED_USER_HOME=str(root / "home"),
                                     TMPDIR=str(directory)))
    log.write(re.sub(rb"https?://\S+", b"<url>", result.stderr))
    if not url:
        log.write(result.stdout)
    result.check_returncode()
    return result.stdout


def download_sparkle(root, log, archive):
    deadline = time.monotonic() + 120
    url = SPARKLE_URL
    for _ in range(5):  # initial request plus at most four redirects
        # Validate the complete authority before curl sees each URL. The
        # restricted alphabet also makes it a single literal curl config value.
        require(re.fullmatch(r"https://(?:github\.com|release-assets\.githubusercontent\.com)/[!-~]+", url)
                and not any(c in url for c in '"\\#'), "unexpected Sparkle download destination")
        remaining = deadline - time.monotonic()
        require(remaining >= 0.001, "Sparkle download timed out")
        response = package_command(root, log, "/usr/bin/curl", "-q", "--fail", "--silent", "--show-error",
                                   "--proto", "=https", "--globoff", "--max-time", f"{remaining:.3f}",
                                   "--output", str(archive), "--write-out", "%{response_code} %{redirect_url}",
                                   "--config", "-", url=url, timeout=remaining)
        code, _, redirect = response.partition(b" ")
        if code == b"200":
            require(archive.is_file() and canonical(archive) == archive and sha(archive) == SPARKLE_SHA256,
                    "Sparkle binary target checksum mismatch")
            return
        require(code in (b"301", b"302", b"303", b"307", b"308"), "unexpected Sparkle download response")
        url = redirect.decode("ascii")
    raise ValueError("too many Sparkle redirects")


def prepare_sparkle(root, evidence):
    # No Xcode, SwiftPM, manifest evaluation, registration or shared cache.
    directory = root / "SourcePackages"
    archive = directory / "Sparkle.zip"
    category = "Sparkle download failed"
    try:
        with (evidence / "package.log").open("xb") as log:
            try:
                directory.mkdir()
                download_sparkle(root, log, archive)
                category = "Sparkle extraction failed"
                package = root / OFFLINE_PACKAGE
                package.parent.mkdir(parents=True)
                package_command(root, log, "/usr/bin/unzip", "-q", str(archive),
                                "Sparkle.xcframework/*", "-d", str(package.parent))
                archive.unlink()
                sparkle_source(package / SPARKLE_SLICE)
                return tree_fingerprint(directory)[0]
            except Exception as error:
                log.write((str(error) + "\n").encode(errors="replace"))
                raise
    except Exception:
        raise ValueError(category) from None


def hosted_writes(developer, temp):
    # What a hosted run showed that xcodebuild itself cannot do without: start the
    # test runner on /dev/null and on a terminal, and save its own files atomically,
    # which goes through a scratch folder of its own. The rule names the program, so
    # the tests and every other tool stay refused.
    # The kernel grants the pty extension for one terminal to the process that opens
    # it. A forked child of the same program inherits the grant and may open that
    # slave again. Another program, or an unrelated terminal of this user, may not.
    slot = f"^{temp}/TemporaryItems/NSIRD_xcodebuild_" + "[A-Za-z0-9]" * 6 + "(/|$)"
    return (f'(require-all (process-path {quote(developer / "usr/bin/xcodebuild")}) (require-any '
            '(literal "/dev/null") (literal "/dev/ptmx") '
            '(require-all (regex #"^/dev/ttys[0-9]+$") (extension "com.apple.sandbox.pty")) '
            f'(regex #{quote(slot)})))')


def sandbox_rules(root, developer, stage, allowed=(), *, hosted=False):
    home = Path(pwd.getpwuid(os.getuid()).pw_dir).resolve()
    temp, cache = (mac_temporary(f"DARWIN_USER_{name}_DIR") for name in ("TEMP", "CACHE"))
    app = root / APP_PRODUCT
    xcode = developer.parent.parent
    staged = app.parent / "Sparkle.framework"
    vendor = root / OFFLINE_PACKAGE / SPARKLE_SLICE
    reads, writes = [subpath(xcode, app)], [subpath(app)]
    placeholder = None
    if stage == "routing-run":
        # SBPL regex literals preserve backslashes. Only '.' needs quoting
        # in this restricted root alphabet; '-' and space are already literal.
        stage = "test-run"
        allowed = ()
        require(re.fullmatch(r"[A-Za-z0-9_./ -]+", str(root)), "invalid routing root")
        prefix = "^" + str(root / "tmp").replace(".", "[.]") + "/agentdeck-read-routing[.]" + "[A-Za-z0-9]" * 6
        pattern = prefix + "/(home/Current[.]app|(RoutingFixture|home/old)[.]app(/Contents(/Helpers(/agentdeck)?)?)?)$"
        fixture = f"(regex #{quote(pattern)})"
        reads.append(fixture)
        writes.append(fixture)
        helper = prefix + "/RoutingFixture[.]app/Contents/Helpers/agentdeck$"
        placeholder = f"(regex #{quote(helper)})"
    # The Updater entry is a symlink. Permit the entry itself and the
    # physical subtree only, never a generic *.app or SourcePackages tree.
    if stage in ("build", "test-build", "registration"):
        for framework in (vendor, staged):
            reads += [literals(framework / SPARKLE_ALIAS), subpath(framework / "Versions/B/Updater.app")]
    if stage == "build":
        writes += [literals(staged / SPARKLE_ALIAS), subpath(staged / "Versions/B/Updater.app")]
    rules = base_policy(root, home) + registration_rules(stage == "registration")
    rules += ["(deny network*)", f"(deny file-read* file-write* {subpath(home)} (with errno 2))",
              '(deny process-exec (regex #"/(lsd|lsregisterd|syspolicyd|codesign|spctl)(/|$)"))',
              '(deny mach-lookup (global-name-regex #"^com[.]apple[.](security[.]syspolicy|syspolicy|syspolicyd|securityd|secd)([.]|$)"))',
              '(deny file-read-data (literal "/Applications") (with errno 2))',
              f'(deny file-read* (require-all (subpath "/Applications") (require-not (literal "/Applications")) (require-not (subpath {quote(xcode)}))) (with errno 2))',
              f'(deny file-read* {subpath("/opt/homebrew", "/usr/local", "/System/Applications", "/Users/Shared")} (with errno 2))',
              f'(deny file-read* (require-all (regex #"[.][aA][pP][pP](/|$)") (require-not (require-any {" ".join(reads)}))) (with errno 2))',
              f"(deny file-write* {subpath('/Applications', '/System', '/Library', '/bin', '/sbin', '/usr', '/opt', '/Users', '/private/etc', '/private/var/db', '/private/var/root', '/Volumes')})"]
    # XCTest and both children share one profile. Include the embedded
    # root-only write boundary; never rely on a nested sandbox_apply.
    if stage == "test-run":
        sentinel = literals(root / INHERITANCE_CANARY)
        rules += [f"(deny file-read-data {sentinel} (with errno 1))", f"(deny file-write* {sentinel})"]
    if stage in ("go", "embedded", "inspect", "test-run"):
        writable = subpath(root)
        if hosted and stage == "test-run":
            writable += " " + hosted_writes(developer, temp)
        rules.append(f"(deny file-write* (require-not (require-any {writable})))")
    if stage == "registration":
        # Native Xcode still writes its logs atomically from macOS scratch space.
        scratch = subpath(root, temp, cache / "com.apple.DeveloperTools")
        rules.append(f"(deny file-write* (require-not (require-any {scratch})))")
    if stage in ("build", "test-build"):
        catalog = "^(/private)?" + str(temp).removeprefix("/private") + "/Untitled-" + "[A-Za-z0-9]" * 8 + "[.]uicatalog(-journal|-wal|-shm)?$"
        rules.append(f'(deny file-read-data (require-all (require-any {subpath(temp)}) (require-not (require-any (vnode-type FIFO) (require-all (vnode-type REGULAR-FILE) (regex #{quote(catalog)}))))) (with errno 33))')
    else:
        rules.append(f"(deny file-read-data {subpath(temp)} (with errno 33))")
    rules += [
        f"(deny file-read-data (require-all (require-any {subpath(cache)}) (require-not (require-any {subpath(cache / 'com.apple.DeveloperTools')}))) (with errno 2))",
        f'(deny file-write* (require-all (regex #"[.][aA][pP][pP](/|$)") (require-not (require-any {" ".join(writes)}))))',
        f"(deny file-write* {subpath(root / 'SourcePackages')})",
    ]
    if stage != "go":
        rules.append(f"(deny file-write* (subpath {quote(root / 'source')}))")
    if stage == "registration":
        # Permit Xcode's directory Touch without permitting replacement, new
        # contents, ownership, ACL, flags, mode, or extended attribute changes.
        app_paths = literals(app)
        attrs = "file-write-create file-write-data file-write-unlink file-write-mode file-write-owner file-write-xattr file-write-flags file-write-acl"
        rules += [f"(deny file-write* (require-all (subpath {quote(app)}) (require-not (require-any {app_paths}))))",
                  f"(deny {attrs} {app_paths})"]
    if stage in ("test-build", "test-run", "embedded"):
        rules.append(f"(deny file-write* (subpath {quote(app)}))")
    if stage in ("registration", "test-build", "test-run", "embedded"):
        ancestors = [parent for parent in app.parents if parent.is_relative_to(root)]
        rules.append(f"(deny file-write-unlink {literals(*ancestors)})")
    if stage == "registration":
        tools = literals("/usr/bin/touch", "/usr/bin/xcrun", LS_TOOL, canonical(LS_TOOL))
        native = subpath(developer, xcode / "Contents/SharedFrameworks")
        rules.append(f"(deny process-exec (require-not (require-any {native} {tools})))")
    if stage == "inspect":
        rules = [rule.replace("|codesign|", "|") for rule in rules] + ["(deny file-write*)"]
    if stage == "go":
        rules += [
            f"(deny process-exec (require-all (subpath {quote(root)}) (require-not (subpath {quote(root / 'goroot')}))))",
            f"(deny file-write* (require-all (subpath {quote(root / 'source')})"
            f" (require-not (subpath {quote(root / FIXED_HELPER.parent)}))))",
            f"(deny file-write* (subpath {quote(root / 'goroot')}))",
        ]
    else:
        # access(X_OK) consults process-exec. Permit that check for the
        # regular fixture file only; it never needs executable mappings.
        rules.append(private_exec(root, allowed, fixture=placeholder))
        if placeholder:
            rules.append(f"(deny file-map-executable {placeholder})")
    return "\n".join(rules) + "\n"


INHERITANCE_CANARY = "headless-sandbox-canary"
HANDSHAKE = "resident-handshake.proof"


def inheritance_identity(root):
    path = root / INHERITANCE_CANARY
    meta = path.lstat()
    require(canonical(path) == path and stat.S_ISREG(meta.st_mode) and meta.st_nlink == 1
            and meta.st_uid == os.getuid() and stat.S_IMODE(meta.st_mode) == 0o600
            and path.read_bytes() == b"resident inheritance\n", "invalid inheritance canary")
    return f"{meta.st_dev}:{meta.st_ino}"


def inheritance_check(root, evidence, *, after=False):
    expected = load(evidence / "inheritance.json")
    require(inheritance_identity(root) == expected["id"] and sha(root / "test-run.sb") == expected["profile"],
            "inherited policy inputs changed")
    proof = root / HANDSHAKE
    if not after:
        require(not proof.exists() and not proof.is_symlink(), "unexpected stale handshake proof")
        return
    meta = proof.lstat()
    digest = load(evidence / "helper-input.json")["sha256"]
    require(canonical(proof) == proof and stat.S_ISREG(meta.st_mode) and meta.st_nlink == 1
            and meta.st_uid == os.getuid() and proof.read_text() == expected["id"] + "\n" + digest + "\n",
            "missing in-process inheritance and handshake proof")
    dump(evidence / "handshake.json", dict(profile=expected["profile"], helper=digest, verified=True))


def prepare(repo, root, evidence, developer, selected, opted_in, hosted=False):
    suite, _ = selector(repo, selected, opted_in)
    if hosted:
        test_names(repo, ROUTING_SUITE)
    require(not evidence.is_relative_to(repo) and not evidence.is_relative_to(root), "evidence must be outside source and build roots")
    require(developer.name == "Developer" and developer.parent.name == "Contents"
            and developer.parent.parent.suffix == ".app", "select a full Xcode installation")
    source = root / "source"
    source.mkdir()
    dump(evidence / "source.json", source_files(repo, source))
    cfg = configure_project(source, hosted)
    if hosted:
        cfg["hosted"] = hosted_context(repo)
    version = plistlib.loads((developer.parent / "version.plist").read_bytes())
    cfg.update(root_id=root_identity(root), repo=str(repo), developer=str(developer), evidence=str(canonical(evidence)), selector=selected,
               opt_in=opted_in == "1", xcode_version=version["CFBundleShortVersionString"],
               xcode_build=version["ProductBuildVersion"], xcode_sha256=sha(developer / "usr/bin/xcodebuild"))
    for item in ("home/.agentdeck-dev", "tmp", "build", "cache/go", "cache/modules", "cache/swift", "gopath"):
        (root / item).mkdir(parents=True, exist_ok=True)
    if not hosted:
        cfg["sparkle"] = prepare_sparkle(root, evidence)
    dump(root / "configuration.json", cfg)
    dump(evidence / "configuration.json", cfg)
    (root / INHERITANCE_CANARY).write_bytes(b"resident inheritance\n")
    (root / INHERITANCE_CANARY).chmod(0o600)
    (root / "hidden-canary").write_text("resident XCTest isolation canary\n")
    phase = root / "build/DerivedData/Build/Intermediates.noindex/AgentDeck.build/Debug/AgentDeck.build" / f"Script-{cfg['script']}.sh"
    allowed = {"go": (), "embedded": (root / INNER_HELPER,), "inspect": (),
               "build": (phase, root / FIXED_HELPER), "test-build": (),
               "test-run": (root / INNER_HELPER, root / "resident-pipe-peer")}
    if hosted:
        allowed["routing-run"] = ()
    for stage, files in allowed.items():
        policy = "routing-run" if stage == "test-run" and suite == ROUTING_SUITE else stage
        # hosted_context alone sets this key, from the runner and its processes.
        text = sandbox_rules(root, developer, policy, files, hosted="hosted" in cfg)
        (root / f"{stage}.sb").write_text(text)
        (evidence / f"{stage}.sb").write_text(text)


def copy_go(root, installed):
    source = canonical(installed)
    require((source / "bin/go").is_file() and (source / "pkg/tool").is_dir(), "invalid Go compiler distribution")
    target = root / "goroot"
    shutil.copytree(source, target, symlinks=True)
    for path in target.rglob("*"):
        if path.is_symlink():
            require(canonical(path).is_relative_to(target), f"external Go installation link: {path}")
    require(sha(target / "bin/go") == sha(source / "bin/go"), "Go compiler copy differs")



def tree_fingerprint(directory, excluded=None):
    # Include private project/scheme/workspace changes and every vendored input.
    # The only excluded source subtree is the fixed Helper output and its lock.
    files = {}
    for base, dirs, names in os.walk(directory, followlinks=False):
        for name in dirs + names:
            path = Path(base, name)
            rel = path.relative_to(directory)
            if rel == excluded:
                dirs.remove(name)
                continue
            info = path.lstat()
            mode = stat.S_IMODE(info.st_mode)
            if stat.S_ISLNK(info.st_mode):
                target = canonical(path)
                require(target.is_relative_to(directory), f"private input link leaves its tree: {rel}")
                files[str(rel)] = ["link", mode, os.readlink(path)]
            elif stat.S_ISREG(info.st_mode):
                files[str(rel)] = ["file", mode, sha(path)]
            elif stat.S_ISDIR(info.st_mode):
                files[str(rel)] = ["directory", mode]
            else:
                raise ValueError(f"unsupported private build input: {rel}")
    encoded = json.dumps(files, sort_keys=True, separators=(",", ":")).encode()
    return dict(paths=len(files), sha256=hashlib.sha256(encoded).hexdigest()), files


def private_inputs(root):
    config = load(root / "configuration.json")
    developer = Path(config["developer"])
    sdk = developer / "Platforms/MacOSX.platform/Developer/SDKs/MacOSX.sdk"
    tools = [developer / f"usr/bin/{name}" for name in ("xcodebuild", "xcresulttool")]
    tools += [developer / "Toolchains/XcodeDefault.xctoolchain/usr/bin" / name
              for name in ("swiftc", "clang", "clang++")]
    metadata = [developer.parent / "version.plist", sdk / "SDKSettings.plist"]
    source, files = tree_fingerprint(root / "source", excluded=FIXED_HELPER.parent.relative_to("source"))
    vendor = {name: value for name, value in files.items() if name.startswith("vendor/")}
    require(vendor and "go.mod" in files and "go.sum" in files, "private vendored Go module is incomplete")
    require(all(canonical(path).is_relative_to(developer.parent.parent) for path in tools + metadata),
            "selected Xcode input escaped its installation")
    result = dict(source=source, go_root=tree_fingerprint(root / "goroot")[0],
                  module={name: files[name] for name in ("go.mod", "go.sum")},
                  vendor=dict(paths=len(vendor), sha256=hashlib.sha256(json.dumps(vendor, sort_keys=True).encode()).hexdigest()),
                  xcode={str(path): dict(physical_path=str(canonical(path)), sha256=sha(path)) for path in tools + metadata},
                  profiles={name: sha(root / f"{name}.sb") for name in
                            ("go", "build", "embedded", "test-build", "test-run", "inspect")},
                  go_tags=[], cwd=str(root / "source"))
    require(result["xcode"][str(tools[0])]["sha256"] == config["xcode_sha256"],
            "native Xcode differed from the prepared toolchain")
    if "hosted" not in config:
        result["sparkle"] = tree_fingerprint(root / "SourcePackages")[0]
        require(result["sparkle"] == config["sparkle"], "offline Sparkle inputs changed")
    else:
        result["profiles"]["routing-run"] = sha(root / "routing-run.sb")
    return result, files


HOSTED_PROFILES = ("go", "build", "embedded", "test-build", "test-run", "inspect", "routing-run")


def freeze_file(path):
    info = path.lstat()
    require(canonical(path) == path and stat.S_ISREG(info.st_mode), "unsafe readonly file")
    path.chmod(stat.S_IMODE(info.st_mode) & ~0o222)


def freeze_tree(directory, *, excluded=None):
    require(canonical(directory) == directory and directory.is_dir(), "unsafe readonly root")
    dirs_to_freeze = [directory]
    files_to_freeze = []
    for base, dirs, names in os.walk(directory, followlinks=False):
        base_path = Path(base)
        for name in list(dirs):
            path = base_path / name
            if excluded is not None and path.relative_to(directory) == excluded:
                dirs.remove(name)
                continue
            info = path.lstat()
            if stat.S_ISDIR(info.st_mode):
                dirs_to_freeze.append(path)
        for name in names:
            path = base_path / name
            info = path.lstat()
            if stat.S_ISREG(info.st_mode):
                files_to_freeze.append((path, stat.S_IMODE(info.st_mode)))
    for path, mode in files_to_freeze:
        path.chmod(mode & ~0o222)
    for path in reversed(dirs_to_freeze):
        info = path.lstat()
        path.chmod(stat.S_IMODE(info.st_mode) & ~0o222)


def require_readonly_file(path):
    info = path.lstat()
    require(canonical(path) == path and stat.S_ISREG(info.st_mode) and (stat.S_IMODE(info.st_mode) & 0o222) == 0,
            "readonly private input violated")


def require_readonly_tree(directory, *, excluded=None):
    info = directory.lstat()
    require(canonical(directory) == directory and stat.S_ISDIR(info.st_mode)
            and (stat.S_IMODE(info.st_mode) & 0o222) == 0, "readonly private input violated")
    for base, dirs, names in os.walk(directory, followlinks=False):
        base_path = Path(base)
        for name in list(dirs):
            path = base_path / name
            if excluded is not None and path.relative_to(directory) == excluded:
                dirs.remove(name)
                continue
            child = path.lstat()
            if stat.S_ISDIR(child.st_mode):
                require((stat.S_IMODE(child.st_mode) & 0o222) == 0, "readonly private input violated")
        for name in names:
            path = base_path / name
            child = path.lstat()
            if stat.S_ISREG(child.st_mode):
                require((stat.S_IMODE(child.st_mode) & 0o222) == 0, "readonly private input violated")


def require_hosted_readonly(root, *, include_goroot=True):
    require_readonly_tree(root / "source", excluded=FIXED_HELPER.parent.relative_to("source"))
    if include_goroot:
        require_readonly_tree(root / "goroot")
    require_readonly_file(root / "configuration.json")
    for name in HOSTED_PROFILES:
        require_readonly_file(root / f"{name}.sb")


def make_writable(directory):
    try:
        info = directory.lstat()
    except OSError:
        return
    if not stat.S_ISDIR(info.st_mode):
        return
    directory.chmod(stat.S_IMODE(info.st_mode) | 0o700)
    for base, dirs, _ in os.walk(directory, followlinks=False):
        base_path = Path(base)
        for name in list(dirs):
            path = base_path / name
            try:
                child = path.lstat()
            except OSError:
                continue
            if stat.S_ISDIR(child.st_mode):
                path.chmod(stat.S_IMODE(child.st_mode) | 0o700)
            else:
                dirs.remove(name)


def nested_ready(root, evidence):
    config = load(root / "configuration.json")
    require(root_identity(root) == config["root_id"] and canonical(evidence) == evidence
            and str(evidence) == config["evidence"] and Path.cwd() == root / "source"
            and os.environ.get("DEVELOPER_DIR") == config["developer"], "not the prepared physical nested build")
    developer = Path(config["developer"])
    phase = root / "build/DerivedData/Build/Intermediates.noindex/AgentDeck.build/Debug/AgentDeck.build" / f"Script-{config['script']}.sh"
    for name, files in (("build", (phase, root / FIXED_HELPER)), ("go", ())):
        require((root / f"{name}.sb").read_text() == sandbox_rules(root, developer, name, files),
                f"unexpected private {name} policy")
    for path in (root / FIXED_HELPER, root / "build/DerivedData", root / "registration.sb"):
        require(not path.exists() and not path.is_symlink(), f"unexpected preexisting private build input: {path}")
    verify_locks(root, evidence)
    if "hosted" in config:
        # Freeze the Go toolchain copy too, then verify every private build
        # input is read-only before snapshotting and invoking unsandboxed Xcode
        # (so SwiftPM keeps its own manifest sandbox without nesting Seatbelt).
        freeze_tree(root / "goroot")
        require_hosted_readonly(root, include_goroot=True)
    facts, source = private_inputs(root)
    dump(evidence / "private-inputs.before.json", facts)
    dump(evidence / "private-source.before.json", source)


def verify_locks(root, evidence):
    locks = {}
    helper_root = root / FIXED_HELPER.parent
    for fd, directory, filename, variable in (
        (8, helper_root, ".agentdeck-worktree.lock", "AGENTDECK_MACOS_LOCKED_HELPER_ROOT"),
        (9, root / "build", ".agentdeck-products.lock", "AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT"),
    ):
        path = directory / filename
        opened, named = os.fstat(fd), path.lstat()
        require(os.environ.get(variable) == str(directory) and stat.S_ISREG(named.st_mode)
                and (opened.st_dev, opened.st_ino) == (named.st_dev, named.st_ino),
                f"nested build did not inherit the expected lock descriptor {fd}")
        contender = subprocess.run(["/usr/bin/lockf", "-s", "-k", "-t", "0", str(path), "/usr/bin/true"],
                                   env=SAFE_ENV, check=False)
        require(contender.returncode == 75, f"descriptor {fd} is not protecting {path}")
        locks[str(fd)] = dict(path=str(path), dev=opened.st_dev, inode=opened.st_ino, competing_exit=contender.returncode)
    record = evidence / "nested-locks.json"
    if record.exists():
        require(load(record) == locks, "lock identities changed")
    else:
        dump(record, locks)


def read_argv(evidence, name):
    parts = (evidence / f"{name}.argv").read_bytes().split(b"\0")
    require(len(parts) > 1 and parts[-1] == b"", f"invalid recorded argv for {name}")
    return [os.fsdecode(part) for part in parts[:-1]]


def build_commands(root, evidence):
    config = load(root / "configuration.json")
    app = read_argv(evidence, "app-native")
    wrapped = read_argv(evidence, "app-build")
    go = read_argv(evidence, "go-build")
    buildinfo = read_argv(evidence, "go-helper-buildinfo")
    go_binary = str(root / "goroot/bin/go")
    go_prefix, go_args = go[:go.index(go_binary)], go[go.index(go_binary) + 1:]
    require(len(go_args) == 6 and go_args[:4] == ["build", "-mod=vendor", "-trimpath", "-o"]
            and go_args[-1] == "./cmd/agentdeck"
            and Path(go_args[4]).parent.parent == root / FIXED_HELPER.parent
            and Path(go_args[4]).name == "agentdeck", "unexpected Go cwd, flags, or output")
    require(go_prefix[:2] == ["/usr/bin/env", "-i"]
            and go_prefix[-3:] == ["/usr/bin/sandbox-exec", "-f", str(root / "go.sb")]
            and all(value in go_prefix for value in ("GOFLAGS=", "GOENV=off", "GOTOOLCHAIN=local", "GOPROXY=off",
                        f"HOME={root / 'home'}", f"GOROOT={root / 'goroot'}", f"GOCACHE={root / 'cache/go'}",
                        f"GOMODCACHE={root / 'cache/modules'}", f"GOPATH={root / 'gopath'}")), "Go build environment drift")
    require(buildinfo == go_prefix + [go_binary, "version", "-m", str(root / FIXED_HELPER)],
            "unexpected Helper build-info command")
    info = (evidence / "go-helper-buildinfo.log").read_text(errors="replace")
    require("-trimpath=true" in info and not re.search(r"\bbuild\s+-tags=", info), "Helper build-info does not match the untagged build")
    require(app[0] == str(Path(config["developer"]) / "usr/bin/xcodebuild") and app[-1] == "build",
            "unexpected native App command")
    required = {"-jobs": "4", "-scheme": "ResidentAppBuild", "-configuration": "Debug",
                "-project": str(root / "source" / PROJECT), "-derivedDataPath": str(root / "build/DerivedData")}
    require(all(app.count(flag) == 1 and app[app.index(flag) + 1] == value for flag, value in required.items())
            and all(app.count(item) == 1 for item in ("CODE_SIGNING_ALLOWED=NO", "CODE_SIGNING_REQUIRED=NO",
                                                        "REGISTER_WITH_LAUNCH_SERVICES=NO")), "unexpected App build arguments")
    require(wrapped[:2] == ["/usr/bin/env", "-i"]
            and wrapped[-len(app)-3:] == ["/usr/bin/sandbox-exec", "-f", str(root / "build.sb"), *app],
            "App command is not under the first-stage registration denial")
    return dict(cwd=str(root / "source"), go=go, go_buildinfo=buildinfo, xcode=wrapped, xcode_native=app)


def verify_compiled_inputs(root, evidence, phase):
    after, _ = private_inputs(root)
    dump(evidence / f"private-inputs.{phase}.json", after)
    require(after == load(evidence / "private-inputs.before.json"), "actual private build input or toolchain drifted")
    commands = build_commands(root, evidence)
    stored = evidence / "compiled-commands.json"
    if stored.exists():
        require(commands == load(stored), "recorded compile command changed")
    else:
        dump(stored, commands)


def pin_helper(root, evidence):
    helper = root / FIXED_HELPER
    info = helper.lstat()
    require(canonical(helper) == helper and stat.S_ISREG(info.st_mode) and info.st_nlink == 1
            and info.st_uid == os.getuid() and stat.S_IMODE(info.st_mode) == 0o700, "invalid newly built Helper")
    dump(evidence / "helper-input.json", dict(sha256=sha(helper), dev=info.st_dev, inode=info.st_ino))


def canaries(root, evidence, opted_in):
    env = dict(SAFE_ENV, HOME=str(root / "home"), CFFIXED_USER_HOME=str(root / "home"), TMPDIR=str(root / "tmp") + "/")
    dump(evidence / "inheritance.json", dict(id=inheritance_identity(root), profile=sha(root / "test-run.sb")))
    log = evidence / "sandbox-preflight.log"
    with log.open("w") as output:
        stages = ["build", "test-build", "test-run", "embedded"]
        if (root / "routing-run.sb").exists():
            stages.append("routing-run")
        for stage in stages:
            sandbox = ["/usr/bin/sandbox-exec", "-f", str(root / f"{stage}.sb")]
            output.write(f"{stage}\n")
            subprocess.run(sandbox + ["/usr/bin/stat", "-f", "%Sp", str(root / "home")], env=env, check=True, stdout=output)
            hidden = subprocess.run(sandbox + ["/usr/bin/stat", str(root / "hidden-canary")], env=env, capture_output=True, text=True)
            output.write(hidden.stderr)
            require(hidden.returncode != 0 and "No such file or directory" in hidden.stderr, f"{stage} exposed the isolation canary")
        require(not (root / "registration.sb").exists(), "registration profile created before App verification")
        output.write(f"registration opt-in staged: {opted_in}\n")


PRODUCT_OWNERS = {".app": "app", ".appex": "widget", ".xctest": "test", ".framework": "framework",
                  ".xpc": "xpc", ".dsym": "symbols"}


def product_owner(path):
    if path.name == "agentdeck" and path.parent.name in ("Helpers", "build"):
        return "helper"
    if path.name == "resident-pipe-peer":
        return "peer"
    return next((PRODUCT_OWNERS[p.suffix.lower()] for p in (path, *path.parents)
                 if p.suffix.lower() in PRODUCT_OWNERS), "products")


class ProductError(ValueError):
    def __init__(self, counts):
        rows = sorted(counts.items())
        self.summary = {
            "total": sum(counts.values()),
            "omitted": 0,
            "issues": [dict(bundle=b, reason=r, signature=s, verification=v, count=n)
                       for (b, r, s, v), n in rows],
        }
        super().__init__(json.dumps(self.summary, sort_keys=True))


class SignatureError(ValueError):
    def __init__(self, reason, shape, verified):
        super().__init__(reason)
        self.shape = shape
        self.verification = "unchecked" if verified is None else ("passed" if verified else "failed")


class ProductChecks:
    """Only fixed labels enter the public summary. Never include exception text or paths."""
    def __init__(self):
        self.counts = Counter()

    def reject(self, path, reason, count=1, *, signature="none", verification="unchecked"):
        self.counts[product_owner(path), reason, signature, verification] += count

    @contextmanager
    def checking(self, path, reason):
        try:
            yield
        except SignatureError as error:
            self.reject(path, str(error), signature=error.shape, verification=error.verification)
        except (OSError, ValueError, KeyError, TypeError, RuntimeError, subprocess.SubprocessError,
                plistlib.InvalidFileException, struct.error):
            self.reject(path, reason)

    def finish(self):
        if self.counts:
            raise ProductError(self.counts)


def product_check(action):
    # Nested checks share one verdict. A direct call must never return a
    # partially validated inventory, even when some entries were usable.
    @wraps(action)
    def checked(*args, checks=None, **kwargs):
        if checks is not None:
            return action(*args, checks=checks, **kwargs)
        checks = ProductChecks()
        result = action(*args, checks=checks, **kwargs)
        checks.finish()
        return result
    return checked


@product_check
def private_inventory(app, allowed=(), *, checks):
    require(canonical(app) == app and app.is_dir(), "missing physical Debug App")
    entries = {}
    for directory, dirs, files in os.walk(app, followlinks=False,
                                          onerror=lambda _: checks.reject(app, "unreadable directory")):
        for name in dirs + files:
            path = Path(directory, name)
            relative = str(path.relative_to(app))
            if relative not in allowed and relative.endswith((".app", ".appex", ".xpc", ".systemextension", ".xctest", ".plugin")):
                checks.reject(path, "unexpected executable bundle")
            with checks.checking(path, "unreadable product entry"):
                info = path.lstat()
                if stat.S_ISLNK(info.st_mode):
                    with checks.checking(path, "unsafe App link"):
                        target = os.readlink(path)
                        require(not Path(target).is_absolute() and canonical(path).is_relative_to(app), "unsafe App link")
                        entries[relative] = ["link", target, info.st_ino]
                elif stat.S_ISREG(info.st_mode):
                    if info.st_nlink != 1:
                        checks.reject(path, "external hard link")
                        continue
                    entries[relative] = ["file", oct(stat.S_IMODE(info.st_mode)), info.st_ino, sha(path)]
                elif stat.S_ISDIR(info.st_mode):
                    entries[relative] = ["directory", oct(stat.S_IMODE(info.st_mode)), info.st_ino]
                else:
                    checks.reject(path, "unexpected App object")
    root_stat = app.lstat()
    return dict(dev=root_stat.st_dev, inode=root_stat.st_ino, mode=oct(stat.S_IMODE(root_stat.st_mode)), entries=entries)


def compare_inventory(base, inventory, after, checks, reason="sealed product drift"):
    if {k: v for k, v in inventory.items() if k != "entries"} != {k: v for k, v in after.items() if k != "entries"}:
        checks.reject(base, "sealed inventory metadata changed")
    before = inventory["entries"]
    for name in before.keys() | after["entries"].keys():
        if before.get(name) != after["entries"].get(name):
            checks.reject(base / name, reason)


def check_seal_contents(base, inventory, checks):
    # Linker signatures cover code, not resources. Compare every path, inode,
    # mode, symlink and digest again after the last signature inspection.
    with checks.checking(base, "unsafe product path"):
        repeat = ProductChecks()
        after = private_inventory(base, inventory["entries"], checks=repeat)
        checks.counts |= repeat.counts  # Do not count the same invalid link twice.
        compare_inventory(base, {k: v for k, v in inventory.items() if k != "vendor"}, after, checks,
                          "product changed during seal")


def current_helper(root, evidence):
    helper = root / FIXED_HELPER
    status = helper.lstat()
    actual = dict(sha256=sha(helper), dev=status.st_dev, inode=status.st_ino)
    require(canonical(helper) == helper and stat.S_ISREG(status.st_mode) and status.st_nlink == 1
            and status.st_uid == os.getuid() and stat.S_IMODE(status.st_mode) == 0o700
            and actual == load(evidence / "helper-input.json"), "fixed Helper drifted")
    return helper, actual


def matches_package_file(original, built):
    if sha(original) == sha(built):
        return True
    # Xcode can thin the pinned universal binary on arm64. Compare the
    # complete slice, including its signature, never just a filename or ID.
    with original.open("rb") as stream:
        if stream.read(8) != bytes.fromhex("cafebabe00000002"):
            return False
        header = stream.read(40)
        if len(header) != 40:
            return False
        for cpu, _, offset, size, _ in struct.iter_unpack(">5I", header):
            if cpu == 0x0100000C and size == built.stat().st_size:
                stream.seek(offset)
                return stream.read(size) == built.read_bytes()
    return False


def sparkle_source(source):
    require(source.is_dir() and canonical(source) == source, "unexpected Sparkle artifact layout")
    entries = private_inventory(source, {str(p) for p in SPARKLE_BUNDLES | {SPARKLE_ALIAS}})["entries"]
    require({name: entry[1] for name, entry in entries.items() if entry[0] == "link"} == SPARKLE_LINKS,
            "unexpected Sparkle source links")
    binaries = set()
    for name, entry in entries.items():
        require(not name.lower().endswith(".framework"), "nested Sparkle framework")
        if entry[0] == "file":
            with (source / name).open("rb") as stream:
                if stream.read(4) in MACHO:
                    binaries.add(name)
    require(binaries == SPARKLE_MACHO and
            all(entries.get(str(p), [None])[0] == "directory" for p in SPARKLE_BUNDLES) and
            all(entries.get(str(p / "_CodeSignature/CodeResources"), [None])[0] == "file"
                for p in [Path("Versions/B"), *(item / "Contents" for item in SPARKLE_BUNDLES)]),
            "incomplete Sparkle source")
    return entries


@product_check
def sparkle_files(root, base, inventory, *, hosted=False, checks):
    # Hosted SwiftPM verifies the pinned binary target. The offline copy is
    # checksum-verified before extraction and fingerprinted across the build.
    source = (root / "build/DerivedData" if hosted else root) / OFFLINE_PACKAGE / SPARKLE_SLICE
    originals = None
    with checks.checking(source, "unexpected Sparkle source links or inventory"):
        originals = sparkle_source(source)
    if originals is None:
        return []
    app = root / APP_PRODUCT
    entries = inventory["entries"]
    verified = []
    for framework in (app / SPARKLE, app.parent / "Sparkle.framework"):
        if not framework.is_relative_to(base):
            continue
        prefix = str(framework.relative_to(base))
        if framework == base:
            prefix = ""
        else:
            if framework != app / SPARKLE and prefix not in entries:
                continue
            if entries.get(prefix, [None])[0] != "directory":
                checks.reject(framework, "missing physical Sparkle framework")
                continue
            prefix += "/"
        contents = {name[len(prefix):] for name in entries if name.startswith(prefix)}
        expected = set(originals)
        if framework == app / SPARKLE:
            # builtin-copy -exclude drops both the public link and versioned
            # directory. Never make runtime resources or signatures optional.
            for item in ("Headers", "PrivateHeaders", "Modules"):
                if item not in contents:
                    directory = "Versions/B/" + item
                    expected -= {key for key in originals if key in (item, directory) or key.startswith(directory + "/")}
        for relative in contents ^ expected:
            checks.reject(framework / relative, "incomplete Sparkle framework or unexpected content")
        for relative in contents & expected:
            name = prefix + relative
            entry = entries[name]
            path = base / name
            original = source / relative
            if entry[0] != originals[relative][0]:
                checks.reject(path, "unexpected Sparkle entry type")
                continue
            if entry[0] == "link":
                with checks.checking(path, "unexpected Sparkle link"):
                    require(entry[1] == SPARKLE_LINKS[relative] and
                            canonical(path) == framework / canonical(original).relative_to(source), "unexpected Sparkle link")
                    verified.append(name)
                continue
            elif entry[0] == "file":
                if entry[-1] != originals[relative][-1]:
                    kind = "binary" if relative in SPARKLE_MACHO else (
                        "signature" if relative.endswith("/_CodeSignature/CodeResources") else "resource")
                    with checks.checking(path, "Sparkle artifact mismatch: " + kind):
                        require(kind == "binary" and matches_package_file(original, path), "Sparkle artifact mismatch")
                        verified.append(name)
                    continue
            verified.append(name)
    return sorted(verified)


def macho_shape(path):
    # Read only headers, including each slice's own CPU and file type. Never
    # run a tool on an untrusted product to generate public diagnostics.
    with path.open("rb") as stream:
        def header(fmt):
            size = struct.calcsize(fmt)
            data = stream.read(size)
            require(len(data) == size, "truncated Mach-O header")
            return struct.unpack(fmt, data)

        magic = stream.read(4)
        if magic not in MACHO:
            return None
        length = os.fstat(stream.fileno()).st_size
        slices = [(None, 0, length)]
        if magic == bytes.fromhex("cafebabe"):
            count, = header(">I")
            require(0 < count <= 32, "invalid universal Mach-O")
            slices = []
            for _ in range(count):
                cpu, _, start, size, _ = header(">5I")
                require(start >= 8 + 20 * count and start + size <= length, "invalid Mach-O slice")
                slices.append((cpu, start, size))
        kinds, arches = set(), set()
        for expected, start, size in slices:
            stream.seek(start)
            magic, cpu, subtype, kind = header("<4I")
            require(size >= 32 and magic == 0xfeedfacf and expected in (None, cpu), "invalid Mach-O header")
            arch = {0x01000007: "x86_64", 0x0100000c: "arm64"}.get(cpu, "other")
            if arch == "arm64" and subtype & 0xffffff == 2:
                arch = "arm64e"
            arches.add(arch)
            kinds.add({1: "object", 2: "execute", 6: "dylib", 8: "bundle", 10: "dsym"}.get(kind, "other"))
        require(len(arches) == len(slices), "duplicate Mach-O slice")
        return (next(iter(kinds)) if len(kinds) == 1 else "mixed", ",".join(sorted(arches)))


@product_check
def verified_copy(source, target, *, framework=False, checks):
    require(canonical(source) == source and canonical(target) == target and source.is_dir() and target.is_dir(),
            "unexpected vendor directory")
    originals = tree_fingerprint(source)[1]
    entries = private_inventory(target, checks=checks)["entries"]
    expected = set(originals)
    if framework:
        # Xcode's builtin-copy omits developer content, never runtime files.
        for item in ("Headers", "PrivateHeaders", "Modules"):
            if item not in entries:
                directory = "Versions/A/" + item
                expected -= {key for key in originals if key in (item, directory) or key.startswith(directory + "/")}
    for name in entries.keys() ^ expected:
        checks.reject(target / name, "unexpected vendor contents")
    verified = []
    for name in entries.keys() & expected:
        entry = entries[name]
        original = originals[name]
        if entry[0] == original[0] and (entry[0] == "directory" or
                (entry[0] == "file" and entry[-1] == original[-1]) or
                (framework and entry[0] == "link" and entry[1] == original[-1])):
            verified.append(target / name)
        else:
            checks.reject(target / name, "vendor artifact mismatch")
    return verified


@product_check
def sparkle_symbols(root, *, hosted, checks):
    products = (root / APP_PRODUCT).parent
    source = (root / "build/DerivedData" if hosted else root) / OFFLINE_PACKAGE
    symbols = source / SPARKLE_SLICE.parent / "dSYMs"
    targets = {item: products / (item + ".dSYM") for item in SPARKLE_DSYMS}
    if not any(path.exists() or path.is_symlink() for path in targets.values()):
        return []
    # Only the exact, unthinned siblings delivered by ProcessXCFramework.
    info = source / "Info.plist"
    declared = False
    with checks.checking(symbols, "unexpected Sparkle symbols declaration"):
        require(canonical(info) == info and canonical(symbols) == symbols, "unexpected Sparkle symbols path")
        library, = plistlib.loads(info.read_bytes())["AvailableLibraries"]
        require(library["LibraryIdentifier"] == SPARKLE_SLICE.parent.name and
                library["LibraryPath"] == SPARKLE_SLICE.name and library.get("DebugSymbolsPath") == "dSYMs",
                "unexpected Sparkle symbols declaration")
        declared = True
    if not declared:
        return []
    verified = []
    for item, target in targets.items():
        if not target.is_dir():
            checks.reject(target, "incomplete Sparkle symbols")
            continue
        with checks.checking(target, "unexpected vendor directory"):
            paths = verified_copy(symbols / target.name, target, checks=checks)
            dwarf = target / "Contents/Resources/DWARF" / Path(item).stem
            with checks.checking(dwarf, "unexpected Sparkle symbol type"):
                require(dwarf in paths and canonical(dwarf) == dwarf and dwarf.is_file() and
                        macho_shape(dwarf) == ("dsym", "arm64,x86_64"), "unexpected Sparkle symbol type")
                verified.append(dwarf)
    return verified


@product_check
def xctest_support(root, *, checks):
    # Only App-hosted tests embed Apple's signed test support. Bind to the
    # admitted Xcode installation, not just the filename or signer identity.
    platform = Path(load(root / "configuration.json")["developer"]) / "Platforms/MacOSX.platform/Developer"
    destination = root / APP_PRODUCT / "Contents/Frameworks"
    def is_library(binary):
        shape = macho_shape(binary)
        return shape is not None and shape[0] == "dylib" and "arm64" in shape[1].split(",")

    verified = []
    for name, directory in XCTEST_FRAMEWORKS.items():
        target = destination / (name + ".framework")
        if target.exists() or target.is_symlink():
            with checks.checking(target, "unexpected XCTest support framework"):
                source = platform / "Library" / directory / target.name
                paths = verified_copy(source, target, framework=True, checks=checks)
                binary = target / "Versions/A" / name
                require(binary in paths and canonical(binary) == binary and
                        (target / "Versions/A/_CodeSignature/CodeResources").is_file() and
                        is_library(binary), "unexpected XCTest support framework")
                verified.extend(paths)
    for name in XCTEST_LIBS:
        target = destination / name
        if target.exists() or target.is_symlink():
            with checks.checking(target, "unexpected XCTest support library"):
                source = platform / "usr/lib" / name
                require(canonical(source) == source and source.is_file() and canonical(target) == target
                        and target.is_file() and sha(source) == sha(target) and is_library(target),
                        "unexpected XCTest support library")
                verified.append(target)
    return verified


def native_binaries(app, *, hosted):
    shared = Path("AgentDeckShared.framework/Versions/A/AgentDeckShared")
    paths = {app / "Contents/MacOS/AgentDeck", app / "Contents/Helpers/agentdeck",
             app / "Contents/Frameworks" / shared, app.parent / shared}
    if hosted:
        bundles = [app.parent / WIDGET, app / "Contents/PlugIns" / WIDGET,
                   app / "Contents/PlugIns" / (APP_TESTS + ".xctest"),
                   *(app.parent / (name + ".xctest") for name in HOSTED_TARGETS)]
        paths.update(bundle / "Contents/MacOS" / bundle.stem for bundle in bundles)
    return paths


@product_check
def product_bundles(app, *, checks):
    require(canonical(app.parent.parent) == app.parent.parent, "unsafe product root")
    actual = {p for p in app.parent.parent.rglob("*") if p.suffix.lower() in
              (".app", ".appex", ".plugin", ".xpc", ".systemextension", ".xctest")}
    aliases = {framework / SPARKLE_ALIAS for framework in (app / SPARKLE, app.parent / "Sparkle.framework")}
    for path in actual:
        if path in aliases:
            with checks.checking(path, "unexpected Sparkle link"):
                require(path.is_symlink() and os.readlink(path) == SPARKLE_LINKS["Updater.app"] and
                        canonical(path) == path.parent / "Versions/B/Updater.app", "unexpected Sparkle link")
        else:
            with checks.checking(path, "unsafe product path"):
                require(canonical(path) == path and path.is_dir(), "unsafe product path")
    vendor = {alias.parent / item for alias in aliases for item in SPARKLE_BUNDLES} | aliases
    return actual, actual - vendor


@product_check
def check_bundle_tree(root, *, checks):
    app = root / APP_PRODUCT
    _, wrappers = product_bundles(app, checks=checks)
    for path in wrappers ^ {app}:
        checks.reject(path, "unexpected executable bundle")
    staged = app.parent / "Sparkle.framework"
    allowed = set(sparkle_symbols(root, hosted=False, checks=checks)) | native_binaries(app, hosted=False)
    if staged.exists() or staged.is_symlink():
        with checks.checking(staged, "unexpected staged Sparkle link"):
            require(canonical(staged) == staged, "unexpected staged Sparkle link")
            staged_inventory = private_inventory(staged, {str(item) for item in SPARKLE_BUNDLES | {SPARKLE_ALIAS}},
                                                 checks=checks)
            allowed.update(staged / name for name in sparkle_files(root, staged, staged_inventory, checks=checks))
    for path in app.parent.parent.rglob("*"):
        if not path.is_relative_to(app) and path not in allowed and not path.is_symlink() and path.is_file():
            with checks.checking(path, "unexpected staged Mach-O"), path.open("rb") as stream:
                require(stream.read(4) not in MACHO, "unexpected staged Mach-O")
    return app


def check_material(base, inventory, checks):
    forbidden = {"CodeResources", "_CodeSignature", "embedded.mobileprovision", "embedded.provisionprofile"}
    for relative in inventory["entries"].keys() - set(inventory.get("vendor", ())):
        if forbidden.intersection(Path(relative).parts):
            checks.reject(base / relative, "product signature material")


def inspect_products(root, inventory, checks, *, hosted, log=None, skip=()):
    require(not skip or checks.counts, "cannot skip signatures on a passing seal")
    app = root / APP_PRODUCT
    base = app.parent.parent if hosted else app
    paths = [root / FIXED_HELPER, root / "resident-pipe-peer"] if hosted else [app, root / FIXED_HELPER]
    native = native_binaries(app, hosted=hosted)
    vendor = set(inventory.get("vendor", ()))
    for relative, entry in inventory["entries"].items():
        if entry[0] != "file" or relative in vendor:
            continue
        path = base / relative
        with checks.checking(path, "unreadable product entry"), path.open("rb") as stream:
            if stream.read(4) not in MACHO:
                continue
            if path not in native:
                checks.reject(path, "unexpected product Mach-O")
                continue
            paths.append(path)
    if hosted and root / INNER_HELPER not in paths:
        checks.reject(root / INNER_HELPER, "missing embedded Mach-O")
    signatures = {}
    for path in paths:
        if path in skip:
            continue
        with checks.checking(path, "signature inspection error"):
            result = inspect_signature(root, path, hosted=hosted, log=log)
            if hosted and path in (root / FIXED_HELPER, root / INNER_HELPER) and result["kind"] != "linker-adhoc":
                checks.reject(path, "unexpected arm64 Go signature", signature="unsigned")
            signatures[str(path.relative_to(root))] = result
    return signatures


@product_check
def check_signatures(root, evidence, inventory, *, checks, skip=()):
    check_material(root / APP_PRODUCT, inventory, checks)
    with (evidence / "signing.log").open("w") as log:
        inspect_products(root, inventory, checks, hosted=False, log=log, skip=skip)


def app_facts(root, evidence, inspect_signature=False):
    cfg = load(root / "configuration.json")
    require(root_identity(root) == cfg["root_id"], "XCTest root changed")
    require(sha(Path(cfg["developer"]) / "usr/bin/xcodebuild") == cfg["xcode_sha256"], "native Xcode changed")
    require(sha(root / "source" / PROJECT / "project.pbxproj") == cfg["private_pbx"], "private Xcode project changed")
    checks = ProductChecks()
    app = check_bundle_tree(root, checks=checks)
    inventory = private_inventory(app, {str(SPARKLE / item) for item in SPARKLE_BUNDLES | {SPARKLE_ALIAS}}, checks=checks)
    inventory["vendor"] = sparkle_files(root, app, inventory, checks=checks)
    info_path = app / "Contents/Info.plist"
    with checks.checking(app, "incorrect App identity or group"):
        require(canonical(info_path) == info_path, "unsafe App plist")
        info = plistlib.loads(info_path.read_bytes())
        require(info["CFBundleIdentifier"] == cfg["bundle"] and info["AgentDeckAppGroupIdentifier"] == cfg["group"] and
                info["CFBundleExecutable"] == "AgentDeck" and info["CFBundlePackageType"] == "APPL",
                "incorrect App identity or group")
    actual = None
    with checks.checking(root / FIXED_HELPER, "fixed Helper drifted"):
        helper, actual = current_helper(root, evidence)
    embedded = root / INNER_HELPER
    with checks.checking(embedded, "embedded Helper mismatch"):
        require(canonical(embedded) == embedded and embedded.is_file() and
                stat.S_IMODE(embedded.stat().st_mode) == 0o755 and actual and sha(embedded) == actual["sha256"],
                "embedded Helper differs from the fixed freshly built Helper")
        subprocess.run(["/usr/bin/cmp", "-s", str(helper), str(embedded)], check=True)
    phase = root / "build/DerivedData/Build/Intermediates.noindex/AgentDeck.build/Debug/AgentDeck.build" / f"Script-{cfg['script']}.sh"
    check_embed_script(phase, checks)
    for item in ("Contents/MacOS/AgentDeck", "Contents/Resources/Assets.car",
                 "Contents/Frameworks/AgentDeckShared.framework/Versions/A/AgentDeckShared"):
        if not (app / item).is_file():
            checks.reject(app / item, "incomplete App")
    if inspect_signature:
        check_signatures(root, evidence, inventory, checks=checks, skip=() if actual else (root / FIXED_HELPER,))
        check_seal_contents(app, inventory, checks)
    checks.finish()
    if inspect_signature:
        shutil.copyfile(info_path, evidence / "built-app-info.plist")
    return dict(app=inventory, helper=actual, bundle=cfg["bundle"], group=cfg["group"])


def graph_targets(log):
    return re.findall(r"^    Target '([^']+)' in project 'AgentDeck'", log, re.M)


def registration_manifest(root, log, node="RegisterWithLaunchServices", *, complete=True):
    location, = re.findall(r"^Build description path: (.+)$", log, re.M)
    manifest = canonical(Path(location) / "manifest.json")
    require(manifest.is_relative_to(root / "build/DerivedData") and manifest.is_file(), "unsafe Xcode manifest path")
    commands = load(manifest)["commands"]
    registration = [item["description"] for item in commands.values()
                    if item.get("description", "").startswith(node + " ")]
    return [Path(item.removeprefix(node + " ")).resolve(strict=complete and node == "RegisterWithLaunchServices")
            for item in registration]


def registration_attempt(root, path, denied):
    log = path.read_text(errors="replace")
    app = root / APP_PRODUCT
    targets = graph_targets(log)
    # The failed initial build must prove the complete native target graph. The
    # incremental retry may omit that summary, but may not report different targets.
    require((not denied and not targets) or targets == ["AgentDeck", "AgentDeckShared"],
            "unexpected native registration target graph")
    if denied or "Build description path: " in log:
        require(registration_manifest(root, log) == [app], "native plan has an unexpected registration object")
    lines = log.splitlines()
    attempt, = [index for index, line in enumerate(lines) if line.startswith("RegisterWithLaunchServices ")]
    resource, delimiter, target = lines[attempt].removeprefix("RegisterWithLaunchServices ").partition(" (in target ")
    require(delimiter and target == "'AgentDeck' from project 'AgentDeck')" and canonical(Path(resource)) == app,
            "unexpected native registration target")
    command, = [shlex.split(line) for line in lines[attempt+1:attempt+7] if "/lsregister " in line]
    require(len(command) == 5 and canonical(Path(command[0])) == canonical(LS_TOOL)
            and command[1:4] == ["-f", "-R", "-trusted"] and canonical(Path(command[4])) == app,
            "unexpected native registration invocation")
    errors = [line for line in lines if line.startswith("error:")]
    if denied:
        require(len(errors) == 1 and "unable to spawn process" in errors[0] and "lsregister" in errors[0]
                and "Operation not permitted" in errors[0], "App build failed outside the blocked registration")
    else:
        require(not errors and "** BUILD SUCCEEDED **" in log and
                not re.search(r"^(?:PhaseScriptExecution|Ld |LinkAssetCatalog|ProcessInfoPlistFile|CodeSign )", log, re.M),
                "sealed registration rebuilt or signed a product")
    return dict(app=str(app), args=command, registration_line=attempt + 1, refused=denied)


def seal(root, evidence, build_status):
    verify_compiled_inputs(root, evidence, "after-app-build")
    config = load(root / "configuration.json")
    status = int(build_status)
    if status == 65 and config["opt_in"]:
        attempt = registration_attempt(root, evidence / "app-build.log", denied=True)
        dump(evidence / "registration-denied.json", attempt)
    else:
        require(status == 0 and "RegisterWithLaunchServices " not in (evidence / "app-build.log").read_text(),
                "App build did not finish in the default no-registration lane")
    facts = app_facts(root, evidence, inspect_signature=True)
    dump(evidence / "sealed-app.json", facts)
    (evidence / "embedded.sha256").write_text(facts["helper"]["sha256"] + "\n")


def authorize_retry(root, evidence):
    cfg = load(root / "configuration.json")
    require(cfg["opt_in"] and cfg["selector"] == SUITE and not (root / "registration.sb").exists(),
            "native registration has not been opted into for this exact suite")
    proof = registration_attempt(root, evidence / "app-build.log", denied=True)
    require(proof == load(evidence / "registration-denied.json"), "registration proof changed")
    require(source_files(Path(cfg["repo"])) == load(evidence / "source.json"), "live release candidate changed")
    verify_compiled_inputs(root, evidence, "before-registration")
    require(app_facts(root, evidence) == load(evidence / "sealed-app.json"), "App changed before registration")
    text = sandbox_rules(root, Path(cfg["developer"]), "registration")
    (root / "registration.sb").write_text(text)
    (evidence / "registration.sb").write_text(text)


def confirm_registration(root, evidence):
    approved = load(evidence / "registration-denied.json")
    result = registration_attempt(root, evidence / "app-registration.log", denied=False)
    require(result["app"] == approved["app"] and result["args"] == approved["args"],
            "unexpected Xcode registration retry")
    require(app_facts(root, evidence) == load(evidence / "sealed-app.json"), "sealed App changed during registration")
    dump(evidence / "registration-completed.json", result)


def test_plan(root, evidence):
    require(app_facts(root, evidence) == load(evidence / "sealed-app.json"), "App was rebuilt during SharedTests build")
    log = (evidence / "test-build.log").read_text(errors="replace")
    require(graph_targets(log) == ["AgentDeckSharedTests", "AgentDeckShared"]
            and "RegisterWithLaunchServices " not in log, "SharedTests build has an unexpected target or registration")
    files = [item for parent in (root / "build/DerivedData/Build/Products", root / "build/TestProducts")
             for item in parent.glob("*.xctestrun")]
    source, = files
    require(canonical(source) == source and source.is_file(), "unsafe native XCTest plan")
    plan = plistlib.loads(source.read_bytes())
    if "TestConfigurations" in plan:
        configuration, = plan["TestConfigurations"]
        target, = configuration["TestTargets"]
        require(configuration.get("IsEnabled", True) and target.get("BlueprintName") == SHARED,
                "unexpected XCTest target")
    else:
        key, = [key for key in plan if not key.startswith("__")]
        require(key == "AgentDeckSharedTests", "unexpected XCTest target")
        target = plan[key]
    bundle = target["TestBundlePath"].replace("__TESTROOT__", str(source.parent))
    bundle_path = canonical(Path(bundle))
    require(bundle_path.is_relative_to(root / "build") and bundle_path.name == "AgentDeckSharedTests.xctest"
            and not target.get("IsAppHostedTestBundle") and not target.get("UITargetAppPath"),
            "native test plan does not contain exactly one hostless SharedTests bundle")
    cfg = load(root / "configuration.json")
    selector(root / "source", cfg["selector"], "1" if cfg["opt_in"] else "0")
    require(target.get("IsEnabled", True) and not any(target.get(k) for k in
            ("OnlyTestIdentifiers", "SkipTestIdentifiers", "OnlyTesting", "SkipTesting", "IsSkipped")),
            "filtered or disabled resident test plan")
    for key in ("EnvironmentVariables", "TestingEnvironmentVariables"):
        env = target.get(key, {})
        require(not any(name in env for name in ("AGENTDECK_ALLOW_DEBUG_REAL_STATE",
            "AGENTDECK_ACCEPTANCE_ACCOUNT_HOME", "HOMEBREW_AGENTDECK_ACCEPTANCE_ACCOUNT_HOME")),
            "XCTest plan inherited a real-state override")
    host = target.get("TestHostPath")
    if host:
        host = host.replace("__PLATFORMS__", cfg["developer"] + "/Platforms").replace("__TESTROOT__", str(source.parent))
        host_path = canonical(Path(host))
        require((host_path.is_relative_to(Path(cfg["developer"])) and host_path.name == "xctest")
                or host_path.is_relative_to(bundle_path), "unexpected XCTest host")
    for dependency in target.get("DependentProductPaths", []):
        path = dependency.replace("__TESTROOT__", str(source.parent))
        require(not re.search(r"[.](app|appex)(/|$)", path), "XCTest depends on an App or extension")
    home = root / "home"
    target.setdefault("EnvironmentVariables", {}).update({
        "HOME": str(home), "CFFIXED_USER_HOME": str(home), "TMPDIR": str(root / "tmp") + "/",
        "AGENTDECK_TEST_HOME": str(home), "AGENTDECK_RESIDENT_XCTEST_ROOT": str(root),
        "AGENTDECK_RESIDENT_XCTEST_ROOT_ID": cfg["root_id"],
        "AGENTDECK_RESIDENT_EMBEDDED_SHA256": (evidence / "embedded.sha256").read_text().strip(),
    })
    checked = source.with_name("ResidentSharedTests.checked.xctestrun")
    with checked.open("xb") as output:
        plistlib.dump(plan, output)
    shutil.copyfile(checked, evidence / "ResidentSharedTests.checked.xctestrun")
    (evidence / "test-plan.path").write_text(str(checked) + "\n")


def record_helper_pair(root, evidence, phase):
    entries = {}
    fixed, embedded = root / FIXED_HELPER, root / INNER_HELPER
    for role, path in (("fixed", fixed), ("embedded", embedded)):
        data = {"path": str(path)}
        try:
            info = path.lstat()
            require(canonical(path) == path and stat.S_ISREG(info.st_mode), "not a physical Helper")
            data.update(sha256=sha(path), mode=oct(stat.S_IMODE(info.st_mode)), inode=info.st_ino)
        except (OSError, ValueError) as error:
            data["error"] = str(error)
        entries[role] = data
    command = ["/usr/bin/cmp", "-s", str(fixed), str(embedded)]
    comparison = None
    if all("sha256" in item for item in entries.values()):
        comparison = subprocess.run(command, env=SAFE_ENV, check=False).returncode
    dump(evidence / f"{phase}-helper.json", dict(**entries, cmp_argv=command, cmp_exit=comparison))
    (evidence / f"{phase}-helper.sha256").write_text("".join(
        f"{item['sha256']}  {item['path']}\n" for item in entries.values() if "sha256" in item))
    expected = load(evidence / "helper-input.json")["sha256"]
    require(comparison == 0 and all(item.get("sha256") == expected for item in entries.values()),
            f"{phase} physical Helper comparison failed")


def test_before(root, evidence):
    record_helper_pair(root, evidence, "test-before")
    verify_compiled_inputs(root, evidence, "before-xctest")
    require(app_facts(root, evidence) == load(evidence / "sealed-app.json"), "sealed App changed before XCTest")


def finish(repo, root, evidence):
    failures = []

    def check(action, *args):
        try:
            action(*args)
        except (OSError, KeyError, ValueError, subprocess.SubprocessError) as error:
            failures.append(str(error))

    def runtime_facts():
        require(app_facts(root, evidence) == load(evidence / "sealed-app.json"), "sealed App changed during XCTest")
        require(source_files(repo) == load(evidence / "source.json"), "release candidate changed during XCTest")
        log = (evidence / "xctest.log").read_text(errors="replace")
        require("RegisterWithLaunchServices " not in log and
                not re.search(r"^(?:PhaseScriptExecution|Ld .*AgentDeck[.]app|LinkAssetCatalog|ProcessInfoPlistFile .*AgentDeck[.]app)", log, re.M),
                "runtime XCTest unexpectedly entered an App build or registration")

    check(record_helper_pair, root, evidence, "test-after")
    check(verify_compiled_inputs, root, evidence, "after-xctest")
    check(runtime_facts)
    dump(evidence / "test-finish.json", dict(failures=failures))
    require(not failures, "; ".join(failures))


def results(repo, selected, path):
    selected_suite, expected = selector(repo, selected, "0", SUITE_SOURCES | APP_SUITES)
    target, suite = selected_suite.split("/")
    cases = {}

    def visit(node, ancestors):
        name = node.get("name", "")
        if node.get("nodeType") == "Test Case":
            method = name.removesuffix("()")
            require([p for p in ancestors if p in HOSTED_TARGETS] == [target] and ancestors[-1] == suite
                    and method in expected and method not in cases, "unexpected or duplicate XCTest result")
            cases[method] = node.get("result")
        for child in node.get("children", []):
            visit(child, (*ancestors, name))

    for item in load(path)["testNodes"]:
        visit(item, ())
    require(set(cases) == expected and all(result == "Passed" for result in cases.values()),
            "selected resident cases are missing or did not all pass")
    for method in sorted(cases):
        print(f"Passed\t{selected_suite}/{method}")
    print(f"{len(cases)} selected XCTest cases passed")
    return dict(passed=len(cases), skipped=0)


def cleanup(root, identity):
    require(root_identity(root) == identity, "private root identity changed; refusing cleanup")
    shutil.rmtree(root)


def hosted_cleanup_root(root, identity):
    require(root_identity(root) == identity, "private root identity changed; refusing cleanup")
    make_writable(root)
    shutil.rmtree(root)



# The hosted path consumes the existing full Debug scheme. It never calls
# authorize_retry or changes a policy used by the standalone harness.
DEBUG_ID = "com.kitdine.agentdeck.debug"
DEBUG_GROUP = "N2FZ2FNRTU.group." + DEBUG_ID
SHARED, APP_TESTS, WIDGET_TESTS = HOSTED_TARGETS = (
    "AgentDeckSharedTests", "AgentDeckAppTests", "AgentDeckWidgetTests")
WIDGET = "AgentDeckWidget.appex"
PHASES = (*HOSTED_SUITES, "ordinary", "restart1", "restart2")


def runner_worker(pid, executable, parent):
    for _ in range(16):
        require(pid > 1, "no runner ancestry")
        binary = executable(pid)
        if binary.name == "Runner.Worker" and binary.parent.name == "bin":
            require(canonical(binary) == binary and binary.is_relative_to("/Users/runner") and
                    not binary.is_relative_to("/Users/runner/work"), "unexpected worker installation")
            return
        pid = parent(pid)
    raise ValueError("missing runner worker")


def hosted_context(repo):
    env = os.environ
    prefix = "kitdine/agent-deck/.github/workflows/"
    events = {"ci.yml": ("push", "pull_request", "workflow_dispatch"),
              "release-preflight.yml": ("workflow_dispatch",)}
    workflow = env.get("GITHUB_WORKFLOW_REF", "").split("@")[0].removeprefix(prefix)
    require(env.get("AGENTDECK_HOSTED_DESKTOP") == "github-hosted" and
            env.get("GITHUB_REPOSITORY") == "kitdine/agent-deck" and
            env.get("GITHUB_JOB") == "desktop" and env.get("GITHUB_ACTIONS") == "true" and
            env.get("GITHUB_WORKFLOW_REF", "").startswith(prefix) and
            env.get("GITHUB_EVENT_NAME") in events.get(workflow, ()), "not a hosted AgentDeck desktop job")
    require(env.get("RUNNER_OS") == "macOS" and env.get("RUNNER_ARCH") == "ARM64" and
            sys.platform == "darwin" and os.uname().machine == "arm64", "runner OS or ARM64 mismatch")
    require(pwd.getpwuid(os.getuid()).pw_dir == "/Users/runner" and
            repo == canonical(Path(env["GITHUB_WORKSPACE"])) == Path("/Users/runner/work/agent-deck/agent-deck"),
            "runner home or canonical workspace mismatch")
    # Corroborate workflow routing with the actual process ancestry, never
    # argv[0], PATH lookup, or a CI=true switch. This is not remote attestation.
    import ctypes
    proc = ctypes.CDLL("/usr/lib/libproc.dylib")
    def executable(pid):
        path = ctypes.create_string_buffer(4096)
        require(proc.proc_pidpath(pid, path, len(path)) > 0, "cannot identify runner ancestor")
        return Path(os.fsdecode(path.value))

    def parent(pid):
        return int(subprocess.check_output(["/bin/ps", "-p", str(pid), "-o", "ppid="], env=SAFE_ENV))

    runner_worker(os.getppid(), executable, parent)
    require(not any(env.get(key) for key in ("AGENTDECK_ALLOW_DEBUG_REAL_STATE", "AGENTDECK_ACCEPTANCE_ACCOUNT_HOME",
        "HOMEBREW_AGENTDECK_ACCEPTANCE_ACCOUNT_HOME", "AGENTDECK_LSREGISTER", "XCODE_XCCONFIG_FILE",
        "AGENTDECK_GO_TAGS", "GOFLAGS")), "unsafe build override")
    def git(*args):
        return subprocess.check_output(["/usr/bin/git", "--no-optional-locks", "-C", str(repo), *args],
                                       env=dict(SAFE_ENV, GIT_CONFIG_GLOBAL="/dev/null",
                                                GIT_CONFIG_NOSYSTEM="1"), text=True).strip()
    head = git("rev-parse", "HEAD")
    require(head == env["GITHUB_SHA"] and not git("status", "--porcelain", "--untracked-files=all"),
            "unexpected hosted checkout")
    require(all(env[k].isdecimal() for k in ("GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT")), "invalid attempt")
    return dict(head=head, tree=git("rev-parse", "HEAD^{tree}"), workflow=workflow,
                run=env["GITHUB_RUN_ID"], attempt=env["GITHUB_RUN_ATTEMPT"])


def hosted_prepare(repo, root, evidence, developer, fixture):
    hosted_context(repo)
    require(developer == canonical(developer) and developer.parent.parent.parent == Path("/Applications"),
            "unexpected developer directory")
    require(root_identity(root) != root_identity(fixture), "shared fixture root")
    prepare(repo, root, evidence, developer, SUITE, "0", hosted=True)
    cfg = load(root / "configuration.json")
    require(cfg["xcode_version"].startswith("26."), "expected Xcode 26.x")
    require("AGENTDECK_DEVELOPMENT_TEAM = N2FZ2FNRTU" in (root / "source" / MAC / "Config/AgentDeck.xcconfig").read_text(),
            "unexpected Debug team")
    dump(evidence / "binding.json", dict(root=root_identity(root), fixture=root_identity(fixture),
                                        config=sha(root / "configuration.json")))
    # The resident groups are denied writes to the products, source and sealed
    # inputs. The other tests run without a sandbox of ours, see hosted_run.
    products = (root / APP_PRODUCT).parent.parent
    protected = [products, root / "source", root / "goroot", root / "resident-pipe-peer",
                 root / "configuration.json", evidence, *sorted(root.glob("*.sb"))]
    ancestors = [p for p in products.parents if p.is_relative_to(root)]
    protection = ('(deny file-write* ' + subpath(*protected) + ')\n'
                  '(deny file-write-unlink ' + literals(*ancestors) + ')\n')
    for name in ("embedded", "test-run", "routing-run"):
        path = root / (name + ".sb")
        path.write_text(path.read_text() + protection)
        shutil.copyfile(path, evidence / path.name)
    # Keep only the excluded Helper output directory writable. Freeze the rest
    # of the private source snapshot, configuration, and policies read-only so
    # Xcode cannot create workspace metadata inside the project while SwiftPM
    # keeps its own manifest sandbox without nesting sandbox-exec.
    helper_dir = root / FIXED_HELPER.parent
    helper_dir.mkdir(parents=True, exist_ok=True)
    helper_dir.chmod(0o700)
    freeze_tree(root / "source", excluded=FIXED_HELPER.parent.relative_to("source"))
    freeze_file(root / "configuration.json")
    for name in HOSTED_PROFILES:
        freeze_file(root / f"{name}.sb")
    require_hosted_readonly(root, include_goroot=False)


def hosted_binding(root, evidence):
    binding = load(evidence / "binding.json")
    require(root_identity(root) == binding["root"] and sha(root / "configuration.json") == binding["config"],
            "hosted root or configuration changed")
    cfg = load(root / "configuration.json")
    require(not cfg["opt_in"] and cfg["selector"] == SUITE and cfg["bundle"] == DEBUG_ID and
            cfg["evidence"] == str(canonical(evidence)) and
            cfg["hosted"] == hosted_context(Path(cfg["repo"])), "wrong hosted binding")
    return cfg


def drift_area(relative):
    project = str(PROJECT)
    workspace = project + "/project.xcworkspace"
    if relative == workspace + "/xcshareddata/swiftpm/Package.resolved":
        return "xcodeproj-package-resolved"
    if relative == workspace + "/contents.xcworkspacedata":
        return "xcodeproj-workspace-data"
    if relative == workspace + "/xcuserdata" or relative.startswith(workspace + "/xcuserdata/"):
        return "xcodeproj-workspace-userdata"
    if relative == workspace + "/xcshareddata" or relative.startswith(workspace + "/xcshareddata/"):
        return "xcodeproj-workspace-shared"
    if relative == project + "/xcuserdata" or relative.startswith(project + "/xcuserdata/"):
        return "xcodeproj-userdata"
    if relative == project or relative.startswith(project + "/"):
        return "xcodeproj-other"
    if relative == str(MAC) or relative.startswith(str(MAC) + "/"):
        return "macos-other"
    return "repo-other"


def private_input_drift(before, after, before_files=None, after_files=None):
    keys = sorted(key for key in (before.keys() | after.keys()) if before.get(key) != after.get(key))
    counts = Counter()
    if before_files is not None and after_files is not None:
        for relative in before_files.keys() | after_files.keys():
            if relative not in before_files:
                counts[drift_area(relative), "added"] += 1
            elif relative not in after_files:
                counts[drift_area(relative), "removed"] += 1
            elif before_files[relative] != after_files[relative]:
                counts[drift_area(relative), "changed"] += 1
    return dict(keys=keys, source_changes=[
        dict(area=area, change=change, count=count)
        for (area, change), count in sorted(counts.items())
    ])


def hosted_inputs(root, evidence):
    cfg = hosted_binding(root, evidence)
    verify_locks(root, evidence)
    require(source_files(Path(cfg["repo"])) == load(evidence / "source.json"), "checkout drift")
    after, after_files = private_inputs(root)
    before = load(evidence / "private-inputs.before.json")
    if after != before:
        before_source = evidence / "private-source.before.json"
        before_files = load(before_source) if before_source.is_file() else None
        dump(evidence / "input-drift.json", private_input_drift(before, after, before_files, after_files))
        raise ValueError("private input or toolchain changed")
    require_hosted_readonly(root, include_goroot=True)
    return cfg


def hosted_commands(root, evidence):
    cfg = hosted_inputs(root, evidence)
    for name in ("nested", "app-build", "go-build", "go-helper-buildinfo"):
        require((evidence / (name + ".exit")).read_text().strip() == "0", name + " did not succeed")
    argv = read_argv(evidence, "app-native")
    expected = [cfg["developer"] + "/usr/bin/xcodebuild", "-project", str(root / "source" / PROJECT),
                "-scheme", "AgentDeck", "-configuration", "Debug", "-derivedDataPath", str(root / "build/DerivedData"),
                "CODE_SIGNING_ALLOWED=NO", "CODE_SIGNING_REQUIRED=NO", "CODE_SIGN_IDENTITY=", "-jobs", "4",
                "-destination", "platform=macOS,arch=arm64", "-disableAutomaticPackageResolution",
                "-skipPackageUpdates", "ARCHS=arm64", "ONLY_ACTIVE_ARCH=YES", "COMPILER_INDEX_STORE_ENABLE=NO",
                "build-for-testing"]
    require(argv == expected and read_argv(evidence, "app-build")[-len(argv)-1:] == [SKIP_POLICY, *argv],
            "wrong hosted build")
    go = read_argv(evidence, "go-build")
    binary = str(root / "goroot/bin/go")
    i = go.index(binary)
    require(go[i-3:i] == ["/usr/bin/sandbox-exec", "-f", str(root / "go.sb")] and
            "GOENV=off" in go and "GOFLAGS=" in go and "GOTOOLCHAIN=local" in go and
            go[i+1:i+5] == ["build", "-mod=vendor", "-trimpath", "-o"] and
            Path(go[i+5]).parent.parent == root / FIXED_HELPER.parent and go[i+6:] == ["./cmd/agentdeck"] and
            read_argv(evidence, "go-helper-buildinfo") == go[:i+1] + ["version", "-m", str(root / FIXED_HELPER)],
            "unexpected hosted Go build")
    info = (evidence / "go-helper-buildinfo.log").read_text()
    require("-trimpath=true" in info and "GOARCH=arm64" in info and "-tags=" not in info, "wrong Go build metadata")
    log = (evidence / "app-build.log").read_text(errors="replace")
    require(set(graph_targets(log)) == {"AgentDeck", "AgentDeckShared", "AgentDeckWidget", *HOSTED_TARGETS}
            and log.count(r"PhaseScriptExecution Embed\ AgentDeck\ Helper ") == 1 and
            not re.search(r"^CodeSign ", log, re.M), "unexpected hosted build graph")
    nodes = hosted_nodes(root, evidence, "app-build", log)
    dump(evidence / "build-proof.json", dict(automatic_app_tasks=nodes[LS_NODE],
         policy_tasks=nodes[POLICY_NODE], go=go, xcode=argv))
    return cfg


def signature_shape(display, rc):
    if rc == 1 and len(display.splitlines()) == 1 and display.strip().endswith(": code object is not signed at all"):
        return "unsigned"
    if rc:
        return "unknown"
    if re.search(r"^(Authority|TeamIdentifier=(?!not set$))", display, re.M):
        return "identity"
    if "Signature=adhoc" in display:
        return "linker-adhoc" if "linker-signed" in display else "adhoc"
    return "other"


def hosted_signature(display, rc, arch, verified):
    shape = signature_shape(display, rc)
    if shape == "unsigned":
        return shape
    if rc:
        raise SignatureError("signature display failed", shape, None)
    if arch != "arm64":
        raise SignatureError("unexpected Mach-O architecture", shape, verified)
    if shape == "identity" or not re.search(r"^TeamIdentifier=not set$", display, re.M):
        raise SignatureError("signature identity", shape, verified)
    if re.search(r"^Entitlements", display, re.M):
        raise SignatureError("signature entitlements", shape, verified)
    if re.search(r"^Sealed Resources=(?!none$)", display, re.M):
        raise SignatureError("unexpected resource seal", shape, verified)
    if shape != "linker-adhoc" or not re.search(
            r"^CodeDirectory .*flags=0x20002\(adhoc,linker-signed\).*hashes=\d+\+0\b", display, re.M):
        raise SignatureError("signature flags or special slots", shape, verified)
    if not verified:
        raise SignatureError("signature verification failed", shape, verified)
    return shape


def inspect_signature(root, path, *, hosted=False, log=None):
    developer = Path(load(root / "configuration.json")["developer"])
    def inspect(*args):
        return subprocess.run(["/usr/bin/sandbox-exec", "-f", str(root / "inspect.sb"), *args],
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=15,
                              env=dict(SAFE_ENV, HOME=str(root / "home"), CFFIXED_USER_HOME=str(root / "home"),
                                       TMPDIR=str(root / "tmp") + "/", DEVELOPER_DIR=str(developer)))
    display = inspect("/usr/bin/codesign", "--display", "--verbose=4", str(path))
    if log is not None:
        log.write(display.stdout)
    arch = None
    if hosted or display.returncode == 0:
        # lipo accepts the executable, not the bundle inspected by codesign.
        binary = path / "Contents/MacOS/AgentDeck" if path == root / APP_PRODUCT else path
        result = inspect(str(developer / "Toolchains/XcodeDefault.xctoolchain/usr/bin/lipo"), "-archs", str(binary))
        arch = result.stdout.strip()
        if result.returncode != 0 or arch != "arm64":
            raise SignatureError("unexpected Mach-O architecture", signature_shape(display.stdout, display.returncode), None)
    # The linker signs the executable with zero special slots and no bundle
    # resource seal. Product inventories independently cover all resources.
    verified = display.returncode == 0 and inspect("/usr/bin/codesign", "--verify", "--strict",
                                                    "--ignore-resources", str(path)).returncode == 0
    kind = hosted_signature(display.stdout, display.returncode, arch, verified)
    return dict(kind=kind, display=display.stdout, verified=verified)



LS_NODE = "RegisterWithLaunchServices"
POLICY_NODE = "RegisterExecutionPolicyException"
SKIP_POLICY = "DisableExecutionPolicyExceptionRegistration=YES"
POLICY_SKIPPED = ("Execution policy exception registration was skipped because the "
                  "DisableExecutionPolicyExceptionRegistration feature flag is set")


def hosted_nodes(root, evidence, phase, log, *, complete=True):
    # The original App, Widget and Shared framework are the only reviewed
    # products. In particular no test bundle receives a policy exception.
    app = root / APP_PRODUCT
    allowed = {LS_NODE: {app}, POLICY_NODE: {app, app.parent / WIDGET, app.parent / "AgentDeckShared.framework"}}
    counts = {}
    for node, paths in allowed.items():
        lines = [line.strip() for line in log.splitlines() if line.lstrip().startswith(node + " ")]
        observed = [Path(line.removeprefix(node + " ").split(" (in target ")[0]).resolve() for line in lines]
        counts[node] = len(observed)
        dump(evidence / (phase + "-nodes.json"), counts)
        if phase != "app-build":
            require(not observed, "unexpected registration or policy task during " + phase)
            continue
        if node == POLICY_NODE and any(path not in paths for path in observed):
            # The native build schedules these nodes even with the feature
            # flag set. A planned node alone never proves it was a no-op.
            tests = {app.parent / (name + ".xctest") for name in (SHARED, WIDGET_TESTS)}
            tests.add(app / "Contents/PlugIns" / (APP_TESTS + ".xctest"))
            require(set(observed) <= paths | tests and all(p.resolve() == p for p in tests),
                    "unexpected build node")
            skipped = re.findall(r"^note: " + re.escape(POLICY_SKIPPED) +
                                 r" \(in target '([^']+)' from project 'AgentDeck'\)$", log, re.M)
            require(SKIP_POLICY in read_argv(evidence, "app-build") and
                    Counter(skipped) == Counter(path.stem for path in observed), "unverified policy skip")
            paths = paths | tests
        require(len(set(observed)) == len(observed) and set(observed) <= paths, "unexpected build node")
        if complete or "Build description path: " in log:
            plan = registration_manifest(root, log, node, complete=complete)
            require(len(set(plan)) == len(plan) and set(plan) <= paths and set(observed) <= set(plan)
                    and (not complete or set(plan) == set(observed)), "unauthorized planned build node")
    return counts


def hosted_bundle(path, suffix):
    info_path = path / "Contents/Info.plist"
    binary = path / "Contents/MacOS" / path.stem
    for item in (path, info_path, binary):
        meta = item.lstat()
        require(canonical(item) == item and meta.st_uid == os.getuid()
                and (stat.S_ISDIR(meta.st_mode) if item == path else stat.S_ISREG(meta.st_mode)
                     and meta.st_nlink == 1), "unsafe product identity")
    info = plistlib.loads(info_path.read_bytes())
    require(info["CFBundleIdentifier"] == DEBUG_ID + suffix and info["AgentDeckAppGroupIdentifier"] == DEBUG_GROUP
            and info["CFBundleExecutable"] == path.stem and info["CFBundlePackageType"] == ("XPC!" if suffix else "APPL"),
            "unexpected bundled identity")
    return path.stat().st_dev, path.stat().st_ino


def hosted_unregister(root, evidence, fixture):
    # This is the former outer cleanup responsibility, even when AppTests
    # failed after the App was built. Never pass a directory tree to find.
    started = evidence / "app-build.started"
    if not started.exists():
        require(not (evidence / "app-build.exit").exists(), "missing native action marker")
        return
    app = root / APP_PRODUCT
    require(canonical(started) == started and started.read_text().strip() == str(app), "wrong action product")
    targets = [(app, ""), (app / "Contents/PlugIns" / WIDGET, ".widget"), (app.parent / WIDGET, ".widget")]
    if (evidence / "fixtures.exit").exists() and (evidence / "fixtures.exit").read_text().strip() == "0":
        targets.append((fixture / "AgentDeck.app", None))
    attempts = {}
    failures = []
    # Each item has its own proof. A partial or foreign product must not
    # suppress cleanup of a different, complete member of the same build.
    try:
        log = (evidence / "app-build.log").read_text(errors="replace")
        hosted_nodes(root, evidence, "app-build", log, complete=False)
    except (OSError, ValueError, KeyError):
        failures.append("nodes")
    for path, suffix in targets:
        if not path.exists() and not path.is_symlink():
            continue
        label = "fixture" if suffix is None else str(path.relative_to(root))
        try:
            if suffix is None:
                # This placeholder has no product plist. Its proof is the
                # exact fixture receipt and the original, private helper path.
                hosted_fixtures(fixture, evidence)
                require(canonical(path) == path and not (path / "Contents/Info.plist").exists(),
                        "foreign fixture bundle")
                device, inode = path.stat().st_dev, path.stat().st_ino
            else:
                device, inode = hosted_bundle(path, suffix)
                seal = evidence / "sealed-products.json"
                if seal.exists():
                    inventory = load(seal)
                    rel = str(path.relative_to(app.parent.parent))
                    require(device == inventory["dev"] and inode == inventory["entries"][rel][2],
                            "replaced sealed bundle")
            require(device == root.stat().st_dev, "foreign product device")
            attempts[label] = dict(device=device, inode=inode)
            # Same fixed tool and -u operation as unregister-macos-bundles.sh,
            # one verified physical bundle per invocation, no recursion.
            result = subprocess.run([str(LS_TOOL), "-u", str(path)], env=SAFE_ENV,
                                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=15)
            attempts[label]["exit"] = result.returncode
        except (OSError, ValueError, KeyError, plistlib.InvalidFileException, subprocess.SubprocessError):
            failures.append(label)
    dump(evidence / "cleanup-products.json", dict(checked=attempts, rejected=failures))
    require(not failures, "unverified native product or build node during cleanup")


def check_embed_script(phase, checks):
    with checks.checking(phase, "unexpected generated Embed script"):
        require(canonical(phase) == phase and phase.read_bytes() == ("#!/bin/sh\n" + EMBED_SCRIPT + "\n").encode(),
                "unexpected generated Embed script")


@product_check
def hosted_inventory(root, *, checks):
    app = root / APP_PRODUCT
    products = app.parent
    widget = app / "Contents/PlugIns" / WIDGET
    expected = {app, widget, products / WIDGET, products / (SHARED + ".xctest"), products / (WIDGET_TESTS + ".xctest")}
    hosts = {products / (APP_TESTS + ".xctest"), app / "Contents/PlugIns" / (APP_TESTS + ".xctest")}
    actual, wrappers = product_bundles(app, checks=checks)
    for path in (wrappers - hosts) ^ expected:
        checks.reject(path, "unexpected product bundle set")
    if not wrappers & hosts:
        checks.reject(products / (APP_TESTS + ".xctest"), "unexpected product bundle set")
    for bundle in (p for p in actual if p.suffix == ".xctest"):
        executable = bundle / "Contents/MacOS" / bundle.stem
        with checks.checking(bundle, "missing XCTest executable"):
            require(canonical(executable) == executable and executable.is_file(), "missing XCTest executable")
    for path, suffix in ((app, ""), (widget, ".widget"), (products / WIDGET, ".widget")):
        with checks.checking(path, "unexpected bundled identity"):
            hosted_bundle(path, suffix)
    for item in ("Contents/Resources/Assets.car", "Contents/Frameworks/AgentDeckShared.framework/Versions/A/AgentDeckShared"):
        if not (app / item).is_file():
            checks.reject(app / item, "incomplete App")
    phase = root / "build/DerivedData/Build/Intermediates.noindex/AgentDeck.build/Debug/AgentDeck.build/Script-A60000000000000000000005.sh"
    check_embed_script(phase, checks)
    inventory = private_inventory(products.parent, {str(p.relative_to(products.parent)) for p in actual}, checks=checks)
    inventory["vendor"] = sparkle_files(root, products.parent, inventory, hosted=True, checks=checks)
    # Both vendor checks walk subtrees of the same inventory. Merge once
    # across all copies so distinct bad links still count separately.
    copies = ProductChecks()
    inventory["vendor"] += sorted(str(path.relative_to(products.parent))
                                  for path in sparkle_symbols(root, hosted=True, checks=copies)
                                  + xctest_support(root, checks=copies))
    checks.counts |= copies.counts
    check_material(products.parent, inventory, checks)
    return inventory


@product_check
def hosted_signatures(root, inventory, *, checks):
    return inspect_products(root, inventory, checks, hosted=True)


PLAN_ISSUE_REASONS = {
    "native xctestrun count", "unsafe plan source", "invalid plan plist", "unsupported plan version",
    "native test configuration count", "disabled test configuration", "incomplete native test plan",
    "filtered or unsupported test target", "unexpected XCTest bundle", "unexpected App test host",
    "unexpected logic test host", "unexpected target dependency", "unresolved test dependency",
    "missing plan path", "non-canonical plan path", "test environment overrides isolation", "missing plan key",
}
PLAN_ISSUE_TARGETS = {"plan", *HOSTED_TARGETS}
PLAN_ISSUE_DETAILS = {
    "none", "OnlyTestIdentifiers", "SkipTestIdentifiers", "OnlyTesting", "SkipTesting",
    "UITargetAppBundleIdentifier", "IsUITestBundle", "UITargetAppPath", "CommandLineArguments",
    "IsSkipped", "IsEnabled", "TestBundlePath", "TestHostPath", "DependentProductPaths",
    "EnvironmentVariables", "TestingEnvironmentVariables", "TestConfigurations", "TestTargets",
    "BlueprintName", "FormatVersion", "outside-products", "unlisted-product",
    "sourcepackages-sparkle", "sourcepackages-other",
    "runner-key", "agentdeck-prefix", "test-runner-prefix", "homebrew-prefix",
    "app-hosted-flag", "non-xctest-host", "outside-developer", "non-file-host", "non-app-host",
    "wrong-bundle-path", "non-dir-bundle", "format-1", "format-2", "format-other",
}


class PlanError(ValueError):
    def __init__(self, reason, *, target="plan", detail="none", message=None):
        super().__init__(message or reason)
        self.reason = reason
        self.target = target
        self.detail = detail

    def summary(self):
        return dict(reason=self.reason, target=self.target, detail=self.detail)


def hosted_plans(root, developer, plan):
    projected = copy.deepcopy(plan)
    if not isinstance(projected, dict):
        raise PlanError("invalid plan plist")
    if "__xctestrun_metadata__" in projected:
        metadata = projected["__xctestrun_metadata__"]
        if not isinstance(metadata, dict) or "FormatVersion" not in metadata:
            raise PlanError("missing plan key", detail="FormatVersion")
        version = metadata["FormatVersion"]
        expected_version = 2 if "TestConfigurations" in projected else 1
        if version != expected_version:
            detail = "format-1" if version == 1 else ("format-2" if version == 2 else "format-other")
            raise PlanError("unsupported plan version", detail=detail)
    if "TestConfigurations" in projected:
        configs = projected["TestConfigurations"]
        if not isinstance(configs, list):
            raise PlanError("missing plan key", detail="TestConfigurations")
        if len(configs) != 1:
            raise PlanError("native test configuration count", detail="TestConfigurations",
                            message=f"native test configuration count={len(configs)} expected=1")
        config = configs[0]
        if not isinstance(config, dict):
            raise PlanError("missing plan key", detail="TestConfigurations")
        if not config.get("IsEnabled", True):
            raise PlanError("disabled test configuration", detail="IsEnabled")
        if "TestTargets" not in config or not isinstance(config["TestTargets"], list):
            raise PlanError("missing plan key", detail="TestTargets")
        targets = config["TestTargets"]
        config["TestTargets"] = [t for t in targets if isinstance(t, dict) and t.get("BlueprintName") == SHARED]
        plan_format = "format-2"
    else:
        non_meta = [(k, v) for k, v in projected.items() if not k.startswith("__")]
        if not all(isinstance(v, dict) for _, v in non_meta):
            raise PlanError("incomplete native test plan", detail="format-1")
        targets = [dict(v, BlueprintName=k) for k, v in non_meta]
        for key in (APP_TESTS, WIDGET_TESTS):
            if key in projected:
                del projected[key]
        plan_format = "format-1"
    if (len(targets) != 3 or not all(isinstance(t, dict) and isinstance(t.get("BlueprintName"), str) for t in targets)
            or {t["BlueprintName"] for t in targets} != set(HOSTED_TARGETS)):
        raise PlanError("incomplete native test plan", detail=plan_format)
    app = root / APP_PRODUCT
    products = app.parent
    sparkle_pkg = root / "build/DerivedData" / OFFLINE_PACKAGE
    allowed_dependencies = {
        app,
        products / "AgentDeckShared.framework",
        products / WIDGET,
        app / "Contents/PlugIns" / WIDGET,
        products / "Sparkle.framework",
        *(products / (item + ".xctest") for item in HOSTED_TARGETS),
        app / "Contents/PlugIns" / (APP_TESTS + ".xctest"),
    }
    shared_dependencies = {
        products / (SHARED + ".xctest"),
        products / "AgentDeckShared.framework",
    }

    def resolve(raw, *, target_name, field):
        if not isinstance(raw, str):
            raise PlanError("unresolved test dependency", target=target_name, detail=field)
        value = raw.replace("__TESTROOT__", str(products.parent))
        if field == "TestHostPath":
            value = value.replace("__PLATFORMS__", str(developer / "Platforms"))
        elif target_name == APP_TESTS:
            value = value.replace("__TESTHOST__", str(app))
        expanded = Path(value)
        if not expanded.is_absolute() or re.search(r"__[A-Z0-9_]+__", value):
            raise PlanError("unresolved test dependency", target=target_name, detail=field)
        if ".." in expanded.parts:
            raise PlanError("non-canonical plan path", target=target_name, detail=field)
        try:
            resolved = canonical(expanded)
        except OSError as error:
            raise PlanError("missing plan path", target=target_name, detail=field) from error
        if str(expanded) != str(resolved):
            raise PlanError("non-canonical plan path", target=target_name, detail=field)
        return resolved

    home = root / "home"
    runner = dict(HOME=str(home), CFFIXED_USER_HOME=str(home), TMPDIR=str(root / "tmp") + "/",
                  AGENTDECK_TEST_HOME=str(home), AGENTDECK_RESIDENT_XCTEST_ROOT=str(root),
                  AGENTDECK_RESIDENT_XCTEST_ROOT_ID=root_identity(root),
                  AGENTDECK_RESIDENT_EMBEDDED_SHA256=sha(root / INNER_HELPER))
    banned_keys = ("OnlyTestIdentifiers", "SkipTestIdentifiers", "OnlyTesting", "SkipTesting",
                   "UITargetAppBundleIdentifier", "IsUITestBundle", "UITargetAppPath",
                   "CommandLineArguments", "IsSkipped")
    for target in targets:
        name = target["BlueprintName"]
        for key in banned_keys:
            if target.get(key):
                raise PlanError("filtered or unsupported test target", target=name, detail=key)
        if not target.get("IsEnabled", True):
            raise PlanError("filtered or unsupported test target", target=name, detail="IsEnabled")
        if "TestBundlePath" not in target:
            raise PlanError("missing plan key", target=name, detail="TestBundlePath")
        bundle = resolve(target["TestBundlePath"], target_name=name, field="TestBundlePath")
        expected = {products / (name + ".xctest")}
        if name == APP_TESTS:
            expected.add(app / "Contents/PlugIns" / (name + ".xctest"))
        if bundle not in expected:
            raise PlanError("unexpected XCTest bundle", target=name, detail="wrong-bundle-path")
        if not bundle.is_dir():
            raise PlanError("unexpected XCTest bundle", target=name, detail="non-dir-bundle")
        if "TestHostPath" not in target:
            raise PlanError("missing plan key", target=name, detail="TestHostPath")
        host = resolve(target["TestHostPath"], target_name=name, field="TestHostPath")
        if name == APP_TESTS:
            if host not in (app, app / "Contents/MacOS/AgentDeck"):
                raise PlanError("unexpected App test host", target=name, detail="non-app-host")
        else:
            if target.get("IsAppHostedTestBundle"):
                raise PlanError("unexpected logic test host", target=name, detail="app-hosted-flag")
            if host.name != "xctest":
                raise PlanError("unexpected logic test host", target=name, detail="non-xctest-host")
            if not host.is_relative_to(developer):
                raise PlanError("unexpected logic test host", target=name, detail="outside-developer")
            if not host.is_file():
                raise PlanError("unexpected logic test host", target=name, detail="non-file-host")
        # Xcode populates DependentProductPaths from the combined scheme's
        # buildables for every test target, including AgentDeckSharedTests.
        # Require every entry to resolve directly (no aliases or traversal) to
        # the exact verified scheme products, then write verified canonical
        # paths for SharedTests' own closure into the projected resident plan.
        shared_canonical_deps = []
        for raw in target.get("DependentProductPaths", []):
            dependency = resolve(raw, target_name=name, field="DependentProductPaths")
            if not dependency.is_relative_to(products):
                if dependency == sparkle_pkg or dependency.is_relative_to(sparkle_pkg):
                    detail = "sourcepackages-sparkle"
                elif "SourcePackages" in dependency.parts:
                    detail = "sourcepackages-other"
                else:
                    detail = "outside-products"
                raise PlanError("unexpected target dependency", target=name, detail=detail)
            if dependency not in allowed_dependencies:
                raise PlanError("unexpected target dependency", target=name, detail="unlisted-product")
            if name == SHARED and dependency in shared_dependencies:
                dep_path = str(dependency)
                if dep_path not in shared_canonical_deps:
                    shared_canonical_deps.append(dep_path)
        for key in ("EnvironmentVariables", "TestingEnvironmentVariables"):
            env = target.get(key, {})
            if not isinstance(env, dict):
                raise PlanError("missing plan key", target=name, detail=key)
            for env_key in env:
                if env_key in runner:
                    raise PlanError("test environment overrides isolation", target=name, detail="runner-key")
                if env_key.startswith("AGENTDECK_"):
                    raise PlanError("test environment overrides isolation", target=name, detail="agentdeck-prefix")
                if env_key.startswith("TEST_RUNNER_"):
                    raise PlanError("test environment overrides isolation", target=name, detail="test-runner-prefix")
                if env_key.startswith("HOMEBREW_AGENTDECK_"):
                    raise PlanError("test environment overrides isolation", target=name, detail="homebrew-prefix")
        if name == SHARED:
            selected = target if "TestConfigurations" in projected else projected[SHARED]
            selected["TestBundlePath"] = str(bundle)
            selected["TestHostPath"] = str(host)
            selected.setdefault("EnvironmentVariables", {}).update(runner)
            if "DependentProductPaths" in selected:
                selected["DependentProductPaths"] = shared_canonical_deps
    return projected, runner


def hosted_check(root, evidence, phase):
    checks = ProductChecks()
    embedded = root / INNER_HELPER
    with checks.checking(embedded, "embedded Helper mismatch"):
        record_helper_pair(root, evidence, phase)
    hosted_inputs(root, evidence)
    with checks.checking(root / FIXED_HELPER, "fixed Helper drifted"):
        current_helper(root, evidence)
    with checks.checking(embedded, "invalid embedded Helper"):
        info = embedded.lstat()
        require(info.st_uid == os.getuid() and info.st_nlink == 1 and stat.S_IMODE(info.st_mode) == 0o755
                and os.access(embedded, os.X_OK), "invalid embedded Helper")
    inventory = hosted_inventory(root, checks=checks)
    compare_inventory((root / APP_PRODUCT).parent.parent, load(evidence / "sealed-products.json"), inventory, checks)
    peer = root / "resident-pipe-peer"
    with checks.checking(peer, "sealed product drift"):
        require(canonical(peer) == peer and sha(peer) == load(evidence / "peer.json"), "sealed product drift")
    if checks.counts:
        error = ProductError(checks.counts)
        dump(evidence / "product-issues.json", error.summary)
        raise error


def hosted_result(repo, phase, path):
    if phase in HOSTED_SUITES:
        return results(repo, HOSTED_SUITES[phase], path)
    cases = {}
    def visit(node, parents):
        name = node.get("name", "")
        if node.get("nodeType") == "Test Case":
            target, = [p for p in parents if p in HOSTED_TARGETS]
            key = (target, parents[-1], name.removesuffix("()"))
            require(key not in cases and not any(s.split("/")[1] in parents for s in SUITE_SOURCES), "duplicate XCTest")
            cases[key] = node.get("result")
        for child in node.get("children", []):
            visit(child, parents + [name])
    for node in load(path)["testNodes"]:
        visit(node, [])
    if phase == "ordinary":
        require(all(v in ("Passed", "Skipped") for v in cases.values()) and
                {k[0] for k, v in cases.items() if v == "Passed"} == set(HOSTED_TARGETS),
                "missing or failed ordinary test group")
    else:
        require(cases == {(APP_TESTS, "SettingsRestartAcceptanceTests", "testRestartPhase" + phase[-1]): "Passed"},
                "missing or skipped restart")
    return dict(passed=list(cases.values()).count("Passed"), skipped=list(cases.values()).count("Skipped"))


class DiagnosticGap(Exception):
    # A fixed name for why there is no result. An empty result is a fact instead.
    pass


@contextmanager
def diagnostic_step(gap):
    try:
        yield
    except DiagnosticGap:
        raise
    except Exception:
        raise DiagnosticGap(gap) from None


class StageProcesses(threading.Thread):
    # Record what this process starts from now on, with all descendants, while one
    # stage runs. It only observes: the kernel announces each fork, exec and exit,
    # and the timeout covers a parent that forked before it was watched.
    # A number may be reused, so a process is its number and its birth. Whatever
    # was read before a check of both belongs to that process: a span is
    # [number, birth, last time known alive, threads]. Thread numbers are unique.
    def __init__(self):
        super().__init__(daemon=True)
        self.library = ctypes.CDLL("/usr/lib/libproc.dylib")
        self.gap, self.done, self.alive, self.spans = None, threading.Event(), [], []
        self.own = [os.getpid(), self.identity(os.getpid())[1]]
        self.known = {(pid, info[1]) for pid in self.children(self.own[0]) if (info := self.identity(pid))}
        self.forks = select.kqueue()
        self.watch(self.own[0])

    def watch(self, pid):
        with suppress(ProcessLookupError):
            self.forks.control([select.kevent(pid, select.KQ_FILTER_PROC, select.KQ_EV_ADD | select.KQ_EV_CLEAR,
                                              select.KQ_NOTE_FORK | select.KQ_NOTE_EXEC | select.KQ_NOTE_EXIT)], 0)

    def children(self, pid):
        pids = (ctypes.c_int * 1024)()
        count = self.library.proc_listchildpids(pid, pids, ctypes.sizeof(pids))
        require(0 <= count < len(pids), "unreadable process list")
        return pids[:count]

    def identity(self, pid):
        # PROC_PIDTBSDINFO, including a child that nobody has reaped yet: the
        # parent and the birth, read at one moment.
        info = ctypes.create_string_buffer(136)
        if self.library.proc_pidinfo(pid, 3, ctypes.c_uint64(1), info, len(info)) != len(info):
            return None
        seconds, micros = struct.unpack_from("QQ", info.raw, 120)
        return struct.unpack_from("I", info.raw, 16)[0], seconds + micros / 1e6

    def threads(self, pid):
        # PROC_PIDLISTTHREADIDS, the numbers that the kernel log carries too.
        ids = (ctypes.c_uint64 * 1024)()
        return ids[:max(0, self.library.proc_pidinfo(pid, 28, ctypes.c_uint64(0), ids, ctypes.sizeof(ids))) // 8]

    def confirm(self, span):
        threads, moment = self.threads(span[0]), time.time()
        info = self.identity(span[0])
        if not info or info[1] != span[1]:
            return False
        span[2] = moment
        span[3].update(threads)
        return True

    def sample(self):
        self.alive = [span for span in self.alive if self.confirm(span)]
        parents = [self.own, *self.alive]
        for parent in parents:
            for pid in self.children(parent[0]):
                info = self.identity(pid)
                if not info or info[0] != parent[0] or (pid, info[1]) in self.known:
                    continue
                current = self.identity(parent[0])
                if not current or current[1] != parent[1]:
                    # The number of the parent already means another process.
                    break
                span = [pid, info[1], info[1], set()]
                self.known.add((pid, info[1]))
                self.spans.append(span)
                self.watch(pid)
                if self.confirm(span):
                    self.alive.append(span)
                    parents.append(span)

    def run(self):
        try:
            while not self.done.is_set():
                self.forks.control(None, 64, .02)
                self.sample()
            self.sample()
        except Exception:
            self.gap = "observer-stopped"


@contextmanager
def stage_processes(record):
    # Diagnostics only: whatever fails here must not change the stage.
    try:
        observer = StageProcesses()
        observer.start()
    except Exception:
        observer = None
        record["gap"] = "observer-start"
    try:
        yield
    finally:
        if observer:
            observer.done.set()
            observer.join(5)
            if observer.is_alive():
                record["gap"] = "observer-late"
            else:
                # The stage itself is a process, so none at all is a failure too.
                record["gap"] = observer.gap or (None if observer.spans else "observer-empty")
                record["spans"] = [[*span[:3], sorted(span[3])] for span in observer.spans]


def hosted_stage(evidence, name, argv, env, output=None):
    dump(evidence / (name + ".argv.json"), argv)
    phase, record, started = name.removesuffix("-parse"), dict(gap=None, spans=[]), time.time()
    test = phase in PHASES
    with (evidence / (name + ".log")).open("xb") as log, stage_processes(record) if test else nullcontext():
        result = subprocess.run(argv, env=env, close_fds=True, stdout=output or log, stderr=log)
        ended = time.time()
    code = result.returncode if result.returncode >= 0 else 128 - result.returncode
    (evidence / (name + ".exit")).write_text(str(code) + "\n")
    if result.returncode < 0:
        # The encoded exit alone cannot tell a signal from an ordinary exit.
        (evidence / (name + ".signal")).write_text(str(-result.returncode) + "\n")
    if code:
        if test:
            # Nothing here may replace the real exit, not even a full disk.
            with suppress(Exception):
                dump(evidence / (name + "-processes.json"), record)
            with suppress(Exception):
                # Without a sandbox of ours, refusals would only be those of others.
                dump(evidence / (name + "-denials.json"), sandbox_denials(evidence, name, started, ended, record)
                     if phase in HOSTED_SUITES else dict(unavailable="not-sandboxed"))
        raise SystemExit(code)


def hosted_env(root, developer):
    return dict(SAFE_ENV, HOME=str(root / "home"), CFFIXED_USER_HOME=str(root / "home"),
                TMPDIR=str(root / "tmp") + "/", DEVELOPER_DIR=str(developer))


def project_hosted_plan(root, developer):
    products = (root / APP_PRODUCT).parent.parent
    originals = list(products.glob("*.xctestrun"))
    if len(originals) != 1:
        raise PlanError("native xctestrun count",
                        message=f"native xctestrun count={len(originals)} expected=1")
    original = originals[0]
    try:
        is_canonical = canonical(original) == original
    except OSError as error:
        raise PlanError("unsafe plan source") from error
    if not is_canonical:
        raise PlanError("unsafe plan source")
    try:
        loaded = plistlib.loads(original.read_bytes())
    except (OSError, plistlib.InvalidFileException, ValueError) as error:
        raise PlanError("invalid plan plist") from error
    plan, runner = hosted_plans(root, developer, loaded)
    projected = products / "Resident.checked.xctestrun"
    with projected.open("xb") as stream:
        plistlib.dump(plan, stream)
    return dict(original=str(original), projected=str(projected), runner=runner,
                original_sha=sha(original), projected_sha=sha(projected))


def seal_products(root, evidence, developer):
    checks = ProductChecks()
    with checks.checking(root, "invalid native test plan"):
        try:
            plans = project_hosted_plan(root, developer)
        except PlanError as error:
            dump(evidence / "plan-issue.json", error.summary())
            if re.fullmatch(r"native (xctestrun|test configuration) count=\d{1,6} expected=1", str(error)):
                print("resident XCTest guard:", error, file=sys.stderr)
            raise
        except ValueError as error:
            if re.fullmatch(r"native (xctestrun|test configuration) count=\d{1,6} expected=1", str(error)):
                print("resident XCTest guard:", error, file=sys.stderr)
            raise
    inventory = hosted_inventory(root, checks=checks)
    signatures = hosted_signatures(root, inventory, checks=checks)
    check_seal_contents((root / APP_PRODUCT).parent.parent, inventory, checks)
    checks.finish()
    dump(evidence / "signatures.json", signatures)
    dump(evidence / "sealed-products.json", inventory)
    dump(evidence / "plans.json", plans)


def hosted_seal(root, evidence):
    cfg = hosted_commands(root, evidence)
    developer = Path(cfg["developer"])
    checks = ProductChecks()
    with checks.checking(root / FIXED_HELPER, "fixed Helper drifted"):
        current_helper(root, evidence)
    with checks.checking(root / INNER_HELPER, "embedded Helper mismatch"):
        record_helper_pair(root, evidence, "sealed")
    if checks.counts:
        # Do not build a peer or inspect an untrusted fixed Helper. Still
        # diagnose independent products of the already completed build.
        inventory = hosted_inventory(root, checks=checks)
        inspect_products(root, inventory, checks, hosted=True, skip=(root / FIXED_HELPER, root / "resident-pipe-peer"))
        checks.finish()
    hosted_stage(evidence, "peer-build", ["/usr/bin/sandbox-exec", "-f", str(root / "build.sb"),
        str(developer / "Toolchains/XcodeDefault.xctoolchain/usr/bin/swiftc"), "-sdk",
        str(developer / "Platforms/MacOSX.platform/Developer/SDKs/MacOSX.sdk"), "-swift-version", "6",
        "-module-cache-path", str(root / "cache/swift"),
        str(root / "source" / MAC / "AgentDeckTests/Fixtures/ResidentPipePeer.swift"),
        "-o", str(root / "resident-pipe-peer")], hosted_env(root, developer))
    dump(evidence / "peer.json", sha(root / "resident-pipe-peer"))
    seal_products(root, evidence, developer)


def hosted_run(root, evidence, fixture, phase):
    binding = load(evidence / "binding.json")
    require(root_identity(fixture) == binding["fixture"], "wrong fixture root")
    hosted_check(root, evidence, phase + "-before")
    developer = Path(load(root / "configuration.json")["developer"])
    env = hosted_env(root, developer)
    plan = load(evidence / "plans.json")
    key = "projected" if phase in HOSTED_SUITES else "original"
    require(sha(Path(plan[key])) == plan[key + "_sha"], "changed test plan")
    args = []
    if phase in HOSTED_SUITES:
        inheritance_check(root, evidence, after=phase == "routing")
        profile = root / ("test-run.sb" if phase == "resident" else "routing-run.sb")
        prefix = ["/usr/bin/sandbox-exec", "-f", str(profile)]
        values = plan["runner"]
        args = ["-only-testing:" + HOSTED_SUITES[phase], "-test-timeouts-enabled", "YES",
                "-maximum-test-execution-time-allowance", "60"]
    else:
        # Xcode opens the host App of these tests through LaunchServices, which
        # drops the arguments and the environment of whatever a sandboxed process
        # opens. So they run as in the plain route of test-macos-app.sh, without a
        # sandbox of ours. They keep the isolated home, and hosted_check compares
        # the sealed products and the source again after every phase.
        prefix = []
        home = fixture / ("home" if phase == "ordinary" else "restart")
        values = dict(HOME=str(home), CFFIXED_USER_HOME=str(home), TMPDIR=str(fixture / "tmp") + "/",
                      AGENTDECK_TEST_HOME=str(home))
        if phase == "ordinary":
            args = ["-skip-testing:" + suite for suite in HOSTED_SUITES.values()]
            values.update(AGENTDECK_NATIVE_FIXTURE_ROOT=str(fixture), AGENTDECK_TEST_REQUIRE_QUOTA_PEERS="1",
                          AGENTDECK_TEST_QUOTA_GUARD_PEER=str(fixture / "quota-guard-peer"),
                          AGENTDECK_TEST_QUOTA_COMMAND_PEER=str(fixture / "quota-command-peer"))
        else:
            args = ["-only-testing:" + APP_TESTS + "/SettingsRestartAcceptanceTests/testRestartPhase" + phase[-1]]
            values.update(AGENTDECK_SETTINGS_RESTART_PHASE=phase[-1])
    env.update(values)
    # Only xcodebuild itself gets the isolated HOME of the plain tests, as in the
    # plain route of test-macos-app.sh. The App is isolated by AGENTDECK_TEST_HOME,
    # and one of its tests proves that the HOME of its account is refused as such.
    env.update({"TEST_RUNNER_" + name: value for name, value in values.items()
                if phase in HOSTED_SUITES or name not in ("HOME", "CFFIXED_USER_HOME")})
    bundle = root / (phase + ".xcresult")
    require(not bundle.exists(), "stale result bundle")
    command = prefix + [str(developer / "usr/bin/xcodebuild"), "-jobs", "4", "-xctestrun", plan[key],
        "-destination", "platform=macOS,arch=arm64", "-parallel-testing-enabled", "NO",
        "-resultBundlePath", str(bundle), *args, "test-without-building"]
    failure = None
    try:
        hosted_stage(evidence, phase, command, env)
    except SystemExit as error:
        failure = error
    try:
        hosted_check(root, evidence, phase + "-after")
        log = (evidence / (phase + ".log")).read_text(errors="replace")
        hosted_nodes(root, evidence, phase, log)
        require(not re.search(r"^(?:Copy |Ld |PhaseScriptExecution |CodeSign |"
                              r"ProcessInfoPlistFile |LinkAssetCatalog|ComputeTargetDependencyGraph)", log, re.M),
                "unexpected product work during test")
        path = evidence / (phase + "-results.json")
        if phase in HOSTED_SUITES:
            # The first reader of a result bundle imports it into a database in the
            # temporary folder, and asks the system for that folder, not TMPDIR.
            # Without a bootstrap there is no answer, so TMPDIR in the root serves.
            env = dict(env, XPC_NULL_BOOTSTRAP="1")
        with path.open("xb") as output:
            hosted_stage(evidence, phase + "-parse", prefix + [str(developer / "usr/bin/xcresulttool"),
                         "get", "test-results", "tests", "--path", str(bundle)], env, output)
        counts = hosted_result(root / "source", phase, path)
        if phase == "resident" and not failure:
            inheritance_check(root, evidence, after=True)
        if not failure:
            dump(evidence / (phase + "-passed.json"), dict(**counts, result_sha=sha(path)))
    finally:
        if failure:
            raise failure


def hosted_fixtures(fixture, evidence):
    helper = fixture / "AgentDeck.app/Contents/Helpers/agentdeck"
    for path in (helper, fixture / "native-driver", fixture / "quota-guard-peer", fixture / "quota-command-peer"):
        require(canonical(path) == path and path.is_file() and os.access(path, os.X_OK), "missing native fixture")
    log = (evidence / "fixture-go.log").read_text()
    require(log.count("NATIVE_RECEIPT ") == 1 and
            f" {helper} {fixture}/account/Library/Application Support/AgentDeck/ownership.lock" in log and
            "--- PASS: TestNativeOwnershipFixture " in log, "fixture registration did not run")


def hosted_groups(root, evidence, fixture, resident):
    if resident:
        try:
            hosted_seal(root, evidence)
        except Exception as error:
            if isinstance(error, ProductError):
                dump(evidence / "product-issues.json", error.summary)
            # Keep the full product shape even on a failed seal.
            try:
                product_classes(root)
            except (OSError, ValueError, KeyError, RuntimeError):
                print("product inventory unavailable", file=sys.stderr)
            raise
        for phase in HOSTED_SUITES:
            hosted_run(root, evidence, fixture, phase)
    else:
        for phase, suite in HOSTED_SUITES.items():
            proof = load(evidence / (phase + "-passed.json"))
            require(proof["passed"] == len(test_names(root / "source", suite)) and proof["skipped"] == 0
                    and proof["result_sha"] == sha(evidence / (phase + "-results.json")), "resident gate missing")
        inheritance_check(root, evidence, after=True)
        hosted_fixtures(fixture, evidence)
        for phase in PHASES[len(HOSTED_SUITES):]:
            hosted_run(root, evidence, fixture, phase)
        hosted_check(root, evidence, "final")


def product_classes(root):
    app = root / APP_PRODUCT
    products = app.parent.parent
    if not products.is_dir() or canonical(products) != products:
        return
    origins = {}
    source = root / "build/DerivedData" / OFFLINE_PACKAGE / SPARKLE_SLICE
    for target in (app / SPARKLE, app.parent / "Sparkle.framework"):
        for name in SPARKLE_MACHO:
            origins[target / name] = source / name
        for parent in [Path("Versions/B"), *(item / "Contents" for item in SPARKLE_BUNDLES)]:
            signature = parent / "_CodeSignature/CodeResources"
            origins[target / signature] = source / signature
    for name in SPARKLE_DSYMS:
        path = Path(name + ".dSYM") / "Contents/Resources/DWARF" / Path(name).stem
        origins[app.parent / path] = source.parent / "dSYMs" / path
    platform = Path(load(root / "configuration.json")["developer"]) / "Platforms/MacOSX.platform/Developer"
    frameworks = app / "Contents/Frameworks"
    for name, directory in XCTEST_FRAMEWORKS.items():
        path = Path(name + ".framework/Versions/A") / name
        origins[frameworks / path] = platform / "Library" / directory / path
        signature = path.parent / "_CodeSignature/CodeResources"
        origins[frameworks / signature] = platform / "Library" / directory / signature
    for name in XCTEST_LIBS:
        origins[frameworks / name] = platform / "usr/lib" / name
    native = native_binaries(app, hosted=True)
    counts = Counter()
    for directory, _, files in os.walk(products, followlinks=False):
        for name in files:
            path = Path(directory) / name
            owner = product_owner(path)
            status = "native" if path in native else "unlisted"
            try:
                info = path.lstat()
                if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
                    continue
                shape = macho_shape(path)
                if not shape:
                    if name == "CodeResources":
                        shape = ("signature", "none")
                    elif path in origins or path in native:
                        shape = ("invalid", "none")
                    elif path.suffix in {".signature", ".bcsymbolmap", ".xctestrun", ".swiftmodule",
                                         ".swiftsourceinfo", ".swiftdoc", ".car", ".tbd"}:
                        shape = ("metadata", "none")
                    else:
                        continue
                if path in origins:
                    status = "mismatch"
                    original = origins[path]
                    if canonical(original) == original and original.is_file():
                        if (matches_package_file(original, path) if original.is_relative_to(source)
                                else sha(original) == sha(path)):
                            status = "match"
            except (OSError, ValueError, RuntimeError):
                shape = ("invalid", "unknown")
            counts[(*shape, owner, status)] += 1
    for fields, count in sorted(counts.items()):
        print("product-class", *fields, count, file=sys.stderr)


def sparkle_structure(root):
    # Call before the private root disappears, even on partial builds. Never
    # walk a redirected framework or publish a path supplied by a product.
    app = root / APP_PRODUCT
    source = root / "build/DerivedData" / OFFLINE_PACKAGE / SPARKLE_SLICE
    for label, framework in (("input", source), ("staged", app.parent / "Sparkle.framework"),
                             ("embedded", app / SPARKLE)):
        try:
            if not framework.is_dir() or canonical(framework) != framework:
                print("sparkle-structure", label, "physical=0", file=sys.stderr)
                continue
            paths = {str(p.relative_to(framework)): p for p in framework.rglob("*")}
            links = {name: os.readlink(p) for name, p in paths.items() if p.is_symlink()}
            physical = paths.keys() - links.keys()
            counts = dict(physical=1, entries=len(paths), links=len(links),
                          alias=int(links.get("Updater.app") == SPARKLE_LINKS["Updater.app"]),
                          current=int(links.get("Versions/Current") == "B"),
                          wrong_links=sum(SPARKLE_LINKS.get(k) != v for k, v in links.items()),
                          headers=sum(k in links for k in ("Headers", "PrivateHeaders", "Modules")),
                          bundles=sum(name.lower().endswith((".app", ".xpc", ".framework")) for name in physical),
                          binaries=len(SPARKLE_MACHO & physical),
                          signatures=sum(k.endswith("/_CodeSignature/CodeResources") for k in physical))
            print("sparkle-structure", label, *(f"{key}={value}" for key, value in counts.items()), file=sys.stderr)
        except (OSError, RuntimeError):
            continue


def hosted_clean(root, evidence, fixture):
    if not (evidence / "binding.json").is_file():
        return
    hosted_binding(root, evidence)
    binding = load(evidence / "binding.json")
    require(root_identity(root) == binding["root"] and root_identity(fixture) == binding["fixture"],
            "unsafe cleanup roots")
    if not (evidence / "nested-locks.json").exists():
        require(not (evidence / "nested.exit").exists(), "nested locks missing after invocation")
        return
    verify_locks(root, evidence)
    sparkle_structure(root)
    try:
        hosted_unregister(root, evidence, fixture)
    finally:
        hosted_leaks(root, evidence, fixture)


def hosted_leaks(root, evidence, fixture):
    expected = {root / INNER_HELPER, root / "resident-pipe-peer", fixture / "native-driver",
                fixture / "AgentDeck.app/Contents/Helpers/agentdeck", fixture / "quota-guard-peer",
                fixture / "quota-command-peer"}
    # Do not signal by name or by a stale PID. A live child fails the job.
    import ctypes
    import time
    proc = ctypes.CDLL("/usr/lib/libproc.dylib")
    for _ in range(50):
        live = []
        for pid in subprocess.check_output(["/bin/ps", "-U", str(os.getuid()), "-o", "pid="],
                                           env=SAFE_ENV).split():
            path = ctypes.create_string_buffer(4096)
            if proc.proc_pidpath(int(pid), path, len(path)) > 0:
                if Path(os.fsdecode(path.value)).resolve() in expected:
                    live.append(int(pid))
        if not live:
            break
        time.sleep(.1)
    dump(evidence / "leaks.json", live)
    require(not live, "live private processes after XCTest")


ISSUE_BUNDLES = {*PRODUCT_OWNERS.values(), "helper", "peer", "products"}
ISSUE_SIGNATURES = {"none", "unsigned", "unknown", "identity", "linker-adhoc", "adhoc", "other"}
ISSUE_VERIFICATIONS = {"unchecked", "passed", "failed"}
ISSUE_REASONS = {
    "unreadable directory", "unexpected executable bundle", "unreadable product entry",
    "unsafe App link", "external hard link", "unexpected App object", "sealed inventory metadata changed",
    "sealed product drift", "invalid embedded Helper", "fixed Helper drifted",
    "product changed during seal", "unexpected Sparkle source links or inventory", "missing physical Sparkle framework",
    "incomplete Sparkle framework or unexpected content", "unexpected Sparkle entry type", "unexpected Sparkle link",
    "Sparkle artifact mismatch: binary", "Sparkle artifact mismatch: resource", "Sparkle artifact mismatch: signature",
    "unexpected vendor contents", "vendor artifact mismatch", "unexpected Sparkle symbols declaration",
    "incomplete Sparkle symbols", "unexpected vendor directory", "unexpected Sparkle symbol type",
    "unexpected XCTest support framework", "unexpected XCTest support library", "unsafe product path",
    "unexpected staged Sparkle link", "unexpected staged Mach-O", "product signature material",
    "unexpected product Mach-O", "missing embedded Mach-O", "signature inspection error",
    "unexpected arm64 Go signature", "incorrect App identity or group", "embedded Helper mismatch",
    "incomplete App", "signature display failed", "unexpected Mach-O architecture", "signature identity",
    "signature entitlements", "unexpected resource seal", "signature flags or special slots",
    "signature verification failed", "unexpected generated Embed script", "unexpected product bundle set",
    "missing XCTest executable", "unexpected bundled identity", "invalid native test plan",
}
# One row per Counter key. No valid combination can displace another.
ISSUE_LIMIT = len(ISSUE_BUNDLES) * len(ISSUE_REASONS) * len(ISSUE_SIGNATURES) * len(ISSUE_VERIFICATIONS)


def public_product_issues(path):
    # Filter the complete private report before applying the public bound.
    data = load(path)
    rows = []
    for row in data["issues"]:
        if (isinstance(row, dict) and all(isinstance(row.get(key), str)
                                         for key in ("bundle", "reason", "signature", "verification"))
                and row["bundle"] in ISSUE_BUNDLES and row["reason"] in ISSUE_REASONS
                and row["signature"] in ISSUE_SIGNATURES and row["verification"] in ISSUE_VERIFICATIONS
                and type(row.get("count")) is int and row["count"] > 0):
            rows.append({key: row[key] for key in ("bundle", "reason", "signature", "verification", "count")})
    total = data["total"] if type(data["total"]) is int else 0
    redacted = max(0, total - sum(row["count"] for row in rows))
    return dict(issues=rows[:ISSUE_LIMIT], total=total,
                omitted=redacted + sum(row["count"] for row in rows[ISSUE_LIMIT:]))


DRIFT_KEYS = {"source", "go_root", "module", "vendor", "xcode", "profiles", "go_tags", "cwd"}
DRIFT_AREAS = {"xcodeproj-userdata", "xcodeproj-workspace-userdata", "xcodeproj-workspace-shared",
               "xcodeproj-workspace-data", "xcodeproj-package-resolved", "xcodeproj-other",
               "macos-other", "repo-other"}
DRIFT_CHANGES = {"added", "removed", "changed"}


def public_input_drift(path):
    data = load(path)
    keys = [key for key in data.get("keys", ()) if isinstance(key, str) and key in DRIFT_KEYS]
    rows = []
    for row in data.get("source_changes", ()):
        if (isinstance(row, dict) and row.get("area") in DRIFT_AREAS
                and row.get("change") in DRIFT_CHANGES
                and type(row.get("count")) is int and row["count"] > 0):
            rows.append(dict(area=row["area"], change=row["change"], count=row["count"]))
    return dict(keys=keys, source_changes=rows)


def public_plan_issue(path):
    data = load(path)
    if not isinstance(data, dict):
        return dict(reason="invalid", target="plan", detail="none")
    reason = data.get("reason") if data.get("reason") in PLAN_ISSUE_REASONS else "invalid"
    target = data.get("target") if data.get("target") in PLAN_ISSUE_TARGETS else "plan"
    detail = data.get("detail") if data.get("detail") in PLAN_ISSUE_DETAILS else "none"
    return dict(reason=reason, target=target, detail=detail)


def public_phase_results(path, target=None):
    counts = dict(passed=0, failed=0, skipped=0, other=0)
    try:
        data = load(path)
    except (OSError, json.JSONDecodeError, UnicodeError):
        return None
    if not isinstance(data, dict) or not isinstance(data.get("testNodes"), list):
        return None

    def visit(node, inside):
        if not isinstance(node, dict):
            return
        inside = inside or node.get("name") == target
        if inside and node.get("nodeType") == "Test Case":
            outcome = node.get("result")
            if outcome == "Passed":
                counts["passed"] += 1
            elif outcome == "Failed":
                counts["failed"] += 1
            elif outcome == "Skipped":
                counts["skipped"] += 1
            else:
                counts["other"] += 1
        for child in node.get("children", ()):
            visit(child, inside)

    for item in data["testNodes"]:
        visit(item, target is None)
    return counts


# Phase logs carry free text from Xcode, XCTest, Foundation and test processes.
# Nothing copied from them is safe to publish, whatever redaction runs first.
# The tables below are the complete public vocabulary: a structured position
# selects a constant and the text is dropped. Extend the tables to learn more;
# never echo a match, and never read a meaning out of prose.
# Sandbox reports name an exact SBPL operation; keep the ones Darwin defines.
PHASE_SBPL = frozenset((
    "file-read-data", "file-read-metadata", "file-read-xattr", "file-write-create", "file-write-data",
    "file-write-unlink", "file-write-mode", "file-write-owner", "file-write-flags", "file-write-times",
    "file-write-xattr", "file-write-acl", "file-write-setugid", "file-ioctl", "file-issue-extension",
    "file-map-executable", "file-link", "file-clone", "mach-lookup", "mach-register", "mach-priv-task-port",
    "mach-task-name", "network-bind", "network-inbound", "network-outbound", "system-socket", "process-exec",
    "process-exec-interpreter", "process-fork", "process-info", "signal", "sysctl-read", "sysctl-write",
    "ipc-posix-shm-read-data", "ipc-posix-shm-write-create", "ipc-posix-shm-write-data", "ipc-posix-sem",
    "iokit-open", "user-preference-read", "user-preference-write", "job-creation", "forbidden-sandbox-reinit",
))
PHASE_DOMAINS = frozenset((
    "NSPOSIXErrorDomain", "NSCocoaErrorDomain", "NSOSStatusErrorDomain", "NSMachErrorDomain", "NSURLErrorDomain",
    "XCTestErrorDomain", "com.apple.XCTestErrorDomain", "XCTFutureErrorDomain", "XCTHTestRunnerErrorDomain",
    "XCTHTestRunSpecificationErrorDomain", "XCTHTestOperationCoordinatorErrorDomain",
    "XCTHTestConfigurationBuilderErrorDomain", "XCUITestingErrorDomain", "XCTAutomationSupportErrorDomain",
    "IDEFoundationErrorDomain", "IDETestingErrorDomain", "IDELaunchErrorDomain",
    "IDETargetAppLaunchCoordinatorErrorDomain", "IDEFoundationSchemeActionErrorDomain",
    "IDETestOperationsObserverErrorDomain", "FBSOpenApplicationErrorDomain",
    "FBSOpenApplicationServiceErrorDomain", "RBSServiceErrorDomain", "RBSRequestErrorDomain",
    "XCTHDaemonControllerErrorDomain", "XCTHTestRunFileSerializationErrorDomain", "com.apple.dt.xctest.error",
    "com.apple.dt.CoreDeviceError", "com.apple.dt.IDEContainerErrorDomain", "DVTDeviceErrorDomain",
    "DVTCoreDeviceErrorDomain", "IDELaunchCoreDeviceErrorDomain", "IDELaunchAppExtensionErrorDomain",
    "IDERunOperationWorkerUnavailabilityErrorDomain", "IDEActivityLogSerializationErrorDomain",
))
# Codes with a documented meaning in a domain that has a stable list. Any other
# number is text, wherever it stands.
PHASE_CODES = {
    "NSPOSIXErrorDomain": frozenset(range(1, 107)),
    "NSCocoaErrorDomain": frozenset((4, 255, 256, 257, 258, 259, 260, 261, 262, 263, 264, 512, 513, 514, 516, 517, 518,
                                     640, 642, 3072, 3328, 3584, 3585, 3586, 3587, 3588, 3840, 4097, 4099, 4101, 4102)),
    "NSOSStatusErrorDomain": frozenset((-43, -54, -61, -600, -1712, -5000, -10810, -10814, -10822, -10825, -10826,
                                        -10827, -34018, -67030, -67050, -67054, -67056, -67061, -67062, -67068)),
    "NSMachErrorDomain": frozenset((1, 3, 4, 5, 8, 14, 15, 1100, 1101, 1102, 1103)),
    "NSURLErrorDomain": frozenset((-999, -1001, -1003, -1004, -1005, -1009, -1100, -1102)),
}
PHASE_DENIAL_CODES = {("NSPOSIXErrorDomain", 1), ("NSPOSIXErrorDomain", 13), ("NSPOSIXErrorDomain", 30),
                      ("NSCocoaErrorDomain", 257), ("NSCocoaErrorDomain", 513), ("NSCocoaErrorDomain", 642)}
# The two places where NSError prints itself: the outermost error, before any
# description, and an underlying error.
PHASE_NSERROR = re.compile(
    r"^(?:[^\"\u201c={]*\berror ?= ?)?[^\"\u201c={]*?\bError Domain=([\w.]{1,80}) Code=(-?\d+)(?![\w.-])|"
    r"\bNSUnderlyingError=0x[0-9a-f]+ \{Error Domain=([\w.]{1,80}) Code=(-?\d+)(?![\w.-])")
# An identifier maps to its longest listed name, never to its own spelling. It
# may name a service, a bundle or a log subsystem.
PHASE_IDENTIFIERS = tuple(sorted((
    "com.apple.lsd", "com.apple.lsd.mapdb", "com.apple.lsd.modifydb", "com.apple.launchservicesd",
    "com.apple.coreservices.launchservicesd", "com.apple.coreservices.appleevents", "com.apple.LaunchServices",
    "com.apple.security.syspolicy", "com.apple.syspolicy", "com.apple.syspolicyd", "com.apple.securityd",
    "com.apple.secd", "com.apple.trustd", "com.apple.testmanagerd", "com.apple.dt.testmanagerd",
    "com.apple.dt.DTXConnectionServices", "com.apple.dt.xctest", "com.apple.dt.xcodebuild", "com.apple.CoreDevice",
    "com.apple.CoreSimulator", "com.apple.remoted", "com.apple.usbmuxd", "com.apple.tccd", "com.apple.cfprefsd",
    "com.apple.logd", "com.apple.diagnosticd", "com.apple.runningboard", "com.apple.windowserver",
    "com.apple.distributed_notifications", "com.apple.system.notification_center",
    "com.apple.system.opendirectoryd", "com.apple.metadata.mds", "com.apple.FSEvents",
    "com.apple.testmanagerd.control", "com.apple.dt.testmanagerd.control", "com.apple.dt", "com.apple.dt.Xcode",
    "com.apple.dt.XCTest", "com.apple.dt.DVTFoundation", "com.apple.dt.DVTCoreDevice", "com.apple.dt.DVTLocalComputer",
    "com.apple.DVTFoundation", "com.apple.DeveloperTools", "com.apple.CrashReporter", "com.apple.crashreport",
    "com.apple.osanalytics", "com.apple.SwiftTesting", "com.apple.coresymbolicationd", "com.apple.security",
    "com.apple.coreservices", "com.apple.system", "com.apple.xpc",
    # The families that a sandbox rule refuses, as launchd registers them.
    "com.apple.lsd.advertisingidentifiers", "com.apple.lsd.diagnostics", "com.apple.lsd.dissemination",
    "com.apple.lsd.encryption", "com.apple.lsd.extensions", "com.apple.lsd.open", "com.apple.lsd.openurl",
    "com.apple.lsd.personaobserver", "com.apple.lsd.plugin", "com.apple.lsd.trustedsignatures",
    "com.apple.security.syspolicy.exec", "com.apple.security.syspolicy.kext", "com.apple.securityd.xpc",
    "com.apple.securityd.general",
), key=len, reverse=True))
def public_digest(text):
    # Names stay out of the public log. Whoever has the source can hash all of
    # them and look a digest up: see case_names.
    return hashlib.sha256(text.encode()).hexdigest()[:12]


# How XCTest starts the message of a failure. What follows is never published,
# except for one fixed word of our own error type.
FAILURE_KINDS = (
    ("crash", r"Crash: |(?:Test|The test runner) crashed|Restarting after unexpected exit"),
    ("timeout", r"Test exceeded execution time allowance|Asynchronous wait failed"),
    ("thrown-timeout", r'failed: caught error: "timedOut"'),
    ("thrown-error", r"failed: caught error: "),
    ("unwrap", r"XCTUnwrap failed"),
    ("assertion", r"XCTAssert[A-Za-z]* failed"),
    ("explicit", r"failed\b"),
)
FAILURE_PLACE = re.compile(r"(?:([A-Za-z0-9_+-]+\.swift):([1-9][0-9]{0,6})|<unknown>:0): ")
FAILURE_CASE_LIMIT, FAILURE_ROW_LIMIT = 40, 8


def public_failure(message):
    place = FAILURE_PLACE.match(message)
    text = message[place.end():] if place else message
    kind = next((kind for kind, start in FAILURE_KINDS if re.match(start, text)), "other")
    return dict(kind=kind, **(dict(at=public_digest(f"{place[1]}:{place[2]}")) if place and place[1] else {}))


def public_phase_failures(path):
    # For each failed case: its target, a digest of target/class/method, and for
    # each different failure its kind and a digest of file:line.
    rows = []

    def messages(node):
        for child in node.get("children", ()):
            if child.get("nodeType") == "Failure Message":
                yield str(child.get("name", ""))
            yield from messages(child)

    def visit(node, parents):
        name = str(node.get("name", ""))
        if node.get("nodeType") == "Test Case" and node.get("result") == "Failed":
            target = next((p for p in parents if p in HOSTED_TARGETS), "unlisted")
            found = Counter(json.dumps(public_failure(text), sort_keys=True) for text in messages(node))
            failures = [dict(json.loads(row), count=count) for row, count in found.items()]
            rows.append(dict(target=target, case=public_digest("/".join((target, *parents[-1:], name.removesuffix("()")))),
                             failures=failures[:FAILURE_ROW_LIMIT], omitted=max(0, len(failures) - FAILURE_ROW_LIMIT)))
        for child in node.get("children", ()):
            visit(child, (*parents, name))

    try:
        for node in load(path)["testNodes"]:
            visit(node, ())
    except (OSError, ValueError, TypeError, LookupError, AttributeError):
        return dict(unavailable="unreadable-results")
    return dict(cases=rows[:FAILURE_CASE_LIMIT], omitted=max(0, len(rows) - FAILURE_CASE_LIMIT))


def case_names(repo, wanted=()):
    # Turns the digests of public_phase_failures back into names, offline, from
    # the source of the same commit. Without digests, lists every test case.
    for target, directory in zip(HOSTED_TARGETS, ("AgentDeckTests", "AgentDeckAppTests", "AgentDeckWidgetTests")):
        for source in sorted((repo / MAC / directory).rglob("*.swift")):
            suite = None
            for number, line in enumerate(source.read_text().splitlines(), 1):
                owner = re.match(r"(?:@\w+ |\w+ )*(?:class|extension|struct|enum|actor) (\w+)", line)
                suite = owner[1] if owner else suite
                case = re.match(r"\s+(?:@\w+ |\w+ )*func (test\w*)\(\)", line)
                found = [f"{target}/{suite}/{case[1]}"] if case else []
                found += [f"{source.name}:{number}"] if wanted else []
                for name in found:
                    if not wanted or public_digest(name) in wanted:
                        print(public_digest(name), name)


PHASE_TOOLS = ("xcodebuild", "xcresulttool", "xctest", "sandbox-exec", "testmanagerd", "xcrun", "codesign", "spctl",
               "lsregister", "launchd", "dyld", "debugserver", "agentdeck", "resident-pipe-peer")
# NSLog and os_log put this before a line. It is text all the same: a process of
# the stage at that moment makes it plausible, not proven, and a test may quote
# it. So the line is unconfirmed, and the name in it is not published.
PHASE_RECORD = re.compile(r"(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d[.]\d{1,6})([+-]\d{4})? ([^\[\]]{1,64})\[(\d+):[0-9a-f]+\] ")
SANDBOX_REPORT = re.compile(r"(?:(\d+) duplicate reports? for )?Sandbox: (.{1,64})\((\d+)\) deny\(\d+\) "
                            r"([a-z][a-z0-9-]*)[*]?(?: (.+))?", re.S)
SANDBOX_KINDS = (("process-exec", "exec"), ("network", "network"), ("system-socket", "network"), ("mach-", "mach"),
                 ("file-", "file"))
# Path components that may be named. Everything else in a path becomes "*".
PHASE_PATH_NAMES = frozenset((
    *PHASE_TOOLS, *(target + ".xctest" for target in HOSTED_TARGETS), *(phase + ".xcresult" for phase in PHASES),
    *(profile + ".sb" for profile in HOSTED_PROFILES), "registration.sb",
    "null", "zero", "tty", "ptmx", "random", "urandom", "fd", "dtracehelper", "stdin", "stdout", "stderr",
    "tmp", "var", "run", "db", "folders", "etc", "usr", "bin", "sbin", "lib", "libexec", "local", "share",
    "home", "source", "goroot", "cache", "build", "restart", "apps", "macos", "scripts", "SourcePackages",
    "DerivedData", "Build", "Products", "Debug", "Intermediates.noindex", "Index.noindex", "ModuleCache.noindex",
    "SDKStatCaches.noindex", "Logs", "Test", "Launch", "Resident.checked.xctestrun", "AgentDeck.app",
    "AgentDeckShared.framework", "AgentDeckWidget.appex", "Sparkle.framework", "Contents", "MacOS", "PlugIns",
    "Helpers", "Resources", "Frameworks", "PrivateFrameworks", "SharedFrameworks", "Versions", "Library",
    "System", "Developer", "Toolchains", "Platforms", "MacOSX.platform", "Agents", "Xcode", "CoreSimulator",
    "CoreServices", "CoreServices.framework", "LaunchServices.framework", "Caches", "Preferences", "Containers",
    "Group Containers", "Application Support", "Keychains", "Saved Application State", "DiagnosticReports",
    "Staging", "Data", "TemporaryItems", "TestReport", "Info.plist", "database.sqlite3",
    "mDNSResponder", "usbmuxd", "syslog", "dyld", "mds",
    "com.apple.DeveloperTools", "com.apple.dt.Xcode", "com.apple.dt.xcodebuild", "com.apple.dt.XCTest",
    "com.apple.dt.xctest.tool", "xcrun_db", "clang", "swift", "sh", "bash", "env",
))
PHASE_PATH_SUFFIXES = (".log", ".plist", ".xcresult", ".xctestrun", ".xctest", ".app", ".framework", ".dylib",
                       ".db", ".sqlite", ".sqlite3", ".json", ".sb", ".sock", ".socket", ".tmp", ".lock",
                       ".bundle", ".xpc", ".xcactivitylog")
PHASE_PATH_PREFIXES = ("NSIRD_xcodebuild_", "NSIRD_xctest_", "NSIRD_xcresulttool_", "NSIRD_", "ttys")
PHASE_PATH_BASES = tuple((label, re.compile(pattern)) for label, pattern in (
    ("<xctest-root>", r"/tmp/agentdeck-macos-xctest\.[^/]*"),
    ("<evidence>", r"/tmp/agentdeck-resident-evidence\.[^/]*"),
    ("<developer>", r"/Applications/Xcode[^/]*\.app/Contents/Developer"),
    ("<xcode>", r"/Applications/Xcode[^/]*\.app"),
    ("<darwin-temp>", r"/var/folders/[^/]+/[^/]+/T"),
    ("<darwin-cache>", r"/var/folders/[^/]+/[^/]+/C"),
    ("<darwin-user>", r"/var/folders/[^/]+/[^/]+/0"),
    ("<repo>", r"/Users/runner/work/agent-deck/agent-deck"),
    ("/Users/Shared", r"/Users/Shared"),
    ("<user-home>", r"/Users/[^/]+"),
    # The runner redirects HOME, so an abbreviated home is not a real account.
    ("~", r"~"),
    *((name, re.escape(name)) for name in (
        "/dev", "/System", "/usr", "/bin", "/sbin", "/Library", "/Applications", "/etc", "/var", "/tmp",
        "/opt", "/Volumes", "/Users")),
))
PHASE_FOLDER_NAMES = ("T", "C")
PHASE_ROW_LIMIT = 24
SANDBOX_ROW_LIMIT = 40
LOG_CLOCK_DRIFT = 1
PHASE_FIELD_LIMIT = 8


def public_path_name(name):
    if name in PHASE_PATH_NAMES:
        return name
    if re.fullmatch(r"[0-9A-F]{8}(?:-[0-9A-F]{4}){3}-[0-9A-F]{12}", name):
        return "<uuid>"
    prefix = next((prefix + "*" for prefix in PHASE_PATH_PREFIXES if name.startswith(prefix)), None)
    return prefix or next(("*" + suffix for suffix in PHASE_PATH_SUFFIXES if name.endswith(suffix)), "*")


def public_root(path, root):
    # The private root and the fixture root share a name template. A write to
    # the fixture is outside the resident sandbox, so never merge the two.
    if root is None:
        return "<xctest-root>"
    return "<root>" if path == root else "<other-xctest-root>"


def public_path(text, root):
    # Return a base label and listed component names, or a constant. The
    # result holds no text of its own, so a misread path loses detail only.
    path = re.sub(r"^/private(?=/)", "", re.sub(r"/{2,}", "/", text.rstrip(".")))
    for label, pattern in PHASE_PATH_BASES:
        match = pattern.match(path)
        if match and path[match.end():match.end() + 1] in ("", "/"):
            parts = []
            for name in filter(None, path[match.end():].split("/")):
                name = public_path_name(name)
                if name != "*" or parts[-1:] != ["*"]:
                    parts.append(name)
            if label == "<xctest-root>":
                label = public_root(match[0], root)
            return "/".join([label, *parts[:PHASE_FIELD_LIMIT]])
    return "<other-path>"


def public_identifiers(text):
    return [next((known for known in PHASE_IDENTIFIERS if name == known or name.startswith(known + ".")), "com.apple.*")
            for name in re.findall(r"\bcom\.apple\.[\w.-]*\w", text) if not name.endswith("ErrorDomain")]


def public_line_facts(line, root=None):
    # Every string and every NSError code returned here is a table constant.
    line = re.sub(r"\x1b\[[0-9;?]*[ -/]*[@-~]", "", line).replace("\u2019", "'").replace("\\/", "/")
    domains = []
    for match in PHASE_NSERROR.finditer(line):
        name, code = next(pair for pair in (match.group(1, 2), match.group(3, 4)) if pair[0])
        if name in PHASE_DOMAINS:
            known = [value for value in PHASE_CODES.get(name, ()) if str(value) == code]
            domains.append(dict(domain=name, code=known[0] if known else "other"))
        else:
            domains.append(dict(domain="other"))
    line = re.sub(r"(?i)\bfile://(?:localhost)?(?=/)", " ", line)
    line = re.sub(r"(?i)\b[a-z][a-z0-9+.-]{0,40}://\S*", " ", line)
    paths = []

    def take_path(match):
        paths.append(public_path(match[0], root))
        return " <path> "

    def take_quoted(match):
        inner = match[1] or match[2] or ""
        if re.match(r"~?/[^/]", inner) and not re.search(r"['\"]|\s/", inner):
            return take_path([inner])
        return match[0]

    def take_named(match):
        # Foundation puts a bare item or folder name in curly quotes. The name
        # alone does not say where the item is.
        inner = match[1]
        if inner.startswith("agentdeck-macos-xctest."):
            paths.append(".../" + public_root("/tmp/" + inner, root))
        elif "/" not in inner and (inner in PHASE_FOLDER_NAMES or public_path_name(inner) != "*"):
            paths.append(".../" + (inner if inner in PHASE_FOLDER_NAMES else public_path_name(inner)))
        else:
            return take_quoted(match)
        return " <path> "

    # Curly quotes nest inside straight ones in NSError descriptions.
    line = re.sub(r"\u201c([^\u201d]*)()\u201d", take_named, line)
    line = re.sub(r"\"([^\"]*)\"|(?<!\w)'([^']*)'", take_quoted, line)
    line = re.sub(r"(?<![\w.~<>/-])(?:~(?=/)|/(?=[\w.]))(?:Application Support|Group Containers|"
                  r"Saved Application State|[^\s'\"\u201c\u201d:,;(){}\[\]<>])*", take_path, line)
    facts = dict(domains=domains, paths=paths, identifiers=public_identifiers(line))
    for key, values in facts.items():
        facts[key] = [value for index, value in enumerate(values) if value not in values[:index]][:PHASE_FIELD_LIMIT]
    return {key: values for key, values in facts.items() if values}


def log_moment(text, zone=None):
    form = "%Y-%m-%d %H:%M:%S.%f"
    return (datetime.strptime(text + zone, form + "%z") if zone else datetime.strptime(text, form)).timestamp()


def public_process(name):
    return name if name in PHASE_TOOLS else "unlisted"


def public_phase_facts(text, root=None, spans=()):
    # Any other line is counted and nothing else: it is neither an event nor a
    # quotation, because its words cannot say which.
    lines, rows, prefixed = text.splitlines(), {}, 0
    for index, line in enumerate(lines):
        record = PHASE_RECORD.match(line)
        try:
            # The prefix is cut to milliseconds, so it may precede the birth.
            moment = log_moment(record[1], record[2]) if record else None
            if not record or not any(span[0] == int(record[4]) and span[1] - .001 <= moment <= span[2] for span in spans):
                continue
        except ValueError:
            continue
        prefixed += 1
        facts = public_line_facts(line[record.end():], root)
        if facts:
            denial = any((item["domain"], item.get("code")) in PHASE_DENIAL_CODES for item in facts.get("domains", ()))
            row = rows.setdefault(json.dumps(facts, sort_keys=True), dict(
                rank=0 if denial else 1 if "domains" in facts else 2,
                public=dict(facts, origin="unconfirmed", line=index + 1, count=0)))
            row["public"]["count"] += 1
    kept = sorted(rows.values(), key=lambda row: (row["rank"], row["public"]["line"]))[:PHASE_ROW_LIMIT]
    return sorted((row["public"] for row in kept), key=lambda row: row["line"]), dict(
        lines=len(lines), unconfirmed_lines=prefixed, unknown_lines=len(lines) - prefixed, rows=len(rows),
        omitted_rows=len(rows) - len(kept))


def public_service(name):
    # Tell a listed service from another one of its family.
    if name in PHASE_IDENTIFIERS:
        return name
    return next((known + ".*" for known in PHASE_IDENTIFIERS if name.startswith(known + ".")),
                "com.apple.*" if name.startswith("com.apple.") else "unlisted")


def public_denial(process, operation, target, root):
    kind = next((kind for prefix, kind in SANDBOX_KINDS if operation.startswith(prefix)), "other")
    if kind == "file" and target.startswith("/dev/"):
        kind = "device"
    if target.startswith("/"):
        target = public_path(target, root)
    elif kind == "mach":
        target = public_service(target)
    elif kind == "network" and target.startswith(("remote:", "local:")):
        target = target[:target.index(":")]
    else:
        target = "redacted" if target == "<private>" else "unlisted" if target else "none"
    return dict(process=public_process(process), operation=operation if operation in PHASE_SBPL else "unlisted",
                kind=kind, target=target)


def denial_rows(rows):
    # Refused reads are common and harmless, so they give way first.
    kept = sorted(rows.values(), key=lambda row: (row["operation"].startswith("file-read"), row["first_ms"]))[:SANDBOX_ROW_LIMIT]
    return sorted(kept, key=lambda row: row["first_ms"]), len(rows) - len(kept)


def denial_report(event):
    # Only the kernel sends these with this subsystem and this sender.
    report = SANDBOX_REPORT.fullmatch(event["eventMessage"]) if (
        event["processID"] == 0 and event["subsystem"] == "com.apple.sandbox.reporting"
        and event["category"] == "violation") else None
    return report, log_moment(event["timestamp"][:-5], event["timestamp"][-5:])


def public_denials(events, started, ended, spans, root=None):
    # A report is ours if its process was known alive then, or if it comes from
    # a thread of that process, even just before the end.
    # The kernel folds repeats of one refusal and reports their number later, when
    # another refusal follows. That tells neither their time nor their thread, and
    # by then the process number may be reused. So repeats are only unconfirmed.
    # The clock of the log may be tens of milliseconds behind. Refusals from the
    # very beginning of the stage may then be missing here, or count as unbound.
    rows, unconfirmed, unbound, listed = {}, {}, 0, 0
    for event in events:
        report, moment = denial_report(event)
        repeats = int(report[1] or 0) if report else 0
        if moment < started or moment > ended and not repeats:
            continue
        mine = [span for span in spans if report and span[0] == int(report[3])]
        if repeats:
            target = unconfirmed if any(span[1] <= moment for span in mine) else None
        else:
            bound = any(span[1] <= moment <= span[2] or event["threadID"] in span[3] for span in mine)
            target = rows if bound else None
        if target is None:
            if moment <= ended:
                unbound += 1
                listed += bool(report) and report[2] in PHASE_TOOLS
            continue
        facts = public_denial(report[2], report[4], report[5] or "", root)
        if target is unconfirmed:
            del facts["process"]
        row = target.setdefault(json.dumps(facts, sort_keys=True), dict(facts, count=0, first_ms=int((moment - started) * 1000)))
        row["count"] += repeats or 1
    kept, omitted = denial_rows(rows)
    weak, omitted_weak = denial_rows(unconfirmed)
    for row in weak:
        # The time of the report is not the time of the refusal.
        del row["first_ms"]
    return dict(rows=kept, omitted_rows=omitted, unconfirmed_rows=weak, omitted_unconfirmed_rows=omitted_weak,
                stage_processes=len(spans), unbound_events=unbound, unbound_listed_events=listed)


def sandbox_events(started, ended):
    with diagnostic_step("log-query"):
        output = subprocess.run([
            "/usr/bin/log", "show", "--start", f"@{int(started)}", "--end", f"@{int(ended) + 1}", "--style", "ndjson",
            "--predicate", 'processID == 0 AND subsystem == "com.apple.sandbox.reporting" AND category == "violation"'],
            env=SAFE_ENV, stdin=subprocess.DEVNULL, capture_output=True, check=True, timeout=90).stdout
    with diagnostic_step("log-parse"):
        *events, footer = [json.loads(line) for line in output.splitlines()]
        complete = footer["finished"] == 1 and footer["count"] == len(events)
    if not complete:
        raise DiagnosticGap("log-incomplete")
    return events


def sandbox_probe(path):
    # Have one read of an empty file refused, and tell who was refused and when.
    # The number is still that of our child while its birth is read, because
    # nobody has reaped it. cat ends with 1 only if it ran and could not read.
    with diagnostic_step("probe-failed"):
        path.touch()
        observer = StageProcesses()
        process = subprocess.Popen(["/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)(deny file-read-data (literal "
                                    f"{quote(path)}))", "/bin/cat", str(path)], env=SAFE_ENV, stdin=subprocess.DEVNULL,
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            born = observer.identity(process.pid)[1]
            require(process.wait(10) == 1, "the read was not refused")
            return process.pid, born, time.time(), str(path)
        finally:
            process.kill()
            process.wait()


def probe_logged(event, probes):
    # The receipt is the report of that one refusal, not of one that looks like it.
    # The log has a clock of its own. It drifts from the time of day by more than
    # the few milliseconds between the birth of a probe and its refusal.
    report, moment = denial_report(event)
    return bool(report) and not report[1] and report[4] == "file-read-data" and any(
        int(report[3]) == pid and born - LOG_CLOCK_DRIFT <= moment <= ended + LOG_CLOCK_DRIFT and report[5] == path for pid, born, ended, path in probes)


def sandbox_denials(evidence, name, started, ended, record):
    # Make refusals of our own once the stage is over. They push out the repeats
    # that the kernel still holds, and as soon as the log shows one, the log is
    # readable and has caught up. Without it, no events would mean nothing. Even
    # with it they do not prove that nothing was refused: the log may miss some.
    try:
        if record["gap"]:
            raise DiagnosticGap(record["gap"])
        probes = []
        for attempt in range(1, 4):
            with diagnostic_step("probe-failed"):
                probes.append(sandbox_probe(canonical(evidence) / f"{name}.probe{attempt}"))
            time.sleep(attempt)
            events = sandbox_events(started, time.time())
            with diagnostic_step("log-parse"):
                if any(probe_logged(event, probes) for event in events):
                    return public_denials(events, started, ended, record["spans"], phase_root(evidence, name))
        raise DiagnosticGap("log-silent")
    except DiagnosticGap as error:
        return dict(unavailable=str(error))
    except Exception:
        return dict(unavailable="unexpected")


def optional_json(path, missing):
    # A diagnostic file may be absent or cut short.
    try:
        return load(path)
    except (OSError, ValueError):
        return missing


def phase_root(evidence, name):
    # Every command of hosted_run names the result bundle: <root>/<phase>.xcresult
    bundle = "/" + name.removesuffix("-parse") + ".xcresult"
    try:
        root, = (item for item in load(evidence / (name + ".argv.json")) if item.endswith(bundle))
    except (OSError, ValueError, TypeError, AttributeError):
        return None
    root = root.removesuffix(bundle).removeprefix("/private")
    return root if re.fullmatch(r"/tmp/agentdeck-macos-xctest\.[^/]+", root) else None


def public_phase_log_diagnostics(evidence, name, exit_text):
    text = (evidence / (name + ".log")).read_text(errors="replace")
    record = optional_json(evidence / (name + "-processes.json"), dict(gap="evidence-missing"))
    facts, exit_info = public_phase_facts(text, phase_root(evidence, name), [] if record["gap"] else record["spans"])
    if record["gap"]:
        # No line could be checked, which is not the same as none that fits.
        exit_info = dict(lines=exit_info["lines"], unavailable=record["gap"])
    if re.fullmatch(r"\d{1,3}", exit_text):
        exit_info["exit_code"] = int(exit_text)
    # An ordinary exit may also be above 128. Only the recorded wait status
    # tells a signal apart.
    signal_path = evidence / (name + ".signal")
    if signal_path.is_file() and re.fullmatch(r"[1-9]\d?", signal_path.read_text().strip()):
        exit_info["signal"] = int(signal_path.read_text())
    return facts, exit_info


def hosted_diagnostics(evidence):
    # Stage stderr stays private. Export only fixed categories and counts.
    result = {}
    if (evidence / "product-issues.json").is_file():
        result["product_issues"] = public_product_issues(evidence / "product-issues.json")
    if (evidence / "input-drift.json").is_file():
        result["input_drift"] = public_input_drift(evidence / "input-drift.json")
    if (evidence / "plan-issue.json").is_file():
        result["plan_issue"] = public_plan_issue(evidence / "plan-issue.json")
    for stage in ("prepare", "nested", "resident-stage", "fixtures", "ordinary-stage", "cleanup", "app-build"):
        path = evidence / (stage + ".log")
        if not path.is_file():
            continue
        text = path.read_text(errors="replace")
        markers = ("workspace definition already exists", "workspace definition unavailable",
                   "Sparkle lock missing or unreadable", "unexpected shared schemes", "unexpected Sparkle entry type",
                   "Sparkle", "package dependencies", "Package.resolved", "error:", "CodeSign ",
                   "hosted build graph", "hosted Go build", "Go build metadata", "private input",
                   "private input or toolchain changed", "private input link leaves its tree",
                   "unsupported private build input", "readonly private input",
                   "lock descriptor", "unexpected build node", "unauthorized planned build node", "unverified policy skip",
                   "test configuration", "native test plan", "xctestrun", "test host", "XCTest bundle",
                   "target dependency", "product bundle set", "architecture", "handshake",
                   "generated Embed script", "unsafe product", "cleanup", "resident XCTest guard:",
                   "vendor artifact mismatch", "unexpected vendor", "unexpected Sparkle symbol",
                   "unexpected XCTest support", "unexpected product Mach-O", "product inventory unavailable",
                   "artifact mismatch", "artifact mismatch: binary", "artifact mismatch: signature",
                   "artifact mismatch: resource", "artifact layout", "incomplete Sparkle", "Sparkle link",
                   "unexpected Sparkle source links", "hosted project preparation failed",
                   "wrong hosted build", "unsafe plan source", "plan version", "filtered or unsupported",
                   "test environment overrides", "not a verified", "unexpected executable bundle",
                   "changed test plan", "inherited policy inputs changed", "unexpected stale handshake proof",
                   "missing in-process inheritance and handshake proof", "stale result bundle",
                   "unexpected registration or policy task", "unexpected product work during test",
                   "unexpected or duplicate XCTest result", "selected resident cases are missing or did not all pass",
                   "duplicate XCTest", "missing or failed ordinary test group", "missing or skipped restart",
                   "missing native fixture", "fixture registration did not run", "resident gate missing",
                   "live private processes after XCTest", "unverified native product or build node during cleanup",
                   "FileNotFoundError", "No such file", "Permission denied", "Operation not permitted")
        result[stage] = [key for key in markers if key in text]
        if stage == "resident-stage":
            arch = r"(?:arm64e?|x86_64|unknown|other|none)"
            rows = re.findall(r"^product-class (object|execute|dylib|bundle|dsym|mixed|invalid|other|signature|metadata) "
                              rf"({arch}(?:,{arch}){{0,3}}) (app|widget|test|framework|xpc|symbols|products|helper) "
                              r"(native|unlisted|match|mismatch) ([1-9][0-9]{0,5})$", text, re.M)
            result["product_classes"] = [dict(kind=k, architectures=a.split(","), bundle=b, vendor=v, count=int(n))
                                         for k, a, b, v, n in rows]
        if stage == "cleanup":
            for label, fields in re.findall(r"^sparkle-structure (input|staged|embedded) (.+)$", text, re.M):
                result.setdefault("sparkle_structure", {})[label] = {
                    key: int(value) for key, value in re.findall(
                        r"\b(physical|entries|links|alias|current|wrong_links|headers|bundles|binaries|signatures)=(\d{1,6})\b",
                        fields)}
        for field in ("native xctestrun count", "native test configuration count"):
            match = re.search(r"resident XCTest guard: " + field + r"=(\d{1,6}) expected=1", text)
            if match:
                result[field] = int(match[1])
        if stage == "app-build":
            targets = set(graph_targets(text))
            expected = {"AgentDeck", "AgentDeckShared", "AgentDeckWidget", *HOSTED_TARGETS}
            result["missing_targets"] = sorted(expected - targets)
            result["other_targets"] = len(targets - expected)
            result["sparkle_target"] = "Target 'Sparkle' in project 'Sparkle'" in text
            result["embed_count"] = text.count(r"PhaseScriptExecution Embed\ AgentDeck\ Helper ")
            result["node_lines"] = {node: sum(line.lstrip().startswith(node + " ") for line in text.splitlines())
                                    for node in (LS_NODE, POLICY_NODE)}
            result["policy_skips"] = text.count(POLICY_SKIPPED)
    phase_results = {}
    phase_targets = {}
    phase_failures = {}
    phase_facts = {}
    phase_exit = {}
    phase_denials = {}
    for phase in PHASES:
        res_path = evidence / (phase + "-results.json")
        if res_path.is_file():
            summary = public_phase_results(res_path)
            if summary is not None:
                phase_results[phase] = summary
        for log_name in (phase, phase + "-parse"):
            exit_path = evidence / (log_name + ".exit")
            log_path = evidence / (log_name + ".log")
            if exit_path.is_file() and log_path.is_file():
                exit_text = exit_path.read_text().strip()
                if exit_text != "0":
                    if phase in phase_results:
                        # A host that never ran its tests shows as one failure.
                        phase_targets[phase] = {name: public_phase_results(res_path, name) for name in HOSTED_TARGETS}
                        phase_failures[phase] = public_phase_failures(res_path)
                    phase_facts[log_name], phase_exit[log_name] = \
                        public_phase_log_diagnostics(evidence, log_name, exit_text)
                    phase_denials[log_name] = optional_json(evidence / (log_name + "-denials.json"),
                                                            dict(unavailable="evidence-missing"))
    if phase_results:
        result["phase_results"] = phase_results
    if phase_targets:
        result["phase_targets"] = phase_targets
        result["phase_failures"] = phase_failures
    # Every stage records its command before it starts.
    result["phases_not_run"] = [phase for phase in PHASES if not (evidence / (phase + ".argv.json")).is_file()]
    if phase_facts:
        result["phase_facts"] = phase_facts
    if phase_exit:
        result["phase_exit"] = phase_exit
    if phase_denials:
        result["phase_denials"] = phase_denials
    return result


def hosted_summary(evidence):
    status = int((evidence / "invocation.exit").read_text())
    report = {"exit": status, "groups": {}, "digests": {}, "stages": {}}
    for phase in PHASES:
        marker = evidence / (phase + "-passed.json")
        if marker.is_file():
            report["groups"][phase] = load(marker)
    for name in ("app-build", "go-build", "go-helper-buildinfo", "nested", "peer-build", "cleanup",
                 "fixtures", "resident-stage", "ordinary-stage", *PHASES, *(p + "-parse" for p in PHASES)):
        path = evidence / (name + ".exit")
        if path.is_file():
            report["stages"][name] = int(path.read_text())
    for path in sorted(evidence.glob("*.json")):
        if re.fullmatch(r"[a-z0-9.-]+", path.name):
            report["digests"][path.name] = sha(path)
    if (evidence / "configuration.json").exists():
        cfg = load(evidence / "configuration.json")
        report.update(cfg["hosted"], xcode=cfg["xcode_version"], build=cfg["xcode_build"])
    if (evidence / "helper-input.json").exists():
        report["helper_sha256"] = load(evidence / "helper-input.json")["sha256"]
    if (evidence / "plans.json").exists():
        plans = load(evidence / "plans.json")
        report["plans"] = [plans["original_sha"], plans["projected_sha"]]
    if (evidence / "signatures.json").exists():
        kinds = [s["kind"] for s in load(evidence / "signatures.json").values()]
        report["signatures"] = {kind: kinds.count(kind) for kind in ("unsigned", "linker-adhoc")}
    if (evidence / "build-proof.json").exists():
        report["automatic_app_tasks"] = load(evidence / "build-proof.json")["automatic_app_tasks"]
    report["node_counts"] = {phase: load(evidence / (phase + "-nodes.json"))
                             for phase in ("app-build", *PHASES) if (evidence / (phase + "-nodes.json")).is_file()}
    if (evidence / "cleanup-products.json").is_file():
        cleanup = load(evidence / "cleanup-products.json")
        report["cleanup_attempts"] = len(cleanup["checked"])
        report["cleanup_rejected"] = len(cleanup["rejected"])
        report["cleanup_nonzero"] = sum(item.get("exit") != 0 for item in cleanup["checked"].values())
    if (evidence / "handshake.json").is_file():
        report["inherited_handshake"] = load(evidence / "handshake.json")["verified"]
    if status:
        report["diagnostics"] = hosted_diagnostics(evidence)
        report["failed_stages"] = [name for name, code in report["stages"].items() if code]
    if not status:
        require(report.get("cleanup_attempts") == 4 and report["cleanup_rejected"] == 0,
                "missing hosted cleanup for App, both Widgets or fixture")
        require(report.get("inherited_handshake") is True and set(report["node_counts"]) == {"app-build", *PHASES}
                and set(report["groups"]) == set(PHASES) and not any(report["stages"].values()) and
                all(report["groups"][phase]["passed"] > 0 and report["groups"][phase]["skipped"] == 0
                    for phase in HOSTED_SUITES) and
                len(report["stages"]) == 9 + 2 * len(PHASES) and load(evidence / "leaks.json") == [] and
                all(k in report for k in ("head", "tree", "plans", "helper_sha256", "signatures", "automatic_app_tasks")),
                "missing hosted stage")
    dump(evidence / "summary.json", report)
    print(json.dumps(report, sort_keys=True))


def hosted_action(action, *args):
    if action == "hosted-admit":
        hosted_context(*args)
    elif action == "hosted-prepare":
        try:
            hosted_prepare(*args)
        except Exception as error:
            # The shell captures preflight output too. Keep the guard safe
            # even when invoked directly, before the normal summary exists.
            message = str(error)
            if message in {"readonly private input violated", "unsafe readonly file", "unsafe readonly root"}:
                category = "readonly private input violated"
            elif message in {
                "workspace definition already exists", "workspace definition unavailable",
                "Sparkle lock missing or unreadable", "unexpected shared schemes",
                "unexpected Sparkle Package.resolved pin",
            }:
                category = message
            else:
                category = "hosted project preparation failed"
            try:
                with (args[2] / "prepare-error.log").open("x") as stream:
                    print(error, error.__cause__ or "", file=stream)
            except OSError:
                pass
            raise ValueError(category) from None
    elif action == "hosted-builder":
        hosted_binding(*args)
    elif action in ("hosted-resident", "hosted-ordinary"):
        hosted_groups(*args, resident=action == "hosted-resident")
    elif action == "hosted-clean":
        hosted_clean(*args)
    elif action == "hosted-summary":
        hosted_summary(*args)
    else:
        raise ValueError("unknown hosted action")

def main(args):
    action, *raw = args
    if action == "hosted-cleanup":
        hosted_cleanup_root(Path(raw[0]), raw[1])
    elif action.startswith("hosted-"):
        hosted_action(action, *map(Path, raw))
    elif action == "selector":
        selector(Path(raw[0]), raw[1], raw[2])
    elif action == "app-selector":
        selector(Path(raw[0]), raw[1], "0", APP_SUITES)
    elif action == "prepare":
        prepare(*map(Path, raw[:4]), *raw[4:])
    elif action == "canaries":
        canaries(Path(raw[0]), Path(raw[1]), raw[2])
    elif action == "seal":
        seal(Path(raw[0]), Path(raw[1]), raw[2])
    elif action == "results":
        results(Path(raw[0]), raw[1], Path(raw[2]))
    elif action == "cleanup":
        cleanup(Path(raw[0]), raw[1])
    elif action == "case-names":
        case_names(Path(raw[0]), raw[1:])
    else:
        steps = dict(copy_go=copy_go, nested_ready=nested_ready, pin_helper=pin_helper, authorize_retry=authorize_retry,
                     confirm_registration=confirm_registration, test_plan=test_plan, test_before=test_before, finish=finish)
        steps[action.replace("-", "_")](*map(Path, raw))


if __name__ == "__main__":
    try:
        main(sys.argv[1:])
    except (OSError, ValueError, KeyError, StopIteration, subprocess.SubprocessError) as error:
        raise SystemExit(f"resident XCTest guard: {error}")

#!/usr/bin/env python3
"""Private macOS build and XCTest guards for the resident Helper suite."""

import copy
import hashlib
import json
import os
from pathlib import Path
import plistlib
import pwd
import re
import secrets
import shlex
import shutil
import stat
import subprocess
import sys
import xml.etree.ElementTree as ET


SUITE = "AgentDeckSharedTests/ResidentHelperSessionTests"
TEST_SOURCE = Path("apps/macos/AgentDeckTests/ResidentHelperSessionTests.swift")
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


def test_names(repo):
    lines = (repo / TEST_SOURCE).read_text()
    names = re.findall(r"^    func (test[A-Za-z0-9_]+)\(", lines, re.M)
    require(len(names) == len(set(names)) == 16 and "testEmbeddedHelperHandshakeAndMiss" in names,
            "the resident suite no longer has the expected 16 distinct methods")
    return set(names)


def selector(repo, selected, opted_in):
    require(opted_in in ("0", "1"), "invalid registration mode")
    names = test_names(repo)
    require(selected in {SUITE, *(SUITE + "/" + name for name in names)}, "unsupported resident XCTest selector")
    require(opted_in == "0" or selected == SUITE, "registration requires the exact full resident suite")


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
    return json.loads(subprocess.check_output(["/usr/bin/plutil", "-convert", "json", "-o", "-", str(pbx)]))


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


def configure_project(source, hosted=False):
    pbx = source / PROJECT / "project.pbxproj"
    before = pbx.read_text()
    expected = xcode_project(pbx)
    objects = expected["objects"]
    project = objects[expected["rootObject"]]
    require(not project["projectDirPath"] and not project["projectRoot"] and not project.get("packageReferences"),
            "unexpected macOS project routing")
    targets = {objects[key]["name"]: key for key in project["targets"]}
    app_id, shared_id, test_id = (targets[name] for name in ("AgentDeck", "AgentDeckShared", "AgentDeckSharedTests"))
    app, shared, tests = (objects[key] for key in (app_id, shared_id, test_id))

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
        entry, = scheme.findall("./BuildAction/BuildActionEntries/BuildActionEntry")
        enabled = scheme.findall("./TestAction/Testables/TestableReference")
        require(entry.get("buildForTesting") == "YES" and
                entry.find("BuildableReference").get("BlueprintIdentifier") == app_id and
                len(enabled) == 3 and all(item.get("skipped") == "NO" for item in enabled) and
                {item.find("BuildableReference").get("BlueprintIdentifier") for item in enabled} ==
                {targets[name] for name in HOSTED_TARGETS} and not scheme.findall(".//ExecutionAction"),
                "unexpected hosted scheme")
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

    schemes = source / PROJECT / "xcshareddata/xcschemes"
    original_scheme, = schemes.glob("*.xcscheme")
    xml = ET.parse(original_scheme)
    reference, = xml.findall("./BuildAction/BuildActionEntries/BuildActionEntry/BuildableReference")
    require(reference.attrib["BlueprintIdentifier"] == app_id, "unexpected App scheme")
    testable, = [item for item in xml.findall("./TestAction/Testables/TestableReference")
                 if item.find("BuildableReference").attrib["BlueprintIdentifier"] == test_id]
    original_scheme.unlink()
    make_scheme(schemes, "ResidentAppBuild", reference)
    make_scheme(schemes, "ResidentSharedTests", testable.find("BuildableReference"), testable)
    workspace = source / PROJECT / "project.xcworkspace"
    workspace.mkdir()
    (workspace / "contents.xcworkspacedata").write_text(
        '<?xml version="1.0" encoding="UTF-8"?>\n<Workspace version="1.0"><FileRef location="self:"/></Workspace>\n')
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


def private_exec(root, allowed):
    scope = f"(require-any {subpath(root)})"
    if not allowed:
        return f"(deny process-exec {scope})"
    exceptions = f"(require-all (vnode-type REGULAR-FILE) (require-any {literals(*allowed)}))"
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


def sandbox_rules(root, developer, stage, allowed=()):
    home = Path(pwd.getpwuid(os.getuid()).pw_dir).resolve()
    temp, cache = (mac_temporary(f"DARWIN_USER_{name}_DIR") for name in ("TEMP", "CACHE"))
    app = root / APP_PRODUCT
    xcode = developer.parent.parent
    rules = base_policy(root, home) + registration_rules(stage == "registration")
    rules += ["(deny network*)", f"(deny file-read* file-write* {subpath(home)} (with errno 2))",
              '(deny process-exec (regex #"/(lsd|lsregisterd|syspolicyd|codesign|spctl)(/|$)"))',
              '(deny mach-lookup (global-name-regex #"^com[.]apple[.](security[.]syspolicy|syspolicy|syspolicyd|securityd|secd)([.]|$)"))',
              '(deny file-read-data (literal "/Applications") (with errno 2))',
              f'(deny file-read* (require-all (subpath "/Applications") (require-not (literal "/Applications")) (require-not (subpath {quote(xcode)}))) (with errno 2))',
              f'(deny file-read* {subpath("/opt/homebrew", "/usr/local", "/System/Applications", "/Users/Shared")} (with errno 2))',
              f'(deny file-read* (require-all (regex #"[.][aA][pP][pP](/|$)") (require-not (subpath {quote(xcode)})) (require-not (subpath {quote(app)}))) (with errno 2))',
              f"(deny file-write* {subpath('/Applications', '/System', '/Library', '/bin', '/sbin', '/usr', '/opt', '/Users', '/private/etc', '/private/var/db', '/private/var/root', '/Volumes')})"]
    # XCTest and both children share one profile. Include the embedded
    # root-only write boundary; never rely on a nested sandbox_apply.
    if stage == "test-run":
        sentinel = literals(root / INHERITANCE_CANARY)
        rules += [f"(deny file-read-data {sentinel} (with errno 1))", f"(deny file-write* {sentinel})"]
    if stage in ("go", "embedded", "inspect", "test-run"):
        rules.append(f"(deny file-write* (require-not (require-any {subpath(root)})))")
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
        f"(deny file-write* (require-all (regex #\"[.][aA][pP][pP](/|$)\") (require-not (subpath {quote(app)}))))",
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
        rules.append(private_exec(root, allowed))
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
    selector(repo, selected, opted_in)
    require(not evidence.is_relative_to(repo) and not evidence.is_relative_to(root), "evidence must be outside source and build roots")
    require(developer.name == "Developer" and developer.parent.name == "Contents"
            and developer.parent.parent.suffix == ".app", "select a full Xcode installation")
    source = root / "source"
    source.mkdir()
    dump(evidence / "source.json", source_files(repo, source))
    cfg = configure_project(source, hosted)
    if hosted:
        cfg["hosted"] = hosted_context(repo)
        workspace = source / PROJECT / "project.xcworkspace"
        workspace.mkdir()
        (workspace / "contents.xcworkspacedata").write_text(
            '<Workspace version="1.0"><FileRef location="self:"/></Workspace>')
    version = plistlib.loads((developer.parent / "version.plist").read_bytes())
    cfg.update(root_id=root_identity(root), repo=str(repo), developer=str(developer), evidence=str(canonical(evidence)), selector=selected,
               opt_in=opted_in == "1", xcode_version=version["CFBundleShortVersionString"],
               xcode_build=version["ProductBuildVersion"], xcode_sha256=sha(developer / "usr/bin/xcodebuild"))
    dump(root / "configuration.json", cfg)
    dump(evidence / "configuration.json", cfg)
    for item in ("home/.agentdeck-dev", "tmp", "build", "cache/go", "cache/modules", "cache/swift", "gopath"):
        (root / item).mkdir(parents=True, exist_ok=True)
    (root / INHERITANCE_CANARY).write_bytes(b"resident inheritance\n")
    (root / INHERITANCE_CANARY).chmod(0o600)
    (root / "hidden-canary").write_text("resident XCTest isolation canary\n")
    phase = root / "build/DerivedData/Build/Intermediates.noindex/AgentDeck.build/Debug/AgentDeck.build" / f"Script-{cfg['script']}.sh"
    allowed = {"go": (), "embedded": (root / INNER_HELPER,), "inspect": (),
               "build": (phase, root / FIXED_HELPER), "test-build": (),
               "test-run": (root / INNER_HELPER, root / "resident-pipe-peer")}
    for stage, files in allowed.items():
        text = sandbox_rules(root, developer, stage, files)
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
    return result, files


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
        for stage in ("build", "test-build", "test-run", "embedded"):
            sandbox = ["/usr/bin/sandbox-exec", "-f", str(root / f"{stage}.sb")]
            output.write(f"{stage}\n")
            subprocess.run(sandbox + ["/usr/bin/stat", "-f", "%Sp", str(root / "home")], env=env, check=True, stdout=output)
            hidden = subprocess.run(sandbox + ["/usr/bin/stat", str(root / "hidden-canary")], env=env, capture_output=True, text=True)
            output.write(hidden.stderr)
            require(hidden.returncode != 0 and "No such file or directory" in hidden.stderr, f"{stage} exposed the isolation canary")
        require(not (root / "registration.sb").exists(), "registration profile created before App verification")
        output.write(f"registration opt-in staged: {opted_in}\n")


def private_inventory(app, allowed=()):
    require(canonical(app) == app and app.is_dir(), "missing physical Debug App")
    entries = {}
    for directory, dirs, files in os.walk(app, followlinks=False):
        for name in dirs + files:
            path = Path(directory, name)
            relative = str(path.relative_to(app))
            info = path.lstat()
            require(relative in allowed or not relative.endswith((".app", ".appex", ".xpc", ".systemextension", ".xctest", ".plugin")),
                    f"unexpected executable bundle inside App: {relative}")
            if path.is_symlink():
                target = os.readlink(path)
                require(not Path(target).is_absolute() and canonical(path).is_relative_to(app), f"unsafe App link {relative}")
                entries[relative] = ["link", target, info.st_ino]
            elif stat.S_ISREG(info.st_mode):
                require(info.st_nlink == 1, f"App file has an external hard link: {relative}")
                entries[relative] = ["file", oct(stat.S_IMODE(info.st_mode)), info.st_ino, sha(path)]
            elif stat.S_ISDIR(info.st_mode):
                entries[relative] = ["directory", oct(stat.S_IMODE(info.st_mode)), info.st_ino]
            else:
                raise ValueError(f"unexpected App object: {relative}")
    root_stat = app.lstat()
    return dict(dev=root_stat.st_dev, inode=root_stat.st_ino, mode=oct(stat.S_IMODE(root_stat.st_mode)), entries=entries)


def current_helper(root, evidence):
    helper = root / FIXED_HELPER
    status = helper.lstat()
    actual = dict(sha256=sha(helper), dev=status.st_dev, inode=status.st_ino)
    require(canonical(helper) == helper and stat.S_ISREG(status.st_mode) and status.st_nlink == 1
            and status.st_uid == os.getuid() and stat.S_IMODE(status.st_mode) == 0o700
            and actual == load(evidence / "helper-input.json"), "fixed Helper drifted")
    return helper, actual


def check_bundle_tree(root):
    app = root / APP_PRODUCT
    products = root / "build/DerivedData/Build/Products"
    wrappers = [item for item in products.rglob("*")
                if item.name.lower().endswith((".app", ".appex", ".xctest", ".xpc", ".plugin", ".systemextension"))]
    require(wrappers == [app], "App build contains an unexpected executable bundle")
    return app


def check_signatures(root, evidence, inventory):
    app = root / APP_PRODUCT
    paths_to_check = [app, root / FIXED_HELPER]
    for relative, item in inventory["entries"].items():
        if item[0] != "file":
            continue
        path = app / relative
        require(path.name not in ("embedded.provisionprofile", "embedded.mobileprovision", "CodeResources")
                and "_CodeSignature" not in path.parts, f"unexpected App signature material: {relative}")
        with path.open("rb") as stream:
            if stream.read(4) in MACHO:
                paths_to_check.append(path)
    with (evidence / "signing.log").open("w") as log:
        for path in paths_to_check:
            inspect_signature(root, path, log=log)


def app_facts(root, evidence, inspect_signature=False):
    cfg = load(root / "configuration.json")
    require(root_identity(root) == cfg["root_id"], "XCTest root changed")
    require(sha(Path(cfg["developer"]) / "usr/bin/xcodebuild") == cfg["xcode_sha256"], "native Xcode changed")
    require(sha(root / "source" / PROJECT / "project.pbxproj") == cfg["private_pbx"], "private Xcode project changed")
    app = check_bundle_tree(root)
    inventory = private_inventory(app)
    info_path = app / "Contents/Info.plist"
    info = plistlib.loads(info_path.read_bytes())
    require(info["CFBundleIdentifier"] == cfg["bundle"] and info["AgentDeckAppGroupIdentifier"] == cfg["group"] and
            info["CFBundleExecutable"] == "AgentDeck" and info["CFBundlePackageType"] == "APPL",
            "incorrect App identity or group")
    helper, actual = current_helper(root, evidence)
    embedded = root / INNER_HELPER
    require(canonical(embedded) == embedded and embedded.is_file() and
            stat.S_IMODE(embedded.stat().st_mode) == 0o755 and sha(embedded) == actual["sha256"],
            "embedded Helper differs from the fixed freshly built Helper")
    subprocess.run(["/usr/bin/cmp", "-s", str(helper), str(embedded)], check=True)
    phase = root / "build/DerivedData/Build/Intermediates.noindex/AgentDeck.build/Debug/AgentDeck.build" / f"Script-{cfg['script']}.sh"
    require(canonical(phase) == phase and phase.read_bytes() == ("#!/bin/sh\n" + EMBED_SCRIPT + "\n").encode(),
            "Xcode generated a different Helper script")
    for item in ("Contents/MacOS/AgentDeck", "Contents/Resources/Assets.car",
                 "Contents/Frameworks/AgentDeckShared.framework/Versions/A/AgentDeckShared"):
        require((app / item).is_file(), f"missing App product {item}")
    if inspect_signature:
        check_signatures(root, evidence, inventory)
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
    target, suite = SUITE.split("/")
    expected = test_names(repo) if selected == SUITE else {selected.rsplit("/", 1)[1]}
    cases = {}

    def visit(node, ancestors):
        name = node.get("name", "")
        if node.get("nodeType") == "Test Case":
            method = name.removesuffix("()")
            require(target in ancestors and suite in ancestors and method in expected and method not in cases,
                    f"unexpected or duplicate XCTest result: {name}")
            cases[method] = node.get("result")
        for child in node.get("children", []):
            visit(child, (*ancestors, name))

    for item in load(path)["testNodes"]:
        visit(item, ())
    require(set(cases) == expected and all(result == "Passed" for result in cases.values()),
            "selected resident cases are missing or did not all pass")
    for method in sorted(cases):
        print(f"Passed\t{SUITE}/{method}")
    print(f"{len(cases)} selected XCTest cases passed")


def cleanup(root, identity):
    require(root_identity(root) == identity, "private root identity changed; refusing cleanup")
    shutil.rmtree(root)



# The hosted path consumes the existing full Debug scheme. It never calls
# authorize_retry or changes a policy used by the standalone harness.
DEBUG_ID = "com.kitdine.agentdeck.debug"
DEBUG_GROUP = "N2FZ2FNRTU.group." + DEBUG_ID
SHARED, APP_TESTS, WIDGET_TESTS = HOSTED_TARGETS = (
    "AgentDeckSharedTests", "AgentDeckAppTests", "AgentDeckWidgetTests")
WIDGET = "AgentDeckWidget.appex"
PHASES = ("resident", "ordinary", "restart1", "restart2")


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
    events = {"ci.yml": ("push", "pull_request"), "release-preflight.yml": ("workflow_dispatch",)}
    workflow = env.get("GITHUB_WORKFLOW_REF", "").split("@")[0].removeprefix(prefix)
    require(env.get("AGENTDECK_HOSTED_DESKTOP") == "github-hosted" and
            env.get("GITHUB_REPOSITORY") == "kitdine/agent-deck" and
            env.get("GITHUB_JOB") == "desktop" and env.get("GITHUB_ACTIONS") == "true" and
            env.get("GITHUB_WORKFLOW_REF", "").startswith(prefix) and
            env.get("GITHUB_EVENT_NAME") in events.get(workflow, ()) and
            env.get("RUNNER_OS") == "macOS" and env.get("RUNNER_ARCH") == "ARM64" and
            sys.platform == "darwin" and os.uname().machine == "arm64" and
            pwd.getpwuid(os.getuid()).pw_dir == "/Users/runner" and
            repo == canonical(Path(env["GITHUB_WORKSPACE"])) == Path("/Users/runner/work/agent-deck/agent-deck"),
            "not a hosted AgentDeck desktop job")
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
    require(cfg["xcode_version"].startswith("26."), "unexpected Xcode version")
    require("AGENTDECK_DEVELOPMENT_TEAM = N2FZ2FNRTU" in (root / "source" / MAC / "Config/AgentDeck.xcconfig").read_text(),
            "unexpected Debug team")
    dump(evidence / "binding.json", dict(root=root_identity(root), fixture=root_identity(fixture),
                                        config=sha(root / "configuration.json")))
    # The ordinary group needs its original App host and driver privileges.
    # Both groups are denied writes to the products, source and sealed inputs.
    products = (root / APP_PRODUCT).parent.parent
    protected = [products, root / "source", root / "goroot", root / "resident-pipe-peer",
                 root / "configuration.json", evidence, *root.glob("*.sb"), root / "ordinary.sb"]
    ancestors = [p for p in products.parents if p.is_relative_to(root)]
    protection = ('(deny file-write* ' + subpath(*protected) + ')\n'
                  '(deny file-write-unlink ' + literals(*ancestors) + ')\n')
    for name in ("embedded", "test-run", "ordinary"):
        path = root / (name + ".sb")
        base = path.read_text() if name != "ordinary" else "(version 1)\n(allow default)\n"
        path.write_text(base + protection)
        shutil.copyfile(path, evidence / path.name)


def hosted_binding(root, evidence):
    binding = load(evidence / "binding.json")
    require(root_identity(root) == binding["root"] and sha(root / "configuration.json") == binding["config"],
            "hosted root or configuration changed")
    cfg = load(root / "configuration.json")
    require(not cfg["opt_in"] and cfg["selector"] == SUITE and cfg["bundle"] == DEBUG_ID and
            cfg["evidence"] == str(canonical(evidence)) and
            cfg["hosted"] == hosted_context(Path(cfg["repo"])), "wrong hosted binding")
    return cfg


def hosted_inputs(root, evidence):
    cfg = hosted_binding(root, evidence)
    verify_locks(root, evidence)
    require(source_files(Path(cfg["repo"])) == load(evidence / "source.json"), "checkout drift")
    require(private_inputs(root)[0] == load(evidence / "private-inputs.before.json"),
            "private input or toolchain changed")
    require(sha(root / "ordinary.sb") == sha(evidence / "ordinary.sb"), "ordinary protection changed")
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
    require(argv == expected and read_argv(evidence, "app-build")[-len(argv):] == argv, "wrong hosted build")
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


def hosted_signature(display, rc, arch, verified):
    # A linker-generated CodeDirectory with no special slots cannot carry
    # entitlements. A certificate-free signature alone is insufficient.
    if rc == 1 and len(display.splitlines()) == 1 and display.strip().endswith(": code object is not signed at all"):
        return "unsigned"
    require(arch == "arm64" and rc == 0 and verified and "Signature=adhoc" in display and
            re.search(r"^CodeDirectory .*flags=0x20002\(adhoc,linker-signed\).*hashes=\d+\+0\b", display, re.M)
            and re.search(r"^TeamIdentifier=not set$", display, re.M)
            and not re.search(r"^(Authority|Entitlements|TeamIdentifier=(?!not set$))", display, re.M),
            "not a verified arm64 linker signature")
    return "linker-adhoc"


def inspect_signature(root, path, *, hosted=False, log=None):
    def inspect(*args):
        return subprocess.run(["/usr/bin/sandbox-exec", "-f", str(root / "inspect.sb"), *args],
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=15,
                              env=dict(SAFE_ENV, HOME=str(root / "home"), CFFIXED_USER_HOME=str(root / "home"),
                                       TMPDIR=str(root / "tmp") + "/"))
    display = inspect("/usr/bin/codesign", "--display", "--verbose=4", str(path))
    if log is not None:
        log.write(display.stdout)
    arch = None
    if hosted or display.returncode == 0:
        # lipo accepts the executable, not the bundle inspected by codesign.
        binary = path / "Contents/MacOS/AgentDeck" if path == root / APP_PRODUCT else path
        result = inspect("/usr/bin/lipo", "-archs", str(binary))
        arch = result.stdout.strip()
        require(result.returncode == 0 and arch == "arm64", "unexpected Mach-O architecture")
    verified = display.returncode == 0 and inspect("/usr/bin/codesign", "--verify", "--strict", str(path)).returncode == 0
    kind = hosted_signature(display.stdout, display.returncode, arch, verified)
    return dict(kind=kind, display=display.stdout, verified=verified)



LS_NODE = "RegisterWithLaunchServices"
POLICY_NODE = "RegisterExecutionPolicyException"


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


def hosted_inventory(root):
    app = root / APP_PRODUCT
    products = app.parent
    widget = app / "Contents/PlugIns" / WIDGET
    expected = {app, widget, products / WIDGET, products / (SHARED + ".xctest"), products / (WIDGET_TESTS + ".xctest")}
    hosts = {products / (APP_TESTS + ".xctest"), app / "Contents/PlugIns" / (APP_TESTS + ".xctest")}
    actual = {p for p in products.parent.rglob("*") if p.suffix.lower() in
              (".app", ".appex", ".plugin", ".xpc", ".systemextension", ".xctest")}
    require(actual - hosts == expected and actual & hosts, "unexpected product bundle set")
    for path in actual:
        require(canonical(path) == path and path.is_dir(), "unsafe product path")
    for bundle in (p for p in actual if p.suffix == ".xctest"):
        executable = bundle / "Contents/MacOS" / bundle.stem
        require(canonical(executable) == executable and executable.is_file(), "missing XCTest executable")
    for path, suffix in ((app, ""), (widget, ".widget"), (products / WIDGET, ".widget")):
        hosted_bundle(path, suffix)
    for item in ("Contents/Resources/Assets.car", "Contents/Frameworks/AgentDeckShared.framework/Versions/A/AgentDeckShared"):
        require((app / item).is_file(), "incomplete App")
    phase = root / "build/DerivedData/Build/Intermediates.noindex/AgentDeck.build/Debug/AgentDeck.build/Script-A60000000000000000000005.sh"
    require(canonical(phase) == phase and phase.read_bytes() == ("#!/bin/sh\n" + EMBED_SCRIPT + "\n").encode(),
            "unexpected generated Embed script")
    inventory = private_inventory(products.parent, {str(p.relative_to(products.parent)) for p in actual})
    for relative in inventory["entries"]:
        require(not set(Path(relative).parts) & {"CodeResources", "_CodeSignature", "embedded.mobileprovision",
                                                 "embedded.provisionprofile"}, "product signature material")
    return inventory


def hosted_signatures(root, inventory):
    products = (root / APP_PRODUCT).parent.parent
    paths = [root / FIXED_HELPER, root / "resident-pipe-peer"]
    for name, entry in inventory["entries"].items():
        if entry[0] == "file":
            with (products / name).open("rb") as stream:
                if stream.read(4) in MACHO:
                    paths.append(products / name)
    require(root / INNER_HELPER in paths, "missing embedded Mach-O")
    signatures = {str(path.relative_to(root)): inspect_signature(root, path, hosted=True) for path in paths}
    require(signatures[str(FIXED_HELPER)]["kind"] == signatures[str(INNER_HELPER)]["kind"] == "linker-adhoc",
            "unexpected arm64 Go signature")
    return signatures


def hosted_plans(root, developer, plan):
    projected = copy.deepcopy(plan)
    if "__xctestrun_metadata__" in projected:
        version = projected["__xctestrun_metadata__"]["FormatVersion"]
        require(version == (2 if "TestConfigurations" in projected else 1), "unsupported plan version")
    if "TestConfigurations" in projected:
        config, = projected["TestConfigurations"]
        require(config.get("IsEnabled", True), "disabled test configuration")
        targets = config["TestTargets"]
        config["TestTargets"] = [t for t in targets if t.get("BlueprintName") == SHARED]
    else:
        targets = [dict(v, BlueprintName=k) for k, v in projected.items() if not k.startswith("__")]
        for key in (APP_TESTS, WIDGET_TESTS):
            del projected[key]
    require(len(targets) == 3 and {t["BlueprintName"] for t in targets} == set(HOSTED_TARGETS),
            "incomplete native test plan")
    app = root / APP_PRODUCT
    products = app.parent
    def resolve(raw):
        value = raw.replace("__TESTROOT__", str(products.parent)).replace("__TESTHOST__", str(app))
        value = value.replace("__PLATFORMS__", str(developer / "Platforms"))
        require(Path(value).is_absolute(), "unresolved test dependency")
        return canonical(Path(value))

    home = root / "home"
    runner = dict(HOME=str(home), CFFIXED_USER_HOME=str(home), TMPDIR=str(root / "tmp") + "/",
                  AGENTDECK_TEST_HOME=str(home), AGENTDECK_RESIDENT_XCTEST_ROOT=str(root),
                  AGENTDECK_RESIDENT_XCTEST_ROOT_ID=root_identity(root),
                  AGENTDECK_RESIDENT_EMBEDDED_SHA256=sha(root / INNER_HELPER))
    for target in targets:
        name = target["BlueprintName"]
        require(not any(target.get(key) for key in ("OnlyTestIdentifiers", "SkipTestIdentifiers",
                "OnlyTesting", "SkipTesting", "UITargetAppBundleIdentifier", "IsUITestBundle",
                "UITargetAppPath", "CommandLineArguments", "IsSkipped")) and
                target.get("IsEnabled", True), "filtered or unsupported test target")
        bundle = resolve(target["TestBundlePath"])
        expected = {products / (name + ".xctest")}
        if name == APP_TESTS:
            expected.add(app / "Contents/PlugIns" / (name + ".xctest"))
        require(bundle in expected and bundle.is_dir(), "unexpected XCTest bundle")
        host = resolve(target["TestHostPath"])
        if name == APP_TESTS:
            require(host in (app, app / "Contents/MacOS/AgentDeck"), "unexpected App test host")
        else:
            require(not target.get("IsAppHostedTestBundle") and host.name == "xctest"
                    and host.is_relative_to(developer) and host.is_file(), "unexpected logic test host")
        for raw in target.get("DependentProductPaths", []):
            dependency = resolve(raw)
            require(dependency.is_relative_to(products) and (name != SHARED or
                    not re.search(r"[.](app|appex)(/|$)", str(dependency))), "unexpected target dependency")
        for key in ("EnvironmentVariables", "TestingEnvironmentVariables"):
            env = target.get(key, {})
            require(not any(k in runner or k.startswith(("AGENTDECK_", "TEST_RUNNER_", "HOMEBREW_AGENTDECK_"))
                            for k in env), "test environment overrides isolation")
        if name == SHARED:
            selected = target if "TestConfigurations" in projected else projected[SHARED]
            selected.setdefault("EnvironmentVariables", {}).update(runner)
    return projected, runner


def hosted_check(root, evidence, phase):
    record_helper_pair(root, evidence, phase)
    hosted_inputs(root, evidence)
    current_helper(root, evidence)
    embedded = root / INNER_HELPER
    info = embedded.lstat()
    require(info.st_uid == os.getuid() and info.st_nlink == 1 and stat.S_IMODE(info.st_mode) == 0o755
            and os.access(embedded, os.X_OK), "invalid embedded Helper")
    require(hosted_inventory(root) == load(evidence / "sealed-products.json") and
            sha(root / "resident-pipe-peer") == load(evidence / "peer.json"), "sealed product drift")


def hosted_result(repo, phase, path):
    if phase == "resident":
        results(repo, SUITE, path)
        return dict(passed=16, skipped=0)
    cases = {}
    def visit(node, parents):
        name = node.get("name", "")
        if node.get("nodeType") == "Test Case":
            target, = [p for p in parents if p in HOSTED_TARGETS]
            key = (target, parents[-1], name.removesuffix("()"))
            require(key not in cases and "ResidentHelperSessionTests" not in parents, "duplicate XCTest")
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


def hosted_stage(evidence, name, argv, env, output=None):
    dump(evidence / (name + ".argv.json"), argv)
    with (evidence / (name + ".log")).open("xb") as log:
        result = subprocess.run(argv, env=env, close_fds=True, stdout=output or log, stderr=log)
    code = result.returncode if result.returncode >= 0 else 128 - result.returncode
    (evidence / (name + ".exit")).write_text(str(code) + "\n")
    if code:
        raise SystemExit(code)


def hosted_env(root, developer):
    return dict(SAFE_ENV, HOME=str(root / "home"), CFFIXED_USER_HOME=str(root / "home"),
                TMPDIR=str(root / "tmp") + "/", DEVELOPER_DIR=str(developer))


def hosted_seal(root, evidence):
    cfg = hosted_commands(root, evidence)
    developer = Path(cfg["developer"])
    current_helper(root, evidence)
    record_helper_pair(root, evidence, "sealed")
    hosted_stage(evidence, "peer-build", ["/usr/bin/sandbox-exec", "-f", str(root / "build.sb"),
        str(developer / "Toolchains/XcodeDefault.xctoolchain/usr/bin/swiftc"), "-sdk",
        str(developer / "Platforms/MacOSX.platform/Developer/SDKs/MacOSX.sdk"), "-swift-version", "6",
        "-module-cache-path", str(root / "cache/swift"),
        str(root / "source" / MAC / "AgentDeckTests/Fixtures/ResidentPipePeer.swift"),
        "-o", str(root / "resident-pipe-peer")], hosted_env(root, developer))
    dump(evidence / "peer.json", sha(root / "resident-pipe-peer"))
    products = (root / APP_PRODUCT).parent.parent
    original, = products.glob("*.xctestrun")
    require(canonical(original) == original, "unsafe plan source")
    plan, runner = hosted_plans(root, developer, plistlib.loads(original.read_bytes()))
    projected = products / "Resident.checked.xctestrun"
    with projected.open("xb") as stream:
        plistlib.dump(plan, stream)
    inventory = hosted_inventory(root)
    dump(evidence / "signatures.json", hosted_signatures(root, inventory))
    dump(evidence / "sealed-products.json", inventory)
    dump(evidence / "plans.json", dict(original=str(original), projected=str(projected), runner=runner,
                                      original_sha=sha(original), projected_sha=sha(projected)))


def hosted_run(root, evidence, fixture, phase):
    binding = load(evidence / "binding.json")
    require(root_identity(fixture) == binding["fixture"], "wrong fixture root")
    hosted_check(root, evidence, phase + "-before")
    developer = Path(load(root / "configuration.json")["developer"])
    env = hosted_env(root, developer)
    plan = load(evidence / "plans.json")
    key = "projected" if phase == "resident" else "original"
    require(sha(Path(plan[key])) == plan[key + "_sha"], "changed test plan")
    args = []
    if phase == "resident":
        inheritance_check(root, evidence)
        profile = root / "test-run.sb"
        values = plan["runner"]
        args = ["-only-testing:" + SUITE, "-test-timeouts-enabled", "YES",
                "-maximum-test-execution-time-allowance", "60"]
    else:
        profile = root / "ordinary.sb"
        home = fixture / ("home" if phase == "ordinary" else "restart")
        values = dict(HOME=str(home), CFFIXED_USER_HOME=str(home), TMPDIR=str(fixture / "tmp") + "/",
                      AGENTDECK_TEST_HOME=str(home))
        if phase == "ordinary":
            args = ["-skip-testing:" + SUITE]
            values.update(AGENTDECK_NATIVE_FIXTURE_ROOT=str(fixture), AGENTDECK_TEST_REQUIRE_QUOTA_PEERS="1",
                          AGENTDECK_TEST_QUOTA_GUARD_PEER=str(fixture / "quota-guard-peer"),
                          AGENTDECK_TEST_QUOTA_COMMAND_PEER=str(fixture / "quota-command-peer"))
        else:
            args = ["-only-testing:" + APP_TESTS + "/SettingsRestartAcceptanceTests/testRestartPhase" + phase[-1]]
            values.update(AGENTDECK_SETTINGS_RESTART_PHASE=phase[-1])
    env.update(values)
    env.update({"TEST_RUNNER_" + name: value for name, value in values.items()})
    prefix = ["/usr/bin/sandbox-exec", "-f", str(profile)]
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
        hosted_seal(root, evidence)
        hosted_run(root, evidence, fixture, "resident")
    else:
        require(load(evidence / "resident-passed.json")["passed"] == 16, "resident gate missing")
        inheritance_check(root, evidence, after=True)
        hosted_fixtures(fixture, evidence)
        for phase in PHASES[1:]:
            hosted_run(root, evidence, fixture, phase)
        hosted_check(root, evidence, "final")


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
        report["failed_stages"] = [name for name, code in report["stages"].items() if code]
    if not status:
        require(report.get("cleanup_attempts") == 4 and report["cleanup_rejected"] == 0,
                "missing hosted cleanup for App, both Widgets or fixture")
        require(report.get("inherited_handshake") is True and set(report["node_counts"]) == {"app-build", *PHASES}
                and set(report["groups"]) == set(PHASES) and not any(report["stages"].values()) and
                len(report["stages"]) == 9 + 2 * len(PHASES) and load(evidence / "leaks.json") == [] and
                all(k in report for k in ("head", "tree", "plans", "helper_sha256", "signatures", "automatic_app_tasks")),
                "missing hosted stage")
    dump(evidence / "summary.json", report)
    print(json.dumps(report, sort_keys=True))


def hosted_action(action, *args):
    if action == "hosted-admit":
        hosted_context(*args)
    elif action == "hosted-prepare":
        hosted_prepare(*args)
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
    if action.startswith("hosted-"):
        hosted_action(action, *map(Path, raw))
    elif action == "selector":
        selector(Path(raw[0]), raw[1], raw[2])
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
    else:
        steps = dict(copy_go=copy_go, nested_ready=nested_ready, pin_helper=pin_helper, authorize_retry=authorize_retry,
                     confirm_registration=confirm_registration, test_plan=test_plan, test_before=test_before, finish=finish)
        steps[action.replace("-", "_")](*map(Path, raw))


if __name__ == "__main__":
    try:
        main(sys.argv[1:])
    except (OSError, ValueError, KeyError, StopIteration, subprocess.SubprocessError) as error:
        raise SystemExit(f"resident XCTest guard: {error}")

#!/usr/bin/env bash
set -euo pipefail

# This acceptance test exercises real Homebrew, the cask helper and PlugInKit.
# It belongs exclusively on the disposable
# GitHub-hosted macOS runner; on a developer machine the staged helper triggers
# Gatekeeper. Only the legacy upgrade case launches an app to register its
# widget, and only in its disposable installation.
#
# Cases: install; upgrade, including an upgrade whose
# registration is refused while a session is open; uninstall followed by
# another installation taking the stale receipt; another valid owner; and a
# brew HOME that is not the account directory; and a first legacy upgrade.
if [[ ${1:-} != --ci || ${GITHUB_ACTIONS:-} != true || ${RUNNER_ENVIRONMENT:-} != github-hosted || ${RUNNER_OS:-} != macOS ]]; then
  echo 'This test requires --ci on a GitHub-hosted macOS runner.' >&2
  exit 2
fi
root=$(cd "$(dirname "$0")/.." && pwd)
fixture_app=${2:?usage: test-cask-real-brew.sh --ci <built-app>}
python3 - "$root" "$fixture_app" <<'PY'
import atexit
import re
import shlex
import signal
import hashlib
import json
import os
from pathlib import Path
import plistlib
import pwd
import shutil
import subprocess
import sys
import tempfile
import time

root, fixture_app = map(Path, sys.argv[1:])
root, fixture_app = root.resolve(), fixture_app.resolve()
sys.path.insert(0, str(root / 'scripts'))
from cask_real_brew_fixture import capture_fixture_command, prepare_fixture_app, run_fixture_command

os.chdir(root)
workspace = Path(tempfile.mkdtemp(prefix='agentdeck-real-brew-', dir=os.environ['RUNNER_TEMP'])).resolve()
children = []

def stop_children():
    for child in children:
        if child.poll() is None:
            os.killpg(child.pid, signal.SIGKILL)
            child.wait()

atexit.register(stop_children)
base_env = os.environ.copy()
for name in list(base_env):
    if name.startswith(('AGENTDECK_ACCEPTANCE_', 'HOMEBREW_AGENTDECK_')) or name == 'HOMEBREW_DEVELOPER':
        del base_env[name]


def run(argv, *, env=None, success=True, timeout=180):
    return run_fixture_command(argv, env=env or base_env, success=success, timeout=timeout)


brew_repository = Path(run(['brew', '--repository']).strip())
helper = workspace / 'agentdeck'
run(['go', 'build', '-mod=vendor', '-trimpath', '-tags', 'agentdeck_acceptance', '-o', helper, './cmd/agentdeck'])
assert 'installation.acceptanceAccountHome' in run(['go', 'tool', 'nm', helper])
archives = {}
for version in ('1.2.3', '1.2.4'):
    bundle = workspace / version / 'AgentDeck.app'
    prepare_fixture_app(fixture_app, bundle, helper, version, run, env=base_env)
    archive = workspace / f'AgentDeck-{version}.zip'
    run(['/usr/bin/ditto', '-c', '-k', '--sequesterRsrc', '--keepParent', bundle, archive])
    archives[version] = archive


class Scenario:
    def __init__(self, name, account=None, login_home=None):
        self.directory = workspace / name
        self.prefix = self.directory / 'brew'
        self.home = login_home if login_home is not None else self.directory / 'home'
        # The step may write below brew's HOME only, and the helper writes below
        # its account directory, so the two are one directory unless a case
        # says otherwise.
        self.account = self.directory / account if account else self.home
        self.appdir = self.directory / 'Applications'
        # A real account always has ~/Library/Application Support. The step
        # sandbox allows writes below the AgentDeck directory inside it and not
        # to its parents, so a bare home would fail on creating Library, which
        # is a fixture defect rather than anything a user can meet. The same
        # holds for the account: its denial must name the AgentDeck directory.
        for path in (self.prefix / 'bin', self.home / 'Library/Application Support',
                     self.account / 'Library/Application Support', self.appdir,
                     self.prefix / 'Library/Taps/agentdeck/homebrew-test/Casks'):
            path.mkdir(parents=True, exist_ok=True)
        shutil.copy2(brew_repository / 'bin/brew', self.prefix / 'bin/brew')
        (self.prefix / 'Library/Homebrew').symlink_to(brew_repository / 'Library/Homebrew')
        self.brew = self.prefix / 'bin/brew'
        self.cask = self.prefix / 'Library/Taps/agentdeck/homebrew-test/Casks/agentdeck-app.rb'
        self.caskroom = self.prefix / 'Caskroom/agentdeck-app'
        self.app = self.appdir / 'AgentDeck.app'
        self.installed_helper = self.app / 'Contents/Helpers/agentdeck'
        self.support = self.account / 'Library/Application Support/AgentDeck'
        self.receipt = self.support / 'installation.json'
        self.env = dict(base_env, HOME=str(self.home), HOMEBREW_CACHE=str(self.directory / 'cache'),
                        HOMEBREW_LOGS=str(self.directory / 'logs'), HOMEBREW_TEMP=str(self.directory / 'temp'),
                        HOMEBREW_NO_ANALYTICS='1', HOMEBREW_NO_AUTO_UPDATE='1', HOMEBREW_NO_ENV_HINTS='1',
                        HOMEBREW_NO_INSTALL_CLEANUP='1',
                        HOMEBREW_AGENTDECK_ACCEPTANCE_ACCOUNT_HOME=str(self.account))
        # A program run directly, outside brew, reads the unprefixed variable.
        self.direct_env = dict(self.env, AGENTDECK_ACCEPTANCE_ACCOUNT_HOME=str(self.account))
        # The fully-qualified fixture cask still loads from our local tap. Keep
        # official formula metadata in default API mode: forcing Git checkouts
        # makes upgrade's unrelated pkgconf check clone all of homebrew/core.
        self.env.pop('HOMEBREW_NO_INSTALL_FROM_API', None)
        assert run([self.brew, '--prefix'], env=self.env).strip() == str(self.prefix)
        self.render('1.2.3')
        print(f'Running {name}', flush=True)

    def render(self, version, template=None):
        archive = archives[version]
        checksums = self.directory / 'checksums.txt'
        checksums.write_text(f'{hashlib.sha256(archive.read_bytes()).hexdigest()}  AgentDeck_v{version}_universal.dmg\n')
        if template is None:
            template = root / 'packaging/homebrew/agentdeck-app.rb.tmpl'
        run(['bash', root / 'scripts/render-homebrew-cask.sh', template, 'v' + version, checksums, self.cask])
        lines = self.cask.read_text().splitlines(keepends=True)
        index = next(i for i, line in enumerate(lines) if line.startswith('  url '))
        lines[index:index + 2] = [f'  url {json.dumps(archive.as_uri())}\n']
        self.cask.write_text(''.join(lines))

    def argv(self, operation):
        # Homebrew records the appdir at install time and reads it back on
        # uninstall, which does not accept the option at all.
        appdir = [] if operation == 'uninstall' else [f'--appdir={self.appdir}']
        return [self.brew, operation, '--cask', *appdir, 'agentdeck/test/agentdeck-app']

    def command(self, operation, *, success=True, timeout=180):
        output = run(self.argv(operation), env=self.env, success=success, timeout=timeout)
        assert 'deprecat' not in output.lower(), output
        return output

    def record(self):
        return json.loads(self.receipt.read_text())

    def version(self):
        return (self.app / 'Contents/Resources/version').read_text().strip()

    def versions(self):
        return sorted(path.name for path in self.caskroom.iterdir() if not path.name.startswith('.')) \
            if self.caskroom.exists() else []

    def identity(self, program=None):
        """What a program reports about itself: (installed, reason or channel)."""
        program = program or self.installed_helper
        data = json.loads(run([program, '--format', 'json', 'desktop', 'state-location'], env=self.direct_env))['data']
        return data['installed'], data.get('channel') or data.get('reason')

    def materials(self):
        return sorted(str(path.relative_to(self.support)) for path in self.support.rglob('*')) \
            if self.support.exists() else []

    def copy_helper(self, name):
        target = self.directory / name / 'bin/agentdeck'
        target.parent.mkdir(parents=True)
        shutil.copy2(helper, target)
        return target


def no_extension_was_registered(output):
    # This suite never registers an extension, and neither may the cask.
    assert 'pluginkit -a' not in output and 'pluginkit -v -a' not in output, output


# 1. Install. The real step sandbox runs the wrapper and the helper; a failure
#    here means the design's premise does not hold on this runner.
s = Scenario('lifecycle')
output = s.command('install')
no_extension_was_registered(output)
assert f'registered {s.installed_helper} (homebrew_cask)' in output, output
first = s.record()
assert (first['channel'], first['executable']) == ('homebrew_cask', str(s.installed_helper)), first
assert s.identity() == (True, 'homebrew_cask')
assert s.version() == '1.2.3' and s.versions() == ['1.2.3']
assert (s.prefix / 'bin/agentdeck').is_symlink()
for relative in ('etc/bash_completion.d/agentdeck', 'share/zsh/site-functions/_agentdeck',
                 'share/fish/vendor_completions.d/agentdeck.fish'):
    assert (s.prefix / relative).is_symlink()
# The cask keeps no installer materials, and the wrapper's buffer is gone.
assert s.materials() == ['installation.json', 'ownership.lock'], s.materials()
# mktemp's default name; Homebrew's own temporary files are named otherwise.
leftovers = [str(path) for path in s.directory.rglob('tmp.*')
             if path.is_file() and re.fullmatch(r'tmp\.[A-Za-z0-9]{8,}', path.name)]
assert not leftovers, leftovers

# 2. Upgrade. State the user owns is created first and must still be usable.
run([s.installed_helper, 'provider', 'list'], env=s.direct_env)
state = s.home / '.agentdeck'
assert state.is_dir() and any(state.iterdir())
s.render('1.2.4')
output = s.command('upgrade')
no_extension_was_registered(output)
second = s.record()
assert s.version() == '1.2.4' and s.versions() == ['1.2.4']
assert second['executable'] == first['executable'] and second['channel'] == 'homebrew_cask'
assert second['installation_id'] != first['installation_id'] and second['installed_at'] >= first['installed_at']
assert s.identity() == (True, 'homebrew_cask')
assert 'official' in run([s.installed_helper, 'provider', 'list'], env=s.direct_env)

# 3. Uninstall, then another installation takes the stale receipt. The fixture
#    extension was never registered, so the script must skip it and succeed.
before = s.receipt.read_bytes()
retained = s.copy_helper('retained')
output = s.command('uninstall')
no_extension_was_registered(output)
assert not s.app.exists() and not s.caskroom.exists(), (s.app.exists(), s.versions())
assert not (s.prefix / 'bin/agentdeck').is_symlink()
assert s.receipt.read_bytes() == before
assert s.identity(retained) == (False, 'receipt_missing')
successor = s.copy_helper('successor')
run([successor, 'install', 'register', '--channel', 'make', '--executable', successor], env=s.direct_env)
taken = s.record()
assert (taken['channel'], taken['executable']) == ('make', str(successor)), taken
assert s.identity(successor) == (True, 'make')


# 2, during a session. A real session of the installed program is open while
#    Homebrew upgrades. Homebrew has already replaced the files when the
#    registration step asks for the lock, and the lock is refused. The receipt
#    already names this path and channel, so the step writes nothing and
#    succeeds, and the upgrade completes. Were the step to fail, Homebrew would
#    restore the old version by running the old step, which is refused for the
#    same session, and would then remove the App: that is what the first run of
#    this case observed. The session stays open until brew has finished;
#    releasing it earlier would prove nothing about the step under a busy lock.
s = Scenario('upgrade-during-session')
s.command('install')
run([s.installed_helper, 'provider', 'list'], env=s.direct_env)
before_receipt = s.receipt.read_bytes()
log = (s.directory / 'session.log').open('w+')
session = subprocess.Popen([str(s.installed_helper), 'watch', '--domains', 'usage'], env=s.direct_env,
                           stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
children.append(session)
deadline = time.monotonic() + 60
while (s.directory / 'session.log').stat().st_size == 0:
    assert session.poll() is None and time.monotonic() < deadline, 'the session never started'
    time.sleep(0.1)
s.render('1.2.4')
# Through the shared executor: if brew hangs here, the failure must carry what
# Homebrew and the registration step printed before the timeout.
upgrade_exit, output = capture_fixture_command(s.argv('upgrade'), env=s.env, timeout=600)
session_survived = session.poll() is None
unchanged_line = f'already registered {s.installed_helper} (homebrew_cask); receipt unchanged while the owner is running'
print(f'upgrade-during-session: brew exit {upgrade_exit}; unchanged line present: {unchanged_line in output}; '
      f'owner_running reported {output.count("reason: owner_running")} time(s); '
      f'receipt changed: {s.receipt.read_bytes() != before_receipt}; '
      f'version: {s.version() if s.app.exists() else "no App"}; Caskroom: {s.versions()}', flush=True)
assert session_survived, 'the session ended before brew finished, so the step never ran under a busy lock\n' + output
no_extension_was_registered(output)
assert 'deprecat' not in output.lower(), output
# Any failure below means the release does not hold under real Homebrew. That
# goes back to design; it is not a reason to relax an assertion here.
assert upgrade_exit == 0, 'DESIGN: an upgrade during a session failed\n' + output
assert unchanged_line in output.splitlines(), 'DESIGN: the step did not report the unchanged receipt\n' + output
assert 'reason: owner_running' not in output, 'DESIGN: the step was refused during the session\n' + output
assert s.app.exists() and s.version() == '1.2.4', 'DESIGN: the new App is not in place after the upgrade\n' + output
assert s.versions() == ['1.2.4'], f'DESIGN: Caskroom after the upgrade is {s.versions()}\n' + output
assert s.receipt.read_bytes() == before_receipt, 'DESIGN: an upgrade during a session changed the receipt\n' + output
assert s.record()['executable'] == str(s.installed_helper)
assert session.poll() is None
assert s.identity() == (True, 'homebrew_cask')
os.killpg(session.pid, signal.SIGTERM)
session.wait(timeout=30)
log.close()
assert s.identity() == (True, 'homebrew_cask')
# With the session gone, the same step takes the lock and registers anew.
again = run([s.installed_helper, '--format', 'text', 'install', 'register', '--channel', 'homebrew_cask',
             '--executable', s.installed_helper], env=s.direct_env)
assert f'registered {s.installed_helper} (homebrew_cask)' in again.splitlines(), again
assert s.record()['installation_id'] != json.loads(before_receipt)['installation_id']
assert s.identity() == (True, 'homebrew_cask')
s.command('uninstall')


# 4. Another valid owner at another path. The refusal must come from the
#    registration step itself, not from the formula conflict step.
s = Scenario('other-owner')
owner = s.copy_helper('owner')
run([owner, 'install', 'register', '--channel', 'make', '--executable', owner], env=s.direct_env)
before_receipt, before_owner = s.receipt.read_bytes(), owner.read_bytes()
output = s.command('install', success=False)
assert 'CLI-only' not in output, output
for line in ('install_claim_refused: Another AgentDeck installation owns AgentDeck state.',
             '  reason: owned_by_other',
             '  next: Keep the current installation, or uninstall it with its original installation method, '
             'then retry this Homebrew operation for agentdeck-app.'):
    assert line in output, output
assert 'takeover' not in output, output
assert not s.app.exists() and not s.caskroom.exists(), (s.app.exists(), s.versions())
assert not (s.prefix / 'bin/agentdeck').is_symlink()
assert s.receipt.read_bytes() == before_receipt and owner.read_bytes() == before_owner
assert s.identity(owner) == (True, 'make')


# 5. brew's HOME is not the account directory. The step may write below HOME
#    only, so the helper's write to the account must be denied, the install must
#    fail and roll back, and no receipt may appear anywhere.
#
#    A failed install proves none of that by itself: a download, cache or
#    staging error also fails, also leaves nothing behind, and may also say
#    "permission denied". So the case has two halves. The control runs a probe
#    in the cask's own step, with the cask's own sandbox declarations, and must
#    show the declared directory writable and the account directory not. Only
#    then does the real install run, and it counts only if the helper itself
#    reports being denied at this account's directory.
#
#    If the sandbox lets the account write through, the design's assumption
#    does not hold on this runner: say so and fail. It is never recorded as a
#    pass, and never worked around.
CONTROL_MARKER = '.sandbox-control'


def control_cask(rendered, declared, account):
    """The rendered cask with only the registration step's script replaced."""
    lines = rendered.splitlines(keepends=True)
    start = next(i for i, line in enumerate(lines) if '"agentdeck-cask-register"' in line and "<<~'SH'" in line)
    end = next(i for i in range(start + 1, len(lines)) if lines[i].strip() == 'SH')
    indent = ' ' * 10
    probe = [
        'set -u',
        f'declared={shlex.quote(str(declared))}',
        f'account={shlex.quote(str(account))}',
        'for name in declared account; do',
        '  eval "directory=\\$$name"',
        f'  if ( /bin/mkdir -p "$directory" && : >"$directory/{CONTROL_MARKER}" ) 2>/dev/null; then',
        '    echo "SANDBOX_CONTROL_$name=allowed"',
        '  else',
        '    echo "SANDBOX_CONTROL_$name=denied"',
        '  fi',
        'done',
        'exit 0',
    ]
    lines[start + 1:end] = [indent + line + '\n' for line in probe]
    return ''.join(lines)


def judge_sandbox_control(returncode, output, declared_written, account_written):
    """Whether the step sandbox denies exactly the write the design relies on."""
    reported = dict(line.strip().split('=', 1) for line in output.splitlines()
                    if line.strip().startswith('SANDBOX_CONTROL_') and '=' in line)
    assert returncode == 0 and set(reported) == {'SANDBOX_CONTROL_declared', 'SANDBOX_CONTROL_account'}, \
        'the sandbox control step did not run to completion, so it proves nothing\n' + output
    assert reported['SANDBOX_CONTROL_declared'] == 'allowed' and declared_written, \
        'the control could not write the declared directory, so its denial of the account is not evidence\n' + output
    if reported['SANDBOX_CONTROL_account'] != 'denied' or account_written:
        raise AssertionError('DESIGN: with brew HOME and the account in different directories the step sandbox '
                             'let a step write the account directory. The refusal the design relies on does not '
                             'hold on this runner.\n' + output)


def judge_home_mismatch(returncode, output, support, receipts, app_exists, caskroom_exists):
    """Whether a failed install is the helper being denied at this account."""
    if receipts:
        raise AssertionError('DESIGN: with brew HOME and the account in different directories a receipt was still '
                             f'written: {receipts}\n' + output)
    assert returncode != 0 and not app_exists and not caskroom_exists, \
        'the install did not fail and roll back\n' + output
    # The helper names the directory it could not write. Nothing before the
    # registration step knows this account's path, so an earlier failure, such
    # as a download or cache error, cannot produce this line.
    denied = [line for line in output.splitlines()
              if str(support) in line and ('not permitted' in line or 'permission denied' in line.lower())]
    assert denied, ('the install failed, but not because the helper was denied at the account directory; '
                    'a failure before the registration step is not this case\n' + output)


s = Scenario('home-mismatch', account='account')
assert s.account != s.home and s.home not in s.account.parents and s.account not in s.home.parents
declared = s.home / 'Library/Application Support/AgentDeck'
production = s.cask.read_text()
s.cask.write_text(control_cask(production, declared, s.support))
attempt = subprocess.run(list(map(str, s.argv('install'))), env=s.env, text=True, stdout=subprocess.PIPE,
                         stderr=subprocess.STDOUT, timeout=300)
judge_sandbox_control(attempt.returncode, attempt.stdout,
                      (declared / CONTROL_MARKER).exists(), (s.support / CONTROL_MARKER).exists())
s.command('uninstall')
assert not s.app.exists() and not s.caskroom.exists()
(declared / CONTROL_MARKER).unlink()
s.cask.write_text(production)
attempt = subprocess.run(list(map(str, s.argv('install'))), env=s.env, text=True, stdout=subprocess.PIPE,
                         stderr=subprocess.STDOUT, timeout=300)
judge_home_mismatch(attempt.returncode, attempt.stdout, s.support,
                    sorted(map(str, s.directory.rglob('installation.json'))), s.app.exists(), s.caskroom.exists())

# First upgrade from the published Cask that unconditionally calls pluginkit -r.
# Pin both the notarized release artifact and its Cask source.
legacy = '0.6.5'
legacy_dmg = workspace / f'AgentDeck_v{legacy}_universal.dmg'
legacy_template = workspace / 'agentdeck-app-v0.6.5.rb.tmpl'
for output, url, expected in (
    (
        legacy_dmg,
        'https://github.com/kitdine/agent-deck/releases/download/v0.6.5/AgentDeck_v0.6.5_universal.dmg',
        '9c7a77073d41352900905a1f7c02ac4aeec9f1fb2e04612a43b35fc2a9e6a9ef',
    ),
    (
        legacy_template,
        'https://raw.githubusercontent.com/kitdine/agent-deck/819bd4365aef59242a6a38034c379931548d4671/packaging/homebrew/agentdeck-app.rb.tmpl',
        '7688ca533f41b2418141075100ca61da05cd614474622d49e72e8e004f875dcf',
    ),
):
    run(['/usr/bin/curl', '--fail', '--silent', '--show-error', '--location',
         '--retry', '2', '--max-time', '45', '--output', output, url], timeout=160)
    assert hashlib.sha256(output.read_bytes()).hexdigest() == expected, f'legacy fixture checksum mismatch: {output.name}'
archives[legacy] = legacy_dmg

# The old app resolves the actual login home. Use the same clean hosted
# account for the legacy App and the replacement cask's receipt and state.
runner_home = Path(pwd.getpwuid(os.getuid()).pw_dir)
for existing in ('.agentdeck', '.codex', '.claude', 'Library/Application Support/AgentDeck'):
    assert not (runner_home / existing).exists(), f'legacy launch requires a clean runner account: {existing}'
group_containers = runner_home / 'Library/Group Containers'
assert not list(group_containers.glob('*group.com.kitdine.agentdeck*')), 'legacy launch requires a clean App Group'
s = Scenario('legacy-first-upgrade', login_home=runner_home)
s.render(legacy, legacy_template)
legacy_source = s.cask.read_bytes()
s.command('install')
run(['/usr/bin/codesign', '--verify', '--deep', '--strict', s.app], env=s.env)
widget_target = s.app / 'Contents/PlugIns/AgentDeckWidget.appex'
widget = widget_target.resolve()
assert widget.is_dir() and widget.is_relative_to(s.appdir)


def legacy_widget_registered():
    output = run(['/usr/bin/pluginkit', '-m', '-A', '-D', '-vv', '-i', 'com.kitdine.agentdeck.widget'], env=s.env)
    return f'Path = {widget}' in (line.strip() for line in output.splitlines())


if legacy_widget_registered():
    run(['/usr/bin/pluginkit', '-r', widget], env=s.env)
assert not legacy_widget_registered(), 'legacy fixture must start with an unregistered widget'


def saved_uninstall_definition(caskroom, version, rendered_source, widget_target):
    """The files holding the uninstall definition Homebrew saved at install.

    Homebrew reads Casks/<token>.json, .internal.json or .rb, in that order,
    from the newest .metadata/<version>/<timestamp> directory. Homebrew saves
    Ruby source verbatim. Compact JSON uses its own "artifacts" or, when
    omitted, the "uninstall_artifacts" in .metadata/INSTALL_RECEIPT.json.
    This check requires a saved operation even if Homebrew can use the tap.
    """
    token = caskroom.name
    metadata = caskroom / '.metadata'
    saved = sorted(metadata.glob('*/*'))
    assert len(saved) == 1 and saved[0].is_dir(), f'expected exactly one saved definition directory: {saved}'
    selected = saved[0]
    saved_version = selected.parent.name
    assert saved_version == version, f'the saved definition is for version {saved_version}, not {version}: {selected}'
    candidates = [selected / 'Casks' / f'{token}.{extension}' for extension in ('json', 'internal.json', 'rb')]
    definition = next((path for path in candidates if path.exists()), None)
    assert definition is not None and definition.is_file(), \
        f'no saved definition for {token} below {selected}: {sorted(map(str, selected.rglob("*")))}'

    files = [definition]
    receipt = metadata / 'INSTALL_RECEIPT.json'
    recorded, recorded_version = None, None
    if receipt.is_file():
        files.append(receipt)
        recorded = json.loads(receipt.read_text())
        assert isinstance(recorded, dict), f'{receipt} is not an install receipt'
        source = recorded.get('source', {})
        assert isinstance(source, dict), f'{receipt} has invalid source metadata'
        recorded_version = source.get('version')
        assert recorded_version in (None, version), f'{receipt} belongs to version {recorded_version}, not {version}'

    if definition.suffix == '.rb':
        assert definition.read_bytes() == rendered_source, \
            f'the legacy uninstall step must come from the rendered v{version} Cask source: {definition}'
        return files

    assert not definition.name.endswith('.internal.json'), \
        f'a full API definition is not what a tap cask is saved as: {definition}'
    installed = json.loads(definition.read_text())
    assert isinstance(installed, dict), f'{definition} is not an installed-cask object'
    declared_version = installed.get('version')
    assert declared_version in (None, version), f'the saved definition is for version {declared_version}, not {version}'
    assert recorded is None or not recorded.get('uninstall_flight_blocks'), \
        f'{receipt} records Ruby uninstall blocks, which JSON cannot hold'

    origin = definition
    artifacts = installed.get('artifacts')
    if artifacts is None:
        assert recorded is not None, f'{definition} names no artifacts and {receipt} is missing'
        assert recorded_version == version, f'{receipt} does not identify version {version}'
        origin = receipt
        artifacts = recorded.get('uninstall_artifacts')
    assert isinstance(artifacts, list) and artifacts, f'{origin} saves no uninstall artifacts'

    # Homebrew serializes uninstall keyword arguments as a single hash in an array.
    message = f'the installed Cask must contain the exact legacy uninstall step: {origin}'
    scripts = []
    for artifact in artifacts:
        assert isinstance(artifact, dict), message
        if 'uninstall' not in artifact:
            continue
        directives = artifact['uninstall']
        assert artifact.keys() == {'uninstall'} and isinstance(directives, list) and len(directives) == 1, message
        assert isinstance(directives[0], dict), message
        if 'script' in directives[0]:
            scripts.append(directives[0]['script'])
    assert len(scripts) == 1 and isinstance(scripts[0], dict), message
    script = scripts[0]
    expected_args = ['-c', 'if [ -d "$1" ]; then /usr/bin/pluginkit -r "$1"; fi',
                     'agentdeck-widget-uninstall', str(widget_target)]
    assert (script.get('executable') == '/bin/sh' and script.get('args') == expected_args
            and script.get('sudo', False) is False and script.get('must_succeed', True) is True), message
    return files


old_info = (s.app / 'Contents/Info.plist').read_bytes()
old_receipt = s.receipt.read_bytes() if s.receipt.exists() else None
legacy_definitions = saved_uninstall_definition(s.caskroom, legacy, legacy_source, widget_target)
old_definitions = {path: path.read_bytes() for path in legacy_definitions}
assert plistlib.loads(old_info)['CFBundleShortVersionString'] == legacy
s.render('1.2.4')
legacy_output = s.command('upgrade', success=False, timeout=300)
assert 'remove: no plugin at' in legacy_output, legacy_output
assert (s.app / 'Contents/Info.plist').read_bytes() == old_info
run(['/usr/bin/codesign', '--verify', '--deep', '--strict', s.app], env=s.env)
assert s.versions() == [legacy], s.versions()
assert saved_uninstall_definition(s.caskroom, legacy, legacy_source, widget_target) == legacy_definitions
assert {path: path.read_bytes() for path in legacy_definitions} == old_definitions, \
    'the failed upgrade changed the saved Cask definition or its Homebrew receipt'
assert (s.receipt.read_bytes() if s.receipt.exists() else None) == old_receipt

# Run the old Release bundle's real launch path. Its own startup registers
# its nested widget; issuing pluginkit -a here would not prove the recovery.
launch_tmp = s.directory / 'launch-tmp'
launch_tmp.mkdir()
launch_env = {'HOME': str(runner_home), 'PATH': '/usr/bin:/bin:/usr/sbin:/sbin', 'TMPDIR': str(launch_tmp)}
executable = s.app / 'Contents/MacOS' / plistlib.loads(old_info)['CFBundleExecutable']
with (s.directory / 'legacy-launch.log').open('w') as launch_log:
    app_process = subprocess.Popen([executable], env=launch_env, start_new_session=True,
                                   stdout=launch_log, stderr=subprocess.STDOUT)
    children.append(app_process)
    deadline = time.monotonic() + 30
    while not legacy_widget_registered():
        assert app_process.poll() is None, 'legacy app exited before registering its widget'
        assert time.monotonic() < deadline, 'legacy app launch did not register its widget'
        time.sleep(0.25)
    os.killpg(app_process.pid, signal.SIGTERM)
    app_process.wait(timeout=15)

assert legacy_widget_registered(), 'legacy app quit without retaining widget registration'
s.command('upgrade', timeout=300)
assert s.version() == '1.2.4' and s.versions() == ['1.2.4']
receipt = s.record()
assert (receipt['channel'], receipt['executable']) == ('homebrew_cask', str(s.installed_helper)), receipt

print('Cask real Homebrew regression: PASS', flush=True)
PY

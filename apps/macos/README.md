# AgentDeck macOS foundation

`AgentDeck.xcodeproj` is the canonical Apple project. It builds a macOS 26
menu-bar host that imports `AgentDeckShared` and embeds only the same-build
`agentdeck` helper at `AgentDeck.app/Contents/Helpers/agentdeck`.

The local identifiers are deliberately non-secret defaults:

- App: `com.kitdine.agentdeck`
- App Group: `N2FZ2FNRTU.group.com.kitdine.agentdeck`
- Reserved Widget extension: `com.kitdine.agentdeck.widget`
- Developer Team: `N2FZ2FNRTU`

The identifiers and Developer Team are non-secret build inputs. Signing private
keys, notarization credentials, and release configuration remain outside the
repository.

Use the focused shared-layer tests without reading any real AgentDeck or client
state. With full Xcode this runs the XCTest target; Command Line Tools run the
same fixture cases through the Foundation-only verifier:

```bash
make test-macos-app
```

An unsigned local application build requires a full Xcode installation. It
builds a local Go helper, disables code signing, and verifies that the result
contains that helper:

```bash
make build-macos-app
```

For Debug development with real state, use Run in the shared Xcode scheme or
explicitly set `AGENTDECK_ALLOW_DEBUG_REAL_STATE=1` when launching the Debug binary.
XCTest and acceptance launches use an isolated `AGENTDECK_TEST_HOME`.

The shared types decode the canonical synthetic fixtures in
`desktop/fixtures/v1`; the App Group projection deliberately omits session IDs,
project names, models, timestamps, recovery commands, and all credentials.
`DesktopLogger` emits only fixed classifications, never helper output or
snapshot content.

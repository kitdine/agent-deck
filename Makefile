GO ?= go
GOCACHE ?= /private/tmp/agent-deck-go-build
GOMODCACHE ?= /private/tmp/agent-deck-go-mod
GO_TEST_RUNNER := scripts/run-go-test.sh
GO_TEST_TIMEOUT ?= 20m
GO_RACE_PACKAGES ?= ./...
DIST_DIR ?= dist
PACKAGE := ./cmd/agentdeck
ARM64_MAX_BYTES ?= 26214400
BUILDINFO_PACKAGE := github.com/kitdine/agent-deck/internal/buildinfo
VERSION_TAG := $(shell git describe --tags --abbrev=0 2>/dev/null || echo v0.0.0)
VERSION_SUFFIX := $(shell if git describe --exact-match --tags HEAD >/dev/null 2>&1 && git diff --quiet && git diff --cached --quiet; then echo ""; else echo "-dev"; fi)
VERSION ?= $(VERSION_TAG)$(VERSION_SUFFIX)
COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
BRANCH ?= $(shell git rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u '+%Y-%m-%d %H:%M:%S')
BUILD_LDFLAGS := -X "$(BUILDINFO_PACKAGE).Version=$(VERSION)"
BUILD_LDFLAGS += -X "$(BUILDINFO_PACKAGE).Commit=$(COMMIT)"
BUILD_LDFLAGS += -X "$(BUILDINFO_PACKAGE).Branch=$(BRANCH)"
BUILD_LDFLAGS += -X "$(BUILDINFO_PACKAGE).BuildTime=$(BUILD_TIME)"
APP_VERSION ?= $(patsubst v%,%,$(VERSION_TAG))
APP_BUILD_NUMBER ?=
MACOS_APP ?= apps/macos/build/DerivedData/Build/Products/Release/AgentDeck.app
PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
DATADIR ?= $(PREFIX)/share/agentdeck
FORCE ?= 0
TAKEOVER ?= 0
APPDIR ?= /Applications
BIN_LINK ?= /usr/local/bin/agentdeck
COMPLETION_SHELL ?= auto
COMPLETION_RC ?=

.PHONY: build build-all release-tag release-archive check-arm64-size check-go-test-runner check-install check-ownership-acceptance check-privacy check-release-distribution check-whitespace install uninstall install-macos-app uninstall-macos-app release-verify clean test test-race vet verify prices-regen check-prices-reproducible test-macos-app build-macos-app build-macos-release package-macos-app check-widget-sandbox check-desktop-refresh-integration check-macos-distribution check-macos-widget-acceptance

.PHONY: release-artifact-verify

build:
	mkdir -p $(DIST_DIR)
	env GOCACHE=$(GOCACHE) GOMODCACHE=$(GOMODCACHE) $(GO) build -mod=vendor -trimpath -ldflags='$(BUILD_LDFLAGS)' -o $(DIST_DIR)/agentdeck $(PACKAGE)

# Release binaries link with -s -w so the archived artifact is the stripped
# binary the size gate measures; no post-link strip diverges ship from gate.
build-all:
	mkdir -p $(DIST_DIR)
	env GOCACHE=$(GOCACHE) GOMODCACHE=$(GOMODCACHE) GOOS=darwin GOARCH=arm64 $(GO) build -mod=vendor -tags=agentdeck_release -trimpath -ldflags='-s -w $(BUILD_LDFLAGS)' -o $(DIST_DIR)/agentdeck_darwin_arm64 $(PACKAGE)
	env GOCACHE=$(GOCACHE) GOMODCACHE=$(GOMODCACHE) GOOS=darwin GOARCH=amd64 $(GO) build -mod=vendor -tags=agentdeck_release -trimpath -ldflags='-s -w $(BUILD_LDFLAGS)' -o $(DIST_DIR)/agentdeck_darwin_amd64 $(PACKAGE)

release-tag:
	@test -n "$(TAG)" || { echo "TAG is required" >&2; exit 2; }
	@test -n "$(RELEASE_NOTES)" || { echo "RELEASE_NOTES is required" >&2; exit 2; }
	bash scripts/create-release-tag.sh "$(TAG)" "$(RELEASE_NOTES)"

release-archive: build-all
	bash scripts/release-archive.sh "$(DIST_DIR)" "$(VERSION)"

release-artifact-verify: release-archive
	bash scripts/verify-release-artifacts.sh "$(DIST_DIR)" "$(VERSION)" "$(COMMIT)"

# Measures the exact arm64 binary release-archive packages, so the gate covers
# the shipped artifact rather than a separately stripped build.
check-arm64-size: build-all
	test $$(wc -c < $(DIST_DIR)/agentdeck_darwin_arm64) -le $(ARM64_MAX_BYTES)

test:
	env GOCACHE=$(GOCACHE) GO_TEST_BIN=$(GO) $(GO_TEST_RUNNER) -timeout=$(GO_TEST_TIMEOUT) ./...

# Race-instrumented SQLite suites compete heavily for runner resources. The
# CLI package can take more than 50 minutes to run its full race suite.
ifneq ($(filter ./... ./cmd/... $(PACKAGE) github.com/kitdine/agent-deck/cmd/agentdeck,$(GO_RACE_PACKAGES)),)
GO_RACE_TIMEOUT ?= 75m
else
GO_RACE_TIMEOUT ?= 30m
endif

test-race:
	env GOCACHE=$(GOCACHE) GO_TEST_BIN=$(GO) $(GO_TEST_RUNNER) -race -p 1 -timeout=$(GO_RACE_TIMEOUT) $(GO_RACE_PACKAGES)

test-macos-app:
	bash scripts/test-macos-app.sh

build-macos-app:
	bash scripts/build-macos-app.sh

# The universal release candidate. It consumes build-all's binaries so the App,
# its embedded helper, and the CLI archives carry one version and one commit.
build-macos-release: build-all
	AGENTDECK_APP_CONFIGURATION=Release AGENTDECK_APP_VERSION="$(APP_VERSION)" \
		AGENTDECK_APP_BUILD_NUMBER="$(APP_BUILD_NUMBER)" \
		AGENTDECK_DIST_DIR="$(DIST_DIR)" bash scripts/build-macos-app.sh

# Signs, assembles, and (unless skipped) notarizes the built candidate. It
# publishes nothing; a real identity and notarization profile are supplied by
# the separately authorized release workflow, never by this target's defaults.
package-macos-app:
	bash scripts/package-macos-app.sh "$(MACOS_APP)" "$(VERSION)" "$(DIST_DIR)"

.PHONY: check-ci-docs-tools check-opencode-hooks check-opencode-hooks-e2e
check-ci-docs-tools:
	python3 -m unittest discover -s scripts/ci -p '*_test.py'
	python3 -m unittest discover -s scripts/hooks -p '*_test.py'

check-opencode-hooks:
	node --test scripts/hooks/opencode-beads.test.mjs

# Opt-in: requires an installed OpenCode V2 CLI. Uses a private server and
# loopback model/Beads fixtures, never the user's service or task store.
check-opencode-hooks-e2e:
	python3 scripts/hooks/opencode-beads-e2e.py

check-go-test-runner:
	bash scripts/test-run-go-test.sh

vet:
	env GOCACHE=$(GOCACHE) $(GO) vet -mod=vendor ./...

# Regenerate and verify the bundled catalog from the checked-in models.dev
# snapshot. Both commands work offline.
prices-regen:
	env GOCACHE=$(GOCACHE) GOMODCACHE=$(GOMODCACHE) $(GO) run -mod=vendor ./tools/genprices

check-prices-reproducible:
	env GOCACHE=$(GOCACHE) GOMODCACHE=$(GOMODCACHE) $(GO) run -mod=vendor ./tools/genprices -check

.PHONY: verify-without-race release-verify-without-race
verify-without-race: check-whitespace check-go-test-runner test vet

verify: verify-without-race test-race

install: build
	@PREFIX="$(PREFIX)" BINDIR="$(BINDIR)" DATADIR="$(DATADIR)" FORCE="$(FORCE)" TAKEOVER="$(TAKEOVER)" COMPLETION_SHELL="$(COMPLETION_SHELL)" COMPLETION_RC="$(COMPLETION_RC)" bash scripts/manage-install.sh install "$(DIST_DIR)/agentdeck"

uninstall:
	@PREFIX="$(PREFIX)" BINDIR="$(BINDIR)" DATADIR="$(DATADIR)" bash scripts/manage-install.sh uninstall

# Installs the already built MACOS_APP (ad-hoc signed, no hardened runtime) as
# the owner of AgentDeck state. Quit any installed AgentDeck.app first; a
# running owner makes registration fail with owner_running.
install-macos-app:
	@APPDIR="$(APPDIR)" BIN_LINK="$(BIN_LINK)" FORCE="$(FORCE)" TAKEOVER="$(TAKEOVER)" bash scripts/install-local-app.sh install "$(MACOS_APP)"

uninstall-macos-app:
	@APPDIR="$(APPDIR)" BIN_LINK="$(BIN_LINK)" bash scripts/install-local-app.sh uninstall

check-install:
	bash scripts/check-installation-resolver.sh
	bash scripts/test-install.sh
	bash scripts/test-install-local-app.sh
	bash scripts/test-unregister-macos-bundles.sh
	bash scripts/test-completion-install.sh
	bash scripts/test-shell-integration-acceptance.sh

# Cross-surface ownership acceptance in a temporary account. Its access barrier
# is sandbox-exec, which cannot nest: run it outside any outer sandbox.
check-ownership-acceptance:
	bash scripts/test-ownership-acceptance-environment.sh

check-privacy:
	@bash scripts/check-privacy.sh
	@bash scripts/test-check-privacy.sh

# The static half of the widget's privacy proof. It is a gate rather than a
# one-off, so it runs from the aggregate release check and not only from the
# task that wrote it. The runtime half is a manual macOS acceptance step.
check-widget-sandbox:
	@bash scripts/check-widget-sandbox.sh

check-desktop-refresh-integration:
	@bash scripts/check-desktop-refresh-integration.sh

# Offline stand-ins for the Debug-only Widget acceptance host and its
# registration check. A stub pluginkit and an in-memory host replace every
# native service: no desktop session, signing identity, bundle registration or
# real container is used. The real host (scripts/run-macos-widget-acceptance.sh)
# is never run here.
check-macos-widget-acceptance:
	bash scripts/test-macos-widget-registration.sh
	python3 -I -B scripts/test-macos-widget-acceptance.py

# Scans tracked and untracked content, not a diff, so a violation already
# committed stays visible instead of only surfacing in diffs that touch it.
check-whitespace:
	@bash scripts/check-whitespace.sh

# The topic-document audit is NOT a make target. It is a documentation-workflow
# tool that reads only docs/topics/** and participates in documentation CI,
# not product build or release paths. Run it directly:
# `bash scripts/check-topic-docs.sh`; see docs/documentation-workflow.md.

check-release-distribution:
	bash scripts/test-release-distribution.sh
	bash scripts/test-release-preflight.sh

# The appcast toolchain test fetches only the pinned Sparkle release archive.
# Keep that setup separate from ordinary product and offline fixture tests.
.PHONY: check-macos-appcast
check-macos-appcast:
	bash scripts/test-render-appcast.sh

# Desktop distribution, in isolation: cask rendering, Homebrew's acceptance of
# the rendered cask, signing order, the notarization and stapling invocations,
# artifact assembly, Formula-to-Cask migration, and mutual exclusion. Reaches no
# Apple service or published tap and leaves no installation behind. It requires
# Homebrew twice: the load check creates and removes a throwaway tap inside the
# local prefix, while the migration check runs `brew install --cask` inside a
# fully temporary prefix and verifies that a preflight refusal rolls back. Both
# fail when `brew` is absent rather than skipping Homebrew's own verdict.
check-macos-distribution: check-macos-appcast
	python3 -B scripts/test-macos-distribution-cleanup.py
	bash scripts/test-macos-distribution.sh
	bash scripts/test-cask-migration.sh

release-verify-without-race: verify-without-race build-all check-arm64-size check-install check-privacy check-widget-sandbox check-macos-widget-acceptance check-release-distribution check-macos-distribution

release-verify: release-verify-without-race test-race

clean:
	rm -rf $(DIST_DIR)

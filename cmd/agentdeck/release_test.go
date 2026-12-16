package main

import (
	"bytes"
	"errors"
	"go/build"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNetworkImportsAreLimitedToPriceUpdateAndLocalScanTransport(t *testing.T) {
	root := filepath.Join("..", "..")
	if err := auditNetworkImports(root); err != nil {
		t.Fatal(err)
	}
}

func TestNetworkImportAuditSkipsUntrackedEditorState(t *testing.T) {
	root := t.TempDir()
	editorState := filepath.Join(root, ".vscode")
	if err := os.Mkdir(editorState, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(editorState, "settings.json"), []byte("private editor state"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(editorState, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(editorState, 0700) })
	if err := auditNetworkImports(root); err != nil {
		t.Fatalf("network import audit accessed editor state: %v", err)
	}
}

func TestNetworkImportAuditRequiresExclusiveBuildTagForAcceptanceFixture(t *testing.T) {
	writeFixture := func(t *testing.T, content string) (string, string) {
		t.Helper()
		root := t.TempDir()
		target := filepath.Join(root, "cmd", "agentdeck", "acceptance_freshness.go")
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return root, target
	}

	t.Run("accepts pricingacceptance tagged net/http", func(t *testing.T) {
		root, target := writeFixture(t, "//go:build pricingacceptance\n\npackage main\n\nimport _ \"net/http\"\n")
		if err := auditNetworkImports(root); err != nil {
			t.Fatalf("expected tagged acceptance fixture to pass: %v", err)
		}
		if ok, err := matchFileRequiresBuildTag(target, "pricingacceptance"); err != nil || !ok {
			t.Fatalf("matchFileRequiresBuildTag = (%v, %v), want (true, nil)", ok, err)
		}
		if ok, err := constraintRequiresBuildTag(target, "pricingacceptance"); err != nil || !ok {
			t.Fatalf("constraintRequiresBuildTag = (%v, %v), want (true, nil)", ok, err)
		}
	})

	for _, tc := range []struct {
		name            string
		content         string
		checkMatchFile  bool
		checkConstraint bool
	}{
		{
			name:            "rejects missing build constraint",
			content:         "package main\n\nimport _ \"net/http\"\n",
			checkMatchFile:  true,
			checkConstraint: true,
		},
		{
			name:            "rejects disjunctive constraint admitting default build",
			content:         "//go:build pricingacceptance || darwin\n\npackage main\n\nimport _ \"net/http\"\n",
			checkConstraint: true,
		},
		{
			name:            "rejects cross-OS disjunctive constraint",
			content:         "//go:build pricingacceptance || linux\n\npackage main\n\nimport _ \"net/http\"\n",
			checkConstraint: true,
		},
		{
			name:            "rejects wrong tag",
			content:         "//go:build othertag\n\npackage main\n\nimport _ \"net/http\"\n",
			checkMatchFile:  true,
			checkConstraint: true,
		},
		{
			name:            "rejects negated required tag",
			content:         "//go:build !pricingacceptance\n\npackage main\n\nimport _ \"net/http\"\n",
			checkMatchFile:  true,
			checkConstraint: true,
		},
		{
			name:            "rejects multiple go:build lines",
			content:         "//go:build pricingacceptance\n//go:build darwin\n\npackage main\n\nimport _ \"net/http\"\n",
			checkMatchFile:  true,
			checkConstraint: true,
		},
		{
			// Reverse order of the case above: a "last line wins" overwrite would
			// leave the accepted tag as the surviving expression, so only an explicit
			// duplicate check at the expression level rejects it.
			name:            "rejects multiple go:build lines in reverse order",
			content:         "//go:build darwin\n//go:build pricingacceptance\n\npackage main\n\nimport _ \"net/http\"\n",
			checkMatchFile:  true,
			checkConstraint: true,
		},
		{
			name:            "rejects invalid go:build expression",
			content:         "//go:build pricingacceptance && (\n\npackage main\n\nimport _ \"net/http\"\n",
			checkMatchFile:  true,
			checkConstraint: true,
		},
		{
			name:            "rejects block-comment-wrapped go:build line",
			content:         "/*\n//go:build pricingacceptance\n*/\n\npackage main\n\nimport _ \"net/http\"\n",
			checkMatchFile:  true,
			checkConstraint: true,
		},
		{
			name:           "rejects constraint no supported platform can satisfy",
			content:        "//go:build pricingacceptance && linux && darwin\n\npackage main\n\nimport _ \"net/http\"\n",
			checkMatchFile: true,
		},
		{
			name:           "rejects constraint that also requires the ignore tag",
			content:        "//go:build pricingacceptance && ignore\n\npackage main\n\nimport _ \"net/http\"\n",
			checkMatchFile: true,
		},
		{
			name:            "rejects disjunction with negated GOOS list",
			content:         "//go:build pricingacceptance || !(darwin || linux || windows)\n\npackage main\n\nimport _ \"net/http\"\n",
			checkConstraint: true,
		},
		{
			name:            "rejects disjunction with negated amd64",
			content:         "//go:build pricingacceptance || !amd64\n\npackage main\n\nimport _ \"net/http\"\n",
			checkConstraint: true,
		},
		{
			name:            "rejects disjunction with negated arm64",
			content:         "//go:build pricingacceptance || !arm64\n\npackage main\n\nimport _ \"net/http\"\n",
			checkConstraint: true,
		},
		{
			name:            "rejects disjunction with negated cgo",
			content:         "//go:build pricingacceptance || !cgo\n\npackage main\n\nimport _ \"net/http\"\n",
			checkConstraint: true,
		},
		{
			name:            "rejects parenthesized disjunctive conjunct",
			content:         "//go:build (pricingacceptance || darwin) && linux\n\npackage main\n\nimport _ \"net/http\"\n",
			checkConstraint: true,
		},
		{
			name:    "rejects raw net import even with tag",
			content: "//go:build pricingacceptance\n\npackage main\n\nimport _ \"net\"\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, target := writeFixture(t, tc.content)
			if err := auditNetworkImports(root); err == nil {
				t.Fatalf("expected audit failure for %s", tc.name)
			}
			if tc.checkMatchFile {
				if ok, err := matchFileRequiresBuildTag(target, "pricingacceptance"); err == nil && ok {
					t.Fatalf("expected matchFileRequiresBuildTag to reject %s", tc.name)
				}
			}
			if tc.checkConstraint {
				if ok, err := constraintRequiresBuildTag(target, "pricingacceptance"); err == nil && ok {
					t.Fatalf("expected constraintRequiresBuildTag to reject %s", tc.name)
				}
			}
		})
	}
}

// The MatchFile stage is the only one that sees file names, so it is pinned
// here independently of the //go:build expression check. Verdicts were
// confirmed with `go list -tags pricingacceptance` under GOOS=darwin, linux and
// windows: the tagged file is built only on its own GOOS, and a file whose name
// starts with "_" is never built. Accepting any single supported GOOS keeps
// these GOOS-only verdicts identical on macOS and Linux hosts; GOARCH and cgo
// are left to the host here, and the syntactic expression check is what keeps
// the default-exclusion verdict host-independent.
func TestNetworkImportBuildTagMatchFileIsHostIndependent(t *testing.T) {
	const header = "package main\n\nimport _ \"net/http\"\n"
	for _, tc := range []struct {
		name       string
		fileName   string
		constraint string
		wantMatch  bool
	}{
		{"accepts single required tag", "acceptance_freshness.go", "//go:build pricingacceptance\n\n", true},
		{"accepts tag with darwin on every host", "acceptance_freshness.go", "//go:build pricingacceptance && darwin\n\n", true},
		{"accepts tag with linux on every host", "acceptance_freshness.go", "//go:build pricingacceptance && linux\n\n", true},
		{"accepts windows-only file name on every host", "acceptance_freshness_windows.go", "//go:build pricingacceptance\n\n", true},
		{"accepts linux-only file name on every host", "acceptance_freshness_linux.go", "//go:build pricingacceptance\n\n", true},
		{"rejects leading underscore file name the toolchain never builds", "_acceptance_freshness.go", "//go:build pricingacceptance\n\n", false},
		{"rejects leading dot file name the toolchain never builds", ".acceptance_freshness.go", "//go:build pricingacceptance\n\n", false},
		{"rejects constraint no supported platform satisfies", "acceptance_freshness.go", "//go:build pricingacceptance && linux && darwin\n\n", false},
		{"rejects file admitted by the default build on one platform", "acceptance_freshness.go", "//go:build pricingacceptance || windows\n\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.fileName)
			if err := os.WriteFile(path, []byte(tc.constraint+header), 0600); err != nil {
				t.Fatal(err)
			}
			ok, err := matchFileRequiresBuildTag(path, "pricingacceptance")
			if err != nil || ok != tc.wantMatch {
				t.Fatalf("matchFileRequiresBuildTag = (%v, %v), want (%v, nil)", ok, err, tc.wantMatch)
			}
			// The combined verdict follows MatchFile whenever the expression
			// check alone would accept, so a MatchFile-only rejection still fails.
			combined, err := fileRequiresBuildTag(path, "pricingacceptance")
			if err != nil || combined != tc.wantMatch {
				t.Fatalf("fileRequiresBuildTag = (%v, %v), want (%v, nil)", combined, err, tc.wantMatch)
			}
		})
	}
}

// The expression check is pure syntax, so it is pinned on parsed expressions
// alone: no file name, GOOS, GOARCH or cgo value of the host is consulted.
func TestNetworkImportBuildConstraintRequiresTopLevelConjunction(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want bool
	}{
		{"pricingacceptance", true},
		{"pricingacceptance && darwin", true},
		{"pricingacceptance && !amd64", true},
		{"darwin && (cgo && pricingacceptance)", true},
		{"(pricingacceptance || darwin) && pricingacceptance", true},
		{"pricingacceptance || !(darwin || linux || windows)", false},
		{"pricingacceptance || !amd64", false},
		{"pricingacceptance || !arm64", false},
		{"pricingacceptance || !cgo", false},
		{"pricingacceptance || darwin", false},
		{"(pricingacceptance || darwin) && linux", false},
		{"!pricingacceptance", false},
		{"!(!pricingacceptance)", false},
		{"pricingacceptance_other && darwin", false},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			expr, err := constraint.Parse("//go:build " + tc.expr)
			if err != nil {
				t.Fatal(err)
			}
			if got := conjunctionRequiresTag(expr, "pricingacceptance"); got != tc.want {
				t.Fatalf("conjunctionRequiresTag(%q) = %v, want %v", tc.expr, got, tc.want)
			}
		})
	}
}

func auditNetworkImports(root string) error {
	// The telemetry receiver binds only 127.0.0.1 and sends nothing; the
	// development-only mock producer posts only to that loopback receiver.
	allowed := map[string]map[string]bool{
		filepath.Clean(filepath.Join(root, "internal", "usage", "price_update.go")):      {"net/http": true},
		filepath.Clean(filepath.Join(root, "internal", "scanruntime", "scanruntime.go")): {"net": true},
		filepath.Clean(filepath.Join(root, "internal", "telemetry", "receiver.go")):      {"net": true, "net/http": true},
		filepath.Clean(filepath.Join(root, "cmd", "agentdeck-perf", "otel.go")):          {"net/http": true},
	}
	// Acceptance-only fixtures may construct in-memory net/http transports,
	// but only while a //go:build constraint keeps them out of default builds.
	buildConstrainedAllowed := map[string]struct {
		imports     map[string]bool
		requiredTag string
	}{
		filepath.Clean(filepath.Join(root, "cmd", "agentdeck", "acceptance_freshness.go")): {
			imports:     map[string]bool{"net/http": true},
			requiredTag: "pricingacceptance",
		},
	}
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && filepath.Clean(path) == filepath.Join(root, ".vscode") {
			return filepath.SkipDir
		}
		if entry.IsDir() || (!strings.HasPrefix(path, filepath.Join(root, "cmd")+string(os.PathSeparator)) && !strings.HasPrefix(path, filepath.Join(root, "internal")+string(os.PathSeparator))) || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		cleanPath := filepath.Clean(path)
		for _, imported := range file.Imports {
			name := strings.Trim(imported.Path.Value, "\"")
			if name == "net" || name == "net/http" {
				if allowed[cleanPath][name] {
					continue
				}
				if rule, ok := buildConstrainedAllowed[cleanPath]; ok && rule.imports[name] {
					okTag, err := fileRequiresBuildTag(cleanPath, rule.requiredTag)
					if err != nil {
						return err
					}
					if okTag {
						continue
					}
				}
				return &networkImportError{path: path, name: name}
			}
		}
		return nil
	})
}

// fileRequiresBuildTag combines two checks, both failing closed on errors.
// MatchFile covers file names and buildability; the syntactic //go:build
// check (conjunctionRequiresTag) is what guarantees, independently of the
// host, that no default build on any GOOS, GOARCH or cgo setting includes the
// file, which MatchFile alone cannot because it evaluates negated GOARCH/cgo
// tags (e.g. "pricingacceptance || !arm64") only for the host's values.
func fileRequiresBuildTag(path, requiredTag string) (bool, error) {
	matched, err := matchFileRequiresBuildTag(path, requiredTag)
	if err != nil || !matched {
		return false, err
	}
	return constraintRequiresBuildTag(path, requiredTag)
}

// acceptanceGOOS lists the platforms the audit evaluates, so its verdict never
// depends on which host (macOS developer machine or Linux CI) runs it.
var acceptanceGOOS = []string{"darwin", "linux", "windows"}

// matchFileRequiresBuildTag uses go/build's MatchFile (file-name suffixes,
// leading-underscore/dot exclusion, //go:build and // +build) on every
// platform in acceptanceGOOS. The file must be excluded from the default
// build on all of them, and included once requiredTag is set on at least one,
// so "pricingacceptance && darwin" is accepted on every host while a file no
// platform can ever build is rejected. GOARCH and cgo still come from the
// host's build.Default, so this stage alone is not host-independent; the
// default-exclusion guarantee rests on conjunctionRequiresTag.
func matchFileRequiresBuildTag(path, requiredTag string) (bool, error) {
	dir, name := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	includedWithTag := false
	for _, goos := range acceptanceGOOS {
		defaultCtx := build.Default
		defaultCtx.GOOS = goos
		defaultCtx.BuildTags = nil
		defaultMatch, err := defaultCtx.MatchFile(dir, name)
		if err != nil || defaultMatch {
			return false, nil
		}
		taggedCtx := defaultCtx
		taggedCtx.BuildTags = []string{requiredTag}
		taggedMatch, err := taggedCtx.MatchFile(dir, name)
		if err != nil {
			return false, nil
		}
		includedWithTag = includedWithTag || taggedMatch
	}
	return includedWithTag, nil
}

func constraintRequiresBuildTag(path, requiredTag string) (bool, error) {
	fset := token.NewFileSet()
	parsedFile, err := parser.ParseFile(fset, path, nil, parser.PackageClauseOnly|parser.ParseComments)
	if err != nil {
		return false, err
	}
	var expr constraint.Expr
	for _, group := range parsedFile.Comments {
		if group.Pos() >= parsedFile.Package {
			break
		}
		for _, comment := range group.List {
			if comment.Pos() >= parsedFile.Package {
				break
			}
			// Go's lexer distinguishes /*...*/ block comments from //... line comments,
			// so a //go:build line wrapped in a block comment never matches IsGoBuild.
			if !constraint.IsGoBuild(comment.Text) {
				continue
			}
			if expr != nil {
				return false, nil
			}
			parsed, err := constraint.Parse(comment.Text)
			if err != nil {
				return false, nil
			}
			expr = parsed
		}
	}
	if expr == nil {
		return false, nil
	}
	return conjunctionRequiresTag(expr, requiredTag), nil
}

// conjunctionRequiresTag is a purely syntactic check: expr must be a top-level
// && conjunction (a single tag counts) with requiredTag as a positive
// conjunct. Such an expression is false whenever requiredTag is unset, for
// every GOOS, GOARCH, cgo setting and other tag, so the default build always
// excludes the file and the verdict cannot depend on the host. Every other
// shape (top-level ||, a negated or parenthesized disjunctive conjunct,
// !requiredTag) is rejected even when it might happen to be safe.
func conjunctionRequiresTag(expr constraint.Expr, requiredTag string) bool {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		return e.Tag == requiredTag
	case *constraint.AndExpr:
		return conjunctionRequiresTag(e.X, requiredTag) || conjunctionRequiresTag(e.Y, requiredTag)
	default:
		return false
	}
}

func TestPrivacyGateScansRepositoryAndGeneratedArtifacts(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "check-privacy.sh"))
	if err != nil {
		t.Fatal(err)
	}
	secret := "sk-" + "abcdefghijklmnopqrstuvwx"
	for _, test := range []struct {
		name    string
		path    string
		tracked bool
	}{
		{name: "tracked", path: "tracked.txt", tracked: true},
		{name: "untracked non-ignored", path: "untracked.txt"},
		{name: "database", path: "state/agentdeck.sqlite3"},
		{name: "backup", path: "backups/portable.adb"},
		{name: "fixture", path: "testdata/fixture.json"},
		{name: "captured output", path: "test-output/captured.log"},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := initPrivacyTestRepository(t)
			path := filepath.Join(repository, test.path)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(secret), 0600); err != nil {
				t.Fatal(err)
			}
			if test.tracked {
				runTestGit(t, repository, "add", test.path)
			}
			command := exec.Command("bash", script)
			command.Dir = repository
			output, err := command.CombinedOutput()
			if err == nil || !bytes.Contains(output, []byte(test.path)) {
				t.Fatalf("privacy gate accepted %s secret: err=%v output=%q", test.name, err, output)
			}
			if bytes.Contains(output, []byte(secret)) {
				t.Fatalf("privacy gate exposed matched content for %s: %q", test.name, output)
			}
		})
	}

	t.Run("ignored file", func(t *testing.T) {
		repository := initPrivacyTestRepository(t)
		if err := os.WriteFile(filepath.Join(repository, ".gitignore"), []byte("ignored.txt\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repository, "ignored.txt"), []byte(secret), 0600); err != nil {
			t.Fatal(err)
		}
		command := exec.Command("bash", script)
		command.Dir = repository
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("privacy gate scanned ignored file: %v: %s", err, output)
		}
	})

	t.Run("untracked editor state", func(t *testing.T) {
		repository := initPrivacyTestRepository(t)
		path := filepath.Join(repository, ".vscode", "settings.json")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(secret), 0000); err != nil {
			t.Fatal(err)
		}
		command := exec.Command("bash", script)
		command.Dir = repository
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("privacy gate accessed untracked editor state: %v: %s", err, output)
		}
	})

	t.Run("tracked editor state", func(t *testing.T) {
		repository := initPrivacyTestRepository(t)
		path := filepath.Join(repository, ".vscode", "settings.json")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(secret), 0600); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, repository, "add", ".vscode/settings.json")
		command := exec.Command("bash", script)
		command.Dir = repository
		output, err := command.CombinedOutput()
		if err == nil || !bytes.Contains(output, []byte(".vscode/settings.json")) {
			t.Fatalf("privacy gate accepted tracked editor-state secret: err=%v output=%q", err, output)
		}
	})

	t.Run("deleted tracked file", func(t *testing.T) {
		repository := initPrivacyTestRepository(t)
		path := filepath.Join(repository, "removed.txt")
		if err := os.WriteFile(path, []byte("synthetic public content"), 0600); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, repository, "add", "removed.txt")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		command := exec.Command("bash", script)
		command.Dir = repository
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("privacy gate rejected a deleted tracked file: %v: %s", err, output)
		}
	})
}

func TestPrivacyGateFailsClosed(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "check-privacy.sh"))
	if err != nil {
		t.Fatal(err)
	}

	t.Run("scanner failure", func(t *testing.T) {
		repository := initPrivacyTestRepository(t)
		if err := os.WriteFile(filepath.Join(repository, "tracked.txt"), []byte("synthetic private content"), 0600); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, repository, "add", "tracked.txt")
		bin := filepath.Join(t.TempDir(), "bin")
		if err := os.MkdirAll(bin, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bin, "grep"), []byte("#!/bin/sh\nexit 2\n"), 0700); err != nil {
			t.Fatal(err)
		}
		command := exec.Command("bash", script)
		command.Dir = repository
		command.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		output, err := command.CombinedOutput()
		assertPrivacyGateFailure(t, err, output, "privacy scan failed: unable to inspect repository files")
	})

	t.Run("git enumeration failure", func(t *testing.T) {
		command := exec.Command("bash", script)
		command.Dir = t.TempDir()
		output, err := command.CombinedOutput()
		assertPrivacyGateFailure(t, err, output, "privacy scan failed: unable to enumerate repository files")
	})
}

func assertPrivacyGateFailure(t *testing.T, err error, output []byte, diagnostic string) {
	t.Helper()
	var exitError *exec.ExitError
	if !errors.As(err, &exitError) || exitError.ExitCode() != 2 {
		t.Fatalf("privacy gate error = %v, output=%q; want exit 2", err, output)
	}
	if string(bytes.TrimSpace(output)) != diagnostic {
		t.Fatalf("privacy gate diagnostic = %q, want %q", output, diagnostic)
	}
	if bytes.Contains(output, []byte("synthetic private content")) {
		t.Fatalf("privacy gate diagnostic exposed file content: %q", output)
	}
}

func initPrivacyTestRepository(t *testing.T) string {
	t.Helper()
	repository := t.TempDir()
	runTestGit(t, repository, "init", "--quiet")
	return repository
}

func runTestGit(t *testing.T, repository string, args ...string) {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = repository
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
}

type networkImportError struct{ path, name string }

func (e *networkImportError) Error() string {
	return "network import outside explicit price update: " + e.path + " imports " + e.name
}

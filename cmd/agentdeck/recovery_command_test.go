package main

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/provider"
	"github.com/kitdine/agent-deck/internal/store"
)

type recoveryFixture struct {
	t           *testing.T
	state, home string
	provider    string
	codexConfig string
}

// newRecoveryFixture adds one Codex provider under an isolated HOME and state
// directory. Its name needs quoting, as a real one may.
func newRecoveryFixture(t *testing.T) recoveryFixture {
	t.Helper()
	root := t.TempDir()
	fixture := recoveryFixture{t: t, state: filepath.Join(root, "state"), home: filepath.Join(root, "home"), provider: "my relay"}
	fixture.codexConfig = filepath.Join(fixture.home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(fixture.codexConfig), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", fixture.home)
	oldHome := userHomeDir
	userHomeDir = func() (string, error) { return fixture.home, nil }
	t.Cleanup(func() { userHomeDir = oldHome })
	fixture.write(fixture.codexConfig, "model = 'keep'\n")
	fixture.run("secret\n", "provider", "add", fixture.provider, "--endpoint", "https://relay.example", "--clients", "codex")
	return fixture
}

func (f recoveryFixture) run(stdin string, args ...string) string {
	f.t.Helper()
	var output, diagnostics bytes.Buffer
	if exit := execute(append([]string{"--state-dir", f.state}, args...), strings.NewReader(stdin), &output, &diagnostics); exit != 0 {
		f.t.Fatalf("agentdeck %v: exit %d: %s", args, exit, diagnostics.String())
	}
	return output.String()
}

func (f recoveryFixture) check(name string) (status, recovery, code string) {
	f.t.Helper()
	var envelope struct {
		Data struct {
			Checks []struct {
				Name     string `json:"name"`
				Status   string `json:"status"`
				Code     string `json:"code"`
				Recovery string `json:"recovery_command"`
			} `json:"checks"`
		} `json:"data"`
	}
	output := f.run("", "--format", "json", "doctor")
	if err := json.Unmarshal([]byte(output), &envelope); err != nil {
		f.t.Fatal(err)
	}
	for _, check := range envelope.Data.Checks {
		if check.Name == name {
			return check.Status, check.Recovery, check.Code
		}
	}
	f.t.Fatalf("no %s check in %s", name, output)
	return "", "", ""
}

// paste runs a recovery line the way a user would: a shell splits it.
func (f recoveryFixture) paste(line, stdin string) {
	f.t.Helper()
	output, err := exec.Command("/bin/sh", "-c", `set -- `+line+`; printf '%s\n' "$@"`).Output()
	if err != nil {
		f.t.Fatalf("shell rejected %q: %v", line, err)
	}
	words := strings.Split(strings.TrimRight(string(output), "\n"), "\n")
	if words[0] != "agentdeck" {
		f.t.Fatalf("recovery is not an agentdeck command: %q", line)
	}
	f.run(stdin, words[1:]...)
}

func (f recoveryFixture) database(mutate func(context.Context, *store.Store) error) {
	f.t.Helper()
	ctx := context.Background()
	database, err := store.Open(ctx, f.state)
	if err != nil {
		f.t.Fatal(err)
	}
	defer database.Close()
	if err := mutate(ctx, database); err != nil {
		f.t.Fatal(err)
	}
}

func (f recoveryFixture) write(path, contents string) {
	f.t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f recoveryFixture) useViaHeadroom() {
	f.t.Helper()
	f.run("", "provider", "set-wrapper", f.provider, "--url", "https://wrapper.example", "--kind", "headroom")
	f.run("", "provider", "use", f.provider, "--via", "--no-shell-setup")
}

func TestDoctorRecoveryCommandsRunAsPasted(t *testing.T) {
	for _, scenario := range []struct {
		name, check, code string
		arrange           func(recoveryFixture)
		stdin, command    string
	}{
		{name: "missing project gate", check: "project_attribution_gate", code: "project_attribution_gate_missing", command: "agentdeck provider use 'my relay' --client codex --credential default --via", arrange: func(f recoveryFixture) {
			f.useViaHeadroom()
			if err := os.Remove(provider.ProjectAttributionGatePath(f.state)); err != nil {
				f.t.Fatal(err)
			}
		}},
		// Only the Claude selection still requires the gate.
		{name: "missing project gate behind another client", check: "project_attribution_gate", code: "project_attribution_gate_missing", command: "agentdeck provider use claude-relay --client claude --credential default --via", arrange: func(f recoveryFixture) {
			claude := filepath.Join(f.home, ".claude", "settings.json")
			if err := os.MkdirAll(filepath.Dir(claude), 0o700); err != nil {
				f.t.Fatal(err)
			}
			f.write(claude, "{}\n")
			f.run("", "provider", "use", f.provider)
			f.run("secret\n", "provider", "add", "claude-relay", "--endpoint", "https://claude.example", "--clients", "claude")
			f.run("", "provider", "set-wrapper", "claude-relay", "--url", "https://wrapper.example", "--kind", "headroom")
			f.run("", "provider", "use", "claude-relay", "--via", "--no-shell-setup")
			if err := os.Remove(provider.ProjectAttributionGatePath(f.state)); err != nil {
				f.t.Fatal(err)
			}
		}},
		{name: "stale project gate", check: "project_attribution_gate", code: "project_attribution_gate_stale", command: "agentdeck provider use 'my relay' --client codex --credential default", arrange: func(f recoveryFixture) {
			f.run("", "provider", "use", f.provider)
			f.write(provider.ProjectAttributionGatePath(f.state), "")
		}},
		{name: "drifted configuration", check: "provider_configuration", code: "provider_config_drift", command: "agentdeck provider use 'my relay' --client codex --credential default", arrange: func(f recoveryFixture) {
			f.run("", "provider", "use", f.provider)
			f.write(f.codexConfig, "model = 'mine'\n")
		}},
		{name: "drifted official selection", check: "provider_configuration", code: "provider_config_drift", command: "agentdeck provider use official --client codex", arrange: func(f recoveryFixture) {
			f.run("", "provider", "use", "official", "--client", "codex")
			f.write(f.codexConfig, "model_provider = 'custom'\n[model_providers.custom]\nbase_url = 'https://elsewhere.example/v1'\n")
		}},
		{name: "lost credential value", check: "provider_credentials", code: "credential_missing", stdin: "replacement\n", command: "agentdeck credential update 'my relay' --credential default --rotate", arrange: func(f recoveryFixture) {
			f.database(func(ctx context.Context, database *store.Store) error {
				_, err := database.Exec(ctx, `DELETE FROM credential_secrets`)
				return err
			})
		}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f := newRecoveryFixture(t)
			scenario.arrange(f)
			_, recovery, code := f.check(scenario.check)
			if code != scenario.code || recovery != scenario.command {
				t.Fatalf("%s: code %q recovery %q, want %q", scenario.check, code, recovery, scenario.command)
			}
			if text := f.run("", "doctor"); !strings.Contains(text, "  recovery: "+recovery+"\n") {
				t.Fatalf("text report does not give %q:\n%s", recovery, text)
			}
			f.paste(recovery, scenario.stdin)
			if status, after, code := f.check(scenario.check); status != "ok" {
				t.Fatalf("after %q the check is %s %q %q", recovery, status, code, after)
			}
		})
	}
}

func TestDoctorGivesWordsWhereItCannotGiveACommand(t *testing.T) {
	for _, scenario := range []struct {
		name, check, code string
		arrange           func(recoveryFixture)
	}{
		{name: "unreadable project gate", check: "project_attribution_gate", code: "project_attribution_gate_unreadable", arrange: func(f recoveryFixture) {
			if err := os.Mkdir(provider.ProjectAttributionGatePath(f.state), 0o700); err != nil {
				f.t.Fatal(err)
			}
		}},
		{name: "stale gate with nothing selected", check: "project_attribution_gate", code: "project_attribution_gate_stale", arrange: func(f recoveryFixture) {
			f.write(provider.ProjectAttributionGatePath(f.state), "")
		}},
		{name: "removed configuration", check: "provider_configuration", code: "provider_config_drift", arrange: func(f recoveryFixture) {
			f.run("", "provider", "use", f.provider)
			if err := os.Remove(f.codexConfig); err != nil {
				f.t.Fatal(err)
			}
		}},
		{name: "unparsable configuration", check: "provider_configuration", code: "provider_config_drift", arrange: func(f recoveryFixture) {
			f.run("", "provider", "use", f.provider)
			f.write(f.codexConfig, "not = = toml\n")
		}},
		// The stored ciphertext belongs to another key: neither saving a new
		// value nor switching would succeed.
		{name: "lost value under another key", check: "provider_credentials", code: "credential_missing", arrange: func(f recoveryFixture) {
			f.run("second\n", "credential", "add", f.provider, "--credential", "second", "--endpoint", "https://relay.example", "--clients", "codex")
			f.database(func(ctx context.Context, database *store.Store) error {
				if _, err := database.Exec(ctx, `DELETE FROM credential_secrets WHERE credential_id=(SELECT id FROM provider_credentials WHERE name='default')`); err != nil {
					return err
				}
				_, err := database.Exec(ctx, `UPDATE credential_secrets SET key_id='another-machine'`)
				return err
			})
		}},
		{name: "drift under another key", check: "provider_configuration", code: "provider_config_drift", arrange: func(f recoveryFixture) {
			f.run("", "provider", "use", f.provider)
			f.write(f.codexConfig, "model = 'mine'\n")
			f.database(func(ctx context.Context, database *store.Store) error {
				_, err := database.Exec(ctx, `UPDATE credential_secrets SET key_id='another-machine'`)
				return err
			})
		}},
		{name: "provider without a credential", check: "provider_credentials", code: "credential_missing", arrange: func(f recoveryFixture) {
			f.run("", "credential", "remove", f.provider)
		}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f := newRecoveryFixture(t)
			scenario.arrange(f)
			_, recovery, code := f.check(scenario.check)
			if code != scenario.code || recovery != "" {
				t.Fatalf("%s: code %q recovery %q, want no command", scenario.check, code, recovery)
			}
			lines := strings.Split(f.run("", "doctor"), "\n")
			for index, line := range lines {
				if strings.HasPrefix(line, scenario.check+": ") {
					if index+1 >= len(lines) || !strings.HasPrefix(lines[index+1], "  next: ") {
						t.Fatalf("%s is not followed by next: %q", scenario.check, lines)
					}
					return
				}
			}
			t.Fatalf("no %s line in %q", scenario.check, lines)
		})
	}
}

// Every command literal doctor and extension diagnosis can hand out must be a
// runnable command line: a known command with its arguments and required flags.
// A literal in a recovery field that is not a command fails too.
func TestEveryRecoveryCommandLiteralParses(t *testing.T) {
	literals := map[string]string{}
	for _, directory := range []string{"../../internal/doctor", "../../internal/extension"} {
		files, err := filepath.Glob(filepath.Join(directory, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			text := func(expression ast.Expr) (string, bool) {
				literal, ok := expression.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					return "", false
				}
				value, err := strconv.Unquote(literal.Value)
				return value, err == nil && value != ""
			}
			isRecovery := func(expression ast.Expr) bool {
				switch name := expression.(type) {
				case *ast.Ident:
					return name.Name == "Recovery" || name.Name == "RecoveryCommand"
				case *ast.SelectorExpr:
					return name.Sel.Name == "Recovery" || name.Sel.Name == "RecoveryCommand"
				}
				return false
			}
			ast.Inspect(file, func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.KeyValueExpr:
					if command, ok := text(value.Value); ok && isRecovery(value.Key) {
						literals[command] = path
					}
				case *ast.AssignStmt:
					for index, target := range value.Lhs {
						if index < len(value.Rhs) && isRecovery(target) {
							if command, ok := text(value.Rhs[index]); ok {
								literals[command] = path
							}
						}
					}
				case *ast.BasicLit:
					if command, ok := text(value); ok && strings.HasPrefix(command, "agentdeck ") {
						literals[command] = path
					}
				}
				return true
			})
		}
	}
	if len(literals) < 10 {
		t.Fatalf("found only %d literals: %v", len(literals), literals)
	}
	for line, path := range literals {
		// A literal ending in a space is completed by the code with a value.
		completed := strings.ReplaceAll(line, "%s", "name")
		if strings.HasSuffix(completed, " ") {
			completed += "name"
		}
		words := strings.Fields(completed)
		if words[0] != "agentdeck" {
			t.Errorf("%s: recovery %q is not an agentdeck command", path, line)
			continue
		}
		command, rest, err := newRootCommand(bytes.NewReader(nil), &bytes.Buffer{}).Find(words[1:])
		if err != nil || !command.Runnable() {
			t.Errorf("%s: %q names no runnable command: %v", path, line, err)
			continue
		}
		if err := command.ParseFlags(rest); err != nil {
			t.Errorf("%s: %q: %v", path, line, err)
			continue
		}
		if err := command.ValidateArgs(command.Flags().Args()); err != nil {
			t.Errorf("%s: %q: %v", path, line, err)
		}
		if err := command.ValidateRequiredFlags(); err != nil {
			t.Errorf("%s: %q: %v", path, line, err)
		}
	}
}

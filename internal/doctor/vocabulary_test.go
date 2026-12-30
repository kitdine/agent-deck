package doctor

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
	"github.com/kitdine/agent-deck/internal/usagehook"
)

// healthVocabulary holds every fixed value a health check can carry on the
// desktop wire. The App's decoder is tested against the same file.
type healthVocabulary struct {
	Names               []string `json:"names"`
	Reasons             []string `json:"reasons"`
	Resources           []string `json:"resources"`
	ActionKinds         []string `json:"action_kinds"`
	ManualPrerequisites []string `json:"manual_prerequisites"`
}

// Values that are not literals where the check is built, and where they are
// collected from instead. Another expression fails the test, so a new source
// of values cannot miss the file.
var vocabularyExpressions = map[string]string{
	"identity.Channel":                       "receipt.go channels",
	"identity.Reason":                        "installation.go and state_ownership.go reasons",
	"reason":                                 "state_ownership.go reasons",
	"group.Reason":                           "source_failure.go reasons",
	"group.Category":                         "source_failure.go categories",
	"string(reason)":                         "store lock reasons",
	"string(store.LockReasonOwnerUnknown)":   "store lock reasons",
	"telemetry.WarningMemoriesNotCounted":    "constant",
	"extensionReport.Reason":                 "extension.go reasons",
	"ActionKind(extensionReport.ActionKind)": "extension.go action kinds",
	"manualPrereq":                           "extension.go prerequisites",
	"code":                                   "launchservices.go codes",
	"strings.Join(affected, \",\")":          "hook clients",
	"resource":                               "lockRows",
	"checkName":                              "lockRows",
	"name":                                   "addCredentialProblems callers",
}

func TestHealthVocabularyMatchesTheDesktopFixture(t *testing.T) {
	sets := map[string]map[string]bool{"Name": {}, "Reason": {}, "Resource": {}, "ActionKind": {}, "ManualPrerequisite": {}}
	fset := token.NewFileSet()
	parse := func(path string) *ast.File {
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	literal := func(expr ast.Expr) (string, bool) {
		value, ok := expr.(*ast.BasicLit)
		if !ok || value.Kind != token.STRING {
			return "", false
		}
		text, err := strconv.Unquote(value.Value)
		return text, err == nil
	}
	add := func(field string, expr ast.Expr, strict bool) {
		set, ok := sets[field]
		if !ok {
			return
		}
		if text, ok := literal(expr); ok {
			if text != "" && text != "null" {
				set[text] = true
			}
		} else if strict && vocabularyExpressions[types.ExprString(expr)] == "" {
			t.Errorf("%s: %s is built from %s, which the vocabulary does not collect", fset.Position(expr.Pos()), field, types.ExprString(expr))
		}
	}
	matches := func(path string, pattern *regexp.Regexp, field string) {
		ast.Inspect(parse(path), func(node ast.Node) bool {
			if expr, ok := node.(*ast.BasicLit); ok {
				if text, ok := literal(expr); ok && pattern.MatchString(text) {
					sets[field][text] = true
				}
			}
			return true
		})
	}

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		ast.Inspect(parse(path), func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CompositeLit:
				if kind, ok := node.Type.(*ast.Ident); !ok || kind.Name != "Check" {
					return true
				}
				for _, element := range node.Elts {
					pair := element.(*ast.KeyValueExpr)
					add(pair.Key.(*ast.Ident).Name, pair.Value, true)
				}
			case *ast.AssignStmt:
				for i, left := range node.Lhs {
					if selector, ok := left.(*ast.SelectorExpr); ok && types.ExprString(selector.X) == "check" {
						add(selector.Sel.Name, node.Rhs[min(i, len(node.Rhs)-1)], true)
					}
				}
			case *ast.CallExpr:
				if types.ExprString(node.Fun) == "addCredentialProblems" {
					add("Name", node.Args[1], true)
				}
			}
			return true
		})
	}
	for _, row := range lockRows {
		sets["Name"][row[0]], sets["Resource"][row[2]] = true, true
	}
	for _, reason := range []store.LockReason{store.LockReasonLive, store.LockReasonLegacy, store.LockReasonOwnerUnknown, store.LockReasonReclaimable} {
		sets["Reason"][string(reason)] = true
	}
	sets["Reason"][telemetry.WarningMemoriesNotCounted] = true
	claude, codex, antigravity := string(usagehook.ClientClaude), string(usagehook.ClientCodex), string(usagehook.ClientAntigravity)
	for _, clients := range [][]string{
		{claude}, {codex}, {claude, codex}, {antigravity},
		{claude, antigravity}, {codex, antigravity}, {claude, codex, antigravity},
	} {
		sets["Reason"][strings.Join(clients, ",")] = true
	}
	matches("launchservices.go", regexp.MustCompile(`^launchservices_(consistent|conflict|stale|unknown|not_applicable)$`), "Reason")
	matches("../extension/extension.go", regexp.MustCompile(`^prereq_`), "ManualPrerequisite")
	matches("../ingest/source_failure.go", regexp.MustCompile(`^(rollout|source)_[a-z_]+$`), "Reason")
	matches("../ingest/source_failure.go", regexp.MustCompile(`^(transcript|codex_active|codex_archive|claude_project)$`), "Resource")
	sets["Resource"][ingest.OpenCodeIssueCategory] = true
	sets["Reason"][ingest.ErrOpenCodeUnsupportedSchema.Error()] = true
	matches("../platform/state_ownership.go", regexp.MustCompile(`^(receipt|real_root|state_path|ownership)_[a-z_]+$`), "Reason")
	for _, path := range []string{"../extension/extension.go", "../installation/installation.go", "../installation/receipt.go"} {
		ast.Inspect(parse(path), func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CompositeLit:
				kind := ""
				if node.Type != nil {
					kind = types.ExprString(node.Type)
				}
				for _, element := range node.Elts {
					if pair, ok := element.(*ast.KeyValueExpr); ok && (kind == "Identity" || kind == "DoctorReport") {
						add(types.ExprString(pair.Key), pair.Value, false)
					}
				}
			case *ast.AssignStmt:
				for i, left := range node.Lhs {
					if selector, ok := left.(*ast.SelectorExpr); ok && types.ExprString(selector.X) == "report" {
						add(selector.Sel.Name, node.Rhs[min(i, len(node.Rhs)-1)], false)
					}
				}
			case *ast.CaseClause:
				// The receipt's channels.
				if strings.HasSuffix(path, "receipt.go") && len(node.List) == 4 {
					for _, value := range node.List {
						add("Reason", value, false)
					}
				}
			}
			return true
		})
	}

	sorted := func(field string) []string {
		values := make([]string, 0, len(sets[field]))
		for value := range sets[field] {
			values = append(values, value)
		}
		sort.Strings(values)
		return values
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(healthVocabulary{Names: sorted("Name"), Reasons: sorted("Reason"), Resources: sorted("Resource"), ActionKinds: sorted("ActionKind"), ManualPrerequisites: sorted("ManualPrerequisite")}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "..", "desktop", "fixtures", "v1", "health-vocabulary.json")
	if os.Getenv("AGENTDECK_UPDATE_FIXTURES") == "1" {
		if err := os.WriteFile(path, encoded.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	existing, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(existing, encoded.Bytes()) {
		t.Fatalf("health vocabulary changed; regenerate with AGENTDECK_UPDATE_FIXTURES=1 and update the App\n%s", encoded.String())
	}
}

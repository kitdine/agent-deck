package session

import (
	"path/filepath"
	"strings"
)

// ObserverPaths are the directories claude-mem runs its observer sessions in,
// and the Claude log directories that stand for them when no record names a
// working directory.
type ObserverPaths struct{ roots, logs []string }

// NewObserverPaths finds them below a home and an optional configured data
// directory.
func NewObserverPaths(home, dataDir string) ObserverPaths {
	var paths ObserverPaths
	add := func(home, root string) {
		root = filepath.Join(root, "observer-sessions")
		paths.roots = append(paths.roots, root)
		if home != "" {
			paths.logs = append(paths.logs, filepath.Join(home, ".claude", "projects", EncodedProject(root)))
		}
	}
	homes := []string{home}
	if resolved, err := filepath.EvalSymlinks(home); err == nil && resolved != home {
		homes = append(homes, resolved)
	}
	for _, home := range homes {
		if home != "" {
			add(home, filepath.Join(home, ".claude-mem"))
		}
		if dataDir != "" {
			add(home, dataDir)
		}
	}
	return paths
}

// EncodedProject is Claude's log directory name of a working directory.
func EncodedProject(path string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, path)
}

// Match reports a working directory or log directory of an observer session.
func (p ObserverPaths) Match(project string) bool {
	for _, root := range p.roots {
		if project == root || strings.HasPrefix(project, root+string(filepath.Separator)) {
			return true
		}
	}
	for _, log := range p.logs {
		if rest, ok := strings.CutPrefix(project, log); ok && (rest == "" || rest[0] == '-' || rest[0] == filepath.Separator) {
			return true
		}
	}
	return false
}

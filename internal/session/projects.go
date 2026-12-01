package session

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// Labels of the projects that are not a directory. The desktop wire carries
// them as they are and the App translates them.
const (
	LabelChatGPTWork      = "ChatGPT Work"
	LabelClaudeMem        = "claude-mem"
	LabelCodexBackground  = "Codex background"
	LabelClaudeBackground = "Claude background"
	LabelTemporary        = "Temporary folders"
	LabelHome             = "Home folder"
	LabelCodexChats       = "Codex chats"
	LabelClaudeChats      = "Claude chats"
)

// ProjectIndex is what grouping knows about the whole index: the accounts'
// home, the repositories seen by scans, and every session's own project.
type ProjectIndex struct {
	homes     []string
	temporary []string
	observers ObserverPaths
	sessions  map[[2]string]*Metadata
	// roots maps a working directory to its main repository.
	roots map[string]projectRootMapping
	// repositories and directories list paths by base name.
	repositories, directories map[string][]string
	// groups holds the answer of every directory asked for.
	groups map[string][2]string
}

type projectRootMapping struct {
	path         string
	boundaryOnly bool
}

// ResolveProjects sets the project identity and label of every session. The
// sessions must be the whole index: grouping depends on the others.
func ResolveProjects(home, observerDir string, values []*Metadata) {
	index := newProjectIndex(home, observerDir, values)
	for _, value := range values {
		value.ProjectID, value.ProjectLabel = ProjectGroup(index, *value)
	}
}

func newProjectIndex(home, observerDir string, values []*Metadata) ProjectIndex {
	index := ProjectIndex{
		temporary: temporaryProjectRoots(),
		observers: NewObserverPaths(home, observerDir),
		sessions:  map[[2]string]*Metadata{}, roots: map[string]projectRootMapping{}, groups: map[string][2]string{},
		repositories: map[string][]string{}, directories: map[string][]string{},
	}
	if home = cleanProject(home); home != "" {
		index.homes = append(index.homes, home)
		if resolved, err := filepath.EvalSymlinks(home); err == nil && resolved != home {
			index.homes = append(index.homes, resolved)
		}
	}
	// Only sessions with a parent look another one up.
	parents := false
	projects := map[string]bool{}
	for _, value := range values {
		parents = parents || value.parentID != ""
		projects[value.Project] = true
		if value.projectRoot == "" {
			continue
		}
		project, root := cleanProject(value.Project), cleanProject(value.projectRoot)
		if project == "" || !closerProjectRoot(project, index.roots[project].path, root) {
			continue
		}
		// Old snapshots may have inherited a container's repository.
		// A gitdir pointer can still explicitly name that repository.
		if value.facts&FactProjectWorktree == 0 && strictProjectAncestor(project, root) &&
			!insideProjectWorktree(root, projectWorktreeContainer(project, index.homes...)) {
			continue
		}
		index.roots[project] = projectRootMapping{path: root}
	}
	// A discovered root is also a grouping boundary, even when every
	// session in that repository was started below it.
	for _, root := range index.roots {
		if _, known := index.roots[root.path]; !known {
			index.roots[root.path] = projectRootMapping{path: root.path, boundaryOnly: true}
		}
	}
	if parents {
		for _, value := range values {
			index.sessions[[2]string{value.Client, value.SessionID}] = value
		}
	}
	seen := map[[2]string]bool{}
	add := func(kind string, list map[string][]string, value string) {
		if value == "" || value == "/" || seen[[2]string{kind, value}] || index.special(value) {
			return
		}
		seen[[2]string{kind, value}] = true
		list[path.Base(value)] = append(list[path.Base(value)], value)
	}
	for project := range projects {
		project = cleanProject(project)
		add("repository", index.repositories, index.roots[project].path)
		if repository, ok := linkedWorktree(project); ok {
			add("repository", index.repositories, repository)
		} else {
			add("directory", index.directories, project)
		}
	}
	return index
}

// Direct roots and gitdir destinations are stronger than inherited roots.
// Among actual ancestors the longest wins. Equal candidates keep index order.
func closerProjectRoot(project, current, candidate string) bool {
	if candidate == "" || systemPath(current) == systemPath(project) {
		return false
	}
	if current == "" || systemPath(candidate) == systemPath(project) {
		return true
	}
	if !strictProjectAncestor(project, current) {
		return false
	}
	return !strictProjectAncestor(project, candidate) || len(systemPath(candidate)) > len(systemPath(current))
}

func strictProjectAncestor(project, root string) bool {
	project, root = systemPath(project), systemPath(root)
	rest, ok := under(project, root)
	return root != "" && ok && rest != ""
}

func temporaryProjectRoots() []string {
	roots := []string{"/tmp", "/private/tmp", "/var/folders", "/private/var/folders"}
	if directory := cleanProject(os.TempDir()); directory != "" && directory != "/" {
		roots = append(roots, directory)
	}
	return roots
}

// special reports a directory that never names a repository by itself.
func (p ProjectIndex) special(value string) bool {
	if _, ok := p.namedWorktree(value); ok {
		return true
	}
	return p.isTemporary(value) || p.isHome(value)
}

func (p ProjectIndex) isHome(value string) bool {
	for _, home := range p.homes {
		if value == home {
			return true
		}
	}
	return value == "/"
}

func (p ProjectIndex) isTemporary(value string) bool {
	if _, ok := p.underHome(value, ""); ok {
		return false
	}
	for _, root := range p.temporary {
		if _, ok := under(value, root); ok {
			return true
		}
	}
	return false
}

// underHome returns the rest of a path below a directory of the home.
func (p ProjectIndex) underHome(value, directory string) (string, bool) {
	for _, home := range p.homes {
		if rest, ok := under(value, path.Join(home, directory)); ok {
			return rest, true
		}
	}
	return "", false
}

func under(value, root string) (string, bool) {
	if value == root {
		return "", true
	}
	return strings.CutPrefix(value, root+"/")
}

// linkedWorktree returns the repository of <repository>/.worktrees/<name> and
// <repository>/.claude/worktrees/<name>.
var linkedWorktreeMarkers = []string{"/.worktrees/", "/.claude/worktrees/"}

func linkedWorktree(value string) (string, bool) {
	best := -1
	for _, marker := range linkedWorktreeMarkers {
		if at := strings.Index(value, marker); at > 0 && (best < 0 || at < best) {
			best = at
		}
	}
	if best < 0 {
		return "", false
	}
	return value[:best], true
}

// projectWorktreeContainer is the nearest layout boundary an ancestor lookup
// can reach without attributing a worktree to its container's repository.
func projectWorktreeContainer(project string, homes ...string) string {
	container := ""
	for _, marker := range linkedWorktreeMarkers {
		if at := strings.LastIndex(project, marker); at > 0 {
			root := systemPath(project[:at+len(marker)-1])
			if len(root) > len(container) {
				container = root
			}
		}
	}
	for _, home := range homes {
		if home == "" {
			continue
		}
		for _, layout := range []string{".t3/worktrees", ".codex/worktrees"} {
			root := systemPath(path.Join(home, layout))
			if len(root) > len(container) && underFold(project, root) {
				container = root
			}
		}
	}
	return container
}

func insideProjectWorktree(project, container string) bool {
	return container == "" || !strings.EqualFold(systemPath(project), container) && underFold(project, container)
}

// namedWorktree returns the repository name of a worktree that T3 Code or
// Codex keeps outside the repository.
func (p ProjectIndex) namedWorktree(value string) (string, bool) {
	if rest, ok := p.underHome(value, ".t3/worktrees"); ok && rest != "" {
		return strings.Split(rest, "/")[0], true
	}
	if rest, ok := p.underHome(value, ".codex/worktrees"); ok {
		if parts := strings.Split(rest, "/"); len(parts) > 1 {
			return parts[1], true
		}
	}
	return "", false
}

var chatGPTWorkDirectory = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}/[^/]`)

// ProjectGroup is the project identity a session is counted under, and its
// display label: the same one for counts, lists, the CLI and the Widget. It
// reads nothing but the index. A label never holds a path.
func ProjectGroup(index ProjectIndex, value Metadata) (identity, label string) {
	project := sessionProject(value)
	if value.Client == "claude" && index.observers.Match(value.Project) {
		return "claude-mem://", LabelClaudeMem
	}
	if project == "" && IsTelemetrySource(value.SourcePath) && value.Client == "codex" && value.facts&FactBackground != 0 {
		return "background://codex", LabelCodexBackground
	}
	for depth, parent := 0, value; project == "" && depth < 8; depth++ {
		next, ok := index.sessions[[2]string{parent.Client, parent.parentID}]
		if !ok || parent.parentID == "" {
			break
		}
		parent, project = *next, sessionProject(*next)
	}
	switch {
	case project == "" && value.Client == "claude":
		return "chats://claude", LabelClaudeChats
	case project == "" && value.Client == "codex":
		return "chats://codex", LabelCodexChats
	case project == "":
		return "chats://" + value.Client, value.Client + " chats"
	case value.Client == "claude" && value.facts.BackgroundCommands(project):
		return "background://claude", LabelClaudeBackground
	}
	if known, ok := index.groups[project]; ok {
		return known[0], known[1]
	}
	identity, label = index.group(project, 0)
	index.groups[project] = [2]string{identity, label}
	return identity, label
}

func (p ProjectIndex) group(project string, depth int) (identity, label string) {
	if p.observers.Match(project) {
		return "claude-mem://", LabelClaudeMem
	}
	if rest, ok := p.underHome(project, "Documents/Codex"); ok && chatGPTWorkDirectory.MatchString(rest) {
		return "chatgpt-work://", LabelChatGPTWork
	}
	if _, ok := p.underHome(project, "Documents"); ok && strings.HasPrefix(strings.ToLower(path.Base(project)), "referenced-chatgpt-conversation-") {
		return "chatgpt-work://", LabelChatGPTWork
	}
	if depth < 8 {
		if root := p.roots[project].path; root != "" && root != project {
			return p.group(root, depth+1)
		}
		if repository, ok := linkedWorktree(project); ok {
			return p.group(repository, depth+1)
		}
		container := projectWorktreeContainer(project, p.homes...)
		var boundary string
		for parent := path.Dir(project); p.roots[project].path == "" && parent != "/" && parent != "." &&
			!p.isHome(parent) && insideProjectWorktree(parent, container); parent = path.Dir(parent) {
			if parentRoot := p.roots[parent]; parentRoot.path != "" {
				if !parentRoot.boundaryOnly {
					return p.group(first(boundary, parent), depth+1)
				}
				// A discovered boundary wins over a farther observed
				// ancestor. It alone does not join an unprobed path.
				boundary = first(boundary, parent)
			}
		}
		if name, ok := p.namedWorktree(project); ok {
			candidates := p.repositories[name]
			if len(candidates) == 0 {
				candidates = p.directories[name]
			}
			if len(candidates) == 1 {
				return p.group(candidates[0], depth+1)
			}
			return "repository://" + name, name
		}
	}
	if _, ok := p.underHome(project, ".claude-mem/logs"); ok {
		return "claude-mem://", LabelClaudeMem
	}
	if p.isTemporary(project) {
		return "temporary://", LabelTemporary
	}
	if p.isHome(project) {
		return "home://", LabelHome
	}
	return project, path.Base(project)
}

// sessionProject is a session's own working directory, or empty when no
// record named one.
func sessionProject(value Metadata) string {
	if missingProject(value.Client, value.Project, value.SourcePath) {
		return ""
	}
	return cleanProject(value.Project)
}

func cleanProject(value string) string {
	value = strings.ReplaceAll(strings.TrimSpace(value), "\\", "/")
	if value == "" {
		return ""
	}
	if value = path.Clean(value); value == "." {
		return ""
	}
	return value
}

// missingProject reports the source directory that stands for a working
// directory no record named. Earlier versions stored it for Codex too.
// An archived source keeps the directory it had before.
func missingProject(client, project, sourcePath string) bool {
	return project == "" || project == NormalizeProject(filepath.Dir(sourcePath)) ||
		client == "codex" && codexSourceDirectory.MatchString(project)
}

var codexSourceDirectory = regexp.MustCompile(`/\.codex/(sessions/\d{4}/\d{2}/\d{2}|archived_sessions)$`)

// fillProjects gives sessions whose own records name no working directory the
// one their source names. Without any, a Claude session keeps its log
// directory, which stands for the project, and a Codex session has none.
func fillProjects(client, sourcePath string, byID map[string]*Result) {
	var known *Result
	for _, item := range byID {
		if item.Project != "" && (known == nil || item.SessionID < known.SessionID) {
			known = item
		}
	}
	for _, item := range byID {
		if item.Project == "" {
			item.Project = fallbackProject(client, sourcePath)
			if known != nil && client == "codex" {
				item.Project = known.Project
			}
		}
	}
}

func fallbackProject(client, sourcePath string) string {
	if client == "codex" {
		return ""
	}
	return NormalizeProject(filepath.Dir(sourcePath))
}

// metadataRows reads every copy of the matching sessions and folds each
// session's copies: the visible one (highest priority, then source path)
// decides, and the others only fill what it lacks.
func metadataRows(ctx context.Context, q documentQueryer, where string, args ...any) ([]Metadata, error) {
	columns, err := optionalColumns(ctx, q, "record_facts", "project_root", "parent_id", "custom_title", "ai_title")
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT m.client,m.session_id,m.project,m.source_path,m.model,m.first_at,m.last_at,`+columns+`
FROM session_metadata m JOIN session_sources s ON s.source_path=m.source_path `+where+` ORDER BY m.client,m.session_id,s.priority DESC,m.source_path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Metadata, 0)
	for rows.Next() {
		var m Metadata
		if err := rows.Scan(&m.Client, &m.SessionID, &m.Project, &m.SourcePath, &m.Model, &m.FirstAt, &m.LastAt, &m.facts, &m.projectRoot, &m.parentID, &m.customTitle, &m.aiTitle); err != nil {
			return nil, err
		}
		if m.Client == "codex" && missingProject(m.Client, m.Project, m.SourcePath) {
			m.Project = ""
		}
		if last := len(out) - 1; last >= 0 && out[last].Client == m.Client && out[last].SessionID == m.SessionID {
			visible := &out[last]
			if missingProject(visible.Client, visible.Project, visible.SourcePath) && !missingProject(m.Client, m.Project, m.SourcePath) {
				visible.Project, visible.projectRoot = m.Project, m.projectRoot
				visible.facts = visible.facts&^FactProjectWorktree | m.facts&FactProjectWorktree
			}
			visible.parentID = first(visible.parentID, m.parentID)
			visible.customTitle, visible.aiTitle = first(visible.customTitle, m.customTitle), first(visible.aiTitle, m.aiTitle)
			continue
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Title = first(out[i].customTitle, out[i].aiTitle)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastAt > out[j].LastAt })
	return out, nil
}

// optionalColumns selects the columns an index opened read-only before its
// upgrade does not have yet.
func optionalColumns(ctx context.Context, q documentQueryer, names ...string) (string, error) {
	rows, err := q.QueryContext(ctx, `SELECT name FROM pragma_table_info('session_metadata')`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return "", err
		}
		have[name] = true
	}
	var out []string
	for _, name := range names {
		switch {
		case have[name]:
			out = append(out, "m."+name)
		case name == "record_facts":
			out = append(out, "0")
		default:
			out = append(out, "''")
		}
	}
	return strings.Join(out, ","), rows.Err()
}

// CompleteIndex records what session sources do not hold themselves: the main
// repository of every session directory, read from its nearest .git entry, and the
// Codex session titles. It writes only rows that change.
func CompleteIndex(ctx context.Context, db *sql.DB, home string) error {
	if home == "" {
		return nil
	}
	roots, err := planProjectRoots(ctx, db, home)
	if err != nil {
		return err
	}
	titles, err := planCodexTitles(ctx, db, home)
	if err != nil {
		return err
	}
	if len(roots)+len(titles) == 0 {
		return nil
	}
	return updateRows(ctx, db, func(tx *sql.Tx) error {
		for _, update := range roots {
			var worktree RecordFacts
			if update.root.worktree {
				worktree = FactProjectWorktree
			}
			if _, err := tx.ExecContext(ctx, `UPDATE session_metadata SET project_root=?,record_facts=(record_facts&~?)|?
WHERE project=? AND project_root=? AND (project_root='' OR record_facts&?=0)`,
				update.root.path, int64(FactProjectWorktree), int64(worktree), update.project, update.previous, int64(FactProjectWorktree)); err != nil {
				return err
			}
		}
		for id, title := range titles {
			if _, err := tx.ExecContext(ctx, `UPDATE session_metadata SET custom_title=? WHERE client='codex' AND session_id=? AND custom_title<>?`, title, id, title); err != nil {
				return err
			}
		}
		return nil
	})
}

// rootReadLimit bounds the time spent on directories that respond slowly.
const rootReadLimit = 5 * time.Second

type resolvedProjectRoot struct {
	path      string
	markerDir string // Directory containing a worktree's gitdir marker.
	worktree  bool
}

type projectRootUpdate struct {
	project, previous string
	root              resolvedProjectRoot
}

func planProjectRoots(ctx context.Context, db *sql.DB, home string) ([]projectRootUpdate, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT project,project_root FROM session_metadata
WHERE project<>'' AND (project_root='' OR (project_root<>project AND record_facts&?=0))`, int64(FactProjectWorktree))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var candidates []projectRootUpdate
	var projects []string
	for rows.Next() {
		var update projectRootUpdate
		if err := rows.Scan(&update.project, &update.previous); err != nil {
			return nil, err
		}
		if update.previous != "" {
			if !strictProjectAncestor(update.project, update.previous) {
				continue
			}
			// Older rows in an in-repo worktree layout already name its
			// repository, even if the index predates worktree provenance.
			if repo, ok := linkedWorktree(cleanProject(update.project)); ok && systemPath(repo) == systemPath(update.previous) {
				continue
			}
		}
		candidates = append(candidates, update)
		projects = append(projects, update.project)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(projects) == 0 {
		return nil, nil
	}
	mounts, known := foreignMounts()
	if !known {
		return nil, nil
	}
	deadline := time.Now().Add(rootReadLimit)
	found := probeProjectRoots(home, projects, mounts, func() bool {
		return ctx.Err() == nil && time.Now().Before(deadline)
	}, os.Lstat, repositoryRoot)
	updates := candidates[:0]
	for _, update := range candidates {
		if root := found[update.project]; root.path != "" && !strictProjectAncestor(update.previous, root.markerDir) &&
			(root.worktree || closerProjectRoot(update.project, update.previous, root.path)) {
			update.root = root
			updates = append(updates, update)
		}
	}
	return updates, ctx.Err()
}

// probeProjectRoots shares directory and marker probes throughout one plan.
// A broken or malformed marker is ignored. A valid gitdir file is interpreted
// by repositoryRoot without opening its target.
func probeProjectRoots(home string, projects, mounts []string, canProbe func() bool,
	stat func(string) (os.FileInfo, error), readMarker func(string, string) (string, error),
) map[string]resolvedProjectRoot {
	isDirectory := projectDirectoryCheck(canProbe, stat)
	type markerResult struct {
		root string
		err  error
	}
	nearest := map[string]resolvedProjectRoot{}
	markers := map[string]markerResult{}
	roots := map[string]resolvedProjectRoot{}
	temporary := temporaryProjectRoots()
	physicalHome, _ := filepath.EvalSymlinks(home)
	if underFold(physicalHome, home) && underFold(home, physicalHome) {
		physicalHome = ""
	}
	isTemporary := func(value string) bool {
		if underFold(value, home) || underFold(value, physicalHome) {
			return false
		}
		for _, root := range temporary {
			if underFold(value, root) {
				return true
			}
		}
		return false
	}
	for _, project := range projects {
		if !canProbe() {
			break
		}
		var root resolvedProjectRoot
		var visited []string
		container := projectWorktreeContainer(project, home, physicalHome)
		for at := path.Clean(project); canProbe() && insideProjectWorktree(at, container); at = path.Dir(at) {
			if found, done := nearest[at]; done {
				root = found
				break
			}
			if physicalHome != "" && guardedPath(physicalHome, systemPath(at), nil) {
				break
			}
			local, ok := readableProject(home, at, mounts, isDirectory)
			if !ok || !canProbe() {
				break
			}
			visited = append(visited, at)
			marker, ok := markers[local]
			if !ok {
				marker.root, marker.err = readMarker(local, local)
				markers[local] = marker
			}
			if marker.err != nil {
				break
			}
			switch marker.root {
			case "":
			case local:
				root = resolvedProjectRoot{path: at}
			default:
				root = resolvedProjectRoot{path: marker.root, markerDir: at, worktree: true}
			}
			if root.path != "" || isTemporary(local) && !isTemporary(path.Dir(local)) {
				break
			}
		}
		for _, at := range visited {
			nearest[at] = root
		}
		if root.path != "" {
			roots[project] = root
		}
	}
	return roots
}

// readableProject returns the path to probe only when every component is a
// directory without symlinks and the requested directory is unguarded.
func readableProject(home, project string, mounts []string, isDirectory func(string) bool) (string, bool) {
	project = systemPath(project)
	if !path.IsAbs(project) || guardedPath(home, project, mounts) || !isDirectory(project) {
		return "", false
	}
	return project, true
}

// projectDirectoryCheck validates paths from the root down and never crosses
// a symlink. It remembers both existing and rejected paths for the plan.
func projectDirectoryCheck(canProbe func() bool, stat func(string) (os.FileInfo, error)) func(string) bool {
	dirs := map[string]bool{}
	return func(project string) bool {
		if directory, known := dirs[project]; known {
			return directory
		}
		for start := 1; start < len(project); {
			end := len(project)
			if next := strings.IndexByte(project[start:], '/'); next >= 0 {
				end = start + next
			}
			prefix := project[:end]
			directory, known := dirs[prefix]
			if !known {
				if !canProbe() {
					return false
				}
				info, err := stat(prefix)
				directory = err == nil && info.IsDir()
				dirs[prefix] = directory
			}
			if !directory {
				dirs[project] = false
				return false
			}
			start = end + 1
		}
		return true
	}
}

// guardedPath decides by the path alone.
func guardedPath(home, project string, mounts []string) bool {
	if project == "/" || underFold(home, project) {
		return true
	}
	for _, name := range []string{"Documents", "Desktop", "Downloads", "Library", "Movies", "Music", "Pictures"} {
		if underFold(project, path.Join(home, name)) {
			return true
		}
		if parts := strings.Split(project, "/"); len(parts) > 3 && strings.EqualFold(parts[1], "Users") && strings.EqualFold(parts[3], name) {
			return true
		}
	}
	for _, root := range append([]string{"/Volumes", "/Network", "/System", "/.vol", "/net", "/home", "/dev"}, mounts...) {
		if underFold(project, root) {
			return true
		}
	}
	return false
}

// systemPath replaces the links macOS itself keeps at the root.
func systemPath(value string) string {
	value = cleanProject(value)
	for _, name := range []string{"/tmp", "/var", "/etc"} {
		if rest, ok := under(value, name); ok && runtime.GOOS == "darwin" {
			return path.Join("/private"+name, rest)
		}
	}
	return value
}

// underFold compares like a case-insensitive volume does.
func underFold(value, root string) bool {
	value, root = systemPath(value), systemPath(root)
	if root == "" {
		return false
	}
	values, roots := strings.Split(value, "/"), strings.Split(root, "/")
	if len(values) < len(roots) {
		return false
	}
	for at, part := range roots {
		if !strings.EqualFold(values[at], part) {
			return false
		}
	}
	return true
}

// repositoryRoot is the main repository a directory's own .git entry names.
// The entry is opened without following a link anywhere in its path.
func repositoryRoot(project, local string) (string, error) {
	file, err := os.OpenFile(local+"/.git", os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
			return "", nil
		}
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	switch {
	case err != nil:
		return "", err
	case info.IsDir():
		return project, nil
	case !info.Mode().IsRegular() || info.Size() > 4096:
		return "", nil
	}
	content, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return "", err
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(content)), "gitdir:")
	if !ok {
		return "", nil
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return "", nil
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(project, target)
	}
	if repository, _, ok := strings.Cut(filepath.Clean(target), "/.git/worktrees/"); ok && repository != "" {
		return repository, nil
	}
	return project, nil
}

// Title bounds.
const (
	titleRunes      = 80
	titleIndexBytes = 8 << 20
)

// cleanTitle makes a session title one line of plain text.
func cleanTitle(value string) string {
	value = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, value)
	value = strings.Join(strings.Fields(value), " ")
	if runes := []rune(value); len(runes) > titleRunes {
		value = strings.TrimSpace(string(runes[:titleRunes]))
	}
	return value
}

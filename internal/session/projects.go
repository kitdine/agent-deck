package session

import (
	"context"
	"database/sql"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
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
	roots map[string]string
	// repositories and directories list paths by base name.
	repositories, directories map[string][]string
	// groups holds the answer of every directory asked for.
	groups map[string][2]string
}

// ResolveProjects sets the project identity and label of every session. The
// sessions must be the whole index: grouping depends on the others.
func ResolveProjects(home string, values []*Metadata) {
	index := newProjectIndex(home, values)
	for _, value := range values {
		value.ProjectID, value.ProjectLabel = ProjectGroup(index, *value)
	}
}

func newProjectIndex(home string, values []*Metadata) ProjectIndex {
	index := ProjectIndex{
		temporary: []string{"/tmp", "/private/tmp", "/var/folders", "/private/var/folders"},
		observers: NewObserverPaths(home, ""),
		sessions:  map[[2]string]*Metadata{}, roots: map[string]string{}, groups: map[string][2]string{},
		repositories: map[string][]string{}, directories: map[string][]string{},
	}
	if directory := cleanProject(os.TempDir()); directory != "" && directory != "/" {
		index.temporary = append(index.temporary, directory)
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
		if value.projectRoot != "" {
			if project := cleanProject(value.Project); project != "" {
				index.roots[project] = cleanProject(value.projectRoot)
			}
		}
		projects[value.Project] = true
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
		add("repository", index.repositories, index.roots[project])
		if repository, ok := linkedWorktree(project); ok {
			add("repository", index.repositories, repository)
		} else {
			add("directory", index.directories, project)
		}
	}
	return index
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
func linkedWorktree(value string) (string, bool) {
	best := -1
	for _, marker := range []string{"/.worktrees/", "/.claude/worktrees/"} {
		if at := strings.Index(value, marker); at > 0 && (best < 0 || at < best) {
			best = at
		}
	}
	if best < 0 {
		return "", false
	}
	return value[:best], true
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
	case project == "" && value.Client == "claude" && index.observers.Match(value.Project):
		return "claude-mem://", LabelClaudeMem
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
	if rest, ok := p.underHome(project, "Documents/Codex"); ok && chatGPTWorkDirectory.MatchString(rest) {
		return "chatgpt-work://", LabelChatGPTWork
	}
	if _, ok := p.underHome(project, "Documents"); ok && strings.HasPrefix(strings.ToLower(path.Base(project)), "referenced-chatgpt-conversation-") {
		return "chatgpt-work://", LabelChatGPTWork
	}
	if depth < 8 {
		if root := p.roots[project]; root != "" && root != project {
			return p.group(root, depth+1)
		}
		if repository, ok := linkedWorktree(project); ok {
			return p.group(repository, depth+1)
		}
		for parent := path.Dir(project); p.roots[project] == "" && parent != "/" && parent != "." && !p.isHome(parent); parent = path.Dir(parent) {
			if p.roots[parent] != "" {
				return p.group(parent, depth+1)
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
	if _, ok := p.underHome(project, ".claude-mem/logs"); ok || p.observers.Match(project) {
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
// repository of every session directory, read from its .git entry, and the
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
		for project, root := range roots {
			if _, err := tx.ExecContext(ctx, `UPDATE session_metadata SET project_root=? WHERE project=? AND project_root=''`, root, project); err != nil {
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

func planProjectRoots(ctx context.Context, db *sql.DB, home string) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT project FROM session_metadata WHERE project<>'' AND project_root=''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var projects []string
	for rows.Next() {
		var project string
		if err := rows.Scan(&project); err != nil {
			return nil, err
		}
		projects = append(projects, project)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	roots := map[string]string{}
	mounts, known := foreignMounts()
	if !known {
		return roots, nil
	}
	deadline := time.Now().Add(rootReadLimit)
	for _, project := range projects {
		if time.Now().After(deadline) {
			break
		}
		local, ok := readableProject(home, project, mounts)
		if !ok {
			continue
		}
		if root := repositoryRoot(project, local); root != "" {
			roots[project] = root
		}
	}
	return roots, nil
}

// readableProject returns the path to look for a .git entry in, or false for
// a directory that is grouped by its path alone: a folder macOS guards with a
// permission prompt, another volume, or one reached through a symbolic link,
// whose target may be either. Nothing past the first link is touched.
func readableProject(home, project string, mounts []string) (string, bool) {
	project = systemPath(project)
	if !path.IsAbs(project) || guardedPath(home, project, mounts) {
		return "", false
	}
	at := ""
	for _, part := range strings.Split(project, "/")[1:] {
		at += "/" + part
		if info, err := os.Lstat(at); err != nil || !info.IsDir() {
			return "", false
		}
	}
	return project, true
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
func repositoryRoot(project, local string) string {
	file, err := os.OpenFile(local+"/.git", os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	switch {
	case err != nil:
		return ""
	case info.IsDir():
		return project
	case !info.Mode().IsRegular() || info.Size() > 4096:
		return ""
	}
	content, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return ""
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(content)), "gitdir:")
	if !ok {
		return ""
	}
	target = strings.TrimSpace(target)
	if !filepath.IsAbs(target) {
		target = filepath.Join(project, target)
	}
	if repository, _, ok := strings.Cut(filepath.Clean(target), "/.git/worktrees/"); ok && repository != "" {
		return repository
	}
	return project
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

package extension

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

const (
	antigravityDuplicateID      = "duplicate_id"
	antigravityUnreadable       = "antigravity_extension_source_unavailable"
	antigravityInvalidConfig    = "antigravity_extension_config_invalid"
	antigravityInvalidMetadata  = "antigravity_extension_metadata_invalid"
	maxAntigravityExtensionFile = 4 << 20
)

var (
	antigravityNativeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{0,127}$`)
	antigravityVersion  = regexp.MustCompile(`^[0-9][A-Za-z0-9.+-]{0,63}$`)
)

type antigravityDiscovery struct {
	observations  []antigravityObservation
	diagnostics   []string
	failureReason string
}

type antigravityObservation struct {
	item store.Extension
	// For an incomplete observation, source identifies either one config or
	// manifest, the contents of a directory, or an unresolved root's scope.
	source antigravityFailedSource
	// layer names the native layer the item was read from. The two user files
	// that hold MCP servers are one layer.
	layer string
	// installed marks a plugin or skill directory, which proves installation
	// and defines nothing a configuration entry of the same layer contradicts.
	installed bool
	// entry is the canonical content of a configuration entry.
	entry string
}

type antigravityFailedSource struct {
	path, scope, id string
	directory       bool
}

func scanAntigravityExtensions(home, workdir string) antigravityDiscovery {
	var discovered antigravityDiscovery
	if root, err := antigravityExtensionRoot(home); err != nil {
		discovered.markIncomplete(antigravityUnreadable, antigravityFailedSource{scope: "user"})
	} else if root != "" {
		base := filepath.Join(root, ".gemini")
		discovered.scanLayer("user", filepath.Join(base, "config"))
		discovered.scanConfig("user", filepath.Join(base, "config"), filepath.Join(base, "antigravity", "mcp_config.json"), "mcp")
	}
	if root, err := antigravityExtensionRoot(workdir); err != nil {
		discovered.markIncomplete(antigravityUnreadable, antigravityFailedSource{scope: "project"})
	} else if root != "" {
		for _, layer := range []string{".agents", ".agent", "_agents", "_agent"} {
			discovered.scanLayer("project", filepath.Join(root, layer))
		}
	}
	return discovered
}

func antigravityExtensionRoot(path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path ||
		slices.Contains(strings.Split(path, string(filepath.Separator)), ".t3") {
		return "", nil
	}
	physical, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if slices.Contains(strings.Split(physical, string(filepath.Separator)), ".t3") {
		return "", nil
	}
	return physical, nil
}

func (i *antigravityDiscovery) scanLayer(scope, path string) {
	for _, config := range []struct{ file, kind string }{
		{"mcp_config.json", "mcp"}, {"plugins.json", "plugin"}, {"skills.json", "skill"}, {"config.json", ""},
	} {
		i.scanConfig(scope, path, filepath.Join(path, config.file), config.kind)
	}
	for _, kind := range []string{"plugin", "skill"} {
		dir := filepath.Join(path, kind+"s")
		f, err := openAntigravityExtension(dir, true)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				i.markIncomplete(antigravityUnreadable, antigravityFailedSource{path: dir, directory: true})
			}
			continue
		}
		entries, err := f.ReadDir(-1)
		_ = f.Close()
		if err != nil {
			i.markIncomplete(antigravityUnreadable, antigravityFailedSource{path: dir, directory: true})
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() || !antigravityNativeID.MatchString(entry.Name()) {
				continue
			}
			id := entry.Name()
			source := filepath.Join(dir, id)
			if kind == "skill" {
				source = filepath.Join(source, "SKILL.md")
			}
			f, err := openAntigravityExtension(source, kind == "plugin")
			if err != nil {
				// ReadDir already observed the plugin directory. For a skill,
				// the manifest itself must exist to establish an installation.
				if kind == "plugin" || !errors.Is(err, fs.ErrNotExist) {
					i.markIncomplete(antigravityUnreadable, antigravityFailedSource{path: source})
				}
				continue
			}
			var data []byte
			if kind == "skill" {
				data, err = readAntigravityExtensionFile(f)
			} else {
				_ = f.Close()
				// A native directory proves installation only. Do not read
				// arbitrary files from a plugin to derive its version or state.
				data = []byte("plugin-directory:" + id)
			}
			if err != nil {
				i.markIncomplete(antigravityUnreadable, antigravityFailedSource{path: source})
				continue
			}
			i.add(scope, kind, id, source, unknown, unknown, antigravityExtensionFingerprint(data), path, true, "")
		}
	}
}

func (i *antigravityDiscovery) scanConfig(scope, layer, path, kind string) {
	source := antigravityFailedSource{path: path}
	f, err := openAntigravityExtension(path, false)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			i.markIncomplete(antigravityUnreadable, source)
		}
		return
	}
	data, err := readAntigravityExtensionFile(f)
	if err != nil {
		i.markIncomplete(antigravityUnreadable, source)
		return
	}
	var config map[string]json.RawMessage
	if !isJSONObject(data) || json.Unmarshal(data, &config) != nil {
		i.markIncomplete(antigravityInvalidConfig, source)
		return
	}
	sections := []struct {
		kind, key string
		entries   map[string]json.RawMessage
	}{
		{kind: "mcp", key: "mcpServers"}, {kind: "plugin", key: "plugins"}, {kind: "skill", key: "skills"},
	}
	for index, section := range sections {
		raw := config[section.key]
		if kind != "" && section.kind != kind || raw == nil {
			continue
		}
		if !isJSONObject(raw) || json.Unmarshal(raw, &sections[index].entries) != nil {
			i.markIncomplete(antigravityInvalidConfig, source)
			return
		}
	}
	fingerprint := antigravityExtensionFingerprint(data)
	for _, section := range sections {
		for id, entry := range section.entries {
			if !antigravityNativeID.MatchString(id) {
				i.note(antigravityInvalidMetadata)
				continue
			}
			var metadata struct {
				Version string `json:"version"`
				Enabled *bool  `json:"enabled"`
			}
			if !isJSONObject(entry) || json.Unmarshal(entry, &metadata) != nil {
				canonical, _ := CanonicalID(platform.AntigravityClient, section.kind, scope, id)
				i.markIncomplete(antigravityInvalidMetadata, antigravityFailedSource{path: path, id: canonical})
				continue
			}
			version, enabled := unknown, unknown
			if antigravityVersion.MatchString(metadata.Version) {
				version = metadata.Version
			}
			if metadata.Enabled != nil {
				if *metadata.Enabled {
					enabled = "enabled"
				} else {
					enabled = "disabled"
				}
			}
			i.add(scope, section.kind, id, path, version, enabled, fingerprint, layer, false, canonicalAntigravityEntry(entry))
		}
	}
}

func isJSONObject(data []byte) bool { return bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) }

// canonicalAntigravityEntry renders an entry independent of key order and
// spacing, so that two files defining the same thing compare equal.
func canonicalAntigravityEntry(entry json.RawMessage) string {
	var value any
	// Numbers keep their text, so large integers do not compare equal as
	// floating point.
	decoder := json.NewDecoder(bytes.NewReader(entry))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil {
		return ""
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(canonical)
}

// sameAntigravityDefinition reports whether a later observation of an ID only
// repeats the first one: the installation directory of an entry configured in
// the same layer, or an entry of that layer with the same content.
func sameAntigravityDefinition(first, later antigravityObservation) bool {
	if first.layer == "" || first.layer != later.layer {
		return false
	}
	if later.installed {
		return !first.installed
	}
	return !first.installed && first.entry != "" && first.entry == later.entry
}

func (i *antigravityDiscovery) add(scope, kind, id, path, version, enabled, fingerprint, layer string, installed bool, entry string) {
	canonical, err := CanonicalID(platform.AntigravityClient, kind, scope, id)
	if err != nil {
		i.note(antigravityInvalidMetadata)
		return
	}
	i.observations = append(i.observations, antigravityObservation{item: store.Extension{
		ID: canonical, Client: platform.AntigravityClient, Kind: kind, Scope: scope, NativeID: id,
		SourcePath: path, Version: version, Enabled: enabled, Fingerprint: fingerprint,
		Capabilities: []string{ReadOnlyCapability}, Diagnostics: []string{},
	}, layer: layer, installed: installed, entry: entry})
}

func (i *antigravityDiscovery) inventory(previous []store.Extension) (map[string]store.Extension, map[string]bool) {
	items := make(map[string]store.Extension, len(i.observations))
	retained := make(map[string]bool)
	byPath := make(map[string]map[string]store.Extension)
	if i.failureReason != "" {
		for _, item := range previous {
			if item.Client != platform.AntigravityClient || item.SourcePath == "" {
				continue
			}
			if byPath[item.SourcePath] == nil {
				byPath[item.SourcePath] = make(map[string]store.Extension)
			}
			byPath[item.SourcePath][item.ID] = item
		}
	}
	retain := func(item store.Extension) {
		if _, exists := items[item.ID]; !exists {
			items[item.ID] = item
			retained[item.ID] = true
		}
	}

	// Replay in native precedence. A verified higher layer wins, while a
	// lower layer cannot displace an unverified row from a preferred source.
	firsts := make(map[string]antigravityObservation, len(i.observations))
	for _, observed := range i.observations {
		item, source := observed.item, observed.source
		switch {
		case item.ID != "":
			if first, exists := items[item.ID]; !exists {
				items[item.ID] = item
				firsts[item.ID] = observed
			} else if !retained[item.ID] && !sameAntigravityDefinition(firsts[item.ID], observed) {
				first.Diagnostics = []string{antigravityDuplicateID}
				items[item.ID] = first
				i.note("antigravity_extension_duplicate_id")
			}
		case source.id != "":
			if item, ok := byPath[source.path][source.id]; ok {
				retain(item)
			}
		case source.directory:
			prefix := source.path + string(filepath.Separator)
			for path, previous := range byPath {
				if strings.HasPrefix(path, prefix) {
					for _, item := range previous {
						retain(item)
					}
				}
			}
		case source.scope != "":
			for _, previous := range byPath {
				for _, item := range previous {
					if item.Scope == source.scope {
						retain(item)
					}
				}
			}
		default:
			for _, item := range byPath[source.path] {
				retain(item)
			}
		}
	}
	slices.Sort(i.diagnostics)
	return items, retained
}

func (i *antigravityDiscovery) markIncomplete(reason string, source antigravityFailedSource) {
	if i.failureReason == "" {
		i.failureReason = reason
	}
	i.observations = append(i.observations, antigravityObservation{source: source})
	i.note(reason)
}

func (i *antigravityDiscovery) note(reason string) {
	if !slices.Contains(i.diagnostics, reason) {
		i.diagnostics = append(i.diagnostics, reason)
	}
}

func antigravityExtensionFingerprint(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func readAntigravityExtensionFile(f *os.File) ([]byte, error) {
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxAntigravityExtensionFile+1))
	if err != nil || len(data) > maxAntigravityExtensionFile {
		return nil, errors.New(antigravityUnreadable)
	}
	return data, nil
}

// Open only paths assembled from the admitted roots, layer names, and checked
// entry IDs. Reopening from the filesystem root also checks every ancestor.
func openAntigravityExtension(path string, dir bool) (*os.File, error) {
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	fd, err := unix.Open("/", flags|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for n, part := range parts {
		openFlags := flags
		file := !dir && n == len(parts)-1
		var expected unix.Stat_t
		if file {
			if err := unix.Fstatat(fd, part, &expected, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				_ = unix.Close(fd)
				return nil, err
			}
			if expected.Mode&unix.S_IFMT != unix.S_IFREG || expected.Nlink != 1 {
				_ = unix.Close(fd)
				return nil, platform.ErrAntigravityPath
			}
		} else {
			openFlags |= unix.O_DIRECTORY
		}
		next, err := unix.Openat(fd, part, openFlags, 0)
		_ = unix.Close(fd)
		if err != nil {
			if file && errors.Is(err, fs.ErrNotExist) {
				// Fstatat observed the file in this directory just before open.
				return nil, platform.ErrAntigravityPath
			}
			return nil, err
		}
		fd = next
		if file {
			var opened unix.Stat_t
			if unix.Fstat(fd, &opened) != nil || opened.Dev != expected.Dev || opened.Ino != expected.Ino ||
				opened.Mode&unix.S_IFMT != unix.S_IFREG || opened.Nlink != 1 {
				_ = unix.Close(fd)
				return nil, platform.ErrAntigravityPath
			}
		}
	}
	return os.NewFile(uintptr(fd), path), nil
}

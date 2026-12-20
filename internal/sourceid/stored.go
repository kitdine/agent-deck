package sourceid

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"
)

// RowIdentity supplies persisted columns and any evidence for a legacy row.
type RowIdentity struct {
	Client   Client
	Kind     Kind
	Identity string

	// EventClients refers only to events with this exact stored source key.
	EventClients []Client
	// Home is supplied only by callers with verified discovery under that
	// absolute home. A migration with only database evidence leaves it empty.
	Home string
}

// ParseStored restores a persisted source key without changing its spelling.
// It reports false when evidence is malformed, insufficient or contradictory.
// A synthetic or detached key may have no kind encoded or supplied.
func ParseStored(stored string, row RowIdentity) (Key, bool) {
	if row.Kind != "" && !isKnownKind(row.Kind) {
		return Key{}, false
	}
	key, ok := storedIdentity(stored, row.Home)
	if !ok {
		return Key{}, false
	}
	if suffix, ok := strings.CutPrefix(row.Identity, "agy:"); ok && suffix != "" {
		if !isPath(stored) || !mergeClient(&key, Antigravity) {
			return Key{}, false
		}
		key.Kind = Conversation
	}
	if key.Kind != "" && row.Kind != "" && key.Kind != row.Kind {
		return Key{}, false
	}
	for _, client := range row.EventClients {
		if client == "" || !mergeClient(&key, client) {
			return Key{}, false
		}
	}
	if !mergeClient(&key, row.Client) || key.Client == "" {
		return Key{}, false
	}
	if row.Kind != "" {
		key.Kind = row.Kind
	}
	if isPath(stored) {
		if key.Kind == "" {
			switch key.Client {
			case Codex, Claude:
				key.Kind = Transcript
			case Antigravity:
				key.Kind = Conversation
			}
		}
		key = PathKey(key.Client, key.Kind, stored)
		return key, key != (Key{})
	}
	return key, true
}

func storedIdentity(stored, home string) (Key, bool) {
	key := Key{Stored: stored}
	switch {
	case isPath(stored):
		key.Client = discoveredPathClient(home, stored)
		return key, true
	case strings.HasPrefix(stored, otelPrefix):
		key.Kind = Telemetry
		key.Client = Codex
		suffix := strings.TrimPrefix(stored, otelPrefix)
		if client, session, projected := strings.Cut(suffix, "/"); projected {
			var known bool
			key.Client, known = LookupClient(client)
			return key, known && session != ""
		}
		return key, suffix != ""
	case strings.HasPrefix(stored, syntheticPrefix):
		// The same synthetic path can hold documents from multiple clients.
		return key, len(stored) > len(syntheticPrefix)
	case strings.HasPrefix(stored, detachedPrefix):
		client, digest, _ := strings.Cut(strings.TrimPrefix(stored, detachedPrefix), ":")
		var known bool
		key.Client, known = LookupClient(client)
		return key, known && isDetachedDigest(digest)
	default:
		if len(stored) > maxLogicalKeyBytes {
			return Key{}, false
		}
		parts := strings.Split(stored, ":")
		if len(parts) < 3 {
			return Key{}, false
		}
		key, err := LogicalKey(Client(parts[0]), Kind(parts[1]), parts[2:]...)
		return key, err == nil
	}
}

func mergeClient(key *Key, client Client) bool {
	if client == "" {
		return true
	}
	if _, ok := LookupClient(string(client)); !ok || (key.Client != "" && key.Client != client) {
		return false
	}
	key.Client = client
	return true
}

func isDetachedDigest(digest string) bool {
	if len(digest) != sha256.Size*2 || digest != strings.ToLower(digest) {
		return false
	}
	var bytes [sha256.Size]byte
	_, err := hex.Decode(bytes[:], []byte(digest))
	return err == nil
}

func discoveredPathClient(home, stored string) Client {
	if !isPath(home) {
		return ""
	}
	clean := path.Clean(stored)
	for _, root := range [...]struct {
		relative string
		client   Client
		// An unreadable native root can itself be a discovery checkpoint.
		allowRoot bool
	}{
		{".codex/archived_sessions", Codex, false},
		{".codex/sessions", Codex, false},
		{".claude/projects", Claude, false},
		{".gemini/antigravity-cli", Antigravity, true},
		{".gemini/antigravity", Antigravity, true},
		{".gemini/antigravity-ide", Antigravity, true},
		{".t3/userdata/providers/antigravity", Antigravity, false},
	} {
		rootPath := path.Join(home, root.relative)
		if (root.allowRoot && stored == rootPath) || strings.HasPrefix(clean, rootPath+"/") {
			return root.client
		}
	}
	return ""
}

// Package sourceid defines the identities shared by source readers and stores.
package sourceid

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Client is a client name in the source identity namespace.
type Client string

const (
	Codex       Client = "codex"
	Claude      Client = "claude"
	Antigravity Client = "antigravity"
	OpenCode    Client = "opencode"
)

// LookupClient resolves an exact name in the closed client namespace. Format
// registration determines separately whether the client is enabled.
func LookupClient(name string) (Client, bool) {
	switch client := Client(name); client {
	case Codex, Claude, Antigravity, OpenCode:
		return client, true
	default:
		return "", false
	}
}

// Kind identifies the type of source a key represents.
type Kind string

const (
	Transcript   Kind = "transcript"
	Conversation Kind = "conversation"
	Telemetry    Kind = "telemetry"
	DBSession    Kind = "db-session"
	Sidecar      Kind = "sidecar"
)

// Key carries source identity alongside its exact persisted spelling.
type Key struct {
	Client Client
	Kind   Kind
	Stored string
}

const (
	maxLogicalKeyBytes = 512
	otelPrefix         = "otel:"
	syntheticPrefix    = "agentdeck://"
	detachedPrefix     = "detached:"
)

var locatorSegment = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)

// PathKey preserves an absolute logical path byte for byte. It returns the
// zero Key for an invalid client, path or kind.
func PathKey(client Client, kind Kind, logicalPath string) Key {
	if _, ok := LookupClient(string(client)); !ok || !isPath(logicalPath) || !isPathKind(kind) {
		return Key{}
	}
	return Key{Client: client, Kind: kind, Stored: logicalPath}
}

// LogicalKey builds a key from opaque locator segments such as a proven
// database lineage ID and an encoded native session ID. The caller supplies
// those IDs, keeping user names and directory names out of the locator.
// OpenCode uses the persistent slot ID L and native session ID. L also
// qualifies session and message identities across replacements and restores.
// Physical object evidence never enters these keys.
func LogicalKey(client Client, kind Kind, segments ...string) (Key, error) {
	if _, ok := LookupClient(string(client)); !ok {
		return Key{}, errors.New("unknown client in logical source key")
	}
	if kind != DBSession {
		return Key{}, errors.New("invalid kind for logical source key")
	}
	if len(segments) == 0 {
		return Key{}, errors.New("logical source key requires a locator")
	}
	prefix := string(client) + ":" + string(kind)
	remaining := maxLogicalKeyBytes - len(prefix)
	for _, segment := range segments {
		if len(segment) >= remaining {
			return Key{}, errors.New("logical source key exceeds 512 bytes")
		}
		if !locatorSegment.MatchString(segment) {
			return Key{}, errors.New("invalid logical source key segment")
		}
		remaining -= 1 + len(segment)
	}
	return Key{Client: client, Kind: kind, Stored: prefix + ":" + strings.Join(segments, ":")}, nil
}

// Detached derives the reserved history key from the original Stored bytes.
func Detached(key Key) Key {
	if _, ok := LookupClient(string(key.Client)); !ok || key.Stored == "" {
		return Key{}
	}
	digest := sha256.Sum256([]byte(key.Stored))
	key.Stored = fmt.Sprintf("%s%s:%x", detachedPrefix, key.Client, digest)
	return key
}

func isPath(stored string) bool {
	return strings.HasPrefix(stored, "/") && !strings.ContainsRune(stored, 0)
}

func isPathKind(kind Kind) bool {
	switch kind {
	case Transcript, Conversation, Sidecar:
		return true
	default:
		return false
	}
}

func isKnownKind(kind Kind) bool {
	return isPathKind(kind) || kind == Telemetry || kind == DBSession
}

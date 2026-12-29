package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"sort"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

// LogicalMark is one live member of a database snapshot in one domain.
type LogicalMark struct {
	Key    sourceid.Key
	Domain Domain
	// Lineage normally identifies a persistent database. For OpenCode it is
	// the stable accounting ID L of the slot, even after replacement or
	// restore. Generation identifies this capture's consistent snapshot.
	Lineage, Generation, Revision string
	// CapturedToken is the item's upper bound in this snapshot. Tokens are
	// compared only for equality. For OpenCode a token proves work eligibility
	// in this round and contains no content digest.
	CapturedToken string
}

// LineageState is what a container capture proved about lineage.
type LineageState int

const (
	// ObservedEmpty is an initialized empty database with no assigned
	// lineage, history, pending recovery or registration conflict.
	ObservedEmpty LineageState = iota + 1
	// FirstAdmission carries a candidate lineage that is committed only with
	// the first batch of members.
	FirstAdmission
	// KnownLineage carries a proven lineage and may have zero members.
	KnownLineage
)

// ContainerCapture is the container evidence a capture returns on its own,
// even when no member exists.
type ContainerCapture struct {
	Client                       sourceid.Client
	ContainerKey, FormatID       string
	FormatRevision               int
	Generation, ProjectionDigest string
	State                        LineageState
	Lineage                      string
	RegistrationVersion          uint64
	// ObjectProof and AdapterProof are bounded and hold no path or content.
	// OpenCode checks the file object within a capture and for cursor or
	// receipt reuse. A different readable, supported object in a later
	// capture does not invalidate L or previously counted facts.
	ObjectProof, AdapterProof []byte
}

// DomainManifest summarizes the live members a complete enumeration of one
// domain produced.
type DomainManifest struct {
	Domain        Domain
	MemberCount   int
	MembersDigest string
}

// Container is a database container slot of a client.
type Container struct {
	Client sourceid.Client
	Slot   string
}

// CommittedRegistration is the committed registration of a container slot
// read back from the core database, with its history proof.
type CommittedRegistration struct {
	Version uint64
	Lineage string
	Proof   []byte
}

// Cursor is a logical cursor: an adapter-defined key with opaque state.
type Cursor struct {
	Key   string
	State []byte
}

// Prepared is a whole-member read up to the captured bound. OpenCode
// history pages (facts and position), token-bound history confirmations
// and single-view current publications are separate results. None proves
// completion of either other operation or substitutes for Prepared.
type Prepared struct {
	Mark          LogicalMark
	Records       []Record
	Next          Cursor
	VerifiedToken string
}

// LogicalSnapshot is one read-only consistent view of a database container.
// Every method honors context cancellation. OpenCode publishes usage only:
// no session manifest, member, cursor or placeholder. For OpenCode only a complete
// current inventory with container revalidation can establish absence.
type LogicalSnapshot interface {
	Enumerate(context.Context, Domain, func(LogicalMark) error) (DomainManifest, error)
	Read(context.Context, LogicalMark, Cursor) (Prepared, error)
	Revalidate(context.Context, LogicalMark, Prepared) error
	// RevalidateContainer is called before every publication, including one
	// with zero members, separately from member revalidation.
	RevalidateContainer(context.Context, ContainerCapture, DomainManifest) error
	Close() error
}

// DatabaseAdapter captures a snapshot of a database container.
type DatabaseAdapter interface {
	Capture(context.Context, Container, CommittedRegistration) (LogicalSnapshot, ContainerCapture, error)
}

// NewDomainManifest summarizes a complete enumeration. The digest is the
// SHA-256 of each (Stored, CapturedToken) pair, length-prefixed and sorted by
// Stored bytes; zero members give 0 and the digest of empty input.
func NewDomainManifest(domain Domain, marks []LogicalMark) DomainManifest {
	sorted := append([]LogicalMark(nil), marks...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Key.Stored < sorted[j].Key.Stored })
	digest := sha256.New()
	var buffer bytes.Buffer
	for _, mark := range sorted {
		for _, field := range []string{mark.Key.Stored, mark.CapturedToken} {
			buffer.Reset()
			_ = binary.Write(&buffer, binary.BigEndian, uint32(len(field)))
			buffer.WriteString(field)
			digest.Write(buffer.Bytes())
		}
	}
	return DomainManifest{Domain: domain, MemberCount: len(sorted), MembersDigest: hex.EncodeToString(digest.Sum(nil))}
}

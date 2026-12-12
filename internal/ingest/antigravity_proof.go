package ingest

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"strconv"
	"strings"
)

// AntigravityProofDomain identifies the owner of a committed checkpoint.
type AntigravityProofDomain byte

const (
	AntigravityProofUsage   AntigravityProofDomain = 1
	AntigravityProofSession AntigravityProofDomain = 2

	proofVersion             = 1
	proofSize                = 159
	proofWithReplacementSize = 288
)

var errAntigravityProof = errors.New("invalid Antigravity publication proof")

// AntigravityProofRow is supplied by the owner of the checked store handles.
// RootIdentity and StoreIdentity are canonical device:inode pairs. Identity is
// the agy:... source identity from the checkpoint, not the logical path.
type AntigravityProofRow struct {
	Domain                         AntigravityProofDomain
	RootIdentity, StoreIdentity    string
	SourceKey, SessionID, Identity string
	Size, Cursor                   int64
	Prefix                         string
}

// AntigravityProofPrefix describes a boundary to verify against the selected
// log. It cannot restore a parser or resume a hash.
type AntigravityProofPrefix struct {
	Cursor int64
	Digest [sha256.Size]byte
}

// Field order in these fixed-width values is the format-1 wire order.
// encoding/binary omits Go struct padding.
type proofPublication struct {
	ID     [16]byte
	Prefix AntigravityProofPrefix
}

type proofHeader struct {
	Version            byte
	Domain             AntigravityProofDomain
	HasReplacement     byte
	Store, Source, Log [sha256.Size]byte
	Reader             uint32
	Current            proofPublication
}

type proofReplacement struct {
	Domain AntigravityProofDomain
	Store  [sha256.Size]byte
	Target proofPublication
	Clean  AntigravityProofPrefix
}

// AntigravityProofRecord holds one P and at most one E. The two local file
// identities come from the verified row, never from the serialized record.
type AntigravityProofRecord struct {
	header      proofHeader
	replacement proofReplacement
	root, store string
}

func proofBinding(purpose string, parts ...string) [sha256.Size]byte {
	h := sha256.New()
	var length [4]byte
	for _, part := range append([]string{"antigravity-proof/" + purpose}, parts...) {
		binary.BigEndian.PutUint32(length[:], uint32(len(part)))
		h.Write(length[:])
		h.Write([]byte(part))
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return sum
}

func proofFileIdentity(value string) bool {
	device, inode, ok := strings.Cut(value, ":")
	if !ok {
		return false
	}
	d, err := strconv.ParseInt(device, 10, 64)
	if err != nil || strconv.FormatInt(d, 10) != device {
		return false
	}
	i, err := strconv.ParseUint(inode, 10, 64)
	return err == nil && strconv.FormatUint(i, 10) == inode
}

func proofDomainValid(domain AntigravityProofDomain) bool {
	return domain == AntigravityProofUsage || domain == AntigravityProofSession
}

// A prefixDigest checkpoint contains the digest of all bytes followed by the
// resumable state of the last complete SHA-256 block. Only the first is shared.
func proofRowDigest(prefix string, cursor int64) ([sha256.Size]byte, bool) {
	var digest [sha256.Size]byte
	sum, state, ok := strings.Cut(prefix, ".")
	h := sha256.New()
	initial, err := h.(encoding.BinaryMarshaler).MarshalBinary()
	if !ok || err != nil || len(sum) != hex.EncodedLen(len(digest)) || len(state) != hex.EncodedLen(len(initial)) {
		return digest, false
	}
	if _, err := hex.Decode(digest[:], []byte(sum)); err != nil {
		return digest, false
	}
	raw, err := hex.DecodeString(state)
	if err != nil || h.(encoding.BinaryUnmarshaler).UnmarshalBinary(raw) != nil {
		return digest, false
	}
	// Go's SHA-256 encoding ends in the number of bytes written. A pending
	// partial block lives outside h in prefixDigest and is never serialized.
	aligned := cursor - cursor%sha256.BlockSize
	if binary.BigEndian.Uint64(raw[len(raw)-8:]) != uint64(aligned) {
		return digest, false
	}
	canonical, err := h.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil || hex.EncodeToString(canonical) != state || hex.EncodeToString(digest[:]) != sum {
		return digest, false
	}
	if aligned == 0 && state != hex.EncodeToString(initial) || aligned == cursor && sum != hex.EncodeToString(h.Sum(nil)) {
		return digest, false
	}
	return digest, true
}

func (row AntigravityProofRow) record() (AntigravityProofRecord, error) {
	var r AntigravityProofRecord
	if !proofDomainValid(row.Domain) || row.Cursor <= 0 || row.Cursor > row.Size ||
		!proofFileIdentity(row.RootIdentity) || !proofFileIdentity(row.StoreIdentity) ||
		row.SourceKey == "" || row.SessionID == "" || uint64(len(row.SourceKey)) > math.MaxUint32 || uint64(len(row.SessionID)) > math.MaxUint32 {
		return r, errAntigravityProof
	}
	device, rest, ok := strings.Cut(strings.TrimPrefix(row.Identity, "agy:"), ":")
	inode, key, hasKey := strings.Cut(rest, ":")
	logID := device + ":" + inode
	if !IsAntigravitySourceIdentity(row.Identity) || !ok || !hasKey || !proofFileIdentity(logID) || len(key) != sha256.Size*2 {
		return r, errAntigravityProof
	}
	if _, err := hex.DecodeString(key); err != nil {
		return r, errAntigravityProof
	}
	digest, ok := proofRowDigest(row.Prefix, row.Cursor)
	if !ok {
		return r, errAntigravityProof
	}
	r.root, r.store = row.RootIdentity, row.StoreIdentity
	r.header = proofHeader{
		Version: proofVersion, Domain: row.Domain, Reader: antigravityReaderVersion,
		Store:   proofBinding("store", string([]byte{byte(row.Domain)}), row.RootIdentity, row.StoreIdentity),
		Source:  proofBinding("source", row.SourceKey, row.SessionID),
		Log:     proofBinding("log", logID),
		Current: proofPublication{Prefix: AntigravityProofPrefix{row.Cursor, digest}},
	}
	return r, nil
}

func (r *AntigravityProofRecord) valid() bool {
	if r == nil || r.header.Version != proofVersion || r.header.Reader != antigravityReaderVersion ||
		!proofDomainValid(r.header.Domain) || r.header.Current.ID == [16]byte{} || r.header.Current.Prefix.Cursor <= 0 {
		return false
	}
	if r.header.HasReplacement == 0 {
		return r.replacement == (proofReplacement{})
	}
	e, current := r.replacement, r.header.Current.Prefix
	return r.header.HasReplacement == 1 && proofDomainValid(e.Domain) && e.Domain != r.header.Domain &&
		e.Target.ID != [16]byte{} && e.Target.Prefix.Cursor > 0 && e.Clean.Cursor > 0 &&
		(e.Clean.Cursor < current.Cursor || e.Clean == current)
}

// DecodeAntigravityProofRecord accepts a raw database value (nil or []byte).
// An unusable proof never changes the original local checkpoint protection.
func DecodeAntigravityProofRecord(value any, row AntigravityProofRow) (*AntigravityProofRecord, error) {
	if value == nil {
		return nil, nil
	}
	raw, ok := value.([]byte)
	if !ok || len(raw) != proofSize && len(raw) != proofWithReplacementSize {
		return nil, errAntigravityProof
	}
	r, err := row.record()
	if err != nil {
		return nil, err
	}
	var header proofHeader
	if _, err = binary.Decode(raw[:proofSize], binary.BigEndian, &header); err != nil {
		return nil, errAntigravityProof
	}
	r.header.Current.ID = header.Current.ID
	if len(raw) == proofWithReplacementSize {
		r.header.HasReplacement = 1
		if _, err = binary.Decode(raw[proofSize:], binary.BigEndian, &r.replacement); err != nil {
			return nil, errAntigravityProof
		}
	}
	if header != r.header || !r.valid() {
		return nil, errAntigravityProof
	}
	return &r, nil
}

// MarshalBinary returns nil for an absent proof. Persist absence as SQL NULL.
func (r *AntigravityProofRecord) MarshalBinary() ([]byte, error) {
	if r == nil {
		return nil, nil
	}
	if !r.valid() {
		return nil, errAntigravityProof
	}
	raw, err := binary.Append(make([]byte, 0, proofWithReplacementSize), binary.BigEndian, r.header)
	if err == nil && r.header.HasReplacement == 1 {
		raw, err = binary.Append(raw, binary.BigEndian, r.replacement)
	}
	return raw, err
}

// Current returns P's boundary, not a parser checkpoint.
func (r *AntigravityProofRecord) Current() AntigravityProofPrefix {
	return r.header.Current.Prefix
}

func (r *AntigravityProofRecord) peerOf(other *AntigravityProofRecord) bool {
	return r.valid() && other.valid() && r.header.Domain != other.header.Domain &&
		r.root == other.root && r.store != other.store &&
		r.header.Source == other.header.Source && r.header.Log == other.header.Log
}

// Replaces matches the exact target P, independently of whether the target
// also holds an E. The caller must still verify both Clean and Current() against
// the log and revalidate the two rows at publication.
func (r *AntigravityProofRecord) Replaces(target *AntigravityProofRecord) (AntigravityProofPrefix, bool) {
	if r.peerOf(target) && r.header.HasReplacement == 1 &&
		r.replacement.Domain == target.header.Domain && r.replacement.Store == target.header.Store &&
		r.replacement.Target == target.header.Current {
		return r.replacement.Clean, true
	}
	return AntigravityProofPrefix{}, false
}

// AntigravityProofAction describes the caller's local checkpoint disposition.
// The caller must clear on conflict, removal or restricted retention, and
// must not publish an otherwise ineligible checkpoint.
type AntigravityProofAction byte

const (
	AntigravityProofKeep           AntigravityProofAction = iota + 1 // unchanged skip or rollback: no write
	AntigravityProofClear                                            // revoke: delete row or write NULL
	AntigravityProofPublish                                          // independent read, including usage rebuild
	AntigravityProofSessionRebuild                                   // explicit session rebuild only
	AntigravityProofBorrow                                           // independently parsed using peer's E
)

// AntigravityProofRelation is the result of checking an old prefix in the
// current file. Missing evidence is distinct from a verified mismatch.
type AntigravityProofRelation byte

const (
	AntigravityProofUnchecked AntigravityProofRelation = iota
	AntigravityProofContinues
	AntigravityProofReplaced
)

// AntigravityProofChange carries facts from the local read. Torn counts all
// torn lines, before recovery. Only pass a peer revalidated at publication.
type AntigravityProofChange struct {
	Action               AntigravityProofAction
	Local, Peer          AntigravityProofRelation
	FullRead, Recognized bool
	Torn                 int
}

// Apply decides what to persist atomically with the local checkpoint. It does
// not authorize reading or publishing data: file boundaries, coverage, source
// stability and transaction preconditions are checked by the caller.
func (c AntigravityProofChange) Apply(row AntigravityProofRow, prior, peer *AntigravityProofRecord) (*AntigravityProofRecord, error) {
	switch c.Action {
	case AntigravityProofKeep:
		return prior, nil
	case AntigravityProofClear:
		return nil, nil
	case AntigravityProofSessionRebuild:
		if row.Domain != AntigravityProofSession {
			return nil, errAntigravityProof
		}
	case AntigravityProofPublish, AntigravityProofBorrow:
	default:
		return nil, errAntigravityProof
	}
	if row.Cursor == 0 && c.Action != AntigravityProofBorrow {
		return nil, nil
	}
	r, err := row.record()
	if err != nil || c.Torn < 0 || c.Local > AntigravityProofReplaced || c.Peer > AntigravityProofReplaced {
		return nil, errAntigravityProof
	}
	same := prior.valid() && prior.header.Domain == r.header.Domain &&
		prior.header.Store == r.header.Store && prior.header.Source == r.header.Source &&
		prior.header.Log == r.header.Log
	rewritten := same && c.Local == AntigravityProofReplaced && prior.Current() != r.Current() &&
		c.FullRead && c.Recognized
	if c.Action == AntigravityProofBorrow {
		if _, ok := peer.Replaces(prior); !ok || !rewritten || c.Torn == 0 ||
			peer.Current().Cursor > row.Cursor || peer.Current().Cursor == row.Cursor && peer.Current() != r.Current() {
			return nil, errAntigravityProof
		}
	}
	if c.Action == AntigravityProofPublish && same && c.Local == AntigravityProofContinues {
		if prior.Current() == r.Current() {
			return prior, nil
		}
		if row.Cursor <= prior.Current().Cursor {
			return nil, errAntigravityProof
		}
		r.header.HasReplacement = prior.header.HasReplacement
		r.replacement = prior.replacement
	}
	for r.header.Current.ID == [16]byte{} {
		if _, err := rand.Read(r.header.Current.ID[:]); err != nil {
			return nil, err
		}
	}
	if c.Action == AntigravityProofPublish && rewritten && c.Torn == 0 &&
		c.Peer == AntigravityProofReplaced && r.peerOf(peer) && peer.Current() != r.Current() {
		r.header.HasReplacement = 1
		r.replacement = proofReplacement{
			Domain: peer.header.Domain, Store: peer.header.Store,
			Target: peer.header.Current, Clean: r.Current(),
		}
	}
	return &r, nil
}

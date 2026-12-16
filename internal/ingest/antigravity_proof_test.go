package ingest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// Independent format-1 vectors. Each binding is SHA-256 of the concatenated
// uint32be-length-prefixed parts (including purpose), computed outside Go.
// The issuer's current prefix is "alpha\nx\n"; the clean replacement was
// "alpha\n". The superseded session had a longer prefix, "older content\n".
const (
	proofStoreU = "3a86e1cbafc6b4e4d614ea663c1017e7b3770c578e32167b9c24e7d3121330c8"
	proofStoreS = "648ef9120b5ba2fc63b5f0f4350484bf491e2d34dd8a72cdd0373dd993629342"
	proofCommon = "411c4c4d581a75c8106baa0bca5f940d3b5b70775cade287e4e4ac08d339446d" +
		"d5303dae35956d686684d6398ee2a85e688cbcaf45500abe759d97d729fd9db0" + "00000006"
	proofCurrent = "0102030405060708090a0b0c0d0e0f10" + "0000000000000008" +
		"533aba9ce0280d6ff501dc2e478f35dbc584a26ec8ba2bc0f9a2fd433f805c45"
	proofOld = "1112131415161718191a1b1c1d1e1f20" + "000000000000000e" +
		"4c5665e73b49b61353b45e8d53741d06c70af0dd97d11a4972a95cee73b4b29f"
	proofClean  = "0000000000000006" + "b6a98d9ce9a2d9149288fa3df42d377c3e42737afdcdaf714e33c0a100b51060"
	proofP      = "010100" + proofStoreU + proofCommon + proofCurrent
	proofPE     = "010101" + proofStoreU + proofCommon + proofCurrent + "02" + proofStoreS + proofOld + proofClean
	proofTarget = "010200" + proofStoreS + proofCommon + proofOld
)

func proofBytes(t *testing.T, s string) []byte {
	t.Helper()
	raw, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func proofRow(domain AntigravityProofDomain, content string) AntigravityProofRow {
	db := "9:100"
	if domain == AntigravityProofSession {
		db = "9:101"
	}
	d := newPrefixDigest()
	_, _ = d.Write([]byte(content))
	return AntigravityProofRow{
		Domain: domain, RootIdentity: "-7:42", StoreIdentity: db,
		SourceKey: "brain/X", SessionID: "X", Identity: "agy:9:1234:" + strings.Repeat("a", 64),
		Size: int64(len(content)), Cursor: int64(len(content)), Prefix: d.proof().Digest,
	}
}

func TestAntigravityProofRecordVectors(t *testing.T) {
	u := proofRow(AntigravityProofUsage, "alpha\nx\n")
	s := proofRow(AntigravityProofSession, "older content\n")
	target, err := DecodeAntigravityProofRecord(proofBytes(t, proofTarget), s)
	if err != nil || target == nil {
		t.Fatalf("target: %v", err)
	}
	for _, tc := range []struct {
		wire string
		size int
	}{{proofP, 159}, {proofPE, 288}} {
		raw := proofBytes(t, tc.wire)
		r, err := DecodeAntigravityProofRecord(raw, u)
		if err != nil || r == nil {
			t.Fatalf("decode %d: %v", tc.size, err)
		}
		got, err := r.MarshalBinary()
		if err != nil || len(got) != tc.size || !bytes.Equal(got, raw) {
			t.Fatalf("encode %d: %x, %v", tc.size, got, err)
		}
		clean, ok := r.Replaces(target)
		if ok != (tc.size == 288) || ok && (clean.Cursor != 6 || !bytes.Equal(clean.Digest[:], proofBytes(t, proofClean[16:]))) {
			t.Fatalf("replacement = %+v, %v", clean, ok)
		}
	}
}

func decodeProof(t *testing.T, wire string, row AntigravityProofRow) *AntigravityProofRecord {
	t.Helper()
	r, err := DecodeAntigravityProofRecord(proofBytes(t, wire), row)
	if err != nil || r == nil {
		t.Fatalf("decode: %v", err)
	}
	return r
}

func TestAntigravityProofRecordPublication(t *testing.T) {
	u := proofRow(AntigravityProofUsage, "alpha\nx\n")
	s := proofRow(AntigravityProofSession, "older content\n")
	provider := decodeProof(t, proofPE, u)
	target := decodeProof(t, proofTarget, s)
	apply := func(c AntigravityProofChange, row AntigravityProofRow, prior, peer *AntigravityProofRecord) *AntigravityProofRecord {
		t.Helper()
		r, err := c.Apply(row, prior, peer)
		if err != nil {
			t.Fatalf("change %+v: %v", c, err)
		}
		return r
	}
	skip := AntigravityProofChange{Action: AntigravityProofKeep}
	if apply(skip, u, nil, nil) != nil || apply(skip, u, provider, nil) != provider {
		t.Fatal("skip or rollback changed the publication")
	}
	clear := AntigravityProofChange{Action: AntigravityProofClear}
	if apply(clear, u, provider, target) != nil {
		t.Fatal("revoked proof still available")
	}

	rewrite := AntigravityProofChange{
		Action: AntigravityProofPublish, FullRead: true, Recognized: true,
		Local: AntigravityProofReplaced, Peer: AntigravityProofReplaced,
	}
	old := proofRow(AntigravityProofUsage, "older content\n")
	first := apply(rewrite, old, nil, target)
	if !first.valid() || first.header.HasReplacement != 0 {
		t.Fatal("first read issued an endorsement")
	}
	clean := proofRow(AntigravityProofUsage, "alpha\n")
	next := apply(rewrite, clean, first, target)
	if boundary, ok := next.Replaces(target); !ok || boundary != next.Current() || next.header.Current.ID == first.header.Current.ID {
		t.Fatal("independent rewrite did not issue a new P and E")
	}
	reread := AntigravityProofChange{Action: AntigravityProofPublish, FullRead: true, Local: AntigravityProofContinues}
	u.Size++ // An incomplete trailing record does not move the cursor.
	u.Identity = "agy:9:1234:" + strings.Repeat("b", 64)
	if got := apply(reread, u, provider, nil); *got != *provider {
		t.Fatal("metadata-only reread or forced usage rebuild changed P or E")
	}
	appended := apply(AntigravityProofChange{Action: AntigravityProofPublish, Local: AntigravityProofContinues, Torn: 1}, u, next, nil)
	if appended.header.Current.ID == next.header.Current.ID || appended.replacement != next.replacement || appended.Current() != provider.Current() {
		t.Fatal("append must advance only P and preserve the exact earlier E")
	}
	borrow := AntigravityProofChange{Action: AntigravityProofBorrow, Local: AntigravityProofReplaced, FullRead: true, Recognized: true, Torn: 1}
	receiving := proofRow(AntigravityProofSession, "alpha\nx\n")
	received := apply(borrow, receiving, target, appended)
	if received.header.HasReplacement != 0 || received.header.Current.ID == target.header.Current.ID {
		t.Fatal("a borrowed rewrite was re-endorsed or reused its ID")
	}
	if _, ok := appended.Replaces(received); ok {
		t.Fatal("old E survived target replacement")
	}
	rebuilt := apply(AntigravityProofChange{Action: AntigravityProofSessionRebuild}, s, target, provider)
	if rebuilt.header.Current.ID == target.header.Current.ID || rebuilt.header.HasReplacement != 0 {
		t.Fatal("explicit session rebuild kept the same ID or issued E")
	}
	if _, ok := provider.Replaces(rebuilt); ok || !provider.valid() {
		t.Fatal("target ABA must invalidate the match, not the provider's P")
	}
	if _, err := borrow.Apply(receiving, rebuilt, provider); err == nil {
		t.Fatal("borrowed a stale proof")
	}
	again := apply(rewrite, old, next, nil)
	if again.header.Current.ID == first.header.Current.ID || again.header.Current.ID == next.header.Current.ID {
		t.Fatal("return to original bytes reused an ID")
	}
}

func TestAntigravityProofRecordRejectsInvalidStorage(t *testing.T) {
	row := proofRow(AntigravityProofUsage, "alpha\nx\n")
	absent, err := DecodeAntigravityProofRecord(nil, row)
	if err != nil || absent != nil {
		t.Fatalf("NULL decoded as %+v: %v", absent, err)
	}
	if wire, err := absent.MarshalBinary(); wire != nil || err != nil {
		t.Fatalf("absence encoded as %x: %v", wire, err)
	}
	reject := func(name string, value any, checkpoint AntigravityProofRow) {
		t.Helper()
		if r, err := DecodeAntigravityProofRecord(value, checkpoint); err == nil || r != nil {
			t.Errorf("accepted %s", name)
		}
	}
	raw := proofBytes(t, proofPE)
	reject("text", string(raw), row)
	reject("integer", 1, row)
	reject("empty blob", []byte{}, row)
	reject("typed nil blob", []byte(nil), row)
	for i := range raw {
		reject("truncated", raw[:i], row)
	}
	reject("trailing data", append(bytes.Clone(raw), 0), row)
	for name, field := range map[string]struct {
		offset int
		hex    string
	}{
		"version": {0, "02"}, "domain": {1, "03"}, "other owner": {1, "02"},
		"unknown flag": {2, "ff"}, "missing flag": {2, "00"},
		"old reader": {99, "00000005"}, "future reader": {99, "00000007"},
		"zero ID":     {103, strings.Repeat("00", 16)},
		"zero cursor": {119, "0000000000000000"}, "overflow": {119, "8000000000000000"},
		"unknown peer": {159, "ff"}, "own domain": {159, "01"},
		"zero target":     {192, strings.Repeat("00", 16)},
		"zero old cursor": {208, "0000000000000000"}, "old overflow": {208, "8000000000000000"},
		"zero clean cursor": {248, "0000000000000000"}, "clean overflow": {248, "8000000000000000"},
		"clean ahead": {248, "0000000000000009"}, "same cursor different digest": {248, "0000000000000008"},
	} {
		bad := bytes.Clone(raw)
		copy(bad[field.offset:], proofBytes(t, field.hex))
		reject(name, bad, row)
	}
	for _, offset := range []int{3, 35, 67, 127} {
		bad := bytes.Clone(raw)
		bad[offset] ^= 1
		reject("binding or digest mismatch", bad, row)
	}
	for name, change := range map[string]func(*AntigravityProofRow){
		"domain":         func(r *AntigravityProofRow) { r.Domain = AntigravityProofSession },
		"root":           func(r *AntigravityProofRow) { r.RootIdentity = "7:42" },
		"database":       func(r *AntigravityProofRow) { r.StoreIdentity = "9:101" },
		"source":         func(r *AntigravityProofRow) { r.SourceKey = "brain/Y" },
		"session":        func(r *AntigravityProofRow) { r.SessionID = "Y" },
		"device":         func(r *AntigravityProofRow) { r.Identity = strings.Replace(r.Identity, "9:", "8:", 1) },
		"inode":          func(r *AntigravityProofRow) { r.Identity = strings.Replace(r.Identity, "1234", "123", 1) },
		"cursor":         func(r *AntigravityProofRow) { r.Cursor-- },
		"size":           func(r *AntigravityProofRow) { r.Size-- },
		"row digest":     func(r *AntigravityProofRow) { r.Prefix = proofRow(r.Domain, "another\n").Prefix },
		"missing state":  func(r *AntigravityProofRow) { r.Prefix = r.Prefix[:64] },
		"bad state":      func(r *AntigravityProofRow) { r.Prefix = r.Prefix[:65] + "00" + r.Prefix[67:] },
		"bad hex":        func(r *AntigravityProofRow) { r.Prefix = "zz" + r.Prefix[2:] },
		"trailing state": func(r *AntigravityProofRow) { r.Prefix += ".00" },
		"other block": func(r *AntigravityProofRow) {
			r.Prefix = r.Prefix[:65] + proofRow(r.Domain, strings.Repeat("b", 64)).Prefix[65:]
		},
	} {
		changed := row
		change(&changed)
		reject(name, raw, changed)
	}
	// The provider's record remains well formed when only the target differs.
	target := decodeProof(t, proofTarget, proofRow(AntigravityProofSession, "older content\n"))
	for _, offset := range []int{160, 192, 215, 216} {
		other := bytes.Clone(raw)
		other[offset] ^= 1
		r, err := DecodeAntigravityProofRecord(other, row)
		if err != nil || r == nil {
			t.Fatalf("target mismatch at %d revoked local P: %v", offset, err)
		}
		if _, ok := r.Replaces(target); ok {
			t.Errorf("E matched another target at offset %d", offset)
		}
	}
}

func TestAntigravityProofRecordNoEndorsement(t *testing.T) {
	old := proofRow(AntigravityProofSession, "older content\n")
	newRow := proofRow(AntigravityProofSession, "alpha\n")
	prior := decodeProof(t, proofTarget, old)
	peer := decodeProof(t, proofP, proofRow(AntigravityProofUsage, "alpha\nx\n"))
	change := AntigravityProofChange{Action: AntigravityProofPublish, FullRead: true, Recognized: true,
		Local: AntigravityProofReplaced, Peer: AntigravityProofReplaced}
	issue, err := change.Apply(newRow, prior, peer)
	if err != nil || issue == nil {
		t.Fatal(err)
	}
	if clean, ok := issue.Replaces(peer); !ok || clean != issue.Current() {
		t.Fatal("session could not issue to usage")
	}
	for name, alter := range map[string]func(*AntigravityProofChange, *AntigravityProofRecord, *AntigravityProofRecord){
		"borrower at old reader": func(_ *AntigravityProofChange, _, p *AntigravityProofRecord) { p.header.Reader-- },
		"issuer at old reader":   func(_ *AntigravityProofChange, p, _ *AntigravityProofRecord) { p.header.Reader-- },
		"wrong root":             func(_ *AntigravityProofChange, _, p *AntigravityProofRecord) { p.root = "1:2" },
		"same database":          func(_ *AntigravityProofChange, p, q *AntigravityProofRecord) { q.store = p.store },
		"other log":              func(_ *AntigravityProofChange, _, p *AntigravityProofRecord) { p.header.Log[0] ^= 1 },
		"other session":          func(_ *AntigravityProofChange, _, p *AntigravityProofRecord) { p.header.Source[0] ^= 1 },
		"unknown local prefix":   func(c *AntigravityProofChange, _, _ *AntigravityProofRecord) { c.Local = AntigravityProofUnchecked },
		"other prefix continued": func(c *AntigravityProofChange, _, _ *AntigravityProofRecord) { c.Peer = AntigravityProofContinues },
		"other prefix unknown":   func(c *AntigravityProofChange, _, _ *AntigravityProofRecord) { c.Peer = AntigravityProofUnchecked },
		"not a full read":        func(c *AntigravityProofChange, _, _ *AntigravityProofRecord) { c.FullRead = false },
		"no recognized record":   func(c *AntigravityProofChange, _, _ *AntigravityProofRecord) { c.Recognized = false },
		"torn even if recovered": func(c *AntigravityProofChange, _, _ *AntigravityProofRecord) { c.Torn = 1 },
		"session rebuild": func(c *AntigravityProofChange, _, _ *AntigravityProofRecord) {
			c.Action = AntigravityProofSessionRebuild
		},
	} {
		c, local, remote := change, *prior, *peer
		alter(&c, &local, &remote)
		if r, err := c.Apply(newRow, &local, &remote); err != nil || r == nil || r.header.HasReplacement != 0 || r.header.Current.ID == prior.header.Current.ID {
			t.Errorf("%s did not produce only a fresh P: %v", name, err)
		}
	}
}

func TestAntigravityProofRecordPrefixAndBinding(t *testing.T) {
	publish := AntigravityProofChange{Action: AntigravityProofPublish}
	for _, length := range []int{1, 63, 64, 65, 183, 220, 311, 402} {
		content := strings.Repeat("a", length-1) + "\n"
		row := proofRow(AntigravityProofUsage, content)
		row.Identity = "agy:-9223372036854775808:18446744073709551615:" + strings.Repeat("b", 64)
		p, err := publish.Apply(row, nil, nil)
		if err != nil || p == nil || p.Current().Digest != sha256.Sum256([]byte(content)) {
			t.Fatalf("length %d: digest/state confusion: %v", length, err)
		}
		raw, err := p.MarshalBinary()
		if err != nil || len(raw) != 159 || !bytes.Equal(raw[127:], p.header.Current.Prefix.Digest[:]) {
			t.Fatalf("length %d: bad serialization: %v", length, err)
		}
		back, err := DecodeAntigravityProofRecord(raw, row)
		if err != nil || back == nil || *back != *p {
			t.Fatalf("round trip %d: %v", length, err)
		}
	}
	for _, identity := range []string{"", "summary", "agy:summary:" + strings.Repeat("b", 64), "agy:1:2:not-a-digest", "agy:01:2:", "agy:1:2:3:" + strings.Repeat("b", 64), "agy:1:18446744073709551616:" + strings.Repeat("b", 64)} {
		row := proofRow(AntigravityProofUsage, "a\n")
		row.Identity = identity
		if got, err := publish.Apply(row, nil, nil); err == nil || got != nil {
			t.Errorf("accepted bad log identity %q", identity)
		}
	}
	if got, err := publish.Apply(AntigravityProofRow{}, nil, nil); err != nil || got != nil {
		t.Fatal("zero cursor should not issue P")
	}
}

func TestAntigravityProofRecordSameBytesNewPublication(t *testing.T) {
	row := proofRow(AntigravityProofUsage, "alpha\nx\n")
	old := decodeProof(t, proofPE, row)
	reread := AntigravityProofChange{Action: AntigravityProofPublish, FullRead: true, Recognized: true, Local: AntigravityProofContinues}
	for _, kind := range []string{"reader", "root", "store", "device", "inode", "source", "revoked"} {
		destination, prior := row, *old
		switch kind {
		case "reader":
			prior.header.Reader--
		case "root":
			destination.RootIdentity = "-7:43"
		case "store":
			destination.StoreIdentity = "9:102"
		case "device":
			destination.Identity = strings.Replace(row.Identity, "agy:9:", "agy:19:", 1)
		case "inode":
			destination.Identity = strings.Replace(row.Identity, "1234:", "12345:", 1)
		case "source":
			destination.SourceKey = "brain/Y"
		case "revoked":
			prior = AntigravityProofRecord{}
		}
		got, err := reread.Apply(destination, &prior, nil)
		if err != nil || !got.valid() || got.header.Current.ID == old.header.Current.ID || got.header.HasReplacement != 0 {
			t.Errorf("%s: expected fresh P alone, got %v", kind, err)
		}
	}
}

func TestAntigravityProofRecordBorrowRequiresExactTarget(t *testing.T) {
	u := proofRow(AntigravityProofUsage, "alpha\nx\n")
	s := proofRow(AntigravityProofSession, "older content\n")
	target := decodeProof(t, proofTarget, s)
	issuer := decodeProof(t, proofPE, u)
	commit := AntigravityProofChange{Action: AntigravityProofBorrow, Local: AntigravityProofReplaced, FullRead: true, Recognized: true, Torn: 1}
	for _, invalid := range []string{"", "alpha\n", "changed\n"} {
		got, err := commit.Apply(proofRow(AntigravityProofSession, invalid), target, issuer)
		if err == nil || got != nil {
			t.Errorf("borrow accepted incompatible current boundary at %d bytes", len(invalid))
		}
	}
	receiver := proofRow(AntigravityProofSession, "alpha\nx\n")
	for _, bad := range []*AntigravityProofRecord{nil, target, decodeProof(t, proofP, u)} {
		if got, err := commit.Apply(receiver, target, bad); err == nil || got != nil {
			t.Error("borrow accepted without an exact endorsement")
		}
	}
	// Even when a new target has the same bytes, a new publication ID cannot
	// inherit E. A mismatch must not mutate the original issuer or receiver.
	changed := *target
	changed.header.Current.ID[0] ^= 1
	if _, ok := issuer.Replaces(&changed); ok {
		t.Fatal("stale E matched the new ID")
	}
	if _, ok := issuer.Replaces(target); !ok {
		t.Fatal("a failed match damaged an independently valid P/E")
	}
}

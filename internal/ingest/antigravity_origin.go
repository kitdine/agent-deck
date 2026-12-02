package ingest

import (
	"bytes"
	"encoding/binary"
)

const (
	antigravitySummaryMetadata       = 17
	antigravitySummaryTrajectoryType = 22
	antigravityBrainUpdate           = 16
	antigravityMetadataParent        = 5
	antigravityMetadataRoot          = 6
	antigravityMetadataDepth         = 17
)

// rawAntigravityBrainUpdate projects the dedicated BRAIN_UPDATE trajectory type
// from the agy 1.5.21 CascadeTrajectorySummary descriptor. The metadata root
// binds it to the candidate summary row. No other protobuf data is retained.
func rawAntigravityBrainUpdate(raw []byte, id string) bool {
	var metadata []byte
	var seenMetadata, seenType, brainUpdate bool
	fields := antigravitySummaryFields{remaining: raw}
	for fields.next() {
		switch fields.number {
		case antigravitySummaryMetadata:
			if seenMetadata || fields.wire != 2 {
				return false
			}
			seenMetadata, metadata = true, fields.data
		case antigravitySummaryTrajectoryType:
			if seenType || fields.wire != 0 {
				return false
			}
			seenType, brainUpdate = true, fields.integer == antigravityBrainUpdate
		}
	}
	if fields.invalid || !brainUpdate || len(metadata) == 0 {
		return false
	}
	root := antigravitySummaryFields{remaining: metadata}
	var matched bool
	for root.next() {
		switch root.number {
		case antigravityMetadataParent:
			if root.wire != 2 || len(root.data) != 0 {
				return false
			}
		case antigravityMetadataRoot:
			if matched || root.wire != 2 || !bytes.Equal(root.data, []byte(id)) {
				return false
			}
			matched = true
		case antigravityMetadataDepth:
			if root.wire != 0 || root.integer != 0 {
				return false
			}
		}
	}
	return matched && !root.invalid
}

// antigravitySummaryFields reads one protobuf field at a time. Unknown
// length-delimited fields are skipped without decoding their contents.
type antigravitySummaryFields struct {
	remaining []byte
	data      []byte
	number    uint64
	wire      uint64
	integer   uint64
	invalid   bool
}

func (f *antigravitySummaryFields) next() bool {
	if len(f.remaining) == 0 {
		return false
	}
	tag, count := binary.Uvarint(f.remaining)
	f.number, f.wire = tag>>3, tag&7
	if count <= 0 || f.number == 0 || f.number > (1<<29)-1 {
		f.invalid = true
		return false
	}
	f.remaining = f.remaining[count:]
	var length uint64
	switch f.wire {
	case 0, 2:
		value, count := binary.Uvarint(f.remaining)
		if count <= 0 {
			f.invalid = true
			return false
		}
		f.remaining = f.remaining[count:]
		if f.wire == 0 {
			f.integer = value
			return true
		}
		length = value
	case 1:
		length = 8
	case 5:
		length = 4
	default:
		f.invalid = true
		return false
	}
	if length > uint64(len(f.remaining)) {
		f.invalid = true
		return false
	}
	f.data, f.remaining = f.remaining[:length], f.remaining[length:]
	return true
}

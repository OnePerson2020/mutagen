package core

import (
	"sort"

	"google.golang.org/protobuf/encoding/protowire"
)

// SnapshotEncoder encodes snapshots to the same bytes as deterministic Protocol
// Buffers marshaling, but reuses the encodings of directory entries shared with
// the previously encoded snapshot. Accelerated scans share unchanged directory
// entries with their baseline, so encoding a rescanned snapshot only re-encodes
// changed directories and their parents. Entries must not be modified once
// encoded. The zero value is ready for use.
type SnapshotEncoder struct {
	// directories maps the non-empty directory entries of the last encoded
	// snapshot to their encodings.
	directories map[*Entry][]byte
}

// Encode encodes a snapshot.
func (e *SnapshotEncoder) Encode(snapshot *Snapshot) []byte {
	previous := e.directories
	e.directories = make(map[*Entry][]byte, len(previous))
	var buffer []byte
	if snapshot.Content != nil {
		buffer = protowire.AppendTag(buffer, 1, protowire.BytesType)
		buffer = protowire.AppendBytes(buffer, e.entry(snapshot.Content, previous))
	}
	buffer = appendBool(buffer, 2, snapshot.PreservesExecutability)
	buffer = appendBool(buffer, 3, snapshot.DecomposesUnicode)
	buffer = appendUint(buffer, 4, snapshot.Directories)
	buffer = appendUint(buffer, 5, snapshot.Files)
	buffer = appendUint(buffer, 6, snapshot.SymbolicLinks)
	buffer = appendUint(buffer, 7, snapshot.TotalFileSize)
	return buffer
}

// entry encodes an entry, reusing the previous encoding of a directory.
func (e *SnapshotEncoder) entry(entry *Entry, previous map[*Entry][]byte) []byte {
	if entry == nil {
		return nil
	}
	if encoded, ok := previous[entry]; ok {
		e.keep(entry, encoded, previous)
		return encoded
	}
	names := make([]string, 0, len(entry.Contents))
	for name := range entry.Contents {
		names = append(names, name)
	}
	sort.Strings(names)

	// Encode the contents first so that the buffer can be allocated once.
	contents := make([][]byte, len(names))
	size := protowire.SizeTag(1) + protowire.SizeVarint(uint64(entry.Kind)) +
		protowire.SizeTag(8) + protowire.SizeBytes(len(entry.Digest)) +
		protowire.SizeTag(9) + 1 +
		protowire.SizeTag(12) + protowire.SizeBytes(len(entry.Target)) +
		protowire.SizeTag(15) + protowire.SizeBytes(len(entry.Problem))
	for i, name := range names {
		contents[i] = e.entry(entry.Contents[name], previous)
		size += protowire.SizeTag(5) + protowire.SizeBytes(mapItemSize(name, contents[i]))
	}
	buffer := make([]byte, 0, size)
	buffer = appendUint(buffer, 1, uint64(entry.Kind))
	for i, name := range names {
		buffer = protowire.AppendTag(buffer, 5, protowire.BytesType)
		buffer = protowire.AppendVarint(buffer, uint64(mapItemSize(name, contents[i])))
		buffer = protowire.AppendTag(buffer, 1, protowire.BytesType)
		buffer = protowire.AppendString(buffer, name)
		buffer = protowire.AppendTag(buffer, 2, protowire.BytesType)
		buffer = protowire.AppendBytes(buffer, contents[i])
	}
	if len(entry.Digest) > 0 {
		buffer = protowire.AppendTag(buffer, 8, protowire.BytesType)
		buffer = protowire.AppendBytes(buffer, entry.Digest)
	}
	buffer = appendBool(buffer, 9, entry.Executable)
	if entry.Target != "" {
		buffer = protowire.AppendTag(buffer, 12, protowire.BytesType)
		buffer = protowire.AppendString(buffer, entry.Target)
	}
	if entry.Problem != "" {
		buffer = protowire.AppendTag(buffer, 15, protowire.BytesType)
		buffer = protowire.AppendString(buffer, entry.Problem)
	}
	if len(entry.Contents) > 0 {
		e.directories[entry] = buffer
	}
	return buffer
}

// keep carries a reused directory's encoding, and those of the directories
// beneath it, over to the current generation.
func (e *SnapshotEncoder) keep(entry *Entry, encoded []byte, previous map[*Entry][]byte) {
	e.directories[entry] = encoded
	for _, content := range entry.Contents {
		if content != nil && len(content.Contents) > 0 {
			if encoded, ok := previous[content]; ok {
				e.keep(content, encoded, previous)
			}
		}
	}
}

// mapItemSize returns the encoded size of a contents map item.
func mapItemSize(name string, content []byte) int {
	return protowire.SizeTag(1) + protowire.SizeBytes(len(name)) +
		protowire.SizeTag(2) + protowire.SizeBytes(len(content))
}

// appendUint appends a non-zero varint field.
func appendUint(buffer []byte, number protowire.Number, value uint64) []byte {
	if value == 0 {
		return buffer
	}
	buffer = protowire.AppendTag(buffer, number, protowire.VarintType)
	return protowire.AppendVarint(buffer, value)
}

// appendBool appends a true boolean field.
func appendBool(buffer []byte, number protowire.Number, value bool) []byte {
	if !value {
		return buffer
	}
	return appendUint(buffer, number, 1)
}

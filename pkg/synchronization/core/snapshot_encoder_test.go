package core

import (
	"bytes"
	"testing"

	"google.golang.org/protobuf/proto"
)

// TestSnapshotEncoderFields verifies that SnapshotEncoder matches deterministic
// marshaling for every entry field, including when it reuses the encoding of a
// directory shared with the previous snapshot.
func TestSnapshotEncoderFields(t *testing.T) {
	shared := &Entry{Contents: map[string]*Entry{
		"file":    {Kind: EntryKind_File, Digest: []byte{1, 2, 3}, Executable: true},
		"link":    {Kind: EntryKind_SymbolicLink, Target: "../file"},
		"bad":     {Kind: EntryKind_Problematic, Problem: "unreadable"},
		"ignored": {Kind: EntryKind_Untracked},
		"empty":   {},
		"phantom": {Kind: EntryKind_PhantomDirectory, Contents: map[string]*Entry{"x": {Kind: EntryKind_File}}},
	}}
	first := &Snapshot{
		Content:                &Entry{Contents: map[string]*Entry{"shared": shared, "b": {Kind: EntryKind_File}}},
		PreservesExecutability: true,
		Directories:            4, Files: 3, SymbolicLinks: 1, TotalFileSize: 1 << 40,
	}
	second := &Snapshot{
		Content:           &Entry{Contents: map[string]*Entry{"shared": shared, "a": {}}},
		DecomposesUnicode: true,
	}
	var encoder SnapshotEncoder
	for _, snapshot := range []*Snapshot{first, second, {}, second} {
		expected, err := proto.MarshalOptions{Deterministic: true}.Marshal(snapshot)
		if err != nil {
			t.Fatal("unable to marshal snapshot:", err)
		}
		if !bytes.Equal(encoder.Encode(snapshot), expected) {
			t.Fatal("encoding differs from deterministic marshaling")
		}
	}
}

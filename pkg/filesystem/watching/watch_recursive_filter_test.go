package watching

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSkipped tests that an event path is skipped when the filter skips a
// directory above it, and that its leaf is judged as what's on disk.
func TestSkipped(t *testing.T) {
	target := t.TempDir()
	if err := os.MkdirAll(filepath.Join(target, "keep", "d.tmp"), 0700); err != nil {
		t.Fatal("unable to create directories:", err)
	}
	if err := os.WriteFile(filepath.Join(target, "keep", "f.tmp"), []byte("data"), 0600); err != nil {
		t.Fatal("unable to write file:", err)
	}

	// Skip anything named "skip" and files (only) ending in ".tmp".
	filter := func(path string, directory, parentMasked bool) (bool, bool) {
		base := filepath.Base(path)
		if base == "skip" || (!directory && filepath.Ext(base) == ".tmp") {
			return true, true
		}
		return false, parentMasked
	}

	for path, expected := range map[string]bool{
		"":           false,
		"a":          false,
		"skip":       true,
		"skip/a/b":   true,
		"a/skip/b":   true,
		"keep/f.tmp": true,  // a file
		"keep/d.tmp": false, // a directory
		"gone.tmp":   false, // gone: it might have been a directory
	} {
		if skipped(target, path, filter) != expected {
			t.Errorf("skipped(%q) != %t", path, expected)
		}
	}
}

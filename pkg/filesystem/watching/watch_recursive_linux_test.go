//go:build linux && !(mutagensspl && mutagenfanotify)

package watching

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestRecursiveWatcherInotifyTree tests the inotify-specific tree handling:
// directories that predate the watch, renamed directories, and directories
// created with contents.
func TestRecursiveWatcherInotifyTree(t *testing.T) {
	directory := t.TempDir()
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(directory, path), []byte("data"), 0600); err != nil {
			t.Fatal("unable to write file:", err)
		}
	}

	// A directory that exists before the watch is covered by the initial walk.
	if err := os.MkdirAll(filepath.Join(directory, "a", "b"), 0700); err != nil {
		t.Fatal("unable to create directories:", err)
	}
	watcher, err := NewRecursiveWatcher(directory)
	if err != nil {
		t.Fatal("unable to establish watch:", err)
	}
	defer watcher.Terminate()
	write("a/b/old")
	verifyWatchEvent(t, watcher, map[string]bool{"a/b/old": true})

	// After a rename, descendants are reported under the new path.
	if err := os.Rename(filepath.Join(directory, "a"), filepath.Join(directory, "c")); err != nil {
		t.Fatal("unable to rename directory:", err)
	}
	verifyWatchEvent(t, watcher, map[string]bool{"a": true, "c": true})
	write("c/b/new")
	verifyWatchEvent(t, watcher, map[string]bool{"c/b/new": true})

	// Nested directories created at once are all watched.
	if err := os.MkdirAll(filepath.Join(directory, "d", "e"), 0700); err != nil {
		t.Fatal("unable to create directories:", err)
	}
	verifyWatchEvent(t, watcher, map[string]bool{"d": true})
	write("d/e/f")
	verifyWatchEvent(t, watcher, map[string]bool{"d/e/f": true})
}

// TestRecursiveWatcherFilter tests that a filtered watcher places no watches in
// skipped directories and reports no events for skipped content.
func TestRecursiveWatcherFilter(t *testing.T) {
	directory := t.TempDir()
	for _, path := range []string{"keep/sub", "skip/a/b"} {
		if err := os.MkdirAll(filepath.Join(directory, path), 0700); err != nil {
			t.Fatal("unable to create directories:", err)
		}
	}
	filter := func(path string, _, _ bool) (bool, bool) {
		return path == "skip" || filepath.Base(path) == "ignored", false
	}
	watcher, err := NewFilteredRecursiveWatcher(directory, filter)
	if err != nil {
		t.Fatal("unable to establish watch:", err)
	}
	defer watcher.Terminate()

	// The target, keep, and keep/sub are watched; skip and its subtree aren't.
	if count := len(watcher.(*recursiveWatcher).directories); count != 3 {
		t.Fatal("unexpected watch count:", count)
	}

	// Skipped content raises no event, so the first event is the last write's.
	for _, path := range []string{"skip/a/file", "keep/ignored", "keep/sub/file"} {
		if err := os.WriteFile(filepath.Join(directory, path), []byte("data"), 0600); err != nil {
			t.Fatal("unable to write file:", err)
		}
	}
	select {
	case path := <-watcher.Events():
		if path != "keep/sub/file" {
			t.Fatal("unexpected event path:", path)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event reception deadline exceeded")
	}
}

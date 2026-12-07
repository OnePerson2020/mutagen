package core

import (
	"bytes"
	"context"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/mutagen-io/mutagen/pkg/filesystem/behavior"
	"github.com/mutagen-io/mutagen/pkg/synchronization/core/ignore"
	mutagenignore "github.com/mutagen-io/mutagen/pkg/synchronization/core/ignore/mutagen"
)

// TestScanAcceleratedMatchesFull verifies that accelerated scans, which reuse
// the baseline and copies of the old caches, yield the same snapshot (including
// totals) and caches as full scans across random filesystem changes, given only
// the re-check paths that a watcher would report for each change.
func TestScanAcceleratedMatchesFull(t *testing.T) {
	root := t.TempDir()
	random := rand.New(rand.NewPCG(1, 2))
	ignorer, err := mutagenignore.NewIgnorer([]string{"*.log", "skip", "phantom", "!phantom/keep"})
	if err != nil {
		t.Fatal("unable to create ignorer:", err)
	}
	scan := func(baseline *Snapshot, recheck map[string]bool, cache *Cache, ignoreCache ignore.IgnoreCache) (*Snapshot, *Cache, ignore.IgnoreCache) {
		t.Helper()
		snapshot, cache, ignoreCache, err := Scan(context.Background(), root, baseline, recheck,
			newTestingHasher(), cache, ignorer, ignoreCache,
			behavior.ProbeMode_ProbeModeAssume, SymbolicLinkMode_SymbolicLinkModePortable, PermissionsMode_PermissionsModePortable,
		)
		if err != nil {
			t.Fatal("scan failed:", err)
		}
		return snapshot, cache, ignoreCache
	}
	names := []string{"a", "b", "c.txt", "d.log", "skip", "phantom", "keep"}
	name := func() string { return names[random.IntN(len(names))] }
	absolute := func(path string) string { return filepath.Join(root, filepath.FromSlash(path)) }
	write := func(path string) {
		file, err := os.OpenFile(absolute(path), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal("unable to open file:", err)
		}
		// Appending always changes the size, so the digest cache can't mask it.
		if _, err := file.Write([]byte(strings.Repeat("x", 1+random.IntN(64)))); err != nil {
			t.Fatal("unable to write file:", err)
		}
		file.Close()
	}
	exists := func(path string) bool {
		_, err := os.Lstat(absolute(path))
		return err == nil
	}
	join := func(directory, name string) string {
		if directory == "" {
			return name
		}
		return directory + "/" + name
	}

	// The encoder persists across steps so that it reuses directory encodings.
	var encoder SnapshotEncoder
	checkEncoding := func(step int, snapshot *Snapshot) {
		t.Helper()
		expected, err := proto.MarshalOptions{Deterministic: true}.Marshal(snapshot)
		if err != nil {
			t.Fatal("unable to marshal snapshot:", err)
		}
		if !bytes.Equal(encoder.Encode(snapshot), expected) {
			t.Fatalf("step %d: encoding differs from deterministic marshaling", step)
		}
	}

	snapshot, cache, ignoreCache := scan(nil, nil, nil, nil)
	checkEncoding(-1, snapshot)
	for step := 0; step < 400; step++ {
		// Collect the current directories and files.
		directories, files := []string{""}, []string(nil)
		filepath.WalkDir(root, func(path string, entry fs.DirEntry, _ error) error {
			if relative, _ := filepath.Rel(root, path); relative != "." {
				if entry.IsDir() {
					directories = append(directories, filepath.ToSlash(relative))
				} else {
					files = append(files, filepath.ToSlash(relative))
				}
			}
			return nil
		})
		directory := directories[random.IntN(len(directories))]

		// Apply a random change and record what a watcher would report.
		recheck := make(map[string]bool)
		switch operation := random.IntN(7); {
		case operation == 0 || len(files) == 0: // create or extend a file
			if path := join(directory, name()); !isDirectory(absolute(path)) {
				write(path)
				recheck[path] = true
			}
		case operation == 1: // remove a file
			path := files[random.IntN(len(files))]
			os.Remove(absolute(path))
			recheck[path] = true
		case operation == 2: // create a directory tree with content
			if path := join(directory, name()); !exists(path) {
				os.MkdirAll(absolute(join(path, name())), 0700)
				write(join(path, name()+".f"))
				recheck[path] = true
			}
		case operation == 3 && directory != "": // remove a directory tree
			os.RemoveAll(absolute(directory))
			recheck[directory] = true
		case operation == 4 && directory != "": // rename a directory
			target := join(directories[random.IntN(len(directories))], name())
			if !exists(target) && !strings.HasPrefix(target+"/", directory+"/") {
				if os.Rename(absolute(directory), absolute(target)) == nil {
					recheck[directory], recheck[target] = true, true
				}
			}
		case operation == 5 && len(files) > 0: // replace a file with a directory
			path := files[random.IntN(len(files))]
			os.Remove(absolute(path))
			os.Mkdir(absolute(path), 0700)
			write(join(path, name()+".f"))
			recheck[path] = true
		case operation == 6 && directory != "": // replace a directory with a file
			os.RemoveAll(absolute(directory))
			write(directory)
			recheck[directory] = true
		}
		if len(recheck) == 0 {
			continue
		}

		// Compare an accelerated scan with a full scan.
		snapshot, cache, ignoreCache = scan(snapshot, recheck, cache, ignoreCache)
		checkEncoding(step, snapshot)
		fullSnapshot, fullCache, fullIgnoreCache := scan(nil, nil, nil, nil)
		if !proto.Equal(snapshot, fullSnapshot) {
			t.Fatalf("step %d (%v): snapshots differ\naccelerated: %d dirs, %d files, %d bytes\nfull: %d dirs, %d files, %d bytes",
				step, recheck, snapshot.Directories, snapshot.Files, snapshot.TotalFileSize,
				fullSnapshot.Directories, fullSnapshot.Files, fullSnapshot.TotalFileSize)
		}
		if !maps.EqualFunc(cache.Entries, fullCache.Entries, func(a, b *CacheEntry) bool { return proto.Equal(a, b) }) {
			t.Fatalf("step %d (%v): digest caches differ: %d vs %d entries", step, recheck, len(cache.Entries), len(fullCache.Entries))
		}
		if !maps.Equal(ignoreCache, fullIgnoreCache) {
			t.Fatalf("step %d (%v): ignore caches differ: %d vs %d entries", step, recheck, len(ignoreCache), len(fullIgnoreCache))
		}
	}
}

// isDirectory reports whether the path is a directory.
func isDirectory(path string) bool {
	metadata, err := os.Lstat(path)
	return err == nil && metadata.IsDir()
}

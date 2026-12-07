//go:build linux && !(mutagensspl && mutagenfanotify)

package watching

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// RecursiveWatchingSupported indicates whether or not the current platform
// supports native recursive watching. On Linux, recursive watching is emulated
// with one inotify watch per directory.
const RecursiveWatchingSupported = true

const (
	// inotifyRecursiveMask is the event mask used for every watched directory.
	inotifyRecursiveMask = unix.IN_MODIFY | unix.IN_ATTRIB |
		unix.IN_CREATE | unix.IN_DELETE |
		unix.IN_MOVED_FROM | unix.IN_MOVED_TO |
		unix.IN_DELETE_SELF | unix.IN_MOVE_SELF |
		unix.IN_ONLYDIR | unix.IN_DONT_FOLLOW | unix.IN_EXCL_UNLINK
	// inotifyReadBufferSize fits at least 64 events with maximum-length names.
	inotifyReadBufferSize = 64 * (unix.SizeofInotifyEvent + unix.NAME_MAX + 1)
)

// recursiveWatcher implements RecursiveWatcher using one inotify watch per
// directory.
type recursiveWatcher struct {
	// target is the watch root.
	target string
	// watch wraps the non-blocking inotify descriptor so that reads go through
	// the Go poller and closing it unblocks the run loop.
	watch *os.File
	// raw provides safe access to the descriptor for adding watches.
	raw syscall.RawConn
	// paths maps watch descriptors to target-relative directory paths. After
	// construction it is only accessed by the run loop.
	paths map[int32]string
	// events is the event delivery channel.
	events chan string
	// writeErrorOnce ensures that only one error is written to errors.
	writeErrorOnce sync.Once
	// errors is the error delivery channel.
	errors chan error
	// cancel is the run loop cancellation function.
	cancel context.CancelFunc
	// done is the run loop completion signaling mechanism.
	done sync.WaitGroup
}

// NewRecursiveWatcher creates a new inotify-based recursive watcher using the
// specified target path.
func NewRecursiveWatcher(target string) (RecursiveWatcher, error) {
	// Enforce that the watch target path is absolute.
	if !filepath.IsAbs(target) {
		return nil, errors.New("watch target path must be absolute")
	}

	// Create the inotify instance.
	descriptor, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("unable to initialize inotify: %w", err)
	}
	watch := os.NewFile(uintptr(descriptor), "inotify")
	raw, err := watch.SyscallConn()
	if err != nil {
		watch.Close()
		return nil, fmt.Errorf("unable to access inotify descriptor: %w", err)
	}

	// Create the watcher and watch the existing directory tree.
	watcher := &recursiveWatcher{
		target: filepath.Clean(target),
		watch:  watch,
		raw:    raw,
		paths:  make(map[int32]string),
		events: make(chan string),
		errors: make(chan error, 1),
	}
	if err := watcher.watchTree(""); err != nil {
		watch.Close()
		return nil, err
	}

	// Start the run loop.
	ctx, cancel := context.WithCancel(context.Background())
	watcher.cancel = cancel
	watcher.done.Add(1)
	go func() {
		err := watcher.run(ctx)
		watcher.writeErrorOnce.Do(func() {
			watcher.errors <- err
		})
		watcher.done.Done()
	}()

	// Success.
	return watcher, nil
}

// watchTree watches the directory at the specified target-relative path and
// every directory beneath it. Watching an already watched directory updates its
// recorded path, which keeps paths correct after a directory is renamed.
func (w *recursiveWatcher) watchTree(path string) error {
	// A directory below the target can vanish or turn out not to be a
	// directory while we walk; the event for that change is reported by its
	// parent's watch, so it's safe to skip.
	skippable := func(err error) bool {
		return path != "" && (errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.EACCES))
	}

	// Add the watch.
	absolute := filepath.Join(w.target, path)
	var descriptor int
	var err error
	if controlErr := w.raw.Control(func(fd uintptr) {
		descriptor, err = unix.InotifyAddWatch(int(fd), absolute, inotifyRecursiveMask)
	}); controlErr != nil {
		return fmt.Errorf("unable to access inotify descriptor: %w", controlErr)
	} else if err != nil {
		if skippable(err) {
			return nil
		}
		return fmt.Errorf("unable to watch %q: %w", absolute, err)
	}
	w.paths[int32(descriptor)] = path

	// Recurse into subdirectories. DirEntry.IsDir doesn't follow symbolic links.
	entries, err := os.ReadDir(absolute)
	if err != nil && !skippable(err) {
		return fmt.Errorf("unable to read directory %q: %w", absolute, err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			if err := w.watchTree(filepath.Join(path, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// run implements the event processing run loop for recursiveWatcher.
func (w *recursiveWatcher) run(ctx context.Context) error {
	var buffer [inotifyReadBufferSize]byte
	for {
		// Read the next group of events. The kernel only returns whole events.
		read, err := w.watch.Read(buffer[:])
		if err != nil {
			return fmt.Errorf("unable to read from inotify watch: %w", err)
		}

		// Process the events.
		for offset := 0; offset+unix.SizeofInotifyEvent <= read; {
			event := (*unix.InotifyEvent)(unsafe.Pointer(&buffer[offset]))
			nameStart := offset + unix.SizeofInotifyEvent
			offset = nameStart + int(event.Len)
			name := string(bytes.TrimRight(buffer[nameStart:offset], "\x00"))

			// Events were dropped, so the caller needs to rescan.
			if event.Mask&unix.IN_Q_OVERFLOW != 0 {
				return ErrWatchInternalOverflow
			}

			// Look up the directory that the event belongs to.
			parent, ok := w.paths[event.Wd]
			if !ok {
				continue
			}

			// Changes to a watched directory itself are reported by its
			// parent's watch, unless the directory is the target.
			if event.Mask&(unix.IN_IGNORED|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0 {
				if parent == "" {
					return errors.New("watch target was deleted or moved")
				}
				if event.Mask&unix.IN_IGNORED != 0 {
					delete(w.paths, event.Wd)
				}
				continue
			}

			// Compute the target-relative event path.
			path := parent
			if name != "" {
				path = filepath.Join(parent, name)
			}

			// Watch a new or moved-in directory before reporting it: anything
			// written into it later raises its own event, and the scan that
			// this event triggers walks anything written into it earlier.
			if event.Mask&unix.IN_ISDIR != 0 && event.Mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0 {
				if err := w.watchTree(path); err != nil {
					return err
				}
			}

			// Transmit the path.
			select {
			case w.events <- path:
			case <-ctx.Done():
				return ErrWatchTerminated
			}
		}
	}
}

// Events implements RecursiveWatcher.Events.
func (w *recursiveWatcher) Events() <-chan string {
	return w.events
}

// Errors implements RecursiveWatcher.Errors.
func (w *recursiveWatcher) Errors() <-chan error {
	return w.errors
}

// Terminate implements RecursiveWatcher.Terminate.
func (w *recursiveWatcher) Terminate() error {
	// Report termination before closing the watch so that the resulting read
	// error in the run loop isn't reported to the consumer.
	w.writeErrorOnce.Do(func() {
		w.errors <- ErrWatchTerminated
	})

	// Close the watch (to unblock reads) and cancel the run loop (to unblock
	// event transmission), then wait for the run loop to exit.
	err := w.watch.Close()
	w.cancel()
	w.done.Wait()
	return err
}

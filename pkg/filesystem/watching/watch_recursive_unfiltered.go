//go:build !linux || (mutagensspl && mutagenfanotify)

package watching

import (
	"sync"
)

// NewFilteredRecursiveWatcher creates a new recursive watcher using the
// specified target path. Native recursive watching covers the whole tree at no
// per-directory cost, so the filter is applied to its events instead: an event
// in skipped content (a .git directory, say) would only drive a
// synchronization cycle that finds nothing to do.
func NewFilteredRecursiveWatcher(target string, filter WatchFilter) (RecursiveWatcher, error) {
	watcher, err := NewRecursiveWatcher(target)
	if err != nil || filter == nil {
		return watcher, err
	}
	w := &filteredWatcher{RecursiveWatcher: watcher, events: make(chan string), done: make(chan struct{})}
	go w.forward(target, filter)
	return w, nil
}

// filteredWatcher passes on the events of a native recursive watcher that its
// filter doesn't skip. The filter is only called from the forwarding goroutine.
type filteredWatcher struct {
	RecursiveWatcher
	events    chan string
	done      chan struct{}
	terminate sync.Once
}

// forward is the event forwarding loop.
func (w *filteredWatcher) forward(target string, filter WatchFilter) {
	for {
		select {
		case <-w.done:
			return
		case path, ok := <-w.RecursiveWatcher.Events():
			if !ok {
				return
			}
			if skipped(target, path, filter) {
				continue
			}
			select {
			case w.events <- path:
			case <-w.done:
				return
			}
		}
	}
}

// Events implements RecursiveWatcher.Events.
func (w *filteredWatcher) Events() <-chan string {
	return w.events
}

// Terminate implements RecursiveWatcher.Terminate.
func (w *filteredWatcher) Terminate() error {
	w.terminate.Do(func() { close(w.done) })
	return w.RecursiveWatcher.Terminate()
}

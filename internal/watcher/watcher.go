package watcher

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

const debounceInterval = 500 * time.Millisecond

// Event carries the set of files that changed in a debounce window.
type Event struct {
	Paths []string
}

// Watch recursively watches root for file changes, debounces rapid saves,
// and sends consolidated Events to the returned channel.
// Close the done channel to stop watching.
func Watch(root string, done <-chan struct{}) (<-chan Event, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}

	// recursively add all directories
	if err := addRecursive(w, root); err != nil {
		w.Close()
		return nil, err
	}

	ch := make(chan Event, 1)

	go func() {
		defer w.Close()
		defer close(ch)

		timer := time.NewTimer(debounceInterval)
		timer.Stop()

		pending := make(map[string]struct{})

		for {
			select {
			case <-done:
				return

			case ev, ok := <-w.Events:
				if !ok {
					return
				}

				// skip .git internals
				rel, _ := filepath.Rel(root, ev.Name)
				if strings.HasPrefix(rel, ".git"+string(filepath.Separator)) || rel == ".git" {
					continue
				}

				// if a new directory was created, watch it
				if ev.Has(fsnotify.Create) {
					if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
						_ = addRecursive(w, ev.Name)
					}
				}

				pending[rel] = struct{}{}
				timer.Reset(debounceInterval)

			case <-timer.C:
				if len(pending) == 0 {
					continue
				}
				paths := make([]string, 0, len(pending))
				for p := range pending {
					paths = append(paths, p)
				}
				pending = make(map[string]struct{})

				select {
				case ch <- Event{Paths: paths}:
				default:
					// drop if consumer is slow
				}

			case _, ok := <-w.Errors:
				if !ok {
					return
				}
			}
		}
	}()

	return ch, nil
}

func addRecursive(w *fsnotify.Watcher, root string) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "vendor" || d.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return w.Add(path)
		}
		return nil
	})
}

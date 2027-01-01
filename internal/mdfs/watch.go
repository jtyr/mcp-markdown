package mdfs

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Watch watches the directory and its non-hidden subdirectories and calls
// onChange (debounced) after every change until the context is canceled.
// Kubernetes updates ConfigMap volumes by atomically swapping the "..data"
// symlink, which creates events in the root directory, so watching the
// directories is enough.
func Watch(ctx context.Context, dir string, debounce time.Duration, logger *slog.Logger, onChange func()) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer func() { _ = w.Close() }()

	addDirs(w, dir, logger)

	var (
		timer   *time.Timer
		trigger = make(chan struct{}, 1)
	)

	for {
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}

			return nil
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}

			logger.Debug("Directory changed", "dir", dir, "event", ev.String())

			// Watch newly created directories.
			if ev.Has(fsnotify.Create) {
				if st, err := os.Stat(ev.Name); err == nil && st.IsDir() && !hiddenPath(dir, ev.Name) {
					addDirs(w, dir, logger)
				}
			}

			if timer == nil {
				timer = time.AfterFunc(debounce, func() {
					select {
					case trigger <- struct{}{}:
					default:
					}
				})
			} else {
				timer.Reset(debounce)
			}
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}

			logger.Error("Directory watcher error", "dir", dir, "error", err)
		case <-trigger:
			onChange()
			// The subdirectories might have been recreated.
			addDirs(w, dir, logger)
		}
	}
}

// addDirs adds the root directory and all its non-hidden subdirectories to the
// watcher. Adding an already watched directory is a no-op.
func addDirs(w *fsnotify.Watcher, root string, logger *slog.Logger) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}

		if p != root && IsHidden(d.Name()) {
			return filepath.SkipDir
		}

		if err := w.Add(p); err != nil {
			logger.Warn("Failed to watch directory", "dir", p, "error", err)
		}

		return nil
	})
}

func hiddenPath(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return true
	}

	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part != "." && IsHidden(part) {
			return true
		}
	}

	return false
}

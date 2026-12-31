// Package store holds a collection loaded from a directory and reloads it
// when the directory changes.
package store

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jtyr/mcp-markdown/internal/mdfs"
)

// Collection is the content loaded from the directory.
type Collection interface {
	// Len returns the number of items.
	Len() int
	// LoadErrors returns the errors of the files that were skipped.
	LoadErrors() []error
}

// Store holds the current collection loaded from a directory.
type Store[C Collection] struct {
	// Kind describes the content (e.g. "rules") for logs and metrics.
	Kind string
	// Debounce is the delay between a change and the reload.
	Debounce time.Duration
	// OnReload is called after every reload attempt (used for metrics).
	OnReload func(c C, err error)

	dir     string
	load    func(dir string) (C, error)
	logger  *slog.Logger
	current atomic.Pointer[C]
	loaded  atomic.Bool

	mu        sync.Mutex
	listeners []func(old, cur C)
}

// New creates a store. The empty collection is used until the first
// successful reload.
func New[C Collection](kind, dir string, empty C, load func(dir string) (C, error), logger *slog.Logger) *Store[C] {
	s := &Store[C]{
		Kind:     kind,
		Debounce: 500 * time.Millisecond,
		dir:      dir,
		load:     load,
		logger:   logger,
	}
	s.current.Store(&empty)

	return s
}

// Dir returns the directory.
func (s *Store[C]) Dir() string {
	return s.dir
}

// Current returns the current collection.
func (s *Store[C]) Current() C {
	return *s.current.Load()
}

// Loaded reports whether the directory was loaded at least once.
func (s *Store[C]) Loaded() bool {
	return s.loaded.Load()
}

// Subscribe registers a function called after every successful reload.
func (s *Store[C]) Subscribe(fn func(old, cur C)) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.listeners = append(s.listeners, fn)
}

// Reload loads the directory. If loading fails, the previous collection is
// kept.
func (s *Store[C]) Reload() error {
	c, err := s.load(s.dir)

	if s.OnReload != nil {
		s.OnReload(c, err)
	}

	if err != nil {
		s.logger.Error("Failed to load "+s.Kind, "dir", s.dir, "error", err)

		return err
	}

	for _, e := range c.LoadErrors() {
		s.logger.Warn("Skipping file", "kind", s.Kind, "error", e)
	}

	old := *s.current.Swap(&c)
	s.loaded.Store(true)

	s.logger.Info("Loaded "+s.Kind, "dir", s.dir, "count", c.Len())

	s.mu.Lock()
	listeners := append([]func(old, cur C){}, s.listeners...)
	s.mu.Unlock()

	for _, fn := range listeners {
		fn(old, c)
	}

	return nil
}

// Watch watches the directory and reloads the collection on every change
// until the context is canceled.
func (s *Store[C]) Watch(ctx context.Context) error {
	return mdfs.Watch(ctx, s.dir, s.Debounce, s.logger, func() { _ = s.Reload() })
}

// Run keeps watching the directory until the context is canceled. If the
// directory doesn't exist (yet) or the watcher fails, it retries every
// retry interval and loads the directory once it appears.
func (s *Store[C]) Run(ctx context.Context, retry time.Duration) {
	for {
		if _, err := os.Stat(s.dir); err == nil {
			if !s.Loaded() {
				_ = s.Reload()
			}

			if s.Loaded() {
				if err := s.Watch(ctx); err != nil {
					s.logger.Error("Failed to watch "+s.Kind, "dir", s.dir, "error", err)
				}

				if ctx.Err() != nil {
					return
				}

				// The directory might have been replaced while not watched.
				_ = s.Reload()
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(retry):
		}
	}
}

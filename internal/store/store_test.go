package store

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jtyr/mcp-markdown/internal/rules"
	"github.com/jtyr/mcp-markdown/internal/testutil"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestReload(t *testing.T) {
	dir := t.TempDir()
	s := New("rules", dir, rules.NewSet(nil), rules.Load, discard)

	if s.Loaded() {
		t.Error("store must not be loaded before the first reload")
	}

	testutil.WriteFile(t, filepath.Join(dir, "yaml.md"), "# YAML\n")

	var calls int

	s.Subscribe(func(old, cur *rules.Set) {
		calls++

		if old.Len() != 0 || cur.Len() != 1 {
			t.Errorf("unexpected sets: %d -> %d", old.Len(), cur.Len())
		}
	})

	if err := s.Reload(); err != nil {
		t.Fatal(err)
	}

	if !s.Loaded() || calls != 1 || s.Current().Len() != 1 {
		t.Errorf("unexpected state: loaded=%v calls=%d len=%d", s.Loaded(), calls, s.Current().Len())
	}

	// A failed reload keeps the previous set.
	missing := New("rules", filepath.Join(dir, "missing"), rules.NewSet(nil), rules.Load, discard)
	if err := missing.Reload(); err == nil || missing.Loaded() {
		t.Error("expected a failed reload")
	}
}

func TestRunWaitsForDirectory(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "commands")

	s := New("rules", dir, rules.NewSet(nil), rules.Load, discard)
	s.Debounce = 50 * time.Millisecond

	reloaded := make(chan *rules.Set, 10)
	s.Subscribe(func(_, cur *rules.Set) { reloaded <- cur })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		s.Run(ctx, 50*time.Millisecond)
		close(done)
	}()

	// The directory appears later (e.g. a delayed volume mount).
	time.Sleep(100 * time.Millisecond)
	testutil.ConfigMapDir(t, mkdir(t, dir), map[string]string{"yaml.md": "# v1\n"})

	waitFor(t, reloaded, func(c *rules.Set) bool { return c.Len() == 1 })

	// Wait for the watcher to start and update the ConfigMap.
	time.Sleep(100 * time.Millisecond)
	testutil.ConfigMapDir(t, dir, map[string]string{"yaml.md": "# v2\n", "helm.md": "# Helm\n"})

	waitFor(t, reloaded, func(c *rules.Set) bool {
		r, ok := c.Get("yaml")

		return ok && r.Title == "v2" && c.Len() == 2
	})

	cancel()
	<-done
}

func mkdir(t *testing.T, dir string) string {
	t.Helper()
	testutil.WriteFile(t, filepath.Join(dir, ".keep"), "")

	return dir
}

func waitFor(t *testing.T, ch <-chan *rules.Set, ok func(*rules.Set) bool) {
	t.Helper()

	deadline := time.After(5 * time.Second)

	for {
		select {
		case c := <-ch:
			if ok(c) {
				return
			}
		case <-deadline:
			t.Fatal("the expected reload didn't happen")
		}
	}
}

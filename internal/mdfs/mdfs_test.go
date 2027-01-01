package mdfs

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jtyr/mcp-markdown/internal/testutil"
)

func TestReadDirConfigMap(t *testing.T) {
	dir := t.TempDir()
	testutil.ConfigMapDir(t, dir, map[string]string{
		"yaml.md":   "# YAML\n",
		"helm.md":   "# Helm\n",
		"notes.txt": "ignored",
	})
	testutil.WriteFile(t, filepath.Join(dir, "sub", "go.md"), "# Go\n")
	testutil.WriteFile(t, filepath.Join(dir, ".hidden", "x.md"), "# Hidden\n")
	testutil.WriteFile(t, filepath.Join(dir, ".hidden.md"), "# Hidden\n")

	if err := os.Symlink(filepath.Join(dir, "sub"), filepath.Join(dir, "dirlink.md")); err != nil {
		t.Fatal(err)
	}

	files, errs, err := ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, f := range files {
		got = append(got, f.Name)
	}

	slices.Sort(got)

	// The files in "..data" and "..<timestamp>" must not appear twice.
	if want := []string{"helm", "sub/go", "yaml"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	if len(errs) != 0 {
		t.Errorf("unexpected errors: %v", errs)
	}

	if _, _, err := ReadDir(filepath.Join(dir, "missing")); err == nil {
		t.Error("expected an error for a missing directory")
	}

	if _, _, err := ReadDir(filepath.Join(dir, "sub", "go.md")); err == nil {
		t.Error("expected an error for a file")
	}
}

func TestSplitFrontMatter(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		fm, body string
		noFM     bool
		wantErr  bool
	}{
		{name: "none", content: "# Title\n", body: "# Title\n", noFM: true},
		{name: "simple", content: "---\na: b\n---\n# Title\n", fm: "a: b", body: "# Title\n"},
		{name: "empty", content: "---\n---\nbody", fm: "", body: "body"},
		{name: "only front matter", content: "---\na: b\n---", fm: "a: b", body: ""},
		{name: "CRLF and BOM", content: "\ufeff---\r\na: b\r\n---\r\nbody\r\n", fm: "a: b", body: "body\n"},
		{name: "unclosed", content: "---\na: b\n", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fm, body, err := SplitFrontMatter([]byte(tt.content))
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if (fm == nil) != tt.noFM || string(fm) != tt.fm || string(body) != tt.body {
				t.Errorf("got (%q, %q), want (%q, %q)", fm, body, tt.fm, tt.body)
			}
		})
	}
}

func TestWatchConfigMapUpdate(t *testing.T) {
	dir := t.TempDir()
	testutil.ConfigMapDir(t, dir, map[string]string{"yaml.md": "# v1\n"})

	var calls atomic.Int32

	changed := make(chan struct{}, 10)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		defer close(done)

		_ = Watch(ctx, dir, 50*time.Millisecond, slog.New(slog.NewTextHandler(io.Discard, nil)), func() {
			calls.Add(1)
			changed <- struct{}{}
		})
	}()

	time.Sleep(100 * time.Millisecond)

	// Update the ConfigMap the same way the kubelet does.
	testutil.ConfigMapDir(t, dir, map[string]string{"yaml.md": "# v2\n", "helm.md": "# Helm\n"})

	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no change detected")
	}

	// All the events of one update are debounced into a single call.
	time.Sleep(200 * time.Millisecond)

	if n := calls.Load(); n != 1 {
		t.Errorf("expected 1 call, got %d", n)
	}

	cancel()
	<-done
}

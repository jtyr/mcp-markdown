// Package testutil provides helpers for the tests.
package testutil

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// WriteFile writes the file and creates its parent directories.
func WriteFile(t *testing.T, p, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// ConfigMapDir creates or updates the directory the same way the kubelet
// does for a ConfigMap volume: the files are written into a new hidden
// timestamped directory, the "..data" symlink is atomically switched to it
// and the visible files are symlinks through "..data". Files missing in the
// new version are removed.
func ConfigMapDir(t *testing.T, dir string, files map[string]string) {
	t.Helper()

	ts := filepath.Join(dir, "..2026_01_01_00_00_00."+time.Now().Format("150405.000000000"))
	for name, content := range files {
		WriteFile(t, filepath.Join(ts, name), content)
	}

	tmpLink := filepath.Join(dir, "..data_tmp")
	if err := os.Symlink(filepath.Base(ts), tmpLink); err != nil {
		t.Fatal(err)
	}

	if err := os.Rename(tmpLink, filepath.Join(dir, "..data")); err != nil {
		t.Fatal(err)
	}

	for name := range files {
		link := filepath.Join(dir, name)
		if _, err := os.Lstat(link); err == nil {
			continue
		}

		if err := os.Symlink(filepath.Join("..data", name), link); err != nil {
			t.Fatal(err)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range entries {
		if _, ok := files[e.Name()]; !ok && e.Type()&os.ModeSymlink != 0 && e.Name() != "..data" {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
}

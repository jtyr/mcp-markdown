// Package mdfs reads Markdown files from a directory and watches it for
// changes. It understands the layout of Kubernetes ConfigMap volumes where
// the files live in a hidden timestamped directory, "..data" points to it and
// the visible files are symlinks through "..data".
package mdfs

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// File is a Markdown file read from the directory.
type File struct {
	// Name is the path relative to the directory without the .md extension
	// using forward slashes (e.g. "yaml" or "github/actions").
	Name string
	// Path is the path of the file relative to the directory.
	Path    string
	Content []byte
}

// ReadDir reads all *.md files from the directory and its subdirectories.
// Hidden files and directories (starting with a dot) are skipped, which
// skips the internal "..data" and "..<timestamp>" directories of ConfigMap
// volumes while following the symlinks pointing into them. Files that cannot
// be read are reported as errors and skipped.
func ReadDir(dir string) ([]File, []error, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, nil, err
	}

	if !info.IsDir() {
		return nil, nil, fmt.Errorf("%s is not a directory", dir)
	}

	var (
		files []File
		errs  []error
	)

	walkErr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == dir {
				return err
			}

			errs = append(errs, err)

			return nil
		}

		if p != dir && IsHidden(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}

			return nil
		}

		if d.IsDir() || !strings.EqualFold(filepath.Ext(d.Name()), ".md") {
			return nil
		}

		// Symlinks (e.g. in ConfigMap volumes) must point to regular files.
		if d.Type()&fs.ModeSymlink != 0 {
			st, err := os.Stat(p)
			if err != nil {
				errs = append(errs, err)

				return nil
			}

			if !st.Mode().IsRegular() {
				return nil
			}
		} else if !d.Type().IsRegular() {
			return nil
		}

		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}

		content, err := os.ReadFile(p)
		if err != nil {
			errs = append(errs, err)

			return nil
		}

		files = append(files, File{
			Name:    strings.TrimSuffix(filepath.ToSlash(rel), filepath.Ext(rel)),
			Path:    rel,
			Content: content,
		})

		return nil
	})
	if walkErr != nil {
		return nil, nil, walkErr
	}

	return files, errs, nil
}

// IsHidden reports whether the file or directory name is hidden.
func IsHidden(name string) bool {
	return strings.HasPrefix(name, ".")
}

// ErrUnclosedFrontMatter is returned when the front matter has no closing
// delimiter.
var ErrUnclosedFrontMatter = errors.New("front matter is not closed")

// SplitFrontMatter splits the content into the YAML front matter (nil if
// there is none) and the body. CRLF line endings are normalized to LF.
func SplitFrontMatter(content []byte) ([]byte, []byte, error) {
	content = bytes.TrimPrefix(content, []byte("\ufeff"))
	normalized := bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))

	if !bytes.HasPrefix(normalized, []byte("---\n")) {
		return nil, normalized, nil
	}

	rest := normalized[len("---\n"):]

	// The closing delimiter can be directly at the start (empty front matter).
	if bytes.HasPrefix(rest, []byte("---\n")) || bytes.Equal(rest, []byte("---")) {
		return []byte{}, bytes.TrimPrefix(rest[3:], []byte("\n")), nil
	}

	idx := bytes.Index(rest, []byte("\n---\n"))
	if idx < 0 {
		if bytes.HasSuffix(rest, []byte("\n---")) {
			return rest[:len(rest)-len("\n---")], nil, nil
		}

		return nil, nil, ErrUnclosedFrontMatter
	}

	return rest[:idx], rest[idx+len("\n---\n"):], nil
}

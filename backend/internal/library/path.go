// Package library manages library roots, filesystem scanning and catalog persistence.
package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"
)

var (
	ErrInvalidPath = errors.New("invalid library path")
	ErrPathEscape  = errors.New("path escapes library root")
)

// NormalizeRootPath validates an absolute, existing directory and resolves symlinks.
func NormalizeRootPath(p string) (string, error) {
	if !utf8.ValidString(p) {
		return "", fmt.Errorf("%w: path must be valid UTF-8", ErrInvalidPath)
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%w: path must be absolute", ErrInvalidPath)
	}
	if strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("%w: path contains NUL", ErrInvalidPath)
	}
	cleaned := filepath.Clean(p)
	real, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("%w: directory does not exist", ErrInvalidPath)
		}
		return "", fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	cleaned = filepath.Clean(real)
	st, err := os.Stat(cleaned)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%w: path is not a directory", ErrInvalidPath)
	}
	return cleaned, nil
}

// ValidateRelativePath checks a slash-separated relative path for traversal attempts.
func ValidateRelativePath(rel string) error {
	if !utf8.ValidString(rel) {
		return fmt.Errorf("%w: path must be valid UTF-8", ErrInvalidPath)
	}
	if rel == "" || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.ContainsRune(rel, 0) {
		return fmt.Errorf("%w: must be a relative path", ErrInvalidPath)
	}
	if strings.HasPrefix(rel, `\`) || strings.Contains(rel, `\`) {
		return fmt.Errorf("%w: backslashes are not allowed", ErrInvalidPath)
	}
	cleaned := pathClean(rel)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(rel, "/../") {
		return fmt.Errorf("%w: path traversal is not allowed", ErrInvalidPath)
	}
	return nil
}

// SafeJoin resolves rel under root, rejecting symlinks and traversal at every component.
func SafeJoin(root, rel string) (string, error) {
	root = filepath.Clean(root)
	if err := ValidateRelativePath(rel); err != nil {
		return "", err
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	r, err := filepath.Rel(root, full)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", ErrPathEscape
	}
	cur := root
	parts := strings.Split(r, string(filepath.Separator))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if err != nil {
			return "", fmt.Errorf("resolve path: %w", err)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: symbolic links are not allowed", ErrPathEscape)
		}
	}
	return full, nil
}

// OpenFileUnderRoot atomically opens a regular file inside rootPath using os.OpenRoot.
// It rejects path traversal, symlink components, non-regular files (FIFO/devices), and paths escaping root.
func OpenFileUnderRoot(rootPath, rel string) (*os.File, error) {
	if err := ValidateRelativePath(rel); err != nil {
		return nil, err
	}
	rootPath = filepath.Clean(rootPath)
	// Reject symlink components (and verify components resolve inside root).
	cur := rootPath
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if err != nil {
			return nil, err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: symbolic links are not allowed", ErrPathEscape)
		}
	}
	r, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	// O_NONBLOCK ensures opening a FIFO (if raced into place) never blocks a goroutine.
	f, err := r.OpenFile(filepath.FromSlash(rel), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !st.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%w: not a regular file", ErrInvalidPath)
	}
	return f, nil
}

func pathClean(p string) string {
	// filepath.Clean on Linux uses slash semantics; explicit to avoid platform surprises.
	return filepath.ToSlash(filepath.Clean(p))
}

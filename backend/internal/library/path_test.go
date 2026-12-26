package library

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeRootPath(t *testing.T) {
	dir := t.TempDir()
	got, err := NormalizeRootPath(dir)
	if err != nil || got != dir {
		t.Fatalf("NormalizeRootPath(%q) = %q, %v", dir, got, err)
	}
	if _, err := NormalizeRootPath("relative/path"); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("relative path: got %v, want ErrInvalidPath", err)
	}
	if _, err := NormalizeRootPath(filepath.Join(dir, "nonexistent")); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("missing path: got %v, want ErrInvalidPath", err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NormalizeRootPath(file); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("file path: got %v, want ErrInvalidPath", err)
	}
}

func TestValidateRelativePath(t *testing.T) {
	bad := []string{"", "/abs/path", "../escape", "a/../../escape", `a\b`, "dir/\x00file"}
	for _, p := range bad {
		if err := ValidateRelativePath(p); err == nil {
			t.Errorf("ValidateRelativePath(%q) expected error", p)
		}
	}
	for _, p := range []string{"artist/album/01.mp3", "track.flac"} {
		if err := ValidateRelativePath(p); err != nil {
			t.Errorf("ValidateRelativePath(%q) unexpected error: %v", p, err)
		}
	}
}

func TestSafeJoinRejectsSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.mp3")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "link.mp3")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "sub", "dir")); err != nil {
		t.Fatal(err)
	}

	if _, err := SafeJoin(root, "link.mp3"); !errors.Is(err, ErrPathEscape) {
		t.Errorf("symlink file: got %v, want ErrPathEscape", err)
	}
	if _, err := SafeJoin(root, "sub/dir/secret.mp3"); !errors.Is(err, ErrPathEscape) {
		t.Errorf("symlink dir: got %v, want ErrPathEscape", err)
	}
	if _, err := SafeJoin(root, "../escape.mp3"); err == nil {
		t.Error("traversal accepted")
	}

	good := filepath.Join(root, "song.mp3")
	if err := os.WriteFile(good, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := SafeJoin(root, "song.mp3"); err != nil || got != good {
		t.Errorf("SafeJoin() = %q, %v", got, err)
	}
}

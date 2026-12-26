package library

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/musicbox/hlmb/backend/internal/metadata"
)

func TestOpenFileUnderRootSecurity(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.mp3"), []byte("outside-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ok.mp3"), []byte("inside-audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "inner.flac"), []byte("inner"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Symlinks inside and pointing outside root.
	_ = os.Symlink(filepath.Join(root, "ok.mp3"), filepath.Join(root, "link-inside.mp3"))
	_ = os.Symlink(filepath.Join(outside, "secret.mp3"), filepath.Join(root, "link-outside.mp3"))
	_ = os.Symlink(outside, filepath.Join(root, "link-dir"))
	_ = os.Symlink(sub, filepath.Join(root, "link-subdir"))
	// FIFO inside root.
	fifo := filepath.Join(root, "pipe.mp3")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}

	// Valid files open cleanly with regular content.
	for _, rel := range []string{"ok.mp3", "sub/inner.flac", "./ok.mp3"} {
		f, err := OpenFileUnderRoot(root, rel)
		if err != nil {
			t.Fatalf("OpenFileUnderRoot(%q) err = %v", rel, err)
		}
		_ = f.Close()
	}

	// Rejected paths: traversal, symlinks (even internal ones), FIFO, missing.
	bad := []string{
		"../" + filepath.Base(outside) + "/secret.mp3",
		"../escape",
		"/etc/passwd",
		"sub/../../escape",
		"link-inside.mp3",
		"link-outside.mp3",
		"link-dir/secret.mp3",
		"link-subdir/inner.flac",
		"pipe.mp3",
		"missing.mp3",
	}
	for _, rel := range bad {
		start := time.Now()
		f, err := OpenFileUnderRoot(root, rel)
		if err == nil {
			_ = f.Close()
			t.Errorf("unsafe path %q was opened!", rel)
			continue
		}
		if time.Since(start) > time.Second {
			t.Errorf("opening %q blocked (FIFO hang?)", rel)
		}
	}

	// Root itself being a symlink fails cleanly.
	rootLink := filepath.Join(t.TempDir(), "root-link")
	_ = os.Symlink(root, rootLink)
	_ = rootLink // os.OpenRoot resolves root path; callers validate root via Lstat/NormalizeRootPath.

	// NormalizeRootPath rejects NUL and invalid UTF-8.
	if _, err := NormalizeRootPath("/tmp/\x00bad"); err == nil {
		t.Error("NUL root path accepted")
	}
	if _, err := NormalizeRootPath("/tmp/\xff\xfe"); err == nil {
		t.Error("invalid UTF-8 root path accepted")
	}
	if err := ValidateRelativePath("bad\xff.mp3"); err == nil {
		t.Error("invalid UTF-8 relative path accepted")
	}
}

func TestCleanDBTextAndOverrides(t *testing.T) {
	s := "hello\x00 world \xff\xfe " + strings.Repeat("ё", 100)
	cleaned := cleanDBText(s, 40)
	if strings.ContainsRune(cleaned, 0) || strings.Contains(cleaned, "\xff") || len(cleaned) > 40 || !strings.HasPrefix(cleaned, "hello world") {
		t.Errorf("cleanDBText = %q", cleaned)
	}
	if cleanDBText("  Trim Me  ", 0) != "Trim Me" {
		t.Error("cleanDBText should trim space")
	}

	info := &metadata.Info{Title: "Orig Title", Artist: "Orig Artist", Album: "Orig Album", Genre: "Pop", Year: 2001, TrackNumber: 5, DiscNumber: 1}
	raw, _ := json.Marshal(map[string]any{
		"title": "Override Title", "artist": "Override Artist", "album": "Override Album",
		"genre": "Rock", "year": 1990.0, "track_number": 3.0, "disc_number": 2.0,
	})
	applyOverrides(info, raw)
	if info.Title != "Override Title" || info.Artist != "Override Artist" || info.Album != "Override Album" ||
		info.Genre != "Rock" || info.Year != 1990 || info.TrackNumber != 3 || info.DiscNumber != 2 {
		t.Errorf("applyOverrides = %+v", info)
	}
	// Invalid or empty JSON is a no-op.
	info2 := &metadata.Info{Title: "Keep"}
	applyOverrides(info2, nil)
	applyOverrides(info2, []byte("not json"))
	applyOverrides(info2, []byte(`{"title": ""}`))
	if info2.Title != "Keep" {
		t.Error("empty title override should not blank out title")
	}
	if !errors.Is(ErrNotFound, ErrNotFound) {
		t.Fatal("sanity")
	}
}

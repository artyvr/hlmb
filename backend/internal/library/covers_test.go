package library

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoverCacheStoreAndPath(t *testing.T) {
	c, err := NewCoverCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name, err := c.Store([]byte("jpeg-data"), "jpg")
	if err != nil {
		t.Fatal(err)
	}
	if len(name) != 68 || !strings.HasSuffix(name, ".jpg") {
		t.Errorf("unexpected cover filename %q", name)
	}
	name2, err := c.Store([]byte("jpeg-data"), "jpg")
	if err != nil || name2 != name {
		t.Errorf("cover dedupe failed: %q vs %q, %v", name, name2, err)
	}
	path, err := c.Path(name)
	if err != nil || filepath.Base(path) != name {
		t.Errorf("Path(%q) = %q, %v", name, path, err)
	}
	if _, err := c.Path("../../etc/passwd"); !errors.Is(err, ErrInvalidCover) {
		t.Errorf("traversal accepted: %v", err)
	}
	if got, err := c.Store(nil, "jpg"); err != nil || got != "" {
		t.Errorf("empty cover: %q, %v", got, err)
	}
}

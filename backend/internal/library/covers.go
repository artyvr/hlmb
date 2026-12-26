package library

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

var (
	ErrInvalidCover = errors.New("invalid cover name")
	coverNameRE     = regexp.MustCompile(`^[a-f0-9]{64}\.(jpg|jpeg|png|webp|gif)$`)
)

// CoverCache stores cover art by content hash under <cacheDir>/covers.
type CoverCache struct {
	dir string
}

// NewCoverCache ensures the cover cache directory exists.
func NewCoverCache(cacheDir string) (*CoverCache, error) {
	dir := filepath.Join(cacheDir, "covers")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create cover cache: %w", err)
	}
	return &CoverCache{dir: dir}, nil
}

// Store writes cover data if absent and returns the cache filename.
func (c *CoverCache) Store(data []byte, ext string) (string, error) {
	if len(data) == 0 {
		return "", nil
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:]) + "." + ext
	target := filepath.Join(c.dir, name)
	if _, err := os.Stat(target); err == nil {
		return name, nil
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("stat cover: %w", err)
	}
	tmp, err := os.CreateTemp(c.dir, ".cover-*")
	if err != nil {
		return "", fmt.Errorf("create temp cover: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write cover: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close cover: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return "", fmt.Errorf("install cover: %w", err)
	}
	return name, nil
}

// Path resolves a validated cover filename to an absolute path within the cache.
func (c *CoverCache) Path(name string) (string, error) {
	if !coverNameRE.MatchString(name) {
		return "", ErrInvalidCover
	}
	return filepath.Join(c.dir, name), nil
}

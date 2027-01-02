package library

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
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

func TestBoundCoverOriginalDownscalesOversizedArt(t *testing.T) {
	// 5000x10 PNG exceeds maxCoverOriginalSide; must be downscaled once to <= 2048 on longest side.
	img := image.NewRGBA(image.Rect(0, 0, 5000, 10))
	for y := 0; y < 10; y++ {
		for x := 0; x < 5000; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x), G: 90, B: 140, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	out, ext := boundCoverOriginal(raw, "png")
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("downscaled cover is not decodable: %v", err)
	}
	if cfg.Width != coverOriginalTargetSide || cfg.Height != 4 {
		t.Errorf("downscaled dimensions = %dx%d, want %dx4", cfg.Width, cfg.Height, coverOriginalTargetSide)
	}
	if ext != "jpg" {
		t.Errorf("downscale output ext=%s, want jpg", ext)
	}

	// Normal-sized and non-image covers are stored byte-for-byte.
	small := encodeSmallPNG(t, 100, 100)
	if got, gotExt := boundCoverOriginal(small, "png"); !bytes.Equal(got, small) || gotExt != "png" {
		t.Error("small cover was modified")
	}
	fake := []byte("not-a-real-image")
	if got, gotExt := boundCoverOriginal(fake, "jpg"); !bytes.Equal(got, fake) || gotExt != "jpg" {
		t.Error("non-image cover was modified")
	}
}

func encodeSmallPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 20, G: 40, B: 60, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

package library

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/sync/singleflight"
)

var (
	ErrInvalidCover = errors.New("invalid cover name")
	coverNameRE     = regexp.MustCompile(`^[a-f0-9]{64}\.(jpg|jpeg|png|webp|gif)$`)

	coverSizePx = map[string]int{
		"s": 256,  // small grid/list thumbnails (up to 2x-3x DPR for 42-96px thumbs)
		"m": 512,  // cards and detail headers (up to 2x DPR for ~180-240px cards)
		"l": 1024, // fullscreen player / large artwork
	}
)

const maxCoverPixels = 50_000_000 // 50 MP decode cap to bound peak RAM on thumbnail resize

// CoverCache stores cover art by content hash under <cacheDir>/covers.
// Immutable originals are stored as <sha256>.<ext>; resized variants are cached lazily under
// <cacheDir>/covers/thumbs and deduplicated with singleflight.
type CoverCache struct {
	dir      string
	thumbDir string

	mu           sync.RWMutex
	stored       map[string]bool
	variantPaths map[string]string // "name|size" -> resolved cached file path
	sf           singleflight.Group
}

// NewCoverCache ensures the cover cache directory exists.
func NewCoverCache(cacheDir string) (*CoverCache, error) {
	dir := filepath.Join(cacheDir, "covers")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create cover cache: %w", err)
	}
	thumbDir := filepath.Join(dir, "thumbs")
	if err := os.MkdirAll(thumbDir, 0o750); err != nil {
		return nil, fmt.Errorf("create cover thumbnail cache: %w", err)
	}
	return &CoverCache{
		dir:          dir,
		thumbDir:     thumbDir,
		stored:       make(map[string]bool),
		variantPaths: make(map[string]string),
	}, nil
}

// Store writes cover data if absent and returns the content-hash cache filename.
func (c *CoverCache) Store(data []byte, ext string) (string, error) {
	if len(data) == 0 {
		return "", nil
	}
	ext = sanitizeCoverExt(ext)
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:]) + "." + ext

	c.mu.RLock()
	known := c.stored[name]
	c.mu.RUnlock()
	if known {
		return name, nil
	}

	_, err, _ := c.sf.Do("store:"+name, func() (any, error) {
		c.mu.RLock()
		already := c.stored[name]
		c.mu.RUnlock()
		if already {
			return nil, nil
		}
		target := filepath.Join(c.dir, name)
		if st, err := os.Stat(target); err == nil {
			if st.Mode().IsRegular() {
				c.markStored(name)
				return nil, nil
			}
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("stat cover: %w", err)
		}
		tmp, err := os.CreateTemp(c.dir, ".cover-*")
		if err != nil {
			return nil, fmt.Errorf("create temp cover: %w", err)
		}
		tmpName := tmp.Name()
		defer os.Remove(tmpName)
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			return nil, fmt.Errorf("write cover: %w", err)
		}
		if err := tmp.Close(); err != nil {
			return nil, fmt.Errorf("close cover: %w", err)
		}
		if err := os.Rename(tmpName, target); err != nil {
			return nil, fmt.Errorf("install cover: %w", err)
		}
		c.markStored(name)
		return nil, nil
	})
	if err != nil {
		return "", err
	}
	return name, nil
}

func (c *CoverCache) markStored(name string) {
	c.mu.Lock()
	if len(c.stored) >= 100000 {
		c.stored = make(map[string]bool)
	}
	c.stored[name] = true
	c.mu.Unlock()
}

func sanitizeCoverExt(ext string) string {
	e := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	switch e {
	case "jpg", "jpeg", "png", "webp", "gif":
		return e
	default:
		return "jpg"
	}
}

func coverContentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	}
	return "application/octet-stream"
}

// Path resolves a validated cover filename to an absolute path within the cache.
func (c *CoverCache) Path(name string) (string, error) {
	if !coverNameRE.MatchString(name) {
		return "", ErrInvalidCover
	}
	return filepath.Join(c.dir, name), nil
}

// Variant returns a cached thumbnail path and its Content-Type for size in {"s","m","l"} (or "" / "orig"
// for the unmodified original file). Invalid size returns ErrInvalidCover. If the source is not a decodable
// raster image, smaller than the target bucket, or too large to decode safely, the original path is returned.
func (c *CoverCache) Variant(name, size string) (string, string, error) {
	origPath, err := c.Path(name)
	if err != nil {
		return "", "", err
	}
	st, err := os.Stat(origPath)
	if err != nil || !st.Mode().IsRegular() {
		if err != nil {
			return "", "", err
		}
		return "", "", os.ErrNotExist
	}
	origCT := coverContentType(name)
	if size == "" || size == "orig" {
		return origPath, origCT, nil
	}
	maxSide, ok := coverSizePx[size]
	if !ok {
		return "", "", ErrInvalidCover
	}

	key := name + "|" + size
	c.mu.RLock()
	cachedPath, cached := c.variantPaths[key]
	c.mu.RUnlock()
	if cached {
		return cachedPath, coverContentType(cachedPath), nil
	}

	res, err, _ := c.sf.Do("thumb:"+key, func() (any, error) {
		// Re-check memory cache under flight.
		c.mu.RLock()
		if p, ok := c.variantPaths[key]; ok {
			c.mu.RUnlock()
			return []string{p}, nil
		}
		c.mu.RUnlock()

		// Check on-disk variants (jpg or png depending on alpha of source).
		hexPart := name[:len(name)-len(filepath.Ext(name))]
		for _, ext := range []string{".jpg", ".png"} {
			p := filepath.Join(c.thumbDir, hexPart+"."+size+ext)
			if st, serr := os.Stat(p); serr == nil && st.Mode().IsRegular() && st.Size() > 0 {
				c.cacheVariantPath(key, p)
				return []string{p}, nil
			}
		}

		data, rerr := os.ReadFile(origPath)
		if rerr != nil {
			return []string{origPath}, nil
		}
		cfg, _, derr := image.DecodeConfig(bytes.NewReader(data))
		if derr != nil || cfg.Width <= 0 || cfg.Height <= 0 ||
			int64(cfg.Width)*int64(cfg.Height) > maxCoverPixels ||
			(cfg.Width <= maxSide && cfg.Height <= maxSide) {
			// Non-decodable, tiny or huge image -> serve original unchanged.
			c.cacheVariantPath(key, origPath)
			return []string{origPath}, nil
		}
		srcImg, _, derr := image.Decode(bytes.NewReader(data))
		if derr != nil {
			c.cacheVariantPath(key, origPath)
			return []string{origPath}, nil
		}

		w, h := cfg.Width, cfg.Height
		newW, newH := w, h
		if w >= h {
			newW = maxSide
			newH = max(1, h*maxSide/w)
		} else {
			newH = maxSide
			newW = max(1, w*maxSide/h)
		}
		dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), srcImg, srcImg.Bounds(), xdraw.Src, nil)

		var buf bytes.Buffer
		outExt := ".jpg"
		if dst.Opaque() {
			if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 84}); err != nil {
				c.cacheVariantPath(key, origPath)
				return []string{origPath}, nil
			}
		} else {
			outExt = ".png"
			if err := png.Encode(&buf, dst); err != nil {
				c.cacheVariantPath(key, origPath)
				return []string{origPath}, nil
			}
		}

		target := filepath.Join(c.thumbDir, hexPart+"."+size+outExt)
		tmp, terr := os.CreateTemp(c.thumbDir, ".thumb-*")
		if terr != nil {
			c.cacheVariantPath(key, origPath)
			return []string{origPath}, nil
		}
		tmpName := tmp.Name()
		defer os.Remove(tmpName)
		if _, werr := tmp.Write(buf.Bytes()); werr != nil {
			_ = tmp.Close()
			c.cacheVariantPath(key, origPath)
			return []string{origPath}, nil
		}
		if cerr := tmp.Close(); cerr != nil {
			c.cacheVariantPath(key, origPath)
			return []string{origPath}, nil
		}
		if rerr := os.Rename(tmpName, target); rerr != nil {
			c.cacheVariantPath(key, origPath)
			return []string{origPath}, nil
		}
		c.cacheVariantPath(key, target)
		return []string{target}, nil
	})
	if err != nil || res == nil {
		return origPath, origCT, nil
	}
	p := res.([]string)[0]
	return p, coverContentType(p), nil
}

func (c *CoverCache) cacheVariantPath(key, p string) {
	c.mu.Lock()
	if len(c.variantPaths) >= 100000 {
		c.variantPaths = make(map[string]string)
	}
	c.variantPaths[key] = p
	c.mu.Unlock()
}

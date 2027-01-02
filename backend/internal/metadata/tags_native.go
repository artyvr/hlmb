package metadata

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	_ "golang.org/x/image/webp"
)

var errTruncatedFrame = errors.New("truncated tag frame")

const (
	maxTagBlockBytes = 32 << 20 // 32 MiB hard cap per tag block read into memory
	maxOggScanBytes  = 4 << 20  // scan at most first 4 MiB of Ogg pages for comment headers
)

// tagMap stores all values for each normalized lowercase tag key (no last-value-wins loss).
type tagMap map[string][]string

func (m tagMap) add(key string, vals ...string) {
	key = strings.ToLower(strings.TrimSpace(key))
	if key == "" {
		return
	}
	for _, v := range vals {
		if c := cleanTagValue(v); c != "" {
			m[key] = append(m[key], c)
		}
	}
}

func (m tagMap) all(keys ...string) []string {
	var out []string
	for _, k := range keys {
		out = append(out, m[strings.ToLower(k)]...)
	}
	return out
}

func (m tagMap) firstRaw(keys ...string) string {
	for _, k := range keys {
		if vs := m[strings.ToLower(k)]; len(vs) > 0 {
			return vs[0]
		}
	}
	return ""
}

func (m tagMap) first(keys ...string) string {
	for _, k := range keys {
		if vs := m[strings.ToLower(k)]; len(vs) > 0 {
			for _, v := range vs {
				if c := cleanTagValue(v); c != "" {
					return c
				}
			}
		}
	}
	return ""
}

type pictureCandidate struct {
	picType int // 3 = front cover per ID3/FLAC picture type
	data    []byte
	ext     string
}

type pictureRank struct {
	front     bool
	decodable bool
	pixels    int64
	bytes     int
}

func rankPicture(p pictureCandidate) pictureRank {
	r := pictureRank{front: p.picType == 3, bytes: len(p.data)}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(p.data)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		r.decodable = true
		r.pixels = int64(cfg.Width) * int64(cfg.Height)
	}
	return r
}

func rankBetter(a, b pictureRank) bool {
	if a.decodable != b.decodable {
		return a.decodable
	}
	if a.front != b.front {
		return a.front
	}
	if a.pixels != b.pixels {
		return a.pixels > b.pixels
	}
	return a.bytes > b.bytes
}

// chooseBestPicture prefers decodable raster images, then front covers (ID3/FLAC picture type 3),
// then the highest pixel count, using raw byte length only as a last tie-breaker. Byte length alone
// is a poor quality proxy: a noisy low-resolution JPEG is often larger than a crisp high-res PNG.
func chooseBestPicture(pics []pictureCandidate) ([]byte, string) {
	if len(pics) == 0 {
		return nil, ""
	}
	best, bestRank := 0, rankPicture(pics[0])
	for i := 1; i < len(pics); i++ {
		if r := rankPicture(pics[i]); rankBetter(r, bestRank) {
			best, bestRank = i, r
		}
	}
	return pics[best].data, pics[best].ext
}

// sniffImageExt detects raster image format from magic bytes with optional hint fallback.
func sniffImageExt(data []byte, hint string) string {
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "jpg"
	}
	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return "png"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "webp"
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return "gif"
	}
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(hint), ".")) {
	case "jpg", "jpeg":
		return "jpg"
	case "png":
		return "png"
	case "webp":
		return "webp"
	case "gif":
		return "gif"
	}
	switch strings.ToLower(strings.TrimSpace(hint)) {
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/png":
		return "png"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	}
	return "jpg"
}

func parseFlacPictureBlock(b []byte) (picType int, mime string, img []byte, ok bool) {
	if len(b) < 8 {
		return 0, "", nil, false
	}
	picType = int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
	mimeLen := int(b[4])<<24 | int(b[5])<<16 | int(b[6])<<8 | int(b[7])
	pos := 8
	if mimeLen < 0 || pos+mimeLen+20 > len(b) {
		return 0, "", nil, false
	}
	mime = string(b[pos : pos+mimeLen])
	pos += mimeLen
	// width (4), height (4), depth (4), colors (4) -> 16 bytes
	pos += 16
	dataLen := uint64(uint32(b[pos])<<24 | uint32(b[pos+1])<<16 | uint32(b[pos+2])<<8 | uint32(b[pos+3]))
	pos += 4
	if dataLen > uint64(len(b)-pos) || dataLen == 0 || dataLen > maxCoverBytes {
		return 0, "", nil, false
	}
	return picType, mime, b[pos : pos+int(dataLen)], true
}

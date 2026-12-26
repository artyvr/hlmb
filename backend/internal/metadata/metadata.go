// Package metadata extracts audio tags, stream properties and cover art.
package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/dhowden/tag"
)

// SupportedExtensions maps lowercase file extensions (without dot) to true.
var SupportedExtensions = map[string]bool{
	"mp3": true, "flac": true, "wav": true, "aac": true,
	"m4a": true, "ogg": true, "opus": true, "wma": true,
}

const maxCoverBytes = 8 << 20 // 8 MiB

var leadingTrackNumber = regexp.MustCompile(`^\d{1,3}\s*[-._)]?\s+`)

// Info holds normalized metadata extracted from an audio file.
type Info struct {
	Title               string
	Artist              string
	Album               string
	AlbumArtist         string
	Genre               string
	ISRC                string
	Format              string
	Codec               string
	Year                int
	TrackNumber         int
	DiscNumber          int
	DurationMS          int
	BitrateKbps         int
	SampleRateHz        int
	BitDepth            int
	Channels            int
	ReplayGainTrackGain *float32
	ReplayGainAlbumGain *float32
	Lyrics              string
	CoverData           []byte
	CoverExt            string
}

// Normalize lowercases and collapses whitespace for deduplication/lookup.
func Normalize(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.TrimSpace(strings.ToLower(s)) {
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// TitleFromFilename derives a display title from a filename, stripping a leading track number.
func TitleFromFilename(name string) string {
	base := name[:len(name)-len(filepath.Ext(name))]
	base = leadingTrackNumber.ReplaceAllString(strings.TrimSpace(base), "")
	base = strings.ReplaceAll(base, "_", " ")
	return strings.TrimSpace(base)
}

// Extract reads tags via dhowden/tag and stream properties via ffprobe.
func Extract(ctx context.Context, path string) (*Info, error) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if !SupportedExtensions[ext] {
		return nil, fmt.Errorf("unsupported audio extension %q", ext)
	}

	info := &Info{
		Format: ext,
		Codec:  ext,
	}

	if f, err := os.Open(path); err == nil {
		if m, err := tag.ReadFrom(f); err == nil && m != nil {
			info.Title = strings.TrimSpace(m.Title())
			info.Artist = strings.TrimSpace(m.Artist())
			info.Album = strings.TrimSpace(m.Album())
			info.AlbumArtist = strings.TrimSpace(m.AlbumArtist())
			info.Genre = strings.TrimSpace(m.Genre())
			info.Year = m.Year()
			info.TrackNumber, _ = m.Track()
			info.DiscNumber, _ = m.Disc()
			info.Lyrics = strings.TrimSpace(m.Lyrics())
			if p := m.Picture(); p != nil && len(p.Data) > 0 && len(p.Data) <= maxCoverBytes {
				info.CoverData = p.Data
				info.CoverExt = pictureExt(p.Ext, p.MIMEType)
			}
			applyRawTags(info, m.Raw())
		}
		_ = f.Close()
	}

	if err := probe(ctx, path, info); err != nil {
		return nil, fmt.Errorf("ffprobe: %w", err)
	}

	// Fill fallback values from filename and directory structure.
	dir := filepath.Base(filepath.Dir(path))
	if info.Title == "" {
		info.Title = TitleFromFilename(filepath.Base(path))
	}
	if info.Album == "" {
		info.Album = dir
	}
	if info.Artist == "" {
		artistDir := filepath.Base(filepath.Dir(filepath.Dir(path)))
		if artistDir != "." && artistDir != string(filepath.Separator) && artistDir != "" {
			info.Artist = artistDir
		} else {
			info.Artist = "Unknown Artist"
		}
	}
	if info.AlbumArtist == "" {
		info.AlbumArtist = info.Artist
	}
	if info.Title == "" {
		info.Title = "Unknown Title"
	}

	if len(info.CoverData) == 0 {
		data, ext := findSiblingCover(path)
		info.CoverData, info.CoverExt = data, ext
	}
	return info, nil
}

type probeOutput struct {
	Format struct {
		Duration   string            `json:"duration"`
		BitRate    string            `json:"bit_rate"`
		FormatName string            `json:"format_name"`
		Tags       map[string]string `json:"tags"`
	} `json:"format"`
	Streams []struct {
		CodecType        string            `json:"codec_type"`
		CodecName        string            `json:"codec_name"`
		SampleRate       string            `json:"sample_rate"`
		Channels         int               `json:"channels"`
		BitsPerSample    int               `json:"bits_per_sample"`
		BitsPerRawSample string            `json:"bits_per_raw_sample"`
		BitRate          string            `json:"bit_rate"`
		Duration         string            `json:"duration"`
		Tags             map[string]string `json:"tags"`
	} `json:"streams"`
}

func probe(ctx context.Context, path string, info *Info) error {
	cmd := exec.CommandContext(ctx, "ffprobe", "-v", "error",
		"-print_format", "json", "-show_format", "-show_streams", path)
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("ffprobe failed: %s", strings.TrimSpace(string(exitErr.Stderr)))
		}
		return err
	}
	var p probeOutput
	if err := json.Unmarshal(out, &p); err != nil {
		return fmt.Errorf("parse ffprobe output: %w", err)
	}

	if secs, err := strconv.ParseFloat(p.Format.Duration, 64); err == nil {
		info.DurationMS = int(secs * 1000)
	}
	if bps, err := strconv.Atoi(p.Format.BitRate); err == nil {
		info.BitrateKbps = bps / 1000
	}
	if p.Format.FormatName != "" {
		info.Format = strings.Split(p.Format.FormatName, ",")[0]
	}

	for _, st := range p.Streams {
		if st.CodecType != "audio" {
			continue
		}
		if st.CodecName != "" {
			info.Codec = st.CodecName
		}
		if sr, err := strconv.Atoi(st.SampleRate); err == nil {
			info.SampleRateHz = sr
		}
		if st.Channels > 0 {
			info.Channels = st.Channels
		}
		if st.BitsPerRawSample != "" {
			if bd, err := strconv.Atoi(st.BitsPerRawSample); err == nil {
				info.BitDepth = bd
			}
		} else if st.BitsPerSample > 0 && st.BitsPerSample <= 64 {
			info.BitDepth = st.BitsPerSample
		}
		if info.DurationMS == 0 {
			if secs, err := strconv.ParseFloat(st.Duration, 64); err == nil {
				info.DurationMS = int(secs * 1000)
			}
		}
		if info.BitrateKbps == 0 {
			if bps, err := strconv.Atoi(st.BitRate); err == nil {
				info.BitrateKbps = bps / 1000
			}
		}
		applyProbeTags(info, st.Tags)
		break
	}
	applyProbeTags(info, p.Format.Tags)
	return nil
}

func applyRawTags(info *Info, raw map[string]interface{}) {
	if len(raw) == 0 {
		return
	}
	strs := make(map[string]string, len(raw))
	for k, v := range raw {
		switch val := v.(type) {
		case string:
			strs[k] = val
		case []string:
			if len(val) > 0 {
				strs[k] = strings.Join(val, "; ")
			}
		}
	}
	applyTagMap(info, strs)
}

func applyProbeTags(info *Info, tags map[string]string) {
	applyTagMap(info, tags)
}

func applyTagMap(info *Info, tags map[string]string) {
	lower := make(map[string]string, len(tags))
	for k, v := range tags {
		lower[strings.ToLower(k)] = strings.TrimSpace(v)
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			if v := lower[k]; v != "" {
				return v
			}
		}
		return ""
	}
	if info.Title == "" {
		info.Title = get("title", "tit2")
	}
	if info.Artist == "" {
		info.Artist = get("artist", "tpe1", "album_artist")
	}
	if info.Album == "" {
		info.Album = get("album", "talb")
	}
	if info.AlbumArtist == "" {
		info.AlbumArtist = get("album_artist", "albumartist", "tpe2")
	}
	if info.Genre == "" {
		info.Genre = get("genre", "tcon")
	}
	if info.ISRC == "" {
		info.ISRC = get("isrc", "tsrc")
	}
	if info.Year == 0 {
		if y := parseYear(get("date", "year", "tyer", "tdrl")); y > 0 {
			info.Year = y
		}
	}
	if info.ReplayGainTrackGain == nil {
		if g := parseGain(get("replaygain_track_gain", "txxx:replaygain_track_gain")); g != nil {
			info.ReplayGainTrackGain = g
		}
	}
	if info.ReplayGainAlbumGain == nil {
		if g := parseGain(get("replaygain_album_gain", "txxx:replaygain_album_gain")); g != nil {
			info.ReplayGainAlbumGain = g
		}
	}
}

func parseYear(s string) int {
	if len(s) >= 4 {
		if y, err := strconv.Atoi(s[:4]); err == nil && y > 0 && y < 3000 {
			return y
		}
	}
	return 0
}

func parseGain(s string) *float32 {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), " dB"))
	f, err := strconv.ParseFloat(s, 32)
	if err != nil {
		return nil
	}
	v := float32(f)
	return &v
}

func pictureExt(ext, mime string) string {
	e := strings.ToLower(strings.TrimPrefix(ext, "."))
	switch e {
	case "jpg", "jpeg", "png", "webp", "gif":
		return e
	}
	switch strings.ToLower(mime) {
	case "image/jpeg":
		return "jpg"
	case "image/png":
		return "png"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	default:
		return "jpg"
	}
}

var coverNames = []string{
	"cover.jpg", "cover.jpeg", "cover.png", "cover.webp",
	"folder.jpg", "folder.png", "front.jpg", "front.png",
}

func findSiblingCover(trackPath string) ([]byte, string) {
	dir := filepath.Dir(trackPath)
	for _, name := range coverNames {
		p := filepath.Join(dir, name)
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > maxCoverBytes {
			continue
		}
		data, err := os.ReadFile(p)
		if err == nil && len(data) > 0 {
			return data, strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
		}
	}
	return nil, ""
}

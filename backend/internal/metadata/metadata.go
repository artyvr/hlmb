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
	"time"
	"unicode"
)

// SupportedExtensions maps lowercase file extensions (without dot) to true.
var SupportedExtensions = map[string]bool{
	"mp3": true, "flac": true, "wav": true, "aac": true,
	"m4a": true, "ogg": true, "opus": true, "wma": true,
}

const (
	maxCoverBytes       = 8 << 20 // 8 MiB
	DefaultProbeTimeout = 20 * time.Second
)

var leadingTrackNumber = regexp.MustCompile(`^\d{1,3}\s*[-._)]?\s+`)

// Info holds normalized metadata extracted from an audio file.
type Info struct {
	Title               string
	Artist              string
	Artists             []string // individual main/collaborating artists in tag order (Artists[0] == primary Artist)
	Album               string
	AlbumArtist         string
	AlbumArtistRaw      string
	Genre               string
	ISRC                string
	Format              string
	Codec               string
	Year                int
	TrackNumber         int
	DiscNumber          int
	Compilation         bool
	HasEmbeddedCover    bool
	AltTitle            string // alternative/subtitle title (TIT3, SUBTITLE, TIT1 etc.)
	SortTitle           string // sort-order title (TSOT, TITLESORT etc.)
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

// ExtractOptions configures optional metadata extraction behavior.
type ExtractOptions struct {
	// ProbeTimeout bounds a single ffprobe invocation (default DefaultProbeTimeout = 20s).
	// Prevents malformed/hanging network files from blocking a scan worker indefinitely.
	ProbeTimeout time.Duration
	// RootPath optionally bounds fallback artist/album folder-name heuristics to directories
	// inside the library root so names outside the root are never used as artist names.
	RootPath string
}

// Normalize lowercases, NFC-normalizes (canonical Unicode composition for Cyrillic/Latin)
// and collapses whitespace for deduplication/lookup.
func Normalize(s string) string {
	s = normNFC(s)
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsSpace(r) {
			if b.Len() > 0 {
				space = true
			}
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// TitleFromFilename derives a display title from a filename, stripping a leading track number.
func TitleFromFilename(name string) string {
	base := name[:len(name)-len(filepath.Ext(name))]
	base = leadingTrackNumber.ReplaceAllString(strings.TrimSpace(base), "")
	base = strings.ReplaceAll(base, "_", " ")
	return cleanTagValue(base)
}

// Extract reads tags and stream properties with default bounds (20s ffprobe timeout).
func Extract(ctx context.Context, path string) (*Info, error) {
	return ExtractWithOptions(ctx, path, ExtractOptions{})
}

// ExtractWithOptions extracts tags via native ID3v2.2/2.3/2.4, FLAC/Vorbis, Ogg/Opus and MP4 parsers
// (with dhowden/tag fallback for WAV/WMA and exotic containers) and stream properties via ffprobe.
// All tag parsers are bounds-checked and never stop on corrupt tag blocks; stream validity is verified by ffprobe.
func ExtractWithOptions(ctx context.Context, path string, opts ExtractOptions) (*Info, error) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if !SupportedExtensions[ext] {
		return nil, fmt.Errorf("unsupported audio extension %q", ext)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	size := st.Size()

	info := &Info{Format: ext, Codec: ext}
	tm := make(tagMap)
	var pics []pictureCandidate

	switch {
	case ext == "flac":
		tm, pics = parseFLACTags(f)
	case ext == "ogg" || ext == "opus":
		tm, pics = parseOggTags(f)
	case ext == "m4a":
		tm, pics = parseMP4Tags(f, size)
	case ext == "wav":
		tm, pics = parseWAVTags(f)
	case ext == "wma":
		// WMA/ASF tags are read from ffprobe format/stream tags (no subprocess tag library guesswork).
	default: // mp3, aac (and any file carrying ID3)
		var id3ok bool
		tm, pics, id3ok = parseID3v2Tags(f, size)
		if !id3ok {
			tm = make(tagMap)
		}
		// Fill gaps from ID3v1 tail if ID3v2 absent or partial
		v1 := parseID3v1Tags(f, size)
		for k, vals := range v1 {
			if len(tm[k]) == 0 {
				tm[k] = vals
			}
		}
	}

	// Merge core fields from tagMap
	info.Title = tm.first("title")
	artists := splitArtistValues(tm.all("artist", "tpe1"))
	info.Artists = artists
	if len(artists) > 0 {
		info.Artist = artists[0]
	}
	info.Album = tm.first("album")
	info.AlbumArtist = tm.first("album_artist", "albumartist", "album artist")
	info.AlbumArtistRaw = info.AlbumArtist
	info.Genre = splitGenreValues(tm.all("genre", "tcon"))
	info.ISRC = normalizeISRC(tm.first("isrc", "tsrc"))
	info.Compilation = parseBoolTag(tm.first("compilation", "tcmp", "cpil"))
	info.Year = parseYearSafe(tm.first("date", "year"))
	if tn := tm.first("track", "tracknumber"); tn != "" {
		info.TrackNumber, _ = parseNumberTotal(tn)
	}
	if dn := tm.first("disc", "discnumber"); dn != "" {
		info.DiscNumber, _ = parseNumberTotal(dn)
	}
	if g := parseGain(tm.first("replaygain_track_gain")); g != nil {
		info.ReplayGainTrackGain = g
	}
	if g := parseGain(tm.first("replaygain_album_gain")); g != nil {
		info.ReplayGainAlbumGain = g
	}
	if l := tm.firstRaw("lyrics"); l != "" {
		info.Lyrics = cleanMultilineTagValue(l)
	}

	if img, imgExt := chooseBestPicture(pics); len(img) > 0 && len(img) <= maxCoverBytes {
		info.CoverData = img
		info.CoverExt = imgExt
		info.HasEmbeddedCover = true
	}

	// Stream properties via ffprobe (with bounded per-file timeout)
	if err := probeStreamProps(ctx, f, path, size, info, opts.ProbeTimeout); err != nil {
		return nil, fmt.Errorf("ffprobe: %w", err)
	}

	// Fallback values from path structure and filename (handling multi-disc folder layouts).
	fileName := filepath.Base(path)
	dirPath := filepath.Dir(path)
	dir := filepath.Base(dirPath)
	albumDirPath := dirPath
	if discFromDir, ok := isDiscDirName(dir); ok {
		if info.DiscNumber == 0 {
			info.DiscNumber = discFromDir
		}
		albumDirPath = filepath.Dir(dirPath)
	}
	if info.Title == "" {
		info.Title = TitleFromFilename(fileName)
	}
	if info.Album == "" {
		albumBase := filepath.Base(albumDirPath)
		if albumBase != "." && albumBase != string(filepath.Separator) && albumBase != "" {
			info.Album = cleanTagValue(albumBase)
		}
	}
	if info.TrackNumber == 0 {
		info.TrackNumber = trackNumberFromFilename(fileName)
	}
	if len(info.Artists) == 0 || info.Artist == "" {
		artistDir := ""
		if opts.RootPath != "" {
			if rel, rerr := filepath.Rel(opts.RootPath, path); rerr == nil {
				relDir := filepath.ToSlash(filepath.Dir(rel))
				if relDir != "." {
					parts := strings.Split(relDir, "/")
					// parts[0..n-2] are inside root; album folder is last part (after skipping disc dir).
					dirsInside := parts
					if len(dirsInside) >= 1 {
						if _, isDisc := isDiscDirName(dirsInside[len(dirsInside)-1]); isDisc {
							dirsInside = dirsInside[:len(dirsInside)-1]
						}
					}
					// Need at least 2 dirs inside root (Artist/Album/file) to infer artist folder.
					if len(dirsInside) >= 2 {
						artistDir = dirsInside[len(dirsInside)-2]
					}
				}
			}
		} else {
			artistDir = filepath.Base(filepath.Dir(albumDirPath))
		}
		if artistDir != "" && artistDir != "." && artistDir != string(filepath.Separator) {
			a := cleanTagValue(artistDir)
			if a != "" {
				info.Artists = []string{a}
				info.Artist = a
			}
		}
		if info.Artist == "" {
			info.Artist = "Unknown Artist"
			info.Artists = []string{"Unknown Artist"}
		}
	}
	// Normalize artist slice so Artists[0] always matches primary Artist
	cleanedArtists := make([]string, 0, len(info.Artists))
	seenA := map[string]bool{}
	if pa := cleanTagValue(info.Artist); pa != "" {
		info.Artist = pa
		cleanedArtists = append(cleanedArtists, pa)
		seenA[strings.ToLower(pa)] = true
	}
	for _, a := range info.Artists {
		ca := cleanTagValue(a)
		if ca == "" || seenA[strings.ToLower(ca)] {
			continue
		}
		seenA[strings.ToLower(ca)] = true
		cleanedArtists = append(cleanedArtists, ca)
	}
	info.Artists = cleanedArtists

	if info.AlbumArtist == "" {
		if info.Compilation {
			info.AlbumArtist = "Various Artists"
		} else {
			info.AlbumArtist = info.Artist
		}
	}
	info.AlbumArtist = cleanTagValue(info.AlbumArtist)
	if info.Title == "" {
		info.Title = "Unknown Title"
	}
	info.Title = cleanTagValue(info.Title)
	info.Album = cleanTagValue(info.Album)
	if info.Album == "" {
		info.Album = "Unknown Album"
	}

	alt := tm.first("subtitle", "alttitle", "alternative_title", "group_title")
	if alt != "" && Normalize(alt) != Normalize(info.Title) {
		info.AltTitle = alt
	}
	info.SortTitle = tm.first("title_sort", "titlesort", "titlesortorder")

	// Folder cover fallback (not embedded -> HasEmbeddedCover stays false)
	if len(info.CoverData) == 0 {
		data, cext := findSiblingCover(path)
		if len(data) > 0 {
			info.CoverData, info.CoverExt = data, sniffImageExt(data, cext)
		}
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

func probe(ctx context.Context, path string, info *Info, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = DefaultProbeTimeout
	}
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// -select_streams a:0 returns only the first audio stream in JSON (skips attached cover video streams).
	cmd := exec.CommandContext(pctx, "ffprobe", "-v", "error", "-select_streams", "a:0",
		"-print_format", "json", "-show_format", "-show_streams", path)
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.Output()
	if err != nil {
		if pctx.Err() != nil {
			return fmt.Errorf("ffprobe timed out or canceled: %w", pctx.Err())
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			msg := strings.TrimSpace(string(exitErr.Stderr))
			if len(msg) > 500 {
				msg = msg[:500]
			}
			if msg == "" {
				msg = exitErr.Error()
			}
			return fmt.Errorf("ffprobe failed: %s", msg)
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
		applyProbeTagMapFallback(info, st.Tags)
		break
	}
	applyProbeTagMapFallback(info, p.Format.Tags)
	return nil
}

// applyProbeTagMapFallback fills fields ffprobe may surface that native tags missed
// (without overwriting richer native multi-value fields already populated).
func applyProbeTagMapFallback(info *Info, tags map[string]string) {
	if len(tags) == 0 {
		return
	}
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
		info.Title = cleanTagValue(get("title", "tit2"))
	}
	if info.Album == "" {
		info.Album = cleanTagValue(get("album", "talb"))
	}
	if info.Genre == "" {
		info.Genre = splitGenreValues([]string{get("genre", "tcon")})
	}
	if info.ISRC == "" {
		info.ISRC = normalizeISRC(get("isrc", "tsrc"))
	}
	if info.AlbumArtist == "" {
		info.AlbumArtist = cleanTagValue(get("album_artist", "albumartist", "tpe2"))
	}
	if info.Year == 0 {
		info.Year = parseYearSafe(get("date", "year", "tyer", "tdrc", "tdrl"))
	}
	if info.TrackNumber == 0 {
		info.TrackNumber, _ = parseNumberTotal(get("track"))
	}
	if info.DiscNumber == 0 {
		info.DiscNumber, _ = parseNumberTotal(get("disc"))
	}
	if !info.Compilation && get("compilation") != "" {
		info.Compilation = parseBoolTag(get("compilation"))
	}
	if info.Artist == "" {
		if a := get("artist", "tpe1"); a != "" {
			parts := splitArtistValues([]string{a})
			if len(parts) > 0 {
				info.Artists = parts
				info.Artist = parts[0]
			}
		}
	}
	if info.ReplayGainTrackGain == nil {
		if g := parseGain(get("replaygain_track_gain")); g != nil {
			info.ReplayGainTrackGain = g
		}
	}
	if info.ReplayGainAlbumGain == nil {
		if g := parseGain(get("replaygain_album_gain")); g != nil {
			info.ReplayGainAlbumGain = g
		}
	}
}

func parseGain(s string) *float32 {
	s = strings.TrimSpace(s)
	sl := strings.ToLower(s)
	if strings.HasSuffix(sl, "db") {
		s = strings.TrimSpace(s[:len(s)-2])
	}
	if strings.Count(s, ",") == 1 && !strings.Contains(s, ".") {
		s = strings.ReplaceAll(s, ",", ".")
	}
	f, err := strconv.ParseFloat(s, 32)
	if err != nil {
		return nil
	}
	v := float32(f)
	return &v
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

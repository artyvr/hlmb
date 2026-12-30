package metadata

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"
)

// id3Genres is the standard ID3v1 genre table (extended through common Winamp entries).
var id3Genres = []string{
	"Blues", "Classic Rock", "Country", "Dance", "Disco", "Funk", "Grunge", "Hip-Hop",
	"Jazz", "Metal", "New Age", "Oldies", "Other", "Pop", "R&B", "Rap",
	"Reggae", "Rock", "Techno", "Industrial", "Alternative", "Ska", "Death Metal", "Pranks",
	"Soundtrack", "Euro-Techno", "Ambient", "Trip-Hop", "Vocal", "Jazz+Funk", "Fusion", "Trance",
	"Classical", "Instrumental", "Acid", "House", "Game", "Sound Clip", "Gospel", "Noise",
	"Alt. Rock", "Bass", "Soul", "Punk", "Space", "Meditative", "Instrumental Pop", "Instrumental Rock",
	"Ethnic", "Gothic", "Darkwave", "Techno-Industrial", "Electronic", "Pop-Folk", "Eurodance", "Dream",
	"Southern Rock", "Comedy", "Cult", "Gangsta Rap", "Top 40", "Christian Rap", "Pop/Funk", "Jungle",
	"Native American", "Cabaret", "New Wave", "Psychedelic", "Rave", "Showtunes", "Trailer", "Lo-Fi",
	"Tribal", "Acid Punk", "Acid Jazz", "Polka", "Retro", "Musical", "Rock & Roll", "Hard Rock",
	"Folk", "Folk-Rock", "National Folk", "Swing", "Fast Fusion", "Bebob", "Latin", "Revival",
	"Celtic", "Bluegrass", "Avantgarde", "Gothic Rock", "Progressive Rock", "Psychedelic Rock", "Symphonic Rock", "Slow Rock",
	"Big Band", "Chorus", "Easy Listening", "Acoustic", "Humour", "Speech", "Chanson", "Opera",
	"Chamber Music", "Sonata", "Symphony", "Booty Bass", "Primus", "Porn Groove", "Satire",
	"Slow Jam", "Club", "Tango", "Samba", "Folklore", "Ballad", "Power Ballad", "Rhythmic Soul",
	"Freestyle", "Duet", "Punk Rock", "Drum Solo", "A Cappella", "Euro-House", "Dance Hall",
	"Goa", "Drum & Bass", "Club-House", "Hardcore", "Terror", "Indie", "BritPop", "Afro-Punk",
	"Polsk Punk", "Beat", "Christian Gangsta Rap", "Heavy Metal", "Black Metal", "Crossover", "Contemporary Christian",
	"Christian Rock", "Merengue", "Salsa", "Thrash Metal", "Anime", "JPop", "Synthpop",
}

var (
	discDirRE    = regexp.MustCompile(`(?i)^(?:disc|disk|cd|диск)\s*(\d+)$`)
	trackFileRE  = regexp.MustCompile(`^\s*(\d{1,3})(?:\s*[-._)]\s*|\s+)`)
	featSplitRE  = regexp.MustCompile(`(?i)\s+(?:feat\.?|featuring|ft\.?)\s+`)
	yearFindRE   = regexp.MustCompile(`(?:^|[^0-9])(\d{4})(?:[^0-9]|$)`)
	nonNulZeroWd = strings.NewReplacer("\x00", "", "\uFEFF", "", "\u200B", "", "\u200C", "", "\u200D", "", "\u2060", "", "\u00AD", "")
)

// normNFC returns s in canonical Unicode NFC form with zero-width/BOM characters stripped.
func normNFC(s string) string {
	s = nonNulZeroWd.Replace(s)
	return norm.NFC.String(s)
}

// cleanTagValue cleans a single-line tag value: valid UTF-8, NFC, no NUL/BOM/zero-width,
// collapsed whitespace (including NBSP) and trimmed.
func cleanTagValue(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = normNFC(s)
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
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
	return b.String()
}

// cleanMultilineTagValue preserves newlines (used for lyrics) while stripping NUL/BOM and normalizing NFC.
func cleanMultilineTagValue(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.TrimSpace(normNFC(s))
}

func cleanUniqueStrings(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, s := range in {
		s = cleanTagValue(s)
		if s == "" {
			continue
		}
		k := strings.ToLower(s)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, s)
	}
	return out
}

// splitArtistValues splits a set of raw artist tag values into individual artists.
// It splits multi-value tag strings on NUL (already split by parser), semicolons and
// "feat."/"featuring"/"ft." separators, never on '/' (preserves "AC/DC" etc.).
func splitArtistValues(raw []string) []string {
	var parts []string
	for _, r := range raw {
		for _, seg := range strings.Split(r, "\x00") {
			for _, semi := range strings.Split(seg, ";") {
				parts = append(parts, featSplitRE.Split(semi, -1)...)
			}
		}
	}
	return cleanUniqueStrings(parts)
}

func splitGenreValues(raw []string) string {
	var parts []string
	for _, r := range raw {
		for _, seg := range strings.Split(r, "\x00") {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				continue
			}
			// ID3v2.3 genre reference "(17)" or "(17)Rock" or bare numeric ID
			if strings.HasPrefix(seg, "(") {
				if end := strings.IndexByte(seg, ')'); end > 1 {
					if n, err := strconv.Atoi(seg[1:end]); err == nil && n >= 0 && n < len(id3Genres) {
						rest := strings.TrimSpace(seg[end+1:])
						if rest != "" && !strings.EqualFold(rest, id3Genres[n]) {
							seg = id3Genres[n] + ", " + rest
						} else {
							seg = id3Genres[n]
						}
						goto done
					}
				}
			}
			if n, err := strconv.Atoi(seg); err == nil && n >= 0 && n < len(id3Genres) && strings.TrimSpace(seg) == seg {
				seg = id3Genres[n]
			}
		done:
			parts = append(parts, seg)
		}
	}
	u := cleanUniqueStrings(parts)
	return strings.Join(u, ", ")
}

// parseNumberTotal parses "3", "03/12", "1 / 2" into (number, total).
func parseNumberTotal(s string) (int, int) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, 0
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, 0
	}
	num, _ := strconv.Atoi(s[:i])
	rest := strings.TrimSpace(s[i:])
	total := 0
	if strings.HasPrefix(rest, "/") {
		rest = strings.TrimSpace(rest[1:])
		j := 0
		for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
			j++
		}
		if j > 0 {
			total, _ = strconv.Atoi(rest[:j])
		}
	}
	if num < 0 || num > 100000 {
		num = 0
	}
	return num, total
}

func parseYearSafe(s string) int {
	s = strings.TrimSpace(s)
	m := yearFindRE.FindStringSubmatch(s)
	if len(m) >= 2 {
		if y, err := strconv.Atoi(m[1]); err == nil && y > 0 && y < 3000 {
			return y
		}
	}
	if len(s) >= 4 {
		if y, err := strconv.Atoi(s[:4]); err == nil && y > 0 && y < 3000 {
			return y
		}
	}
	return 0
}

func parseBoolTag(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "1" || s == "true" || s == "yes"
}

func isDiscDirName(name string) (int, bool) {
	m := discDirRE.FindStringSubmatch(strings.TrimSpace(name))
	if len(m) != 2 {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 || n > 100 {
		return 0, false
	}
	return n, true
}

func trackNumberFromFilename(name string) int {
	m := trackFileRE.FindStringSubmatch(name)
	if len(m) != 2 {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// decodeLatin1 converts ISO-8859-1 bytes to a string (used by ID3 encoding 0 and ID3v1).
func decodeLatin1(b []byte) string {
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return string(runes)
}

// maybeRepairWindows1251 detects classic Russian cp1251 bytes wrongly decoded as Latin-1
// (e.g. "П"=0xCF->"Ï") and returns repaired UTF-8 text when confidence is high.
// Genuine Latin-1 strings like "Beyoncé" or "Müller" are left untouched.
func maybeRepairWindows1251(s string) string {
	// Must round-trip cleanly back to single bytes (Latin-1 range only).
	bs := make([]byte, 0, len(s))
	hiCount, d0d1Count := 0, 0
	for _, r := range s {
		if r > 0xFF {
			return s
		}
		b := byte(r)
		bs = append(bs, b)
		if b >= 0xC0 && b <= 0xFF {
			hiCount++
			if b == 0xD0 || b == 0xD1 {
				d0d1Count++
			}
		}
	}
	if hiCount < 3 && !(hiCount >= 1 && d0d1Count >= 1) {
		return s
	}
	dec := charmap.Windows1251.NewDecoder()
	out, err := dec.Bytes(bs)
	if err != nil {
		return s
	}
	// Windows1251 maps bytes 0x98 -> undefined (returns error above for 0x98); require mostly Cyrillic letters.
	cyrLetters, totalLetters := 0, 0
	for _, r := range string(out) {
		if unicode.IsLetter(r) {
			totalLetters++
			if unicode.Is(unicode.Cyrillic, r) {
				cyrLetters++
			}
		}
	}
	if totalLetters >= 2 && cyrLetters*100/totalLetters >= 70 {
		return string(out)
	}
	return s
}

func decodeUTF16Bytes(b []byte, bigEndian bool) string {
	if len(b) < 2 {
		return ""
	}
	u16 := make([]uint16, len(b)/2)
	for i := range u16 {
		if bigEndian {
			u16[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
		} else {
			u16[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
	}
	return string(utf16.Decode(u16))
}

// decodeID3Raw decodes an ID3 text payload (with encoding byte at index 0) into one string,
// preserving embedded NUL separators (caller decides whether to split them) and newlines.
func decodeID3Raw(payload []byte) (string, error) {
	if len(payload) == 0 {
		return "", nil
	}
	enc := payload[0]
	body := payload[1:]
	switch enc {
	case 0:
		return decodeLatin1(body), nil
	case 1:
		if len(body) >= 2 && body[0] == 0xFE && body[1] == 0xFF {
			return decodeUTF16Bytes(body[2:], true), nil
		}
		if len(body) >= 2 && body[0] == 0xFF && body[1] == 0xFE {
			return decodeUTF16Bytes(body[2:], false), nil
		}
		return decodeUTF16Bytes(body, true), nil
	case 2:
		return decodeUTF16Bytes(body, true), nil
	case 3:
		return strings.ToValidUTF8(string(body), ""), nil
	default:
		return decodeLatin1(body), nil
	}
}

// decodeID3Strings decodes an ID3 text frame payload into individual non-empty values
// split on NUL separators (ID3v2.4 multi-value separator), cleaned and NFC-normalized.
func decodeID3Strings(payload []byte) ([]string, error) {
	raw, err := decodeID3Raw(payload)
	if err != nil || len(payload) == 0 {
		return nil, err
	}
	return cleanSplitTagValues(raw, payload[0]), nil
}

func cleanSplitTagValues(raw string, enc byte) []string {
	parts := strings.Split(raw, "\x00")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if enc == 0 {
			p = maybeRepairWindows1251(p)
		}
		if c := cleanTagValue(p); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// id3TermLen returns the byte length of a NUL terminator in the given ID3 encoding.
func id3TermLen(enc byte) int {
	if enc == 1 || enc == 2 {
		return 2
	}
	return 1
}

// decodeID3DescAndValue decodes a UTF-16/Latin1 null-terminated description followed by its value
// in the SAME encoding (shared BOM per ID3 spec), returning (description, value, ok).
func decodeID3DescAndValue(b []byte, enc byte) (string, string, bool) {
	if enc != 1 {
		idx := bytes.IndexByte(b, 0)
		if idx < 0 {
			return "", "", false
		}
		dv := cleanSplitTagValues(decodeLatinOrRaw(b[:idx], enc), enc)
		desc := ""
		if len(dv) > 0 {
			desc = dv[0]
		}
		valB := b[idx+1:]
		val, _ := decodeID3Raw(append([]byte{enc}, valB...))
		vals := cleanSplitTagValues(val, enc)
		valOut := ""
		if len(vals) > 0 {
			valOut = strings.Join(vals, "\n")
		}
		return desc, valOut, true
	}
	// UTF-16 with BOM at start of b (or assume BE if absent)
	be := true
	bomLen := 0
	if len(b) >= 2 {
		if b[0] == 0xFF && b[1] == 0xFE {
			be = false
			bomLen = 2
		} else if b[0] == 0xFE && b[1] == 0xFF {
			be = true
			bomLen = 2
		}
	}
	for i := bomLen; i+1 < len(b); i += 2 {
		if b[i] == 0 && b[i+1] == 0 {
			desc := cleanTagValue(decodeUTF16Bytes(b[bomLen:i], be))
			val := cleanMultilineTagValue(decodeUTF16Bytes(b[i+2:], be))
			return desc, val, true
		}
	}
	return "", "", false
}

func decodeLatinOrRaw(b []byte, enc byte) string {
	s, _ := decodeID3Raw(append([]byte{enc}, b...))
	return s
}

// id3SkipDesc returns byte count consumed by the null-terminated description in payload after encoding byte.
func id3SkipDesc(b []byte, enc byte) (int, bool) {
	if enc != 1 {
		idx := bytes.IndexByte(b, 0)
		if idx < 0 {
			return 0, false
		}
		return idx + 1, true
	}
	be := true
	bomLen := 0
	if len(b) >= 2 {
		if b[0] == 0xFF && b[1] == 0xFE {
			be = false
			bomLen = 2
			_ = be
		} else if b[0] == 0xFE && b[1] == 0xFF {
			bomLen = 2
		}
	}
	for i := bomLen; i+1 < len(b); i += 2 {
		if b[i] == 0 && b[i+1] == 0 {
			return i + 2, true
		}
	}
	return 0, false
}

// normalizeISRC cleans ISRC to canonical uppercase alnum (12-char standard code without hyphens).
func normalizeISRC(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.NewReplacer("-", "", " ", "").Replace(s)
	if len(s) == 12 {
		return s
	}
	return cleanTagValue(s)
}

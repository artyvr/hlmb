package metadata

import (
	"encoding/binary"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

type mp4Box struct {
	typ       string
	start     int64 // start of full box header
	dataStart int64 // start of payload
	end       int64 // exclusive end of box
}

// readMP4Box reads an MP4 ISO BMFF box header at offset, bounded by limit.
func readMP4Box(ra io.ReaderAt, offset, limit int64) (mp4Box, bool) {
	if offset < 0 || offset+8 > limit {
		return mp4Box{}, false
	}
	hdr := make([]byte, 16)
	n, _ := ra.ReadAt(hdr, offset)
	if n < 8 {
		return mp4Box{}, false
	}
	size := int64(binary.BigEndian.Uint32(hdr[0:4]))
	typ := string(hdr[4:8])
	hdrSize := int64(8)
	if size == 1 {
		if offset+16 > limit || n < 16 {
			return mp4Box{}, false
		}
		u64 := binary.BigEndian.Uint64(hdr[8:16])
		if u64 < 16 || u64 > uint64(^uint64(0)>>1) {
			return mp4Box{}, false
		}
		size = int64(u64)
		hdrSize = 16
	} else if size == 0 {
		size = limit - offset
	}
	if size < hdrSize || offset+size > limit {
		return mp4Box{}, false
	}
	return mp4Box{typ: typ, start: offset, dataStart: offset + hdrSize, end: offset + size}, true
}

func parseMP4Tags(f *os.File, fileSize int64) (tagMap, []pictureCandidate) {
	tm := make(tagMap)
	var pics []pictureCandidate
	if fileSize <= 0 {
		return tm, pics
	}
	ra := io.NewSectionReader(f, 0, fileSize)
	// Walk top-level boxes, descending only into moov (and its udta/meta/ilst),
	// never into mdat audio/video payloads.
	for offset := int64(0); offset < fileSize; {
		b, ok := readMP4Box(ra, offset, fileSize)
		if !ok {
			break
		}
		if b.typ == "moov" {
			walkMP4MetadataTree(ra, b.dataStart, b.end, false, tm, &pics)
		}
		offset = b.end
	}
	return tm, pics
}

func walkMP4MetadataTree(ra io.ReaderAt, start, end int64, inIlst bool, tm tagMap, pics *[]pictureCandidate) {
	ra2 := ra
	for offset := start; offset < end; {
		b, ok := readMP4Box(ra2, offset, end)
		if !ok {
			return
		}
		if inIlst {
			// Inside ilst: child boxes are items (©nam, ©ART, ----, trkn, etc.)
			parseMP4Item(ra2, b, tm, pics)
		} else {
			switch b.typ {
			case "meta":
				// FullBox header: skip 4 bytes version+flags after box header
				walkMP4MetadataTree(ra2, b.dataStart+4, b.end, false, tm, pics)
			case "ilst":
				walkMP4MetadataTree(ra2, b.dataStart, b.end, true, tm, pics)
			case "moov", "udta":
				walkMP4MetadataTree(ra2, b.dataStart, b.end, false, tm, pics)
			}
		}
		offset = b.end
	}
}

var mp4TextAtoms = map[string]string{
	"\xa9nam": "title",
	"\xa9ART": "artist",
	"\xa9art": "artist",
	"aART":    "album_artist",
	"\xa9alb": "album",
	"\xa9day": "date",
	"\xa9gen": "genre",
	"\xa9lyr": "lyrics",
	"\xa9wrt": "composer",
	"\xa9cmt": "comment",
	"ISRC":    "isrc",
}

func parseMP4Item(ra io.ReaderAt, item mp4Box, tm tagMap, pics *[]pictureCandidate) {
	typ := item.typ
	// Freeform "----" atom: sub-atoms mean, name, data (1..N).
	if typ == "----" {
		var name string
		var dataBoxes []mp4Box
		for off := item.dataStart; off < item.end; {
			sb, ok := readMP4Box(ra, off, item.end)
			if !ok {
				return
			}
			switch sb.typ {
			case "mean":
				// mean unused for key mapping; accept any vendor namespace
			case "name":
				if sb.dataStart+4 <= sb.end {
					buf := make([]byte, sb.end-sb.dataStart-4)
					if _, err := ra.ReadAt(buf, sb.dataStart+4); err == nil {
						name = strings.ToLower(strings.TrimSpace(string(buf)))
					}
				}
			case "data":
				dataBoxes = append(dataBoxes, sb)
			}
			off = sb.end
		}
		if name != "" {
			for _, db := range dataBoxes {
				vals := decodeMP4DataBox(ra, db, name)
				for _, v := range vals {
					tm.add(name, v)
				}
			}
		}
		return
	}

	var dataBoxes []mp4Box
	for off := item.dataStart; off < item.end; {
		sb, ok := readMP4Box(ra, off, item.end)
		if !ok {
			return
		}
		if sb.typ == "data" {
			dataBoxes = append(dataBoxes, sb)
		}
		off = sb.end
	}
	for _, db := range dataBoxes {
		// Picture atom: handle raw image bytes before text decoding
		if typ == "covr" {
			raw, class, ok := readMP4DataPayload(ra, db)
			if ok && len(raw) > 0 && len(raw) <= maxCoverBytes {
				mime := ""
				switch class {
				case 13:
					mime = "image/jpeg"
				case 14:
					mime = "image/png"
				case 27:
					mime = "image/webp"
				}
				ext := sniffImageExt(raw, mime)
				*pics = append(*pics, pictureCandidate{picType: 3, data: raw, ext: ext})
			}
			continue
		}
		key := ""
		if k, ok := mp4TextAtoms[typ]; ok {
			key = k
		}
		vals := decodeMP4DataBox(ra, db, typ)
		for _, v := range vals {
			if key != "" {
				tm.add(key, v)
			}
		}
	}
}

func readMP4DataPayload(ra io.ReaderAt, db mp4Box) ([]byte, int, bool) {
	// data box payload: 1-byte version + 3-byte type/class flags + 4-byte locale + value bytes
	if db.dataStart+8 > db.end {
		return nil, 0, false
	}
	hdr := make([]byte, 8)
	if _, err := ra.ReadAt(hdr, db.dataStart); err != nil {
		return nil, 0, false
	}
	class := int(binary.BigEndian.Uint32(hdr[0:4]) & 0x00FFFFFF)
	valStart := db.dataStart + 8
	ln := db.end - valStart
	if ln <= 0 || ln > maxTagBlockBytes {
		return nil, class, false
	}
	val := make([]byte, ln)
	if _, err := ra.ReadAt(val, valStart); err != nil {
		return nil, class, false
	}
	return val, class, true
}

func decodeMP4DataBox(ra io.ReaderAt, db mp4Box, atomName string) []string {
	raw, class, ok := readMP4DataPayload(ra, db)
	if !ok || len(raw) == 0 {
		return nil
	}
	switch atomName {
	case "trkn", "disk":
		if class == 1 {
			return []string{strings.TrimSpace(string(raw))}
		}
		// Standard MP4 trkn/disk payload: 2 reserved bytes + uint16 num + uint16 total (+ optional 2 bytes)
		if len(raw) >= 6 {
			num := int(binary.BigEndian.Uint16(raw[2:4]))
			total := int(binary.BigEndian.Uint16(raw[4:6]))
			if total > 0 {
				return []string{strconv.Itoa(num) + "/" + strconv.Itoa(total)}
			}
			return []string{strconv.Itoa(num)}
		}
		if len(raw) >= 4 {
			num := int(binary.BigEndian.Uint16(raw[0:2]))
			return []string{strconv.Itoa(num)}
		}
		return nil
	case "cpil", "compilation":
		if class == 1 {
			return []string{strings.TrimSpace(string(raw))}
		}
		if raw[0] != 0 {
			return []string{"1"}
		}
		return []string{"0"}
	case "gnre":
		// MP4 gnre is 1-based ID3 genre index
		var n int
		if class == 1 {
			v, err := strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil {
				return nil
			}
			n = v
		} else if len(raw) >= 2 {
			n = int(binary.BigEndian.Uint16(raw[:2]))
		}
		if n >= 1 && n <= len(id3Genres) {
			return []string{id3Genres[n-1]}
		}
		return nil
	}
	switch class {
	case 1: // UTF-8 text (some taggers write cp1251 Cyrillic bytes here without UTF-8 encoding)
		return []string{decodeMP4TextValue(raw, 1)}
	case 2: // UTF-16BE text with optional BOM
		b := raw
		if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
			b = b[2:]
		}
		return []string{decodeUTF16Bytes(b, true)}
	case 21, 22: // signed / unsigned integer (1, 2, 3, 4, 8 bytes big-endian)
		if len(raw) <= 4 {
			v := uint64(0)
			for _, c := range raw {
				v = v<<8 | uint64(c)
			}
			return []string{strconv.FormatUint(v, 10)}
		}
	}
	// Implicit class 0 fallback for printable text
	if class == 0 {
		allPrint := true
		for _, c := range raw {
			if c < 0x09 || (c > 0x0D && c < 0x20) {
				allPrint = false
				break
			}
		}
		if allPrint {
			return []string{decodeMP4TextValue(raw, 0)}
		}
	}
	return nil
}

// decodeMP4TextValue decodes MP4 text atoms, repairing cp1251 Cyrillic written by taggers
// that omit UTF-8/latin-1 conversion. Genuine UTF-8 and Latin-1 values are preserved.
func decodeMP4TextValue(raw []byte, class int) string {
	if class == 0 {
		latin := decodeLatin1(raw)
		return maybeRepairWindows1251(latin)
	}
	if utf8.Valid(raw) {
		return maybeRepairWindows1251(string(raw))
	}
	latin := decodeLatin1(raw)
	if repaired := maybeRepairWindows1251(latin); repaired != latin {
		return repaired
	}
	return strings.ToValidUTF8(string(raw), "")
}

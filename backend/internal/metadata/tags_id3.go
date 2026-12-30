package metadata

import (
	"bytes"
	"encoding/binary"
	"os"
	"strconv"
	"strings"
)

var id3v22FrameNames = map[string]string{
	"TT2": "tit2", "TP1": "tpe1", "TP2": "tpe2", "TAL": "talb", "TCO": "tcon",
	"TYE": "tyer", "TRK": "trck", "TPA": "tpos", "PIC": "apic", "ULT": "uslt",
	"TT1": "tit1", "TTS": "tit3", "TRC": "tsrc",
}

var id3CanonicalKeys = map[string]string{
	"tit2": "title", "tpe1": "artist", "tpe2": "album_artist", "talb": "album",
	"tcon": "genre", "tdrc": "date", "tyer": "year", "trck": "track", "tpos": "disc",
	"tsrc": "isrc", "tcmp": "compilation", "tit3": "subtitle", "tit1": "group_title", "tsot": "title_sort",
}

func deunsyncID3(b []byte) []byte {
	if !bytes.Contains(b, []byte{0xFF, 0x00}) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		out = append(out, b[i])
		if b[i] == 0xFF && i+1 < len(b) && b[i+1] == 0x00 {
			if i+2 >= len(b) || b[i+2] >= 0xE0 || b[i+2] == 0x00 {
				i++ // skip inserted 0x00
			}
		}
	}
	return out
}

func looksLikeFrameID(b []byte) bool {
	if len(b) < 3 {
		return false
	}
	nonZero := false
	for _, c := range b {
		if c == 0 {
			continue
		}
		nonZero = true
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return nonZero
}

// parseID3v2Tags reads and parses an ID3v2 tag at the start of file f.
func parseID3v2Tags(f *os.File, fileSize int64) (tagMap, []pictureCandidate, bool) {
	tm := make(tagMap)
	var pics []pictureCandidate
	if fileSize < 10 {
		return tm, pics, false
	}
	hdr := make([]byte, 10)
	if _, err := f.ReadAt(hdr, 0); err != nil || string(hdr[:3]) != "ID3" {
		return tm, pics, false
	}
	ver := int(hdr[3])
	if ver != 2 && ver != 3 && ver != 4 {
		return tm, pics, false
	}
	tagSize := int64(int(hdr[6]&0x7F)<<21 | int(hdr[7]&0x7F)<<14 | int(hdr[8]&0x7F)<<7 | int(hdr[9]&0x7F))
	if tagSize <= 0 {
		return tm, pics, true
	}
	maxAvail := fileSize - 10
	if maxAvail < 0 {
		maxAvail = 0
	}
	readSize := tagSize
	if readSize > maxTagBlockBytes {
		readSize = maxTagBlockBytes
	}
	if readSize > maxAvail {
		readSize = maxAvail
	}
	buf := make([]byte, readSize)
	n, _ := f.ReadAt(buf, 10)
	buf = buf[:n]
	tm, pics = parseID3v2Body(buf, ver, hdr[5])
	return tm, pics, true
}

func parseID3v2Bytes(data []byte) (tagMap, []pictureCandidate) {
	tm := make(tagMap)
	if len(data) < 10 || string(data[:3]) != "ID3" {
		return tm, nil
	}
	ver := int(data[3])
	if ver != 2 && ver != 3 && ver != 4 {
		return tm, nil
	}
	tagSize := int(int(data[6]&0x7F)<<21 | int(data[7]&0x7F)<<14 | int(data[8]&0x7F)<<7 | int(data[9]&0x7F))
	if tagSize > maxTagBlockBytes {
		tagSize = maxTagBlockBytes
	}
	if 10+tagSize > len(data) {
		tagSize = len(data) - 10
	}
	if tagSize <= 0 {
		return tm, nil
	}
	body := append([]byte(nil), data[10:10+tagSize]...)
	t, p := parseID3v2Body(body, ver, data[5])
	return t, p
}

func parseID3v2Body(buf []byte, ver int, flags byte) (tagMap, []pictureCandidate) {
	tm := make(tagMap)
	var pics []pictureCandidate
	globalUnsync := flags&0x80 != 0
	if globalUnsync {
		buf = deunsyncID3(buf)
	}

	pos := 0
	if flags&0x40 != 0 {
		if ver == 3 && len(buf) >= 4 {
			extSz := int(binary.BigEndian.Uint32(buf[0:4]))
			skipA := 4 + extSz
			skipB := extSz
			switch {
			case skipA >= 6 && skipA <= len(buf) && looksLikeFrameID(buf[skipA:minInt(skipA+4, len(buf))]):
				pos = skipA
			case skipB >= 6 && skipB <= len(buf) && looksLikeFrameID(buf[skipB:minInt(skipB+4, len(buf))]):
				pos = skipB
			default:
				pos = skipA
			}
		} else if ver == 4 && len(buf) >= 4 {
			extSz := int(int(buf[0]&0x7F)<<21 | int(buf[1]&0x7F)<<14 | int(buf[2]&0x7F)<<7 | int(buf[3]&0x7F))
			if extSz >= 6 && extSz <= len(buf) {
				pos = extSz
			}
		}
	}

	for frames := 0; frames < 10000; frames++ {
		if pos >= len(buf) {
			break
		}
		var id string
		size := 0
		var f2 byte
		hdrLen := 10
		if ver == 2 {
			if pos+6 > len(buf) {
				break
			}
			id = string(buf[pos : pos+3])
			size = int(buf[pos+3])<<16 | int(buf[pos+4])<<8 | int(buf[pos+5])
			hdrLen = 6
			if id == "\x00\x00\x00" || size == 0 {
				break
			}
			if canonical, ok := id3v22FrameNames[id]; ok {
				id = canonical
			} else {
				id = ""
			}
		} else {
			if pos+10 > len(buf) {
				break
			}
			id = strings.ToLower(string(buf[pos : pos+4]))
			if id == "\x00\x00\x00\x00" {
				break
			}
			if ver == 3 {
				size = int(uint32(buf[pos+4])<<24 | uint32(buf[pos+5])<<16 | uint32(buf[pos+6])<<8 | uint32(buf[pos+7]))
			} else {
				size = int(buf[pos+4]&0x7F)<<21 | int(buf[pos+5]&0x7F)<<14 | int(buf[pos+6]&0x7F)<<7 | int(buf[pos+7]&0x7F)
			}
			f2 = buf[pos+9]
			if size == 0 {
				break
			}
			if !looksLikeFrameID([]byte(id)) {
				break
			}
		}
		pos += hdrLen
		if size <= 0 {
			break
		}
		end := pos + size
		lastPartial := false
		if end > len(buf) || end < pos {
			end = len(buf)
			lastPartial = true
		}
		payload := buf[pos:end]
		pos = end

		if id == "" {
			if lastPartial {
				break
			}
			continue
		}

		if ver == 3 {
			if f2&0xC0 != 0 {
				continue
			}
			if f2&0x20 != 0 && len(payload) > 0 {
				payload = payload[1:]
			}
		} else if ver == 4 {
			if f2&0x0C != 0 { // compressed or encrypted
				continue
			}
			if f2&0x40 != 0 && len(payload) > 0 {
				payload = payload[1:]
			}
			if f2&0x01 != 0 && len(payload) >= 4 {
				payload = payload[4:]
			}
			if f2&0x02 != 0 && !globalUnsync {
				cp := append([]byte(nil), payload...)
				payload = deunsyncID3(cp)
			}
		}

		switch {
		case id == "apic" && len(payload) > 1:
			if pt, img, ok := parseID3Picture(payload, ver); ok {
				ext := sniffImageExt(img, "")
				pics = append(pics, pictureCandidate{picType: pt, data: img, ext: ext})
			}
		case id == "uslt" && len(payload) > 4:
			enc := payload[0]
			_, val, ok := decodeID3DescAndValue(payload[4:], enc)
			if ok && val != "" {
				tm["lyrics"] = append(tm["lyrics"], cleanMultilineTagValue(val))
			}
		case id == "txxx" && len(payload) > 1:
			enc := payload[0]
			desc, val, ok := decodeID3DescAndValue(payload[1:], enc)
			if ok && desc != "" && val != "" {
				key := normalizeTXXXKey(desc)
				vals := cleanSplitTagValues(val, 3)
				if key != "" && len(vals) > 0 {
					tm[key] = append(tm[key], vals...)
				}
			}
		default:
			if key := id3CanonicalKeys[id]; key != "" {
				if vals, err := decodeID3Strings(payload); err == nil && len(vals) > 0 {
					tm[key] = append(tm[key], vals...)
				}
			}
		}
		if lastPartial {
			break
		}
	}
	return tm, pics
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func normalizeTXXXKey(desc string) string {
	s := strings.ToLower(cleanTagValue(desc))
	s = strings.ReplaceAll(s, ":", "_")
	s = strings.Join(strings.Fields(s), "_")
	return s
}

func parseID3Picture(payload []byte, ver int) (int, []byte, bool) {
	if len(payload) < 5 {
		return 0, nil, false
	}
	enc := payload[0]
	pos := 1
	if ver == 2 {
		pos += 3
	} else {
		idx := bytes.IndexByte(payload[pos:], 0)
		if idx < 0 {
			return 0, nil, false
		}
		pos += idx + 1
	}
	if pos >= len(payload) {
		return 0, nil, false
	}
	picType := int(payload[pos])
	pos++
	skip, ok := id3SkipDesc(payload[pos:], enc)
	if !ok {
		return 0, nil, false
	}
	pos += skip
	if pos >= len(payload) {
		return 0, nil, false
	}
	img := payload[pos:]
	if len(img) == 0 || len(img) > maxCoverBytes {
		return 0, nil, false
	}
	return picType, img, true
}

func parseID3v1Tags(f *os.File, fileSize int64) tagMap {
	tm := make(tagMap)
	if fileSize < 128 {
		return tm
	}
	buf := make([]byte, 128)
	if _, err := f.ReadAt(buf, fileSize-128); err != nil || string(buf[:3]) != "TAG" {
		return tm
	}
	latinField := func(b []byte) string {
		s := strings.TrimRight(string(b), "\x00 ")
		l1 := decodeLatin1([]byte(s))
		return cleanTagValue(maybeRepairWindows1251(l1))
	}
	if v := latinField(buf[3:33]); v != "" {
		tm.add("title", v)
	}
	if v := latinField(buf[33:63]); v != "" {
		tm.add("artist", v)
	}
	if v := latinField(buf[63:93]); v != "" {
		tm.add("album", v)
	}
	if y := parseYearSafe(latinField(buf[93:97])); y > 0 {
		tm.add("year", strconv.Itoa(y))
	}
	if buf[125] == 0 && buf[126] > 0 {
		tm.add("track", strconv.Itoa(int(buf[126])))
	}
	if int(buf[127]) < len(id3Genres) {
		tm.add("genre", id3Genres[buf[127]])
	}
	return tm
}

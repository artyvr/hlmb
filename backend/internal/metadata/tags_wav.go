package metadata

import (
	"encoding/binary"
	"io"
	"os"
	"unicode/utf8"
)

func decodeRIFFText(b []byte) string {
	for len(b) > 0 && (b[len(b)-1] == 0 || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	if len(b) == 0 {
		return ""
	}
	var s string
	if utf8.Valid(b) {
		s = string(b)
	} else {
		s = decodeLatin1(b)
	}
	return cleanTagValue(maybeRepairWindows1251(s))
}

func parseWAVTags(f *os.File) (tagMap, []pictureCandidate) {
	tm := make(tagMap)
	var pics []pictureCandidate
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return tm, pics
	}
	hdr := make([]byte, 12)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return tm, pics
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return tm, pics
	}
	chHdr := make([]byte, 8)
	for chunks := 0; chunks < 512; chunks++ {
		if _, err := io.ReadFull(f, chHdr); err != nil {
			return tm, pics
		}
		cid := string(chHdr[0:4])
		csize := uint64(binary.LittleEndian.Uint32(chHdr[4:8]))
		consume := csize
		switch {
		case cid == "LIST":
			if csize < 4 || csize > maxTagBlockBytes {
				break
			}
			buf := make([]byte, csize)
			n, err := io.ReadFull(f, buf)
			if n < 4 {
				return tm, pics
			}
			consume = 0 // already read csize bytes
			if err == nil && string(buf[:4]) == "INFO" {
				pos := uint64(4)
				end := csize
				for pos+8 <= uint64(end) {
					subID := string(buf[pos : pos+4])
					subLen := uint64(binary.LittleEndian.Uint32(buf[pos+4 : pos+8]))
					pos += 8
					if subLen > uint64(end)-pos {
						subLen = uint64(end) - pos
					}
					val := decodeRIFFText(buf[pos : pos+subLen])
					switch subID {
					case "INAM":
						tm.add("title", val)
					case "IART":
						if val != "" {
							tm["artist"] = append(tm["artist"], val) // preserve repeated IART values
						}
					case "IPRD":
						tm.add("album", val)
					case "IGNR":
						tm.add("genre", val)
					case "ICRD":
						tm.add("date", val)
					case "ITRK", "IPRT":
						tm.add("track", val)
					case "ISRC":
						tm.add("isrc", val)
					case "ICMT":
						tm.add("comment", val)
					}
					adv := subLen
					if adv&1 != 0 {
						adv++
					}
					if adv > uint64(end)-pos {
						pos = uint64(end)
					} else {
						pos += adv
					}
				}
			}
			if n < int(csize) {
				return tm, pics
			}
		case cid == "id3 " || cid == "ID3":
			if csize == 0 || csize > maxTagBlockBytes {
				break
			}
			buf := make([]byte, csize)
			n, _ := io.ReadFull(f, buf)
			consume = 0
			if n >= 10 {
				itm, ipics := parseID3v2Bytes(buf[:n])
				// Prefer ID3 chunk values for core fields when present:
				merged := make(tagMap)
				mergeTagMaps(merged, itm)
				for k, vals := range tm {
					merged[k] = append(merged[k], vals...)
				}
				tm = merged
				pics = append(pics, ipics...)
			}
		}
		if consume > 0 {
			skip := int64(consume) + int64(consume&1)
			if _, err := f.Seek(skip, io.SeekCurrent); err != nil {
				return tm, pics
			}
		} else if csize&1 != 0 {
			if _, err := f.Seek(1, io.SeekCurrent); err != nil {
				return tm, pics
			}
		}
	}
	return tm, pics
}

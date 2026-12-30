package metadata

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"io"
	"os"
	"strings"
)

func parseVorbisCommentsBody(b []byte) (tagMap, []pictureCandidate) {
	tm := make(tagMap)
	var pics []pictureCandidate
	if len(b) < 8 {
		return tm, pics
	}
	vendorLen := uint64(binary.LittleEndian.Uint32(b[0:4]))
	pos := uint64(4) + vendorLen
	if pos+4 > uint64(len(b)) {
		return tm, pics
	}
	count := uint64(binary.LittleEndian.Uint32(b[pos : pos+4]))
	pos += 4
	// Sanity bound on count relative to minimum 4-byte length prefix per comment.
	maxPossible := uint64(len(b))/4 + 1
	if count > maxPossible {
		count = maxPossible
	}
	for i := uint64(0); i < count; i++ {
		if pos+4 > uint64(len(b)) {
			break
		}
		l := uint64(binary.LittleEndian.Uint32(b[pos : pos+4]))
		pos += 4
		if l > uint64(len(b))-pos {
			break
		}
		raw := string(b[pos : pos+l])
		pos += l
		eq := strings.IndexByte(raw, '=')
		if eq <= 0 {
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(raw[:eq]))
		val := raw[eq+1:]
		if key == "METADATA_BLOCK_PICTURE" {
			// Base64-encoded FLAC PICTURE block (cap input size before decoding).
			if len(val) <= (maxCoverBytes+65536)*2 {
				dec := make([]byte, base64.StdEncoding.DecodedLen(len(val)))
				n, err := base64.StdEncoding.Decode(dec, []byte(val))
				if err == nil {
					if pt, mime, img, ok := parseFlacPictureBlock(dec[:n]); ok {
						pics = append(pics, pictureCandidate{picType: pt, data: img, ext: sniffImageExt(img, mime)})
					}
				}
			}
			continue
		}
		tm.add(key, val)
	}
	return tm, pics
}

func mergeTagMaps(dst tagMap, src tagMap) {
	for k, vals := range src {
		dst[k] = append(dst[k], vals...)
	}
}

func parseFLACTags(f *os.File) (tagMap, []pictureCandidate) {
	tm := make(tagMap)
	var pics []pictureCandidate
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(f, hdr); err != nil || string(hdr) != "fLaC" {
		return tm, pics
	}
	bh := make([]byte, 4)
	for blocks := 0; blocks < 256; blocks++ {
		if _, err := io.ReadFull(f, bh); err != nil {
			break
		}
		last := bh[0]&0x80 != 0
		bt := bh[0] & 0x7F
		length := int(bh[1])<<16 | int(bh[2])<<8 | int(bh[3])
		switch bt {
		case 4: // VORBIS_COMMENT
			readLen := length
			if readLen > maxTagBlockBytes {
				readLen = maxTagBlockBytes
			}
			buf := make([]byte, readLen)
			n, err := io.ReadFull(f, buf)
			if err != nil {
				// Salvage complete comments in a partial block if file is truncated.
				ctm, cpics := parseVorbisCommentsBody(buf[:n])
				mergeTagMaps(tm, ctm)
				pics = append(pics, cpics...)
				return tm, pics
			}
			ctm, cpics := parseVorbisCommentsBody(buf)
			mergeTagMaps(tm, ctm)
			pics = append(pics, cpics...)
			if length > readLen {
				if _, err := f.Seek(int64(length-readLen), io.SeekCurrent); err != nil {
					return tm, pics
				}
			}
		case 6: // PICTURE
			if length > maxCoverBytes+65536 {
				if _, err := f.Seek(int64(length), io.SeekCurrent); err != nil {
					return tm, pics
				}
			} else if length > 0 {
				buf := make([]byte, length)
				if _, err := io.ReadFull(f, buf); err != nil {
					return tm, pics
				}
				if pt, mime, img, ok := parseFlacPictureBlock(buf); ok {
					pics = append(pics, pictureCandidate{picType: pt, data: img, ext: sniffImageExt(img, mime)})
				}
			}
		default:
			if _, err := f.Seek(int64(length), io.SeekCurrent); err != nil {
				return tm, pics
			}
		}
		if last {
			break
		}
	}
	return tm, pics
}

func parseOggTags(f *os.File) (tagMap, []pictureCandidate) {
	tm := make(tagMap)
	var pics []pictureCandidate
	var curPacket []byte
	var totalRead int
	for totalRead < maxOggScanBytes {
		hdr := make([]byte, 27)
		if _, err := io.ReadFull(f, hdr); err != nil {
			return tm, pics
		}
		totalRead += 27
		if string(hdr[:4]) != "OggS" {
			// Lost framing sync: scan forward up to 64 KiB for next "OggS" capture pattern.
			chunk := make([]byte, 4096)
			n, err := f.Read(chunk)
			totalRead += n
			idx := bytes.Index(chunk[:n], []byte("OggS"))
			if err != nil || idx < 0 {
				return tm, pics
			}
			// Seek back to just before OggS minus unread remainder
			unread := n - idx
			if _, serr := f.Seek(-int64(unread), io.SeekCurrent); serr != nil {
				return tm, pics
			}
			continue
		}
		segCount := int(hdr[26])
		lacing := make([]byte, segCount)
		if segCount > 0 {
			if _, err := io.ReadFull(f, lacing); err != nil {
				return tm, pics
			}
		}
		totalRead += segCount
		dataLen := 0
		for _, l := range lacing {
			dataLen += int(l)
		}
		data := make([]byte, dataLen)
		if dataLen > 0 {
			if _, err := io.ReadFull(f, data); err != nil {
				return tm, pics
			}
		}
		totalRead += dataLen
		pos := 0
		for _, l := range lacing {
			l := int(l)
			if pos+l <= len(data) {
				curPacket = append(curPacket, data[pos:pos+l]...)
			}
			pos += l
			if l < 255 {
				// Complete packet assembled.
				if bytes.HasPrefix(curPacket, []byte("\x03vorbis")) {
					ctm, cp := parseVorbisCommentsBody(curPacket[7:])
					mergeTagMaps(tm, ctm)
					pics = append(pics, cp...)
					return tm, pics // header found; no need to read audio stream
				}
				if bytes.HasPrefix(curPacket, []byte("OpusTags")) {
					ctm, cp := parseVorbisCommentsBody(curPacket[8:])
					mergeTagMaps(tm, ctm)
					pics = append(pics, cp...)
					return tm, pics
				}
				curPacket = curPacket[:0]
			}
		}
	}
	return tm, pics
}

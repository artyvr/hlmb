package metadata

import (
	"encoding/binary"
	"io"
	"os"
)

type mp3FrameInfo struct {
	version      int // 1 = MPEG-1, 2 = MPEG-2, 25 = MPEG-2.5
	sampleRate   int
	channels     int
	bitrateKbps  int
	frameLen     int
	samplesFrame int
}

var mp3BitrateMPEG1 = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
var mp3BitrateMPEG2 = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
var mp3SampleRates = [3]int{44100, 48000, 32000}

func parseMP3FrameHeader(b []byte) (mp3FrameInfo, bool) {
	if len(b) < 4 {
		return mp3FrameInfo{}, false
	}
	if b[0] != 0xFF || (b[1]&0xE0) != 0xE0 {
		return mp3FrameInfo{}, false
	}
	vBits := (b[1] >> 3) & 3
	layer := (b[1] >> 1) & 3
	if layer != 1 { // Layer III only (other layers -> ffprobe fallback)
		return mp3FrameInfo{}, false
	}
	ver := 0
	switch vBits {
	case 3:
		ver = 1
	case 2:
		ver = 2
	case 0:
		ver = 25
	default:
		return mp3FrameInfo{}, false
	}
	brIdx := int(b[2] >> 4)
	srIdx := int((b[2] >> 2) & 3)
	if brIdx == 0 || brIdx == 15 || srIdx == 3 {
		return mp3FrameInfo{}, false
	}
	kbps := mp3BitrateMPEG2[brIdx]
	srDiv := 2
	samplesFrame := 576
	if ver == 1 {
		kbps = mp3BitrateMPEG1[brIdx]
		srDiv = 1
		samplesFrame = 1152
	} else if ver == 25 {
		srDiv = 4
	}
	sr := mp3SampleRates[srIdx] / srDiv
	padding := int((b[2] >> 1) & 1)
	// Frame length formula per ISO/IEC 11172-3 / 13818-3:
	// floor(samplesPerFrame/8 * bitrate / sampleRate) + padding (samplesPerFrame/8 = 144 or 72).
	frameLen := ((samplesFrame / 8) * kbps * 1000 / sr) + padding
	if frameLen <= 0 {
		return mp3FrameInfo{}, false
	}
	ch := 2
	if (b[3]>>6)&3 == 3 {
		ch = 1
	}
	return mp3FrameInfo{version: ver, sampleRate: sr, channels: ch, bitrateKbps: kbps, frameLen: frameLen, samplesFrame: samplesFrame}, true
}

// probeMP3Stream parses the first MP3 audio frame + optional Xing/Info VBR tag in-process.
// Uses conservative sync validation (second consecutive frame must also match); falls back to ffprobe
// on free-format, Layer I/II, non-consecutive sync or unknown total samples.
func probeMP3Stream(f *os.File, size int64, info *Info) bool {
	// Determine start of audio data after ID3v2 tag (if present).
	audioStart := int64(0)
	hdr10 := make([]byte, 10)
	if n, _ := f.ReadAt(hdr10, 0); n == 10 && string(hdr10[:3]) == "ID3" {
		sz := int64(int(hdr10[6]&0x7F)<<21 | int(hdr10[7]&0x7F)<<14 | int(hdr10[8]&0x7F)<<7 | int(hdr10[9]&0x7F))
		audioStart = 10 + sz
		if hdr10[5]&0x10 != 0 {
			audioStart += 10 // footer flag
		}
	}
	audioEnd := size
	// Exclude trailing ID3v1 tag if present (128 bytes "TAG").
	if tail, err := readAtN(f, size-128, 128); err == nil && len(tail) == 128 && string(tail[:3]) == "TAG" {
		audioEnd = size - 128
	}
	if audioEnd-audioStart <= 0 {
		return false
	}

	// Read up to 64 KiB window from audioStart to locate first valid frame sync.
	winLen := audioEnd - audioStart
	if winLen > 65536 {
		winLen = 65536
	}
	win, err := readAtN(f, audioStart, int(winLen))
	if err != nil && len(win) == 0 {
		return false
	}
	var fi mp3FrameInfo
	frameStartRel := -1
	for i := 0; i+4 <= len(win); i++ {
		if win[i] != 0xFF || (win[i+1]&0xE0) != 0xE0 {
			continue
		}
		cand, ok := parseMP3FrameHeader(win[i:])
		if !ok {
			continue
		}
		// Validate next consecutive frame header if within buffer/EOF to reject false sync in junk.
		nextPos := audioStart + int64(i) + int64(cand.frameLen)
		nextOK := false
		if nextPos+4 <= audioEnd {
			if b2, rerr := readAtN(f, nextPos, 4); rerr == nil || len(b2) == 4 {
				nf, nok := parseMP3FrameHeader(b2)
				nextOK = nok && nf.sampleRate == cand.sampleRate && nf.version == cand.version
			}
		}
		if nextOK {
			fi = cand
			frameStartRel = i
			break
		}
	}
	if frameStartRel < 0 {
		return false
	}

	frameStartAbs := audioStart + int64(frameStartRel)
	// Xing/Info header offset depends on MPEG version and channel mode.
	xOff := 36
	if fi.version != 1 {
		if fi.channels == 1 {
			xOff = 13
		} else {
			xOff = 21
		}
	} else if fi.channels == 1 {
		xOff = 21
	}

	if xb, err := readAtN(f, frameStartAbs+int64(xOff), 24); err == nil || len(xb) >= 8 {
		if len(xb) >= 8 && (string(xb[:4]) == "Xing" || string(xb[:4]) == "Info") {
			flags := binary.BigEndian.Uint32(xb[4:8])
			var frames, bytesCnt uint32
			pos := 8
			if flags&0x01 != 0 && len(xb) >= pos+4 {
				frames = binary.BigEndian.Uint32(xb[pos : pos+4])
				pos += 4
			}
			if flags&0x02 != 0 && len(xb) >= pos+4 {
				bytesCnt = binary.BigEndian.Uint32(xb[pos : pos+4])
			}
			if frames > 0 {
				durationMS := int(int64(frames) * int64(fi.samplesFrame) * 1000 / int64(fi.sampleRate))
				if durationMS <= 0 {
					return false
				}
				audioBytes := int64(bytesCnt)
				if audioBytes == 0 {
					audioBytes = audioEnd - frameStartAbs
				}
				info.Format = "mp3"
				info.Codec = "mp3"
				info.SampleRateHz = fi.sampleRate
				info.Channels = fi.channels
				info.DurationMS = durationMS
				info.BitrateKbps = int(audioBytes * 8 / int64(durationMS))
				if info.BitrateKbps <= 0 {
					info.BitrateKbps = fi.bitrateKbps
				}
				return true
			}
		}
	}

	// CBR / no Xing header: estimate duration from audio bytes and header bitrate.
	audioBytes := audioEnd - frameStartAbs
	if audioBytes <= 0 || fi.bitrateKbps <= 0 {
		return false
	}
	durationMS := audioBytes * 8 / int64(fi.bitrateKbps)
	if durationMS <= 0 {
		return false
	}
	info.Format = "mp3"
	info.Codec = "mp3"
	info.SampleRateHz = fi.sampleRate
	info.Channels = fi.channels
	info.DurationMS = int(durationMS)
	info.BitrateKbps = fi.bitrateKbps
	return true
}

func readAtN(f *os.File, offset int64, n int) ([]byte, error) {
	if offset < 0 || n <= 0 {
		return nil, io.EOF
	}
	b := make([]byte, n)
	m, err := f.ReadAt(b, offset)
	return b[:m], err
}

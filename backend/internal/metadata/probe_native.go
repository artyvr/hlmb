package metadata

import (
	"context"
	"encoding/binary"
	"io"
	"os"
	"time"
)

// probeStreamProps fills stream properties from deterministic container headers for WAV and FLAC
// (avoiding ~50ms process-loader CPU cost of spawning ffprobe per file), and falls back to ffprobe
// for compressed formats (MP3, MP4/AAC, Ogg/Opus, WMA) or non-standard/truncated headers.
func probeStreamProps(ctx context.Context, f *os.File, path string, size int64, info *Info, timeout time.Duration) error {
	switch info.Format {
	case "wav":
		if probeWAVStream(f, info) {
			return nil
		}
	case "flac":
		if probeFLACStream(f, size, info) {
			return nil
		}
	case "mp3":
		if probeMP3Stream(f, size, info) {
			return nil
		}
	}
	return probe(ctx, path, info, timeout)
}

func probeWAVStream(f *os.File, info *Info) bool {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false
	}
	hdr := make([]byte, 12)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return false
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return false
	}
	var (
		foundFmt   bool
		audioFmt   uint16
		channels   uint16
		sampleRate uint32
		byteRate   uint32
		bitsPer    uint16
	)
	chHdr := make([]byte, 8)
	for chunks := 0; chunks < 128; chunks++ {
		if _, err := io.ReadFull(f, chHdr); err != nil {
			return false
		}
		cid := string(chHdr[0:4])
		csize := uint64(binary.LittleEndian.Uint32(chHdr[4:8]))
		if cid == "fmt " {
			if csize < 16 || csize > 65536 {
				return false
			}
			buf := make([]byte, csize)
			if _, err := io.ReadFull(f, buf); err != nil {
				return false
			}
			if csize&1 != 0 {
				if _, err := f.Seek(1, io.SeekCurrent); err != nil {
					return false
				}
			}
			audioFmt = binary.LittleEndian.Uint16(buf[0:2])
			if audioFmt == 0xFFFE { // WAVE_FORMAT_EXTENSIBLE
				if len(buf) < 26 {
					return false
				}
				audioFmt = binary.LittleEndian.Uint16(buf[24:26])
			}
			channels = binary.LittleEndian.Uint16(buf[2:4])
			sampleRate = binary.LittleEndian.Uint32(buf[4:8])
			byteRate = binary.LittleEndian.Uint32(buf[8:12])
			bitsPer = binary.LittleEndian.Uint16(buf[14:16])
			foundFmt = true
			continue
		}
		if cid == "data" {
			if !foundFmt || byteRate == 0 || sampleRate == 0 || channels == 0 {
				// Unusual chunk order without fmt before data: let ffprobe handle.
				return false
			}
			if csize == 0 || csize == 0xFFFFFFFF || csize > (1<<62) {
				return false // streaming/unknown-size WAV -> ffprobe
			}
			durationMS := int(int64(csize) * 1000 / int64(byteRate))
			if durationMS <= 0 {
				return false
			}
			codec := ""
			switch audioFmt {
			case 1: // integer PCM
				switch bitsPer {
				case 8:
					codec = "pcm_u8"
				case 16:
					codec = "pcm_s16le"
				case 24:
					codec = "pcm_s24le"
				case 32:
					codec = "pcm_s32le"
				default:
					return false
				}
			case 3: // IEEE float
				switch bitsPer {
				case 32:
					codec = "pcm_f32le"
				case 64:
					codec = "pcm_f64le"
				default:
					return false
				}
			default:
				return false // ADPCM/ALAW/etc. -> ffprobe
			}
			info.Format = "wav"
			info.Codec = codec
			info.SampleRateHz = int(sampleRate)
			info.Channels = int(channels)
			info.BitDepth = int(bitsPer)
			info.DurationMS = durationMS
			info.BitrateKbps = int(int64(byteRate) * 8 / 1000)
			return true
		}
		// Skip other chunks (LIST, JUNK, bext, cue, fact, etc.) without reading into RAM.
		skip := int64(csize) + int64(csize&1)
		if skip < 0 {
			return false
		}
		if _, err := f.Seek(skip, io.SeekCurrent); err != nil {
			return false
		}
	}
	return false
}

func probeFLACStream(f *os.File, fileSize int64, info *Info) bool {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false
	}
	hdr := make([]byte, 8) // "fLaC" + first metadata block header (type 0 STREAMINFO, len 34)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return false
	}
	if string(hdr[:4]) != "fLaC" {
		return false
	}
	bt := hdr[4] & 0x7F
	blen := int(hdr[5])<<16 | int(hdr[6])<<8 | int(hdr[7])
	if bt != 0 || blen != 34 {
		return false
	}
	b := make([]byte, 34)
	if _, err := io.ReadFull(f, b); err != nil {
		return false
	}
	u := binary.BigEndian.Uint64(b[10:18])
	sr := uint64((u >> 44) & 0xFFFFF)
	ch := uint64((u>>41)&0x07) + 1
	bps := uint64((u>>36)&0x1F) + 1
	totalSamples := u & 0xFFFFFFFFF
	if sr < 8000 || sr > 768000 || ch < 1 || ch > 8 || bps < 8 || bps > 32 || totalSamples == 0 {
		return false
	}
	durationMS := totalSamples * 1000 / sr
	if durationMS == 0 {
		return false
	}
	bitrateKbps := (uint64(fileSize) * 8) / durationMS
	if bitrateKbps > 1_000_000 {
		bitrateKbps = 1_000_000
	}
	info.Format = "flac"
	info.Codec = "flac"
	info.SampleRateHz = int(sr)
	info.Channels = int(ch)
	info.BitDepth = int(bps)
	info.DurationMS = int(durationMS)
	info.BitrateKbps = int(bitrateKbps)
	return true
}

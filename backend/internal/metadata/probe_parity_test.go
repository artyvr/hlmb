package metadata

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"
)

// runFFprobeRef runs ffprobe to get reference stream properties for parity assertions.
func runFFprobeRef(t *testing.T, path string) (durMS int, sr int, ch int, bps int, codec string) {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "a:0",
		"-print_format", "json", "-show_format", "-show_streams", path).Output()
	if err != nil {
		t.Fatalf("ffprobe reference failed for %s: %v", path, err)
	}
	var p struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			CodecName        string `json:"codec_name"`
			SampleRate       string `json:"sample_rate"`
			Channels         int    `json:"channels"`
			BitsPerSample    int    `json:"bits_per_sample"`
			BitsPerRawSample string `json:"bits_per_raw_sample"`
			Duration         string `json:"duration"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &p); err != nil || len(p.Streams) == 0 {
		t.Fatalf("parse ffprobe ref: %v", err)
	}
	st := p.Streams[0]
	var secs float64
	_, _ = fmt.Sscanf(p.Format.Duration, "%f", &secs)
	durMS = int(secs*1000 + 0.5)
	if durMS == 0 {
		_, _ = fmt.Sscanf(st.Duration, "%f", &secs)
		durMS = int(secs*1000 + 0.5)
	}
	_, _ = fmt.Sscanf(st.SampleRate, "%d", &sr)
	ch = st.Channels
	bps = st.BitsPerSample
	if st.BitsPerRawSample != "" {
		_, _ = fmt.Sscanf(st.BitsPerRawSample, "%d", &bps)
	}
	codec = st.CodecName
	return
}

func TestNativeStreamProbeParityWithFFprobe(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	dir := t.TempDir()
	cover := filepath.Join(dir, "cover.jpg")
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi", "-i", "testsrc=size=600x600:duration=0.1", "-frames:v", "1", cover).CombinedOutput(); err != nil {
		t.Fatalf("cover: %v %s", err, out)
	}

	cases := []struct {
		name string
		args []string
	}{
		{"pcm16.wav", []string{"-c:a", "pcm_s16le", "-ar", "44100", "-ac", "2"}},
		{"pcm24.wav", []string{"-c:a", "pcm_s24le", "-ar", "48000", "-ac", "1"}},
		{"pcm32f.wav", []string{"-c:a", "pcm_f32le", "-ar", "96000", "-ac", "2"}},
		{"flac16.flac", []string{"-c:a", "flac", "-ar", "44100", "-ac", "2"}},
		{"flac24.flac", []string{"-c:a", "flac", "-ar", "48000", "-ac", "1"}},
		{"mp3_128.mp3", []string{"-c:a", "libmp3lame", "-b:a", "128k", "-ar", "44100", "-ac", "2"}},
		{"mp3_320.mp3", []string{"-c:a", "libmp3lame", "-b:a", "320k", "-ar", "48000", "-ac", "2"}},
		{"mp3_vbr_q2.mp3", []string{"-c:a", "libmp3lame", "-q:a", "2", "-ar", "44100", "-ac", "2"}},
		{"mp3_mpeg2_22k.mp3", []string{"-c:a", "libmp3lame", "-b:a", "64k", "-ar", "22050", "-ac", "1"}},
		{"mp3_vbr_32khz.mp3", []string{"-c:a", "libmp3lame", "-q:a", "4", "-ar", "32000", "-ac", "2"}},
		// Non-PCM WAV (ADPCM) must fall back to ffprobe cleanly and still match reference:
		{"adpcm.wav", []string{"-c:a", "adpcm_ima_wav", "-ar", "44100", "-ac", "1"}},
	}

	for i, tc := range cases {
		p := filepath.Join(dir, tc.name)
		args := []string{"-y", "-v", "error", "-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:duration=2.37", 330+i*55)}
		// Add cover + tags to half of MP3 cases so ID3 skip and APIC picture parsing are exercised too.
		if tc.name == "mp3_128.mp3" || tc.name == "mp3_vbr_q2.mp3" || tc.name == "mp3_320.mp3" {
			args = append(args, "-i", cover, "-map", "0:a", "-map", "1:v")
			args = append(args, "-c:a", "libmp3lame", "-c:v", "mjpeg", "-disposition:v:1", "attached_pic")
			args = append(args, tc.args[2:]...)
		} else {
			args = append(args, tc.args...)
		}
		args = append(args, p)
		if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
			t.Fatalf("encode %s: %v %s", tc.name, err, out)
		}

		refDur, refSR, refCH, refBPS, refCodec := runFFprobeRef(t, p)
		info, err := Extract(context.Background(), p)
		if err != nil {
			t.Fatalf("Extract(%s): %v", tc.name, err)
		}
		if info.SampleRateHz != refSR || info.Channels != refCH {
			t.Errorf("%s: stream mismatch native (sr=%d ch=%d) vs ffprobe (sr=%d ch=%d)", tc.name, info.SampleRateHz, info.Channels, refSR, refCH)
		}
		// Duration within 2% or 150 ms (encoder padding / bitrate rounding differences on MP3).
		tol := refDur*2/100 + 60
		if tol < 150 {
			tol = 150
		}
		diff := info.DurationMS - refDur
		if diff < 0 {
			diff = -diff
		}
		if diff > tol {
			t.Errorf("%s: duration mismatch native=%dms vs ffprobe=%dms (diff=%dms > tol=%dms)", tc.name, info.DurationMS, refDur, diff, tol)
		}
		if tc.name == "pcm16.wav" && (info.BitDepth != refBPS || info.Codec != refCodec) {
			t.Errorf("pcm16.wav bitdepth/codec native=%d/%s ref=%d/%s", info.BitDepth, info.Codec, refBPS, refCodec)
		}
		if (tc.name == "pcm24.wav" || tc.name == "flac16.flac" || tc.name == "flac24.flac") && info.BitDepth != refBPS {
			t.Errorf("%s bitdepth native=%d ref=%d", tc.name, info.BitDepth, refBPS)
		}
		switch tc.name {
		case "mp3_128.mp3", "mp3_vbr_q2.mp3", "mp3_320.mp3":
			if !info.HasEmbeddedCover || len(info.CoverData) == 0 {
				t.Errorf("%s: expected embedded cover flag true", tc.name)
			}
		default:
			// Sibling cover.jpg may fill CoverData, but HasEmbeddedCover must remain false.
			if info.HasEmbeddedCover {
				t.Errorf("%s: HasEmbeddedCover must be false for sibling cover", tc.name)
			}
		}
	}
}

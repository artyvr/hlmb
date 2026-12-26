package metadata

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		"  The   Beatles ": "the beatles",
		"AC/DC":            "ac/dc",
		"":                 "",
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTitleFromFilename(t *testing.T) {
	cases := map[string]string{
		"01 - Song_Name.mp3": "Song Name",
		"03. Track.flac":     "Track",
		"My_Song.wav":        "My Song",
	}
	for in, want := range cases {
		if got := TitleFromFilename(in); got != want {
			t.Errorf("TitleFromFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExtractWAVWithTagsAndCover(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	track := filepath.Join(dir, "artist", "album", "01 - Song.wav")
	if err := os.MkdirAll(filepath.Dir(track), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=0.25",
		"-ac", "1", "-ar", "8000", "-c:a", "pcm_s16le",
		"-metadata", "title=Real Title",
		"-metadata", "artist=Real Artist",
		"-metadata", "album=Real Album",
		"-metadata", "genre=Jazz",
		"-metadata", "date=2021-05-01",
		track)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate wav: %v %s", err, out)
	}
	// Sibling cover art.
	if err := os.WriteFile(filepath.Join(filepath.Dir(track), "cover.jpg"), []byte("fake-jpeg"), 0o644); err != nil {
		t.Fatal(err)
	}

	info, err := Extract(context.Background(), track)
	if err != nil {
		t.Fatalf("Extract() error = %v", err)
	}
	if info.Title != "Real Title" || info.Artist != "Real Artist" || info.Album != "Real Album" {
		t.Errorf("unexpected tags: %+v", info)
	}
	if info.Genre != "Jazz" || info.Year != 2021 {
		t.Errorf("unexpected genre/year: %+v", info)
	}
	if info.Codec != "pcm_s16le" || info.SampleRateHz != 8000 || info.Channels != 1 || info.BitDepth != 16 {
		t.Errorf("unexpected stream properties: %+v", info)
	}
	if info.DurationMS < 200 || info.DurationMS > 350 {
		t.Errorf("unexpected duration: %d", info.DurationMS)
	}
	if string(info.CoverData) != "fake-jpeg" || info.CoverExt != "jpg" {
		t.Errorf("unexpected cover: %q %q", info.CoverData, info.CoverExt)
	}
}

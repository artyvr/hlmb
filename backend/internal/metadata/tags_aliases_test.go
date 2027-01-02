package metadata

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func makeFreeformMP4Item(name, value string, class uint32) []byte {
	meanB := append([]byte{0, 0, 0, 0}, []byte("com.apple.iTunes")...)
	nameB := append([]byte{0, 0, 0, 0}, []byte(name)...)
	data := mp4DataItem("data", class, []byte(value))
	return mp4BoxBytes("----", append(append(mp4BoxBytes("mean", meanB), mp4BoxBytes("name", nameB)...), data[8:]...))
}

func TestMP4CyrillicRepairAndFreeformAliases(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg missing")
	}
	dir := t.TempDir()
	base := filepath.Join(dir, "orig.m4a")
	runFFBounded(t, "-y", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1",
		"-c:a", "aac", "-f", "mp4", base)

	// cp1251 bytes for "Привет" mislabeled as UTF-8 (class 1) andImplicit Latin-1 (class 0),
	// plus freeform multi-artist / album-artist / subtitle atoms.
	cp1251 := []byte{0xCF, 0xF0, 0xE8, 0xE2, 0xE5, 0xF2}
	extra := mp4DataItem("\xa9nam", 1, cp1251)
	extra = append(extra, makeFreeformMP4Item("ARTISTS", "Исполнитель А; Исполнитель Б", 1)...)
	extra = append(extra, makeFreeformMP4Item("ALBUMARTISTS", "Сборник", 1)...)
	extra = append(extra, makeFreeformMP4Item("SUBTITLE", "Альтернативное название", 1)...)

	patched, err := injectIntoMP4Ilst(mustReadFile(t, base), extra)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "aliases.m4a")
	if err := os.WriteFile(p, patched, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := Extract(context.Background(), p)
	if err != nil {
		t.Fatalf("Extract MP4: %v", err)
	}
	if info.Title != "Привет" {
		t.Errorf("cp1251 title = %q, want Привет", info.Title)
	}
	wantArtists := []string{"Исполнитель А", "Исполнитель Б"}
	if !reflect.DeepEqual(info.Artists, wantArtists) {
		t.Errorf("ARTISTS = %#v, want %#v", info.Artists, wantArtists)
	}
	if info.AlbumArtist != "Сборник" {
		t.Errorf("ALBUMARTISTS = %q, want Сборник", info.AlbumArtist)
	}
	if info.AltTitle != "Альтернативное название" {
		t.Errorf("SUBTITLE = %q, want Альтернативное название", info.AltTitle)
	}
}

func TestMP4Class0CyrillicRepair(t *testing.T) {
	cp1251 := []byte{0xCF, 0xF0, 0xE8, 0xE2, 0xE5, 0xF2}
	payload := append([]byte{0, 0, 0, 0, 0, 0, 0, 0}, cp1251...) // class 0, locale 0
	p := filepath.Join(t.TempDir(), "data.bin")
	if err := os.WriteFile(p, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got := decodeMP4DataBox(f, mp4Box{dataStart: 0, end: int64(len(payload))}, "\xa9nam")
	if len(got) != 1 || got[0] != "Привет" {
		t.Fatalf("class 0 decode = %#v, want [Привет]", got)
	}
	// Genuine Latin-1 must not be mangled.
	if s := maybeRepairWindows1251("Müller"); s != "Müller" {
		t.Fatalf("Latin-1 mangled into %q", s)
	}
}

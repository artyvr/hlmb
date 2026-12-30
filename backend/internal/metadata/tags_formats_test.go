package metadata

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func runFFBounded(t *testing.T, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg %v failed: %v (%s)", args, err, out)
	}
	return out
}

func stripLeadingID3(b []byte) []byte {
	if len(b) >= 10 && string(b[:3]) == "ID3" {
		sz := int(b[6]&0x7F)<<21 | int(b[7]&0x7F)<<14 | int(b[8]&0x7F)<<7 | int(b[9]&0x7F)
		end := 10 + sz
		if b[5]&0x10 != 0 {
			end += 10
		}
		if end <= len(b) {
			return b[end:]
		}
	}
	return b
}

func syncsafe4(n int) []byte {
	return []byte{byte((n >> 21) & 0x7F), byte((n >> 14) & 0x7F), byte((n >> 7) & 0x7F), byte(n & 0x7F)}
}

func id3Frame24(id string, payload []byte) []byte {
	out := []byte(id)
	out = append(out, syncsafe4(len(payload))...)
	out = append(out, 0, 0)
	out = append(out, payload...)
	return out
}

func buildID3v24(frames ...[]byte) []byte {
	var body []byte
	for _, f := range frames {
		body = append(body, f...)
	}
	hdr := []byte{'I', 'D', '3', 4, 0, 0}
	hdr = append(hdr, syncsafe4(len(body))...)
	return append(hdr, body...)
}

func makeMP3WithCustomID3(t *testing.T, id3Tag []byte) string {
	t.Helper()
	dir := t.TempDir()
	raw := filepath.Join(dir, "raw.mp3")
	runFFBounded(t, "-y", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-c:a", "libmp3lame", "-b:a", "128k", raw)
	audio := stripLeadingID3(mustReadFile(t, raw))
	out := append(append([]byte(nil), id3Tag...), audio...)
	p := filepath.Join(dir, "custom.mp3")
	if err := os.WriteFile(p, out, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func mustReadFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestID3v24MultiArtistDatesAltTitleAndReplayGain(t *testing.T) {
	tpe1 := append([]byte{3}, []byte("Artist A\x00Artist B")...)
	tit3 := append([]byte{3}, []byte("Альтернативное название")...)
	tsot := append([]byte{3}, []byte("Sort Title")...)
	txReplay := append([]byte{3}, []byte("replaygain_track_gain\x00-6.50 dB")...)

	tag := buildID3v24(
		id3Frame24("TIT2", append([]byte{3}, []byte("Song Title")...)),
		id3Frame24("TPE1", tpe1),
		id3Frame24("TDRC", append([]byte{3}, []byte("2021-05-01T12:34:56")...)),
		id3Frame24("TRCK", append([]byte{3}, []byte("03/12")...)),
		id3Frame24("TPOS", append([]byte{3}, []byte("1/2")...)),
		id3Frame24("TIT3", tit3),
		id3Frame24("TSOT", tsot),
		id3Frame24("TXXX", txReplay),
	)
	tm, _ := parseID3v2Bytes(tag)
	artists := splitArtistValues(tm.all("artist"))
	if !reflect.DeepEqual(artists, []string{"Artist A", "Artist B"}) {
		t.Fatalf("Artists = %#v, want [Artist A Artist B]", artists)
	}
	if y := parseYearSafe(tm.first("date", "year")); y != 2021 {
		t.Fatalf("Year from TDRC with timestamp = %d, want 2021", y)
	}
	if tn, _ := parseNumberTotal(tm.first("track")); tn != 3 {
		t.Fatalf("TrackNumber = %d, want 3", tn)
	}
	if dn, _ := parseNumberTotal(tm.first("disc")); dn != 1 {
		t.Fatalf("DiscNumber = %d, want 1", dn)
	}
	if tm.first("subtitle") != "Альтернативное название" || tm.first("title_sort") != "Sort Title" {
		t.Fatalf("alt/sort titles missing: subtitle=%q sort=%q", tm.first("subtitle"), tm.first("title_sort"))
	}
	g := parseGain(tm.first("replaygain_track_gain"))
	if g == nil || *g < -6.51 || *g > -6.49 {
		t.Fatalf("ReplayGain track gain = %v", g)
	}

	// Full end-to-end Extract on real MP3 with embedded picture choosing front cover type 3:
	imgA := mustReadFile(t, filepath.Join(makeCoverFile(t, "red"), "c.jpg"))
	imgB := mustReadFile(t, filepath.Join(makeCoverFile(t, "blue"), "c.jpg"))
	picOther := append([]byte{0}, []byte("image/jpeg")...)
	picOther = append(picOther, 0) // NUL
	picOther = append(picOther, 4) // picture type 4 (back cover)
	picOther = append(picOther, 0) // empty description NUL
	picOther = append(picOther, imgA...)
	picFront := append([]byte{0}, []byte("image/jpeg")...)
	picFront = append(picFront, 0)
	picFront = append(picFront, 3) // front cover
	picFront = append(picFront, 0)
	picFront = append(picFront, imgB...)
	tagFull := buildID3v24(
		id3Frame24("APIC", picOther),
		id3Frame24("APIC", picFront),
		id3Frame24("TIT2", append([]byte{3}, []byte("Song Title")...)),
		id3Frame24("TPE1", tpe1),
	)
	mp3Path := makeMP3WithCustomID3(t, tagFull)
	info, err := Extract(context.Background(), mp3Path)
	if err != nil {
		t.Fatalf("Extract custom MP3: %v", err)
	}
	if !info.HasEmbeddedCover || !bytes.Equal(info.CoverData, imgB) || info.CoverExt != "jpg" {
		t.Fatalf("expected front cover image chosen, HasEmbeddedCover=%v len=%d want %d", info.HasEmbeddedCover, len(info.CoverData), len(imgB))
	}
	if !reflect.DeepEqual(info.Artists, []string{"Artist A", "Artist B"}) {
		t.Fatalf("info.Artists = %#v", info.Artists)
	}
}

func makeCoverFile(t *testing.T, color string) string {
	t.Helper()
	dir := t.TempDir()
	c := filepath.Join(dir, "c.jpg")
	runFFBounded(t, "-y", "-v", "error", "-f", "lavfi", "-i", "color=c="+color+":size=64x64", "-frames:v", "1", c)
	return dir
}

func TestCyrillicEncodingsAndUnicodeNFC(t *testing.T) {
	// cp1251 bytes for "Привет" and "Ёлка"
	prn := []byte{0xCF, 0xF0, 0xE8, 0xE2, 0xE5, 0xF2}
	elka := []byte{0xA8, 0xEB, 0xEA, 0xE0} // Ё = A8, л = EB, к = EA, а = E0
	t1 := append([]byte{0}, prn...)
	t2 := append([]byte{0}, elka...)
	tm1, _ := parseID3v2Bytes(buildID3v24(id3Frame24("TIT2", t1), id3Frame24("TPE1", t2)))
	if tm1.first("title") != "Привет" || tm1.first("artist") != "Ёлка" {
		t.Fatalf("cp1251 repair failed: title=%q artist=%q", tm1.first("title"), tm1.first("artist"))
	}

	// Genuine Latin-1 names must never be mangled.
	for _, name := range []string{"Beyoncé", "Müller", "Sigur Rós", "Motörhead"} {
		lb := make([]byte, 0, len(name))
		for _, r := range name {
			lb = append(lb, byte(r))
		}
		tm, _ := parseID3v2Bytes(buildID3v24(id3Frame24("TPE1", append([]byte{0}, lb...))))
		if got := tm.first("artist"); got != name {
			t.Fatalf("Latin-1 artist mangled: got %q, want %q", got, name)
		}
	}

	// UTF-16LE with BOM (encoding 1) Russian artist:
	utf16LE := []byte{0xFF, 0xFE}
	for _, r := range "Исполнитель" {
		b := make([]byte, 2)
		binary.LittleEndian.PutUint16(b, uint16(r))
		utf16LE = append(utf16LE, b...)
	}
	tmU, _ := parseID3v2Bytes(buildID3v24(id3Frame24("TPE1", append([]byte{1}, utf16LE...))))
	if got := tmU.first("artist"); got != "Исполнитель" {
		t.Fatalf("UTF-16LE TPE1 = %q", got)
	}

	// NFC equivalence for decomposed Cyrillic Ё ("Е" + combining diaeresis U+0308) and NBSP/whitespace collapsing.
	decomposed := "Е\u0308лка"
	if Normalize("Ёлка") != Normalize(decomposed) {
		t.Fatalf("NFC normalization mismatch: %q vs %q", Normalize("Ёлка"), Normalize(decomposed))
	}
	if Normalize("  Ёлка\u00A0  Rock ") != "ёлка rock" {
		t.Fatalf("Normalize whitespace/nbsp failed: %q", Normalize("  Ёлка\u00A0  Rock "))
	}
}

func buildVorbisBlock(entries [][2]string) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, uint32(4))
	b.WriteString("test")
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(entries)))
	for _, kv := range entries {
		s := kv[0] + "=" + kv[1]
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(s)))
		b.WriteString(s)
	}
	return b.Bytes()
}

func replaceFlacVorbisBlock(orig []byte, commentPayload []byte) ([]byte, error) {
	if len(orig) < 4 || string(orig[:4]) != "fLaC" {
		return nil, fmt.Errorf("not flac")
	}
	out := []byte("fLaC")
	pos := 4
	for {
		if pos+4 > len(orig) {
			return nil, fmt.Errorf("truncated flac block header")
		}
		hdr := orig[pos : pos+4]
		last := hdr[0]&0x80 != 0
		bt := hdr[0] & 0x7F
		ln := int(hdr[1])<<16 | int(hdr[2])<<8 | int(hdr[3])
		pos += 4
		if ln < 0 || pos+ln > len(orig) {
			return nil, fmt.Errorf("truncated flac block")
		}
		if bt != 4 {
			h := append([]byte(nil), hdr...)
			h[0] &^= 0x80
			out = append(out, h...)
			out = append(out, orig[pos:pos+ln]...)
		}
		pos += ln
		if last {
			break
		}
	}
	bl := len(commentPayload)
	out = append(out, 0x80|4, byte(bl>>16), byte(bl>>8), byte(bl))
	out = append(out, commentPayload...)
	return out, nil
}

func TestFLACRepeatedArtistsTrackTotalAndEmbeddedPicture(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg missing")
	}
	dir := t.TempDir()
	flac := filepath.Join(dir, "orig.flac")
	runFFBounded(t, "-y", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "flac", flac)

	jpgBytes := mustReadFile(t, filepath.Join(makeCoverFile(t, "green"), "c.jpg"))
	// Build FLAC PICTURE block manually (type 3 front cover, image/jpeg)
	var picBuf bytes.Buffer
	_ = binary.Write(&picBuf, binary.BigEndian, uint32(3))
	_ = binary.Write(&picBuf, binary.BigEndian, uint32(len("image/jpeg")))
	picBuf.WriteString("image/jpeg")
	_ = binary.Write(&picBuf, binary.BigEndian, uint32(64)) // w
	_ = binary.Write(&picBuf, binary.BigEndian, uint32(64)) // h
	_ = binary.Write(&picBuf, binary.BigEndian, uint32(24)) // depth
	_ = binary.Write(&picBuf, binary.BigEndian, uint32(0))  // colors
	_ = binary.Write(&picBuf, binary.BigEndian, uint32(len(jpgBytes)))
	picBuf.Write(jpgBytes)

	vorbis := buildVorbisBlock([][2]string{
		{"TITLE", "Дуэт"},
		{"ARTIST", "Исполнитель Один"},
		{"ARTIST", "Исполнитель Два"},
		{"ALBUM", "Альбом FLAC"},
		{"TRACKNUMBER", "01/12"},
		{"DISCNUMBER", "2/3"},
		{"DATE", "2019-11-20"},
		{"METADATA_BLOCK_PICTURE", base64.StdEncoding.EncodeToString(picBuf.Bytes())},
	})
	newFlac, err := replaceFlacVorbisBlock(mustReadFile(t, flac), vorbis)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "multi.flac")
	if err := os.WriteFile(p, newFlac, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := Extract(context.Background(), p)
	if err != nil {
		t.Fatalf("Extract FLAC: %v", err)
	}
	wantArtists := []string{"Исполнитель Один", "Исполнитель Два"}
	if !reflect.DeepEqual(info.Artists, wantArtists) {
		t.Fatalf("FLAC repeated ARTIST lost values: got %#v, want %#v", info.Artists, wantArtists)
	}
	if info.TrackNumber != 1 || info.DiscNumber != 2 {
		t.Fatalf("Vorbis n/total parse: track=%d disc=%d (want 1, 2)", info.TrackNumber, info.DiscNumber)
	}
	if info.Year != 2019 {
		t.Fatalf("FLAC year = %d want 2019", info.Year)
	}
	if !info.HasEmbeddedCover || !bytes.Equal(info.CoverData, jpgBytes) || info.CoverExt != "jpg" {
		t.Fatalf("FLAC embedded picture mismatch: has=%v len=%d", info.HasEmbeddedCover, len(info.CoverData))
	}
}

func mp4BoxBytes(typ string, payload []byte) []byte {
	sz := uint32(8 + len(payload))
	b := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(b[0:4], sz)
	copy(b[4:8], typ)
	return append(b, payload...)
}

func mp4DataItem(typ string, class uint32, payload []byte) []byte {
	var dhdr []byte
	v := binary.BigEndian.AppendUint32(nil, class)
	dhdr = append(dhdr, v...)
	dhdr = append(dhdr, 0, 0, 0, 0)
	dataBox := mp4BoxBytes("data", append(dhdr, payload...))
	return mp4BoxBytes(typ, dataBox)
}

func injectIntoMP4Ilst(orig []byte, extraItems []byte) ([]byte, error) {
	// Locate top-level moov, then udta, then meta, then ilst using 32-bit box headers and grow each size.
	findChild := func(buf []byte, start, end int, want string, skipMeta bool) (int, int, bool) {
		for p := start; p+8 <= end; {
			sz := int(binary.BigEndian.Uint32(buf[p : p+4]))
			if sz < 8 || p+sz > end {
				return 0, 0, false
			}
			typ := string(buf[p+4 : p+8])
			if typ == want {
				dataStart := p + 8
				if skipMeta {
					dataStart += 4
				}
				return p, dataStart, true
			}
			p += sz
		}
		return 0, 0, false
	}
	moovPos, moovData, ok := findChild(orig, 0, len(orig), "moov", false)
	if !ok {
		return nil, fmt.Errorf("moov not found")
	}
	moovSz := int(binary.BigEndian.Uint32(orig[moovPos : moovPos+4]))
	udtaPos, udtaData, ok := findChild(orig, moovData, moovPos+moovSz, "udta", false)
	if !ok {
		return nil, fmt.Errorf("udta not found")
	}
	udtaSz := int(binary.BigEndian.Uint32(orig[udtaPos : udtaPos+4]))
	metaPos, metaData, ok := findChild(orig, udtaData, udtaPos+udtaSz, "meta", true)
	if !ok {
		return nil, fmt.Errorf("meta not found")
	}
	metaSz := int(binary.BigEndian.Uint32(orig[metaPos : metaPos+4]))
	ilstPos, _, ok := findChild(orig, metaData, metaPos+metaSz, "ilst", false)
	if !ok {
		return nil, fmt.Errorf("ilst not found")
	}
	ilstSz := int(binary.BigEndian.Uint32(orig[ilstPos : ilstPos+4]))

	delta := len(extraItems)
	out := make([]byte, 0, len(orig)+delta)
	out = append(out, orig[:ilstPos+ilstSz]...)
	out = append(out, extraItems...)
	out = append(out, orig[ilstPos+ilstSz:]...)
	for _, pos := range []int{moovPos, udtaPos, metaPos, ilstPos} {
		sz := binary.BigEndian.Uint32(out[pos : pos+4])
		binary.BigEndian.PutUint32(out[pos:pos+4], sz+uint32(delta))
	}
	return out, nil
}

func TestMP4MultipleArtistAtomsAndFreeformISRC(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg missing")
	}
	dir := t.TempDir()
	m4a := filepath.Join(dir, "orig.m4a")
	runFFBounded(t, "-y", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "aac", "-metadata", "artist=First", "-f", "mp4", m4a)

	extra := mp4DataItem("\xa9ART", 1, []byte("Second"))
	// freeform ---- atom with mean + name + data
	meanB := append([]byte{0, 0, 0, 0}, []byte("com.apple.iTunes")...)
	nameB := append([]byte{0, 0, 0, 0}, []byte("ISRC")...)
	freeform := mp4BoxBytes("----", append(append(mp4BoxBytes("mean", meanB), mp4BoxBytes("name", nameB)...), mp4DataItem("data", 1, []byte("USRC11800123"))[8:]...))
	extra = append(extra, freeform...)

	orig := mustReadFile(t, m4a)
	// strip any ID3 tag? MP4 has no ID3. Inject extra atoms into ilst.
	patched, err := injectIntoMP4Ilst(orig, extra)
	if err != nil {
		t.Fatalf("inject into MP4: %v", err)
	}
	p := filepath.Join(dir, "multi.m4a")
	if err := os.WriteFile(p, patched, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := Extract(context.Background(), p)
	if err != nil {
		t.Fatalf("Extract MP4: %v", err)
	}
	if !reflect.DeepEqual(info.Artists, []string{"First", "Second"}) {
		t.Fatalf("MP4 repeated ©ART: got %#v want [First Second]", info.Artists)
	}
	if info.ISRC != "USRC11800123" {
		t.Fatalf("MP4 freeform ISRC = %q, want USRC11800123", info.ISRC)
	}
	// Verify stream props via native/fallback probe still parse patched MP4 container cleanly.
	if info.DurationMS < 500 {
		t.Fatalf("MP4 duration after patch = %d", info.DurationMS)
	}
}

func TestTagParsersNeverPanicOnCorruptInput(t *testing.T) {
	// Seed buffers with realistic tag structures then randomly truncate/corrupt thousands of times.
	seedID3 := buildID3v24(
		id3Frame24("TIT2", append([]byte{1, 0xFF, 0xFE}, []byte{0x70, 0x04, 0x80, 0x04}...)),
		id3Frame24("TPE1", append([]byte{0}, []byte("A\x00B")...)),
		id3Frame24("APIC", append([]byte{0}, append([]byte("image/jpeg\x00\x03\x00"), bytes.Repeat([]byte{0xFF, 0xD8}, 50)...)...)),
	)
	seedVorbis := buildVorbisBlock([][2]string{{"ARTIST", "A"}, {"ARTIST", "B"}, {"TITLE", "T"}})

	rngState := uint64(123456789)
	nextRand := func(n int) int {
		rngState ^= rngState << 13
		rngState ^= rngState >> 7
		rngState ^= rngState << 17
		if n <= 0 {
			return 0
		}
		return int(rngState % uint64(n))
	}

	mutFile, merr := os.CreateTemp(t.TempDir(), "mut-*.m4a")
	if merr != nil {
		t.Fatal(merr)
	}
	defer mutFile.Close()
	called := 0
	for i := 0; i < 5000; i++ {
		b := append([]byte(nil), seedID3...)
		for m := 0; m < 1+nextRand(6); m++ {
			if len(b) > 0 {
				b[nextRand(len(b))] = byte(nextRand(256))
			}
		}
		if nextRand(3) == 0 && len(b) > 0 {
			b = b[:nextRand(len(b))]
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("ID3 parser panicked on mutation %d: %v", i, r)
				}
			}()
			parseID3v2Bytes(b)
			called++
		}()

		vb := append([]byte(nil), seedVorbis...)
		if nextRand(2) == 0 {
			vb = vb[:nextRand(len(vb)+1)]
		}
		for m := 0; m < 1+nextRand(4); m++ {
			if len(vb) > 0 {
				vb[nextRand(len(vb))] = byte(nextRand(256))
			}
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("Vorbis parser panicked on mutation %d: %v", i, r)
				}
			}()
			parseVorbisCommentsBody(vb)
		}()

		// MP4 random box buffer
		mb := make([]byte, 512)
		for j := range mb {
			mb[j] = byte(nextRand(256))
		}
		copy(mb, []byte{0, 0, 1, 0, 'f', 't', 'y', 'p'})
		copy(mb[64:], []byte{0, 0, 0, 40, 'm', 'o', 'o', 'v', 0, 0, 0, 24, 'u', 'd', 't', 'a'})
		_, _ = mutFile.WriteAt(mb, 0)
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("MP4 parser panicked on mutation %d: %v", i, r)
				}
			}()
			_, _ = parseMP4Tags(mutFile, int64(len(mb)))
		}()
	}
	if called != 5000 {
		t.Fatal("mutation loop incomplete")
	}
}

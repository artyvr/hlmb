package metadata

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"testing"
)

func encodeTestPNG(t *testing.T, w, h int, noisy bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(42))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if noisy {
				img.SetRGBA(x, y, color.RGBA{R: uint8(rng.Intn(256)), G: uint8(rng.Intn(256)), B: uint8(rng.Intn(256)), A: 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{R: 30, G: 60, B: 90, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 30, G: 60, B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestChooseBestPicturePrefersFrontAndResolution(t *testing.T) {
	smallNoisy := encodeTestPNG(t, 160, 160, true)
	largeSolid := encodeTestJPEG(t, 800, 800)
	if len(smallNoisy) <= len(largeSolid) {
		t.Fatalf("test fixture should make noisy small image larger than large solid JPEG: %d vs %d", len(smallNoisy), len(largeSolid))
	}

	got, ext := chooseBestPicture([]pictureCandidate{
		{picType: 3, data: largeSolid, ext: "jpg"},
		{picType: 3, data: smallNoisy, ext: "png"},
	})
	if !bytes.Equal(got, largeSolid) || ext != "jpg" {
		t.Fatalf("expected higher-resolution front cover, got ext=%s len=%d", ext, len(got))
	}

	// Front cover wins over a larger-resolution back cover.
	got, _ = chooseBestPicture([]pictureCandidate{
		{picType: 4, data: largeSolid, ext: "jpg"},
		{picType: 3, data: smallNoisy, ext: "png"},
	})
	if !bytes.Equal(got, smallNoisy) {
		t.Fatal("front cover must win over back cover regardless of resolution")
	}

	// A decodable back cover beats an undecodable front cover.
	garbage := []byte("not-an-image")
	got, _ = chooseBestPicture([]pictureCandidate{
		{picType: 3, data: garbage, ext: "jpg"},
		{picType: 4, data: largeSolid, ext: "jpg"},
	})
	if !bytes.Equal(got, largeSolid) {
		t.Fatal("decodable image must beat undecodable front cover")
	}

	// All undecodable: fall back to byte length.
	biggerGarbage := append([]byte("not-an-image"), bytes.Repeat([]byte("x"), 100)...)
	got, _ = chooseBestPicture([]pictureCandidate{
		{picType: 3, data: garbage, ext: "jpg"},
		{picType: 3, data: biggerGarbage, ext: "jpg"},
	})
	if !bytes.Equal(got, biggerGarbage) {
		t.Fatal("undecodable fallback should prefer larger payload")
	}
}

package content

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestPlaylistAndLyricsValidators(t *testing.T) {
	if got, err := ValidatePlaylistName("  Моя Музыка  "); err != nil || got != "Моя Музыка" {
		t.Fatalf("name = %q err = %v", got, err)
	}
	for _, bad := range []string{"", "   ", "\x00abc", strings.Repeat("a", 201), "bad\xffutf8"} {
		if _, err := ValidatePlaylistName(bad); !errors.Is(err, ErrValidation) {
			t.Errorf("ValidatePlaylistName(%q) err = %v, want ErrValidation", bad, err)
		}
	}
	if _, err := ValidatePlaylistDescription(strings.Repeat("д", 2001)); !errors.Is(err, ErrValidation) {
		t.Errorf("long description error = %v", err)
	}
	if _, err := ValidatePlaylistDescription("ok\x00desc"); !errors.Is(err, ErrValidation) {
		t.Errorf("NUL description error = %v", err)
	}
	if got, err := ValidatePlaylistDescription(strings.Repeat("x", 2000)); err != nil || len(got) != 2000 {
		t.Errorf("2000-rune description should be accepted: %d %v", len(got), err)
	}
	if !ValidateItemType("track") || !ValidateItemType("album") || !ValidateItemType("artist") || ValidateItemType("playlist") || ValidateItemType("") {
		t.Error("ValidateItemType mismatch")
	}
}

func TestM3UAndLRCEdgeCases(t *testing.T) {
	a := uuid.New()
	ids, err := ParseM3U("#EXTM3U\n# comment\n  " + a.String() + "  \nhttp://example.test/api/v1/stream/" + a.String() + "?token=xyz\n")
	if err != nil || len(ids) != 1 || ids[0] != a {
		t.Fatalf("ParseM3U = %v, %v", ids, err)
	}
	lines := ParseLRC("[00:01]one\ninvalid line\n[99:59.9]two\n[01:02.5]three\n")
	if len(lines) != 3 || lines[1].TimeMS != (99*60+59)*1000+900 || lines[2].TimeMS != 62500 {
		t.Fatalf("ParseLRC lines = %+v", lines)
	}
}

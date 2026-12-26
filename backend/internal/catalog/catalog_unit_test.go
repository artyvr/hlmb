package catalog

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNormalizeTrackSortOrder(t *testing.T) {
	cases := []struct {
		sort, order      string
		wantSort, wOrder string
		wantDesc         bool
		wantErr          bool
	}{
		{"", "", "added", "desc", true, false},
		{"added", "", "added", "desc", true, false},
		{"added", "asc", "added", "asc", false, false},
		{"title", "", "title", "asc", false, false},
		{"title", "DESC", "title", "desc", true, false},
		{"year", "", "year", "desc", true, false},
		{"year", "asc", "year", "asc", false, false},
		{"track", "", "track", "asc", false, false},
		{"track", "desc", "track", "desc", true, false},
		{"bogus", "", "", "", false, true},
		{"title", "sideways", "", "", false, true},
		{"title; DROP TABLE tracks", "", "", "", false, true},
	}
	for _, tc := range cases {
		s, o, d, err := normalizeTrackSortOrder(tc.sort, tc.order)
		if tc.wantErr {
			if !errors.Is(err, ErrInvalidFilter) {
				t.Errorf("normalizeTrackSortOrder(%q,%q) err = %v", tc.sort, tc.order, err)
			}
			continue
		}
		if err != nil || s != tc.wantSort || o != tc.wOrder || d != tc.wantDesc {
			t.Errorf("normalizeTrackSortOrder(%q,%q) = %q,%q,%v,%v", tc.sort, tc.order, s, o, d, err)
		}
	}
}

func TestCursorValidationAndRoundTrip(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	id := uuid.New()
	year := 2020
	tr := Track{ID: id, TitleNorm: "track title", AddedAt: now, Year: &year, DiscNum: 2, TrackNum: 7}

	for _, sk := range []string{"added", "title", "year", "track"} {
		for _, dir := range []string{"asc", "desc"} {
			enc := encodeTrackCursor(sk, dir, tr)
			dec, err := decodeTrackCursor(enc, sk, dir)
			if err != nil {
				t.Fatalf("decodeTrackCursor(%s,%s) err = %v", sk, dir, err)
			}
			if dec.ID != id.String() || dec.Title != tr.TitleNorm || dec.Year != year || dec.Disc != 2 || dec.TrackNum != 7 {
				t.Errorf("cursor roundtrip mismatch: %+v", dec)
			}
			// Wrong sort or order rejected.
			if _, err := decodeTrackCursor(enc, sk, otherDir(dir)); !errors.Is(err, ErrInvalidCursor) {
				t.Errorf("cursor accepted for different order %s", dir)
			}
			otherSort := "title"
			if sk == "title" {
				otherSort = "year"
			}
			if _, err := decodeTrackCursor(enc, otherSort, dir); !errors.Is(err, ErrInvalidCursor) {
				t.Error("cursor accepted for different sort")
			}
		}
	}

	// Malformed cursors -> ErrInvalidCursor, never panic or DB error.
	for _, bad := range []string{"!!!not-base64!!!", "e30", "{}", encodeCursorPayloadForTest(`{"s":"added","o":"desc","a":"not-a-date","i":"` + id.String() + `"}`), encodeCursorPayloadForTest(`{"s":"added","o":"desc","a":"2024-01-01T00:00:00Z","i":"not-uuid"}`), strings.Repeat("a", 3000)} {
		if _, err := decodeTrackCursor(bad, "added", "desc"); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("bad cursor %q accepted: %v", bad, err)
		}
	}
	// Time cursor decode rejects invalid timestamps and UUIDs.
	if _, _, err := decodeCursor("garbage"); !errors.Is(err, ErrInvalidCursor) {
		t.Error("decodeCursor accepted garbage")
	}
}

func encodeCursorPayloadForTest(s string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

func otherDir(d string) string {
	if d == "asc" {
		return "desc"
	}
	return "asc"
}

func TestValidateSearchQueryLimits(t *testing.T) {
	if err := ValidateSearchQuery("  Привет Мир  "); err != nil {
		t.Errorf("valid Cyrillic query rejected: %v", err)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("q", 201), strings.Repeat("ё", 201), "abc\x00def", "\xff\xfe"} {
		if err := ValidateSearchQuery(bad); !errors.Is(err, ErrInvalidFilter) {
			t.Errorf("ValidateSearchQuery(%q) err = %v, want ErrInvalidFilter", bad, err)
		}
	}
	if err := ValidateSearchQuery(strings.Repeat("a", 200)); err != nil {
		t.Errorf("200-rune query rejected: %v", err)
	}
}

func TestEscapeLikePatternAndAlnumFlags(t *testing.T) {
	got := escapeLikePattern(`100%_x\y`)
	if !strings.HasPrefix(got, "%") || !strings.HasSuffix(got, "%") || !strings.Contains(got, `\%`) || !strings.Contains(got, `\_`) || !strings.Contains(got, `\\`) {
		t.Errorf("escapeLikePattern escaping incorrect: %q", got)
	}

	cases := []struct {
		q     string
		alnum bool
		trig  bool
	}{
		{"!!!", false, false},
		{"%_", false, false},
		{"ab", true, false},
		{"аб", true, false},
		{"Ночь", true, true},
		{"ab!cd", true, false},
		{"ab!cde", true, true},
		{"a1b", true, true},
	}
	for _, tc := range cases {
		a, tr := queryAlnumFlags(tc.q)
		if a != tc.alnum || tr != tc.trig {
			t.Errorf("queryAlnumFlags(%q) = (%v,%v), want (%v,%v)", tc.q, a, tr, tc.alnum, tc.trig)
		}
	}
}

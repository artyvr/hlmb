package streaming

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTokenSignVerify(t *testing.T) {
	m := NewTokenManager("secret-32-chars-minimum-ok", time.Minute)
	tid, uid, sid := uuid.New(), uuid.New(), uuid.New()
	tok, _ := m.Sign(tid, uid)
	got, err := m.Verify(tok, tid)
	if err != nil || got != uid {
		t.Fatalf("verify = %v, %v; want %v", got, err, uid)
	}
	if _, err := m.Verify(tok, uuid.New()); err == nil {
		t.Fatal("token accepted for different track")
	}
	if _, err := m.Verify(tok+"x", tid); err == nil {
		t.Fatal("tampered token accepted")
	}
	if _, _, err := m.VerifySession(tok+"x", tid); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}

	// Session-bound token roundtrip.
	stok, _ := m.SignSession(tid, uid, sid)
	gotUID, gotSID, err := m.VerifySession(stok, tid)
	if err != nil || gotUID != uid || gotSID != sid {
		t.Fatalf("session token verify = %v, %v, %v", gotUID, gotSID, err)
	}

	// Formatting edge cases must fail cleanly, never panic.
	for _, bad := range []string{"", ".", "a.b.c", "!!!.===", "e30.e30"} {
		if _, _, err := m.VerifySession(bad, tid); err == nil {
			t.Errorf("malformed token %q accepted", bad)
		}
	}

	expired := NewTokenManager("secret-32-chars-minimum-ok", -time.Minute)
	tok, _ = expired.SignSession(tid, uid, sid)
	if _, _, err := expired.VerifySession(tok, tid); err == nil {
		t.Fatal("expired token accepted")
	}
}

func TestParseBitrateHelpers(t *testing.T) {
	if got := ParseBitrate("320k"); got != "320k" {
		t.Fatalf("ParseBitrate(320k) = %s", got)
	}
	if got := ParseBitrate("96"); got != "96k" {
		t.Fatalf("ParseBitrate(96) = %s, want 96k", got)
	}
	if got := ParseBitrate(""); got != "192k" {
		t.Fatalf("ParseBitrate(empty) = %s", got)
	}
	// Strict validator rejects non-standard and out-of-range values with ErrInvalidBitrate.
	for _, bad := range []string{"8k", "64", "64k", "200", "abc", "128x", "+128k", "128kk", "96.5k"} {
		if _, err := ParseBitrateStrict(bad); !errors.Is(err, ErrInvalidBitrate) {
			t.Errorf("ParseBitrateStrict(%q) error = %v, want ErrInvalidBitrate", bad, err)
		}
	}
	for _, okVal := range []string{"96k", "128", "192K", "256k", "320"} {
		b, err := ParseBitrateStrict(okVal)
		if err != nil || b == "" {
			t.Errorf("ParseBitrateStrict(%q) = %q, %v", okVal, b, err)
		}
	}
}

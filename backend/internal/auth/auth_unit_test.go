package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/domain"
)

func TestJWTEdgeCases(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"
	m := NewTokenManager(secret, 15*time.Minute)
	uid, sid := uuid.New(), uuid.New()

	makeSigned := func(claims Claims, method jwt.SigningMethod) string {
		tok := jwt.NewWithClaims(method, claims)
		s, err := tok.SignedString([]byte(secret))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	baseClaims := func() Claims {
		return Claims{
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer:    jwtIssuer,
				Subject:   uid.String(),
				ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			},
			Role: domain.RoleUser,
			SID:  sid.String(),
			Type: "access",
		}
	}

	// Wrong signing method (HS512 signed with same secret must be rejected via WithValidMethods).
	hs512 := makeSigned(baseClaims(), jwt.SigningMethodHS512)
	if _, err := m.ParseAccessToken(hs512); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("HS512 token accepted: %v", err)
	}
	// Wrong issuer.
	c := baseClaims()
	c.Issuer = "other"
	if _, err := m.ParseAccessToken(makeSigned(c, jwt.SigningMethodHS256)); !errors.Is(err, ErrInvalidToken) {
		t.Error("wrong issuer accepted")
	}
	// Non-access type.
	c = baseClaims()
	c.Type = "refresh"
	if _, err := m.ParseAccessToken(makeSigned(c, jwt.SigningMethodHS256)); !errors.Is(err, ErrInvalidToken) {
		t.Error("non-access type accepted")
	}
	// Invalid role.
	c = baseClaims()
	c.Role = "superadmin"
	if _, err := m.ParseAccessToken(makeSigned(c, jwt.SigningMethodHS256)); !errors.Is(err, ErrInvalidToken) {
		t.Error("invalid role accepted")
	}
	// Non-UUID subject and SID.
	c = baseClaims()
	c.Subject = "not-a-uuid"
	if _, err := m.ParseAccessToken(makeSigned(c, jwt.SigningMethodHS256)); !errors.Is(err, ErrInvalidToken) {
		t.Error("non-uuid subject accepted")
	}
	c = baseClaims()
	c.SID = "bad-sid"
	if _, err := m.ParseAccessToken(makeSigned(c, jwt.SigningMethodHS256)); !errors.Is(err, ErrInvalidToken) {
		t.Error("non-uuid sid accepted")
	}
	// Missing expiry.
	c = baseClaims()
	c.ExpiresAt = nil
	if _, err := m.ParseAccessToken(makeSigned(c, jwt.SigningMethodHS256)); !errors.Is(err, ErrInvalidToken) {
		t.Error("token without exp accepted")
	}
}

func TestVerifyPasswordBoundsAndFormats(t *testing.T) {
	valid, err := HashPassword("some-password-123")
	if err != nil {
		t.Fatal(err)
	}
	badHashes := []string{
		"",
		"$argon2i$v=19$m=65536,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
		"$argon2id$v=18$m=65536,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
		"$argon2id$v=19$m=0,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
		"$argon2id$v=19$m=99999999,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB", // OOM guard
		"$argon2id$v=19$m=65536,t=99,p=2$AAAAAAAAAAAAAAAAAAAAAA$BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
		"$argon2id$v=19$m=65536,t=3,p=99$AAAAAAAAAAAAAAAAAAAAAA$BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
		"$argon2id$v=19$m=65536,t=3,p=2$!!!invalidbase64$BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
		"$argon2id$v=19$m=65536,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$!!!invalidbase64",
	}
	for _, bh := range badHashes {
		if VerifyPassword(bh, "some-password-123") {
			t.Errorf("bad hash accepted: %s", bh)
		}
	}
	if !VerifyPassword(valid, "some-password-123") || VerifyPassword(valid, "wrong") {
		t.Fatal("roundtrip failed")
	}
}

func TestBootstrapInitialAdminInputGuards(t *testing.T) {
	ctx := context.Background()
	if err := BootstrapInitialAdmin(ctx, nil, config.Config{}, nil); err == nil {
		t.Error("expected error for nil pool")
	}
	// Invalid credentials must fail before touching pool.
	if err := BootstrapInitialAdmin(ctx, nil, config.Config{AdminUsername: "bad user", AdminPassword: "validpass123"}, nil); err == nil {
		t.Error("expected error for invalid admin username")
	}
	if err := BootstrapInitialAdmin(ctx, nil, config.Config{AdminUsername: "admin", AdminPassword: "short"}, nil); err == nil {
		t.Error("expected error for short admin password")
	}
	if err := BootstrapInitialAdmin(ctx, nil, config.Config{AdminUsername: "admin", AdminPassword: "valid\x00pass1234"}, nil); err == nil {
		t.Error("expected error for NUL admin password")
	}
}

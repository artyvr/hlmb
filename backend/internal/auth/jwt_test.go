package auth

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/domain"
)

func TestAccessTokenRoundTrip(t *testing.T) {
	m := NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)
	userID, sessionID := uuid.New(), uuid.New()
	raw, exp, err := m.NewAccessToken(userID, domain.RoleAdmin, sessionID)
	if err != nil {
		t.Fatalf("NewAccessToken() error = %v", err)
	}
	if time.Until(exp) <= 0 {
		t.Error("access token already expired")
	}
	claims, err := m.ParseAccessToken(raw)
	if err != nil {
		t.Fatalf("ParseAccessToken() error = %v", err)
	}
	if claims.Subject != userID.String() || claims.SID != sessionID.String() || claims.Role != domain.RoleAdmin || claims.Type != "access" {
		t.Errorf("unexpected claims: %+v", claims)
	}
}

func TestAccessTokenRejectsTamperingAndExpiry(t *testing.T) {
	m := NewTokenManager("0123456789abcdef0123456789abcdef", -time.Minute)
	raw, _, err := m.NewAccessToken(uuid.New(), domain.RoleUser, uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.ParseAccessToken(raw); err != ErrInvalidToken {
		t.Errorf("expired token: got %v, want ErrInvalidToken", err)
	}

	valid := NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)
	raw, _, _ = valid.NewAccessToken(uuid.New(), domain.RoleUser, uuid.New())
	if _, err := valid.ParseAccessToken(raw + "tamper"); err != ErrInvalidToken {
		t.Errorf("tampered token: got %v, want ErrInvalidToken", err)
	}
	if _, err := NewTokenManager("fedcba9876543210fedcba9876543210", 15*time.Minute).ParseAccessToken(raw); err != ErrInvalidToken {
		t.Errorf("wrong secret: got %v, want ErrInvalidToken", err)
	}
	if _, err := valid.ParseAccessToken("not-a-jwt"); err != ErrInvalidToken {
		t.Errorf("malformed token: got %v, want ErrInvalidToken", err)
	}
}

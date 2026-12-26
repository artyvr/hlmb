package streaming

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrInvalidToken is returned when a stream token fails verification.
var ErrInvalidToken = errors.New("invalid stream token")

// TokenManager signs and verifies HMAC stream tokens bound to a track, user and (optionally) session.
type TokenManager struct {
	secret []byte
	ttl    time.Duration
}

func NewTokenManager(secret string, ttl time.Duration) *TokenManager {
	if strings.TrimSpace(secret) == "" {
		secret = "stream-token-secret"
	}
	if ttl == 0 {
		ttl = 10 * time.Minute
	}
	return &TokenManager{secret: []byte(secret), ttl: ttl}
}

// Sign issues a stream token not bound to a specific session (legacy-compatible helper).
func (m *TokenManager) Sign(trackID, userID uuid.UUID) (string, time.Time) {
	return m.SignSession(trackID, userID, uuid.Nil)
}

// SignSession issues a stream token bound to track ID, user ID and issuing session ID.
func (m *TokenManager) SignSession(trackID, userID, sessionID uuid.UUID) (string, time.Time) {
	exp := time.Now().Add(m.ttl)
	var payload string
	if sessionID != uuid.Nil {
		payload = fmt.Sprintf("%s:%s:%s:%d", trackID.String(), userID.String(), sessionID.String(), exp.Unix())
	} else {
		payload = fmt.Sprintf("%s:%s:%d", trackID.String(), userID.String(), exp.Unix())
	}
	mac := hmac.New(sha256.New, m.secret)
	_, _ = mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	tok := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + sig
	return tok, exp
}

// Verify checks a stream token's HMAC, track binding and expiry, returning its user ID.
func (m *TokenManager) Verify(token string, trackID uuid.UUID) (uuid.UUID, error) {
	uid, _, err := m.VerifySession(token, trackID)
	return uid, err
}

// VerifySession checks HMAC, track binding and expiry and returns user ID and session ID
// (sessionID is uuid.Nil only for legacy unbound tokens produced by Sign).
func (m *TokenManager) VerifySession(token string, trackID uuid.UUID) (uuid.UUID, uuid.UUID, error) {
	if len(token) == 0 || len(token) > 1024 {
		return uuid.Nil, uuid.Nil, ErrInvalidToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return uuid.Nil, uuid.Nil, ErrInvalidToken
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || len(payloadBytes) > 256 {
		return uuid.Nil, uuid.Nil, ErrInvalidToken
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(sigBytes) != sha256.Size {
		return uuid.Nil, uuid.Nil, ErrInvalidToken
	}
	mac := hmac.New(sha256.New, m.secret)
	_, _ = mac.Write(payloadBytes)
	if !hmac.Equal(sigBytes, mac.Sum(nil)) {
		return uuid.Nil, uuid.Nil, ErrInvalidToken
	}
	fields := strings.Split(string(payloadBytes), ":")
	var sid uuid.UUID
	var expStr string
	switch len(fields) {
	case 3:
		expStr = fields[2]
	case 4:
		sid, err = uuid.Parse(fields[2])
		if err != nil {
			return uuid.Nil, uuid.Nil, ErrInvalidToken
		}
		expStr = fields[3]
	default:
		return uuid.Nil, uuid.Nil, ErrInvalidToken
	}
	tid, err := uuid.Parse(fields[0])
	if err != nil || tid != trackID {
		return uuid.Nil, uuid.Nil, ErrInvalidToken
	}
	uid, err := uuid.Parse(fields[1])
	if err != nil {
		return uuid.Nil, uuid.Nil, ErrInvalidToken
	}
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > expUnix {
		return uuid.Nil, uuid.Nil, ErrInvalidToken
	}
	return uid, sid, nil
}

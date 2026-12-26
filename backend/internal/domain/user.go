// Package domain contains core data types shared across backend packages.
package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Role names supported by the RBAC system.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// User represents an authenticated MusicBox account.
type User struct {
	ID          uuid.UUID       `json:"id"`
	Username    string          `json:"username"`
	DisplayName string          `json:"display_name"`
	Role        string          `json:"role"`
	IsActive    bool            `json:"is_active"`
	Settings    json.RawMessage `json:"settings"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

// Session represents a refresh-token-backed device session.
type Session struct {
	ID         uuid.UUID  `json:"id"`
	UserID     uuid.UUID  `json:"user_id"`
	DeviceName string     `json:"device_name"`
	UserAgent  string     `json:"user_agent"`
	IP         string     `json:"ip"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt time.Time  `json:"last_used_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

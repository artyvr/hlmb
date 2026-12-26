package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/musicbox/hlmb/backend/internal/auth"
	"github.com/musicbox/hlmb/backend/internal/catalog"
	"github.com/musicbox/hlmb/backend/internal/content"
	"github.com/musicbox/hlmb/backend/internal/domain"
	"github.com/musicbox/hlmb/backend/internal/library"
	"github.com/musicbox/hlmb/backend/internal/user"
)

type userContextKey struct{}
type sessionContextKey struct{}
type trustedProxyContextKey struct{}

// CurrentUser returns the authenticated user from request context.
func CurrentUser(r *http.Request) *domain.User {
	u, _ := r.Context().Value(userContextKey{}).(*domain.User)
	return u
}

// CurrentSession returns the active session from request context.
func CurrentSession(r *http.Request) *domain.Session {
	s, _ := r.Context().Value(sessionContextKey{}).(*domain.Session)
	return s
}

func contextWithUserAndSession(ctx context.Context, u *domain.User, s *domain.Session) context.Context {
	ctx = context.WithValue(ctx, userContextKey{}, u)
	ctx = context.WithValue(ctx, sessionContextKey{}, s)
	return ctx
}

// proxyIPMiddleware validates X-Real-IP / X-Forwarded-For ONLY when TrustedProxy is enabled AND the immediate
// peer (RemoteAddr) belongs to TrustedProxyCIDRs. Untrusted peers can never spoof client IP via headers.
func proxyIPMiddleware(prefixes []netip.Prefix, enabled bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if enabled && peerTrusted(r.RemoteAddr, prefixes) {
				if ip, ok := proxyHeaderIP(r.Header.Get("X-Real-IP")); ok {
					r.RemoteAddr = net.JoinHostPort(ip.String(), "0")
				} else if ip, ok := forwardedForIP(r.Header.Get("X-Forwarded-For")); ok {
					r.RemoteAddr = net.JoinHostPort(ip.String(), "0")
				}
				ctx := context.WithValue(r.Context(), trustedProxyContextKey{}, true)
				r = r.WithContext(ctx)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func peerTrusted(remoteAddr string, prefixes []netip.Prefix) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func proxyHeaderIP(raw string) (netip.Addr, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func forwardedForIP(raw string) (netip.Addr, bool) {
	for _, part := range strings.Split(raw, ",") {
		s := strings.TrimSpace(part)
		if s == "" {
			continue
		}
		addr, err := netip.ParseAddr(s)
		if err == nil {
			return addr.Unmap(), true
		}
	}
	return netip.Addr{}, false
}

func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Auth == nil {
			writeError(w, http.StatusServiceUnavailable, "service_unavailable", "authentication service is not configured")
			return
		}
		header := r.Header.Get("Authorization")
		token, ok := strings.CutPrefix(header, "Bearer ")
		if !ok || strings.TrimSpace(token) == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing bearer token")
			return
		}
		u, sess, err := s.Auth.Authenticate(r.Context(), token)
		if err != nil {
			if errors.Is(err, auth.ErrInvalidToken) {
				writeError(w, http.StatusUnauthorized, "invalid_token", "invalid or expired access token")
				return
			}
			s.Logger.Error("authentication lookup failed", "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			return
		}
		ctx := contextWithUserAndSession(r.Context(), u, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// streamAuth authenticates stream endpoints using either a Bearer access token or a session-bound HMAC ?token=.
func (s *Server) streamAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Auth == nil {
			writeError(w, http.StatusServiceUnavailable, "service_unavailable", "authentication service is not configured")
			return
		}
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		if header != "" {
			token, ok := strings.CutPrefix(header, "Bearer ")
			if !ok || strings.TrimSpace(token) == "" {
				writeError(w, http.StatusUnauthorized, "unauthorized", "invalid authorization header")
				return
			}
			u, sess, err := s.Auth.Authenticate(r.Context(), token)
			if err != nil {
				if errors.Is(err, auth.ErrInvalidToken) {
					writeError(w, http.StatusUnauthorized, "invalid_token", "invalid or expired access token")
					return
				}
				s.Logger.Error("stream bearer authentication failed", "error", err)
				writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
				return
			}
			next.ServeHTTP(w, r.WithContext(contextWithUserAndSession(r.Context(), u, sess)))
			return
		}

		if s.StreamTokens == nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "stream token authentication is not configured")
			return
		}
		rawToken := r.URL.Query().Get("token")
		if rawToken == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing token")
			return
		}
		id, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			writeValidationError(w, errors.New("invalid track id"))
			return
		}
		uid, sid, err := s.StreamTokens.VerifySession(rawToken, id)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid or expired stream token")
			return
		}
		// Verify user is still active and bound session (when present) has not been revoked/expired.
		var ok bool
		if sid != uuid.Nil {
			err = s.Pool.QueryRow(r.Context(), `
				SELECT EXISTS(
					SELECT 1 FROM users u
					JOIN user_sessions s ON s.user_id = u.id
					WHERE u.id = $1 AND s.id = $2
					  AND u.is_active AND s.revoked_at IS NULL AND s.expires_at > now()
				)
			`, uid, sid).Scan(&ok)
		} else {
			err = s.Pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND is_active)`, uid).Scan(&ok)
		}
		if err != nil {
			s.Logger.Error("stream token session lookup failed", "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			return
		}
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized", "stream token is no longer valid")
			return
		}
		u := &domain.User{ID: uid, IsActive: true}
		var sess *domain.Session
		if sid != uuid.Nil {
			sess = &domain.Session{ID: sid, UserID: uid}
		}
		ctx := contextWithUserAndSession(r.Context(), u, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// streamLimit enforces MaxConcurrentStreams simultaneous active streams (503 stream_limit_reached + Retry-After: 5).
func (s *Server) streamLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(s.Config.MaxConcurrentStreams)
		if limit <= 0 {
			limit = 64
		}
		cur := s.activeStreams.Add(1)
		if cur > limit {
			s.activeStreams.Add(-1)
			w.Header().Set("Retry-After", "5")
			writeError(w, http.StatusServiceUnavailable, "stream_limit_reached", "too many concurrent streams")
			return
		}
		defer s.activeStreams.Add(-1)
		next.ServeHTTP(w, r)
	})
}

// authenticateWS allows browser WebSocket clients (which cannot set Authorization
// headers) to pass a short-lived access token in the query string. Only used on /ws.
func (s *Server) authenticateWS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			if tok := r.URL.Query().Get("token"); tok != "" {
				r.Header.Set("Authorization", "Bearer "+tok)
			}
		}
		s.authenticate(next).ServeHTTP(w, r)
	}
}

func requireRole(roles ...string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(roles))
	for _, r := range roles {
		allowed[r] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u := CurrentUser(r)
			if u == nil {
				writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
				return
			}
			if _, ok := allowed[u.Role]; !ok {
				writeError(w, http.StatusForbidden, "forbidden", "insufficient permissions")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (s *Server) handleServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrValidation), errors.Is(err, content.ErrValidation),
		errors.Is(err, library.ErrValidation), errors.Is(err, catalog.ErrInvalidFilter), errors.Is(err, ErrValidation):
		writeValidationError(w, err)
		return
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	case errors.Is(err, auth.ErrInvalidToken):
		writeError(w, http.StatusUnauthorized, "invalid_token", "invalid or expired token")
		return
	case errors.Is(err, auth.ErrTooManyRequests):
		windowSec := int(s.Config.LoginRateWindow.Seconds())
		if windowSec < 1 {
			windowSec = 60
		}
		w.Header().Set("Retry-After", strconv.Itoa(windowSec))
		writeError(w, http.StatusTooManyRequests, "too_many_requests", "too many login attempts, try again later")
		return
	case errors.Is(err, auth.ErrRegistrationDisabled):
		writeError(w, http.StatusForbidden, "registration_disabled", "public registration is disabled")
		return
	case errors.Is(err, auth.ErrForbidden), errors.Is(err, content.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	case errors.Is(err, auth.ErrNotFound), errors.Is(err, user.ErrNotFound), errors.Is(err, library.ErrNotFound), errors.Is(err, catalog.ErrNotFound), errors.Is(err, content.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "resource not found")
		return
	case errors.Is(err, catalog.ErrInvalidCursor), errors.Is(err, library.ErrInvalidCursor), errors.Is(err, user.ErrInvalidCursor):
		writeValidationError(w, err)
		return
	case errors.Is(err, user.ErrConflict):
		writeError(w, http.StatusConflict, "username_taken", "username is already in use")
		return
	case errors.Is(err, library.ErrConflict), errors.Is(err, library.ErrScanInProgress):
		writeError(w, http.StatusConflict, "conflict", err.Error())
		return
	case errors.Is(err, library.ErrInvalidPath), errors.Is(err, library.ErrPathEscape), errors.Is(err, library.ErrInvalidCover):
		writeError(w, http.StatusBadRequest, "validation_error", cleanValidationMessage(err))
		return
	case errors.Is(err, library.ErrManagerClosed):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "scan service is shutting down")
		return
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "request_timeout", "request timed out")
		return
	case errors.Is(err, context.Canceled):
		writeError(w, 408, "request_canceled", "request was canceled")
		return
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			writeError(w, http.StatusConflict, "conflict", "resource already exists")
			return
		case "23503", "23514", "22P02", "22001", "22021", "22000":
			writeError(w, http.StatusBadRequest, "validation_error", "invalid field value")
			return
		case "57014":
			writeError(w, http.StatusGatewayTimeout, "request_timeout", "database query canceled or timed out")
			return
		}
	}
	if s.Logger != nil {
		s.Logger.Error("request failed", "error", err)
	}
	writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
}

// clientIP extracts the client IP from RemoteAddr. Proxy headers are only honored because
// proxyIPMiddleware has already validated them and rewritten RemoteAddr.
func clientIP(r *http.Request, _ bool) string {
	remote := r.RemoteAddr
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(remote, "[]")
}

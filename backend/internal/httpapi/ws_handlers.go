package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/ws"
)

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	if s.WS == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "websocket unavailable")
		return
	}
	u := CurrentUser(r)
	sess := CurrentSession(r)
	if u == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	var sid uuid.UUID
	if sess != nil {
		sid = sess.ID
	}
	ctx := ws.ContextWithIdentity(r.Context(), u.ID, sid)
	s.WS.ServeHTTP(w, r.WithContext(ctx))
}

func (s *Server) publishEvent(eventType string, payload any) {
	if s.WS != nil {
		s.WS.Publish(eventType, payload)
	}
}

func (s *Server) publishToUser(userID uuid.UUID, eventType string, payload any) {
	if s.WS != nil && userID != uuid.Nil {
		s.WS.PublishTo(userID, eventType, payload)
	}
}

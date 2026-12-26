package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/content"
)

type createPlaylistReq struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	IsPublic    bool   `json:"is_public"`
}
type updatePlaylistReq struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	IsPublic    *bool   `json:"is_public"`
}
type playlistTrackReq struct {
	TrackID uuid.UUID `json:"track_id"`
}
type reorderReq struct {
	TrackIDs []uuid.UUID `json:"track_ids"`
}
type shareReq struct {
	Enable bool `json:"enable"`
}

func (s *Server) publishPlaylistTo(ownerID uuid.UUID, id uuid.UUID, extra map[string]any) {
	payload := map[string]any{"id": id}
	for k, v := range extra {
		payload[k] = v
	}
	s.publishToUser(ownerID, "playlist.updated", payload)
}

func (s *Server) handleListPlaylists(w http.ResponseWriter, r *http.Request) {
	items, err := s.Content.ListPlaylists(r.Context(), CurrentUser(r).ID)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
func (s *Server) handleCreatePlaylist(w http.ResponseWriter, r *http.Request) {
	var req createPlaylistReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	name, err := content.ValidatePlaylistName(req.Name)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	desc, err := content.ValidatePlaylistDescription(req.Description)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	uid := CurrentUser(r).ID
	p, err := s.Content.CreatePlaylist(r.Context(), uid, name, desc, req.IsPublic)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
	s.publishPlaylistTo(uid, p.ID, map[string]any{"owner_id": uid})
}
func (s *Server) handleGetPlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid playlist id"))
		return
	}
	p, tracks, err := s.Content.GetPlaylist(r.Context(), id, CurrentUser(r).ID)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlist": p, "tracks": tracks})
}
func (s *Server) handleUpdatePlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid playlist id"))
		return
	}
	var req updatePlaylistReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	if req.Name != nil {
		if _, err := content.ValidatePlaylistName(*req.Name); err != nil {
			s.handleServiceError(w, err)
			return
		}
	}
	if req.Description != nil {
		if _, err := content.ValidatePlaylistDescription(*req.Description); err != nil {
			s.handleServiceError(w, err)
			return
		}
	}
	uid := CurrentUser(r).ID
	p, err := s.Content.UpdatePlaylist(r.Context(), id, uid, req.Name, req.Description, req.IsPublic)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
	s.publishPlaylistTo(uid, id, nil)
}
func (s *Server) handleDeletePlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid playlist id"))
		return
	}
	uid := CurrentUser(r).ID
	if err := s.Content.DeletePlaylist(r.Context(), id, uid); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.publishPlaylistTo(uid, id, map[string]any{"deleted": true})
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) handleAddPlaylistTrack(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid playlist id"))
		return
	}
	var req playlistTrackReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	if req.TrackID == uuid.Nil {
		writeValidationError(w, errorsNewValidation("track_id is required"))
		return
	}
	uid := CurrentUser(r).ID
	if err := s.Content.AddTrack(r.Context(), id, uid, req.TrackID); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.publishPlaylistTo(uid, id, map[string]any{"track_id": req.TrackID})
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) handleRemovePlaylistTrack(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid playlist id"))
		return
	}
	tid, err := uuid.Parse(chi.URLParam(r, "trackID"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid track id"))
		return
	}
	uid := CurrentUser(r).ID
	if err := s.Content.RemoveTrack(r.Context(), id, uid, tid); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.publishPlaylistTo(uid, id, map[string]any{"track_id": tid, "removed": true})
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) handleReorderPlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid playlist id"))
		return
	}
	var req reorderReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	uid := CurrentUser(r).ID
	if err := s.Content.Reorder(r.Context(), id, uid, req.TrackIDs); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.publishPlaylistTo(uid, id, map[string]any{"reordered": true})
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) handleSharePlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid playlist id"))
		return
	}
	var req shareReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	uid := CurrentUser(r).ID
	token, err := s.Content.Share(r.Context(), id, uid, req.Enable)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.publishPlaylistTo(uid, id, map[string]any{"shared": req.Enable})
	writeJSON(w, http.StatusOK, map[string]any{"share_token": token})
}

func (s *Server) handleDeleteSharePlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid playlist id"))
		return
	}
	uid := CurrentUser(r).ID
	if _, err := s.Content.Share(r.Context(), id, uid, false); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.publishPlaylistTo(uid, id, map[string]any{"shared": false})
	writeJSON(w, http.StatusOK, map[string]any{"share_token": nil})
}

func (s *Server) handleImportPlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid playlist id"))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
	if err != nil {
		writeValidationError(w, wrapValidation("request body is too large or unreadable"))
		return
	}
	uid := CurrentUser(r).ID
	added, err := s.Content.ImportM3U(r.Context(), id, uid, string(body))
	if err != nil {
		if errors.Is(err, content.ErrNotFound) || errors.Is(err, content.ErrForbidden) {
			s.handleServiceError(w, err)
			return
		}
		if errors.Is(err, content.ErrValidation) {
			writeValidationError(w, err)
			return
		}
		writeValidationError(w, fmt.Errorf("%w: %v", ErrValidation, err))
		return
	}
	s.publishPlaylistTo(uid, id, map[string]any{"imported": added})
	writeJSON(w, http.StatusOK, map[string]any{"added": added})
}

// attachmentContentDisposition builds a header value with both ASCII fallback filename and RFC 5987 filename*.
func attachmentContentDisposition(name string) string {
	var clean strings.Builder
	for _, r := range name {
		switch {
		case r < 32 || r == 127 || r == '"' || r == '\\' || r == '/' || r == '\r' || r == '\n':
			clean.WriteByte('_')
		default:
			clean.WriteRune(r)
		}
	}
	safe := strings.TrimSpace(clean.String())
	if safe == "" || !utf8.ValidString(safe) {
		safe = "playlist.m3u8"
	}
	runes := []rune(safe)
	if len(runes) > 120 {
		runes = runes[:120]
		safe = string(runes)
	}
	if !strings.HasSuffix(strings.ToLower(safe), ".m3u8") && !strings.HasSuffix(strings.ToLower(safe), ".m3u") {
		safe += ".m3u8"
	}
	var ascii strings.Builder
	for _, r := range safe {
		if r >= 32 && r <= 126 && r != '"' && r != '\\' {
			ascii.WriteRune(r)
		} else {
			ascii.WriteByte('_')
		}
	}
	const hexChars = "0123456789ABCDEF"
	var enc strings.Builder
	for _, b := range []byte(safe) {
		ok := (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') ||
			b == '-' || b == '.' || b == '_' || b == '~'
		if ok {
			enc.WriteByte(b)
		} else {
			enc.WriteByte('%')
			enc.WriteByte(hexChars[b>>4])
			enc.WriteByte(hexChars[b&15])
		}
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii.String(), enc.String())
}

func (s *Server) handleExportPlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid playlist id"))
		return
	}
	name, body, err := s.Content.ExportM3U(r.Context(), id, CurrentUser(r).ID)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Content-Disposition", attachmentContentDisposition(name))
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, body)
}

type favoriteReq struct {
	ItemType string    `json:"item_type"`
	ItemID   uuid.UUID `json:"item_id"`
}

func (s *Server) handleListFavorites(w http.ResponseWriter, r *http.Request) {
	items, err := s.Content.ListFavorites(r.Context(), CurrentUser(r).ID, r.URL.Query().Get("type"))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
func (s *Server) handleAddFavorite(w http.ResponseWriter, r *http.Request) {
	var req favoriteReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	if !content.ValidateItemType(req.ItemType) || req.ItemID == uuid.Nil {
		writeValidationError(w, errorsNewValidation("invalid favorite item"))
		return
	}
	uid := CurrentUser(r).ID
	if err := s.Content.AddFavorite(r.Context(), uid, req.ItemType, req.ItemID); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.publishToUser(uid, "favorites.updated", map[string]any{"user_id": uid.String()})
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) handleRemoveFavorite(w http.ResponseWriter, r *http.Request) {
	t := chi.URLParam(r, "type")
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || !content.ValidateItemType(t) {
		writeValidationError(w, errorsNewValidation("invalid favorite item"))
		return
	}
	uid := CurrentUser(r).ID
	if err := s.Content.RemoveFavorite(r.Context(), uid, t, id); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.publishToUser(uid, "favorites.updated", map[string]any{"user_id": uid.String()})
	w.WriteHeader(http.StatusNoContent)
}

type playReq struct {
	TrackID          uuid.UUID `json:"track_id"`
	DurationPlayedMS int       `json:"duration_played_ms"`
	Device           string    `json:"device"`
}

func (s *Server) handleRecordPlay(w http.ResponseWriter, r *http.Request) {
	var req playReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	if req.TrackID == uuid.Nil {
		writeValidationError(w, errorsNewValidation("track_id is required"))
		return
	}
	if req.DurationPlayedMS < 0 || req.DurationPlayedMS > content.MaxPlayDurationMS {
		writeValidationError(w, errorsNewValidation("duration_played_ms must be between 0 and 86400000"))
		return
	}
	if err := validateMaxLen("device", req.Device, 128); err != nil {
		writeValidationError(w, err)
		return
	}
	if err := s.Content.RecordPlay(r.Context(), CurrentUser(r).ID, req.TrackID, req.DurationPlayedMS, req.Device); err != nil {
		s.handleServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	items, err := s.Content.ListHistory(r.Context(), CurrentUser(r).ID, parseLimit(r, 50, 200))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
func (s *Server) handleClearHistory(w http.ResponseWriter, r *http.Request) {
	if err := s.Content.ClearHistory(r.Context(), CurrentUser(r).ID); err != nil {
		s.handleServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) handleTopTracks(w http.ResponseWriter, r *http.Request) {
	items, err := s.Content.TopTracks(r.Context(), CurrentUser(r).ID, r.URL.Query().Get("period"), parseLimit(r, 20, 100))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type lyricsReq struct {
	Format   string `json:"format"`
	Content  string `json:"content"`
	Source   string `json:"source"`
	Language string `json:"language"`
}

func (s *Server) handleGetLyrics(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid track id"))
		return
	}
	l, err := s.Content.GetLyrics(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	var lines []content.LRCLine
	if l.Format == "lrc" || l.Format == "elrc" {
		lines = content.ParseLRC(l.Content)
	}
	writeJSON(w, http.StatusOK, map[string]any{"lyrics": l, "lines": lines})
}
func (s *Server) handlePutLyrics(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errorsNewValidation("invalid track id"))
		return
	}
	var req lyricsReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	l, err := s.Content.UpsertLyrics(r.Context(), id, req.Format, req.Content, req.Source, req.Language)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) handleTopAlbums(w http.ResponseWriter, r *http.Request) {
	items, err := s.Content.TopAlbums(r.Context(), CurrentUser(r).ID, r.URL.Query().Get("period"), parseLimit(r, 20, 100))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleTopArtists(w http.ResponseWriter, r *http.Request) {
	items, err := s.Content.TopArtists(r.Context(), CurrentUser(r).ID, r.URL.Query().Get("period"), parseLimit(r, 20, 100))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

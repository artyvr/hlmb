package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/catalog"
)

func (s *Server) handleListTracks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q != "" {
		if err := catalog.ValidateSearchQuery(q); err != nil {
			writeValidationError(w, err)
			return
		}
	}
	f := catalog.TrackFilter{
		Genre:  r.URL.Query().Get("genre"),
		Query:  q,
		Sort:   r.URL.Query().Get("sort"),
		Order:  r.URL.Query().Get("order"),
		Cursor: r.URL.Query().Get("cursor"),
		Limit:  parseLimit(r, 50, 200),
	}
	if v := r.URL.Query().Get("album_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			writeValidationError(w, errors.New("invalid album_id"))
			return
		}
		f.AlbumID = &id
	}
	if v := r.URL.Query().Get("artist_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			writeValidationError(w, errors.New("invalid artist_id"))
			return
		}
		f.ArtistID = &id
	}
	page, err := s.Catalog.ListTracks(r.Context(), f)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleGetTrack(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid track id"))
		return
	}
	t, err := s.Catalog.GetTrack(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleListAlbums(w http.ResponseWriter, r *http.Request) {
	page, err := s.Catalog.ListAlbums(r.Context(), parseLimit(r, 50, 200), r.URL.Query().Get("cursor"), r.URL.Query().Get("q"))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleGetAlbum(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid album id"))
		return
	}
	al, tracks, err := s.Catalog.GetAlbum(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"album": al, "tracks": tracks})
}

func (s *Server) handleListArtists(w http.ResponseWriter, r *http.Request) {
	page, err := s.Catalog.ListArtists(r.Context(), parseLimit(r, 50, 200), r.URL.Query().Get("cursor"), r.URL.Query().Get("q"))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleGetArtist(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid artist id"))
		return
	}
	ar, albums, tracks, err := s.Catalog.GetArtist(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"artist": ar, "albums": albums, "tracks": tracks})
}

func (s *Server) handleGenres(w http.ResponseWriter, r *http.Request) {
	items, err := s.Catalog.ListGenres(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if err := catalog.ValidateSearchQuery(q); err != nil {
		writeValidationError(w, err)
		return
	}
	res, err := s.Catalog.Search(r.Context(), q, parseLimit(r, 10, 50))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func parseLimit(r *http.Request, def, max int) int {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

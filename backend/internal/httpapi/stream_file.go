package httpapi

import (
	"context"
	"mime"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/library"
)

// resolveTrackFile returns an active track and its enabled library root.
// Disabled roots and non-active tracks return library.ErrNotFound (mapped to 404 on streams).
func (s *Server) resolveTrackFile(ctx context.Context, id uuid.UUID) (*library.TrackInfo, *library.Root, error) {
	t, err := s.Library.GetTrack(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if t.ScanStatus != "active" {
		return nil, nil, library.ErrNotFound
	}
	root, err := s.Library.GetRoot(ctx, t.LibraryRootID)
	if err != nil {
		return nil, nil, err
	}
	if !root.IsEnabled {
		return nil, nil, library.ErrNotFound
	}
	if err := library.ValidateRelativePath(t.Path); err != nil {
		return nil, nil, library.ErrNotFound
	}
	return t, root, nil
}

func mimeTypeForFormat(format, path string) string {
	switch strings.ToLower(format) {
	case "mp3", "mpeg":
		return "audio/mpeg"
	case "flac":
		return "audio/flac"
	case "wav":
		return "audio/wav"
	case "ogg", "opus":
		return "audio/ogg"
	case "m4a", "mp4", "aac":
		return "audio/mp4"
	case "wma":
		return "audio/x-ms-wma"
	}
	if mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); mt != "" {
		return mt
	}
	return "application/octet-stream"
}

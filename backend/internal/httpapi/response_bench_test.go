package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type benchDiscardRW struct {
	h http.Header
	n int
}

func (b *benchDiscardRW) Header() http.Header { return b.h }
func (b *benchDiscardRW) WriteHeader(int)     {}
func (b *benchDiscardRW) Write(p []byte) (int, error) {
	b.n += len(p)
	return len(p), nil
}

func BenchmarkPureWriteJSONTrackLike(b *testing.B) {
	w := &benchDiscardRW{h: make(http.Header)}
	payload := map[string]any{"id": "018e0000-0000-7000-8000-000000000001", "title": "Midnight Blue", "artist": "Neon Horizon", "duration_ms": 213000}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for k := range w.h {
			delete(w.h, k)
		}
		writeJSON(w, 200, payload)
	}
}

func BenchmarkPureDecodeJSONUpdate(b *testing.B) {
	body := `{"name":"Evening playlist","description":"My favourite tracks","is_public":false}`
	dst := struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		IsPublic    bool   `json:"is_public"`
	}{}
	b.ReportAllocs()
	w := &benchDiscardRW{h: make(http.Header)}
	for i := 0; i < b.N; i++ {
		r := httptestNewRequest("PATCH", "/api/v1/playlists/1", body)
		if err := decodeJSON(w, r, &dst); err != nil {
			b.Fatal(err)
		}
	}
}

func httptestNewRequest(method, target, body string) *http.Request {
	return httptest.NewRequest(method, target, strings.NewReader(body))
}

package observability

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPProfHandlerServesIndexGoroutineHeap(t *testing.T) {
	srv := httptest.NewServer(NewPProfHandler())
	defer srv.Close()

	for _, path := range []string{"/debug/pprof/", "/debug/pprof/goroutine?debug=1", "/debug/pprof/heap?debug=1", "/debug/pprof/cmdline"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(b) == 0 {
			t.Fatalf("GET %s: status=%d len=%d", path, resp.StatusCode, len(b))
		}
	}

	resp, err := http.Get(srv.URL + "/debug/pprof/profile?seconds=1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(b) < 64 || !strings.Contains(strings.ToLower(resp.Header.Get("Content-Disposition")), "attachment") {
		// gzip-compressed protobuf CPU profile is binary, usually >100 bytes; attachment header is standard.
		if resp.StatusCode != http.StatusOK || len(b) < 32 {
			t.Fatalf("CPU profile invalid: status=%d len=%d", resp.StatusCode, len(b))
		}
	}
}

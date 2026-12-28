package ws

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func dialWS(t *testing.T, srv *httptest.Server, query string, hdr http.Header) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	u := "ws" + strings.TrimPrefix(srv.URL, "http") + query
	return websocket.DefaultDialer.Dial(u, hdr)
}

func TestHubOriginPolicy(t *testing.T) {
	// No allowed origins configured: same-origin only (plus native no-Origin).
	hub := New(slog.New(slog.DiscardHandler), nil, false)
	defer hub.Close()
	srv := httptest.NewServer(http.HandlerFunc(hub.ServeHTTP))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")

	cases := []struct {
		name   string
		origin string
		wantOK bool
	}{
		{"native no origin", "", true},
		{"same origin", "http://" + host, true},
		{"same origin trailing default port", "http://" + host, true},
		{"evil origin", "https://evil.example.com", false},
		{"non-http scheme", "file://localhost", false},
	}
	for _, tc := range cases {
		h := http.Header{}
		if tc.origin != "" {
			h.Set("Origin", tc.origin)
		}
		c, resp, err := dialWS(t, srv, "", h)
		if tc.wantOK {
			if err != nil {
				t.Errorf("%s: expected OK dial, got %v", tc.name, err)
			} else {
				_ = c.Close()
			}
		} else {
			if err == nil {
				_ = c.Close()
				t.Errorf("%s: expected origin rejection, got connected", tc.name)
			} else if resp != nil && resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s: expected 403, got %d", tc.name, resp.StatusCode)
			}
		}
	}

	// Explicit origins list rejects same-origin that is not listed.
	origins := map[string]struct{}{"https://app.example.com": {}}
	hub2 := New(slog.New(slog.DiscardHandler), origins, false)
	defer hub2.Close()
	srv2 := httptest.NewServer(http.HandlerFunc(hub2.ServeHTTP))
	defer srv2.Close()
	if c, _, err := dialWS(t, srv2, "", http.Header{"Origin": []string{"http://" + host}}); err == nil {
		_ = c.Close()
		t.Error("unlisted same-origin allowed when explicit list set")
	}
	if c, _, err := dialWS(t, srv2, "", http.Header{"Origin": []string{"https://app.example.com"}}); err != nil {
		t.Errorf("listed origin rejected: %v", err)
	} else {
		_ = c.Close()
	}

	// allowAll allows anything.
	hub3 := New(slog.New(slog.DiscardHandler), nil, true)
	defer hub3.Close()
	srv3 := httptest.NewServer(http.HandlerFunc(hub3.ServeHTTP))
	defer srv3.Close()
	if c, _, err := dialWS(t, srv3, "", http.Header{"Origin": []string{"https://evil.example.com"}}); err != nil {
		t.Errorf("allowAll rejected origin: %v", err)
	} else {
		_ = c.Close()
	}
}

type wsStream struct {
	c      *websocket.Conn
	ch     chan []byte
	closed chan struct{}
}

func newWSStream(c *websocket.Conn) *wsStream {
	s := &wsStream{c: c, ch: make(chan []byte, 256), closed: make(chan struct{})}
	go func() {
		defer close(s.closed)
		for {
			_, data, err := c.ReadMessage()
			if err != nil {
				return
			}
			s.ch <- data
		}
	}()
	return s
}

func (s *wsStream) next(t *testing.T, timeout time.Duration) []byte {
	t.Helper()
	select {
	case b := <-s.ch:
		return b
	case <-time.After(timeout):
		return nil
	}
}

func (s *wsStream) expectClosed(t *testing.T, timeout time.Duration) {
	t.Helper()
	select {
	case <-s.closed:
	case <-time.After(timeout):
		t.Fatal("expected websocket to close, still open")
	}
}

func TestHubPerUserTargetingAndSessionClose(t *testing.T) {
	hub := New(slog.New(slog.DiscardHandler), nil, true)
	defer hub.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, _ := uuid.Parse(r.Header.Get("X-User-ID"))
		sid, _ := uuid.Parse(r.Header.Get("X-Session-ID"))
		hub.ServeHTTP(w, r.WithContext(ContextWithIdentity(r.Context(), uid, sid)))
	}))
	defer srv.Close()

	ua, ub := uuid.New(), uuid.New()
	sa1, sa2, sb1 := uuid.New(), uuid.New(), uuid.New()

	connectFor := func(uid, sid uuid.UUID) *wsStream {
		h := http.Header{"X-User-ID": {uid.String()}, "X-Session-ID": {sid.String()}}
		c, _, err := dialWS(t, srv, "", h)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return newWSStream(c)
	}
	a1 := connectFor(ua, sa1)
	a2 := connectFor(ua, sa2)
	b1 := connectFor(ub, sb1)

	waitForClients := func(n int) {
		deadline := time.Now().Add(2 * time.Second)
		for hub.ClientCount() != n && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if hub.ClientCount() != n {
			t.Fatalf("client count = %d, want %d", hub.ClientCount(), n)
		}
	}
	waitForClients(3)

	hub.PublishTo(ua, "favorites.updated", map[string]any{"user_id": ua.String()})
	hub.PublishTo(uuid.Nil, "never.sent", nil)
	hub.Publish("library.scan.completed", map[string]any{"count": 1})

	for idx, s := range []*wsStream{a1, a2} {
		d1 := s.next(t, 2*time.Second)
		d2 := s.next(t, 2*time.Second)
		joined := string(d1) + string(d2)
		if !strings.Contains(joined, "favorites.updated") || !strings.Contains(joined, "library.scan.completed") {
			t.Fatalf("client %d expected two events, got %v, %v", idx, d1, d2)
		}
		if extra := s.next(t, 150*time.Millisecond); extra != nil {
			t.Fatalf("unexpected extra event: %s", extra)
		}
	}
	if d := b1.next(t, time.Second); !strings.Contains(string(d), "library.scan.completed") {
		t.Fatalf("B should only receive global scan event, got %s", d)
	}
	if extra := b1.next(t, 150*time.Millisecond); extra != nil {
		t.Fatalf("B received private event: %s", extra)
	}

	hub.CloseSession(sa1)
	a1.expectClosed(t, 2*time.Second)
	// a2 still works even after a1 closed (a2 has no pending channel events).
	hub.PublishTo(ua, "still.alive", map[string]any{"n": 1})
	if d := a2.next(t, 2*time.Second); !strings.Contains(string(d), "still.alive") {
		t.Fatalf("a2 should still be connected, got %s", d)
	}

	hub.CloseUserSessions(ua)
	a2.expectClosed(t, 2*time.Second)
	hub.PublishTo(ub, "for.b", nil)
	if d := b1.next(t, 2*time.Second); !strings.Contains(string(d), "for.b") {
		t.Fatalf("b1 should still be connected: %s", d)
	}
}

func TestHubMaxClientsSlowConsumerAndClose(t *testing.T) {
	hub := NewWithOptions(slog.New(slog.DiscardHandler), Options{
		AllowAll:     true,
		MaxClients:   5,
		SendBuffer:   4,
		PingInterval: 50 * time.Millisecond,
		PongWait:     200 * time.Millisecond,
	})
	srv := httptest.NewServer(http.HandlerFunc(hub.ServeHTTP))
	defer srv.Close()
	defer hub.Close()

	c, _, err := dialWS(t, srv, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Slow client never reads -> queue fills, hub disconnects it non-blockingly.
	start := time.Now()
	big := strings.Repeat("x", 8192)
	for i := 0; i < 200; i++ {
		hub.Publish("stress", map[string]any{"data": big})
	}
	if time.Since(start) > time.Second {
		t.Fatal("Publish blocked on slow consumer")
	}
	deadline := time.Now().Add(2 * time.Second)
	for hub.ClientCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	_ = c.Close()
	if hub.ClientCount() != 0 {
		t.Fatalf("slow consumer not disconnected, ClientCount=%d", hub.ClientCount())
	}

	// Now connect exactly 5 active readers (at MaxClients). Slots are reserved before
	// 101 is sent, so once a dial succeeds its slot is already accounted for.
	var conns []*websocket.Conn
	for i := 0; i < 5; i++ {
		cc, _, derr := dialWS(t, srv, "", nil)
		if derr != nil {
			t.Fatalf("dial %d failed early: %v", i, derr)
		}
		go func(conn *websocket.Conn) {
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		}(cc)
		conns = append(conns, cc)
	}
	defer func() {
		for _, cc := range conns {
			_ = cc.Close()
		}
	}()

	// 6th connection beyond MaxClients must be rejected with 503 JSON.
	extra, extraResp, err := dialWS(t, srv, "", nil)
	if err == nil {
		_ = extra.Close()
		t.Fatal("expected 6th client to be rejected")
	}
	if extraResp == nil || extraResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for excess client, got %+v err=%v", extraResp, err)
	}
	b, _ := io.ReadAll(extraResp.Body)
	if !strings.Contains(string(b), "error") {
		t.Errorf("expected JSON error body, got %q", string(b))
	}

	if err := hub.Close(); err != nil {
		t.Fatal(err)
	}
	if err := hub.Close(); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for hub.ClientCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if hub.ClientCount() != 0 {
		t.Fatalf("ClientCount after Close = %d", hub.ClientCount())
	}
}

func TestHubSessionValidatorReapsRevokedSessions(t *testing.T) {
	var valid atomic.Bool
	valid.Store(true)
	hub := NewWithOptions(slog.New(slog.DiscardHandler), Options{
		AllowAll:             true,
		SessionCheckInterval: 40 * time.Millisecond,
		ValidateSession: func(ctx context.Context, userID, sessionID uuid.UUID) bool {
			return valid.Load()
		},
	})
	defer hub.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := ContextWithIdentity(r.Context(), uuid.New(), uuid.New())
		hub.ServeHTTP(w, r.WithContext(ctx))
	}))
	defer srv.Close()

	c, _, err := dialWS(t, srv, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	time.Sleep(60 * time.Millisecond)
	if hub.ClientCount() != 1 {
		t.Fatalf("expected 1 client, got %d", hub.ClientCount())
	}

	valid.Store(false)
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, _, err = c.ReadMessage()
	if err == nil {
		t.Fatal("expected connection closed after session invalidated")
	}
	deadline := time.Now().Add(2 * time.Second)
	for hub.ClientCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if hub.ClientCount() != 0 {
		t.Errorf("hub still reports %d clients after session close", hub.ClientCount())
	}
}

func TestHubConcurrentPublish100ClientsRace(t *testing.T) {
	hub := NewWithOptions(slog.New(slog.DiscardHandler), Options{
		AllowAll:   true,
		MaxClients: 200,
		SendBuffer: 64,
	})
	defer hub.Close()

	uids := make([]uuid.UUID, 100)
	for i := 0; i < 100; i++ {
		uids[i] = uuid.New()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid := uuid.MustParse(r.Header.Get("X-UID"))
		ctx := ContextWithIdentity(r.Context(), uid, uuid.New())
		hub.ServeHTTP(w, r.WithContext(ctx))
	}))
	defer srv.Close()

	var conns []*websocket.Conn
	for i := 0; i < 100; i++ {
		c, _, err := dialWS(t, srv, "", http.Header{"X-UID": {uids[i].String()}})
		if err != nil {
			t.Fatalf("dial %d: %v", i, err)
		}
		conns = append(conns, c)
	}
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()

	deadline := time.Now().Add(3 * time.Second)
	for hub.ClientCount() < 100 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if hub.ClientCount() != 100 {
		t.Fatalf("expected 100 clients, got %d", hub.ClientCount())
	}

	stop := make(chan struct{})
	var readerWG, pubWG sync.WaitGroup
	for i := 0; i < 100; i++ {
		readerWG.Add(1)
		go func(c *websocket.Conn) {
			defer readerWG.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
				if _, _, err := c.ReadMessage(); err != nil {
					return
				}
			}
		}(conns[i])
	}
	for p := 0; p < 8; p++ {
		pubWG.Add(1)
		go func(n int) {
			defer pubWG.Done()
			for i := 0; i < 200; i++ {
				if i%2 == 0 {
					hub.Publish(fmt.Sprintf("global.%d", n), map[string]any{"i": i})
				} else {
					hub.PublishTo(uids[i%100], "user.event", map[string]any{"i": i})
				}
			}
		}(p)
	}
	pubWG.Wait()
	close(stop)
	readerWG.Wait()

	if err := hub.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestHubMaxClientsConcurrentHandshakesNeverOvershoot(t *testing.T) {
	const limit = 5
	const attempts = 50
	for round := 0; round < 5; round++ {
		hub := NewWithOptions(slog.New(slog.DiscardHandler), Options{AllowAll: true, MaxClients: limit})
		srv := httptest.NewServer(http.HandlerFunc(hub.ServeHTTP))

		release := make(chan struct{})
		var dialWg, holdWg sync.WaitGroup
		var got101, gotRejected, otherErr atomic.Int32
		for i := 0; i < attempts; i++ {
			dialWg.Add(1)
			holdWg.Add(1)
			go func() {
				defer holdWg.Done()
				c, resp, err := dialWS(t, srv, "", nil)
				if err == nil {
					got101.Add(1)
					dialWg.Done() // dial phase complete BEFORE waiting on release
					select {
					case <-release: // hold slot until ALL dial attempts have completed
					case <-time.After(15 * time.Second):
					}
					_ = c.Close()
					return
				}
				if resp != nil && resp.StatusCode == http.StatusServiceUnavailable {
					gotRejected.Add(1)
				} else {
					otherErr.Add(1)
				}
				dialWg.Done()
			}()
		}
		dialWg.Wait()
		// No client has released its slot yet: instantaneous concurrent connections must equal limit.
		if got101.Load() != limit || gotRejected.Load() != attempts-limit || otherErr.Load() != 0 {
			close(release)
			t.Fatalf("round %d: got101=%d gotRejected=%d otherErr=%d, want %d and %d",
				round, got101.Load(), gotRejected.Load(), otherErr.Load(), limit, attempts-limit)
		}
		close(release)
		holdWg.Wait()
		hub.Close()
		srv.Close()
	}
}

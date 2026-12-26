// Package ws implements a concurrent, per-user targeted WebSocket event hub.
package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// Event is the JSON envelope sent to WebSocket clients.
type Event struct {
	Type    string `json:"type"`
	Payload any    `json:"payload,omitempty"`
	TS      string `json:"ts"`
}

// Options configures a Hub.
type Options struct {
	AllowedOrigins       map[string]struct{}
	AllowAll             bool
	MaxClients           int
	SendBuffer           int
	PingInterval         time.Duration
	PongWait             time.Duration
	WriteWait            time.Duration
	SessionCheckInterval time.Duration
	// ValidateSession returns whether (userID, sessionID) is still active. Nil disables checks.
	ValidateSession func(ctx context.Context, userID, sessionID uuid.UUID) bool
}

type contextKey int

const identityContextKey contextKey = 1

type identity struct {
	userID    uuid.UUID
	sessionID uuid.UUID
}

// ContextWithIdentity stores the authenticated user and session IDs on a request context for ServeHTTP.
func ContextWithIdentity(ctx context.Context, userID, sessionID uuid.UUID) context.Context {
	return context.WithValue(ctx, identityContextKey, identity{userID: userID, sessionID: sessionID})
}

type client struct {
	hub        *Hub
	conn       *websocket.Conn // guarded by connMu
	connMu     sync.Mutex
	closedFlag bool // guarded by connMu; set before closing socket so setConn never races
	send       chan []byte
	done       chan struct{}
	closeOnce  sync.Once
	userID     uuid.UUID
	sessionID  uuid.UUID
}

// setConn attaches the upgraded socket; if close() ran during the handshake it closes
// conn immediately and returns false so no socket can leak past close().
func (c *client) setConn(conn *websocket.Conn) bool {
	c.connMu.Lock()
	if c.closedFlag {
		c.connMu.Unlock()
		_ = conn.Close()
		return false
	}
	c.conn = conn
	c.connMu.Unlock()
	return true
}

func (c *client) close() {
	c.closeOnce.Do(func() {
		close(c.done)
		c.connMu.Lock()
		c.closedFlag = true
		conn := c.conn
		c.connMu.Unlock()
		if conn != nil {
			_ = conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
			_ = conn.Close()
		}
	})
}

// Hub manages WebSocket connections with non-blocking per-client outbound queues.
type Hub struct {
	mu        sync.RWMutex
	clients   map[*client]struct{}
	byUser    map[uuid.UUID]map[*client]struct{}
	bySession map[uuid.UUID]map[*client]struct{}
	logger    *slog.Logger
	up        websocket.Upgrader

	allowedOrigins       map[string]struct{}
	allowAll             bool
	maxClients           int
	sendBuffer           int
	pingInterval         time.Duration
	pongWait             time.Duration
	writeWait            time.Duration
	sessionCheckInterval time.Duration
	validateSession      func(ctx context.Context, userID, sessionID uuid.UUID) bool

	sweepCancel context.CancelFunc
	closed      bool
	wg          sync.WaitGroup
}

// New constructs a Hub with default limits. allowAll explicitly opts into allowing any Origin.
func New(logger *slog.Logger, allowedOrigins map[string]struct{}, allowAll bool) *Hub {
	return NewWithOptions(logger, Options{AllowedOrigins: allowedOrigins, AllowAll: allowAll})
}

// NewWithOptions constructs a Hub with custom options.
func NewWithOptions(logger *slog.Logger, opts Options) *Hub {
	if logger == nil {
		logger = slog.Default()
	}
	if opts.MaxClients <= 0 {
		opts.MaxClients = 1000
	}
	if opts.SendBuffer <= 0 {
		opts.SendBuffer = 128
	}
	if opts.PingInterval <= 0 {
		opts.PingInterval = 20 * time.Second
	}
	if opts.PongWait <= 0 {
		opts.PongWait = 60 * time.Second
	}
	if opts.WriteWait <= 0 {
		opts.WriteWait = 5 * time.Second
	}
	if opts.SessionCheckInterval <= 0 {
		opts.SessionCheckInterval = 30 * time.Second
	}

	h := &Hub{
		clients:              make(map[*client]struct{}),
		byUser:               make(map[uuid.UUID]map[*client]struct{}),
		bySession:            make(map[uuid.UUID]map[*client]struct{}),
		logger:               logger,
		allowedOrigins:       opts.AllowedOrigins,
		allowAll:             opts.AllowAll,
		maxClients:           opts.MaxClients,
		sendBuffer:           opts.SendBuffer,
		pingInterval:         opts.PingInterval,
		pongWait:             opts.PongWait,
		writeWait:            opts.WriteWait,
		sessionCheckInterval: opts.SessionCheckInterval,
		validateSession:      opts.ValidateSession,
	}
	h.up = websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 4096,
		CheckOrigin:     h.checkOrigin,
	}
	return h
}

func (h *Hub) checkOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || h.allowAll {
		return true
	}
	if _, ok := h.allowedOrigins[origin]; ok {
		return true
	}
	if len(h.allowedOrigins) == 0 {
		reqScheme := "http"
		if r.TLS != nil {
			reqScheme = "https"
		}
		return SameOrigin(origin, r.Host, reqScheme)
	}
	return false
}

// SameOrigin reports whether origin's host (and effective port) matches reqHost.
func SameOrigin(origin, reqHost, reqScheme string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	oh, op := splitHostPortNormalized(u.Host, u.Scheme)
	rh, rp := splitHostPortNormalized(reqHost, reqScheme)
	return strings.EqualFold(oh, rh) && op == rp
}

func splitHostPortNormalized(hostport, scheme string) (string, string) {
	host := hostport
	port := ""
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		host, port = h, p
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if port == "" {
		switch strings.ToLower(scheme) {
		case "https", "wss":
			port = "443"
		default:
			port = "80"
		}
	}
	return host, port
}

// register atomically checks capacity/closed state and indexes the client BEFORE the
// HTTP 101 handshake is sent, so:
//   - concurrent handshakes can never exceed MaxClients, and
//   - any Publish/PublishTo made after the client's Dial returns is enqueued into cl.send
//     (delivered as soon as writePump starts) instead of being lost in a handshake gap.
func (h *Hub) register(cl *client) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || len(h.clients) >= h.maxClients {
		return false
	}
	h.clients[cl] = struct{}{}
	if cl.userID != uuid.Nil {
		m := h.byUser[cl.userID]
		if m == nil {
			m = make(map[*client]struct{})
			h.byUser[cl.userID] = m
		}
		m[cl] = struct{}{}
	}
	if cl.sessionID != uuid.Nil {
		m := h.bySession[cl.sessionID]
		if m == nil {
			m = make(map[*client]struct{})
			h.bySession[cl.sessionID] = m
		}
		m[cl] = struct{}{}
	}
	h.wg.Add(1) // one wg unit for the whole ServeHTTP lifetime (incl. its writePump)
	if h.validateSession != nil && h.sweepCancel == nil {
		var sctx context.Context
		sctx, h.sweepCancel = context.WithCancel(context.Background())
		h.wg.Add(1)
		go h.sessionSweeper(sctx)
	}
	return true
}

func (h *Hub) unregister(cl *client) {
	h.mu.Lock()
	if _, ok := h.clients[cl]; ok {
		delete(h.clients, cl)
		if m := h.byUser[cl.userID]; m != nil {
			delete(m, cl)
			if len(m) == 0 {
				delete(h.byUser, cl.userID)
			}
		}
		if m := h.bySession[cl.sessionID]; m != nil {
			delete(m, cl)
			if len(m) == 0 {
				delete(h.bySession, cl.sessionID)
			}
		}
	}
	// Stop session sweeper when idle to avoid lingering goroutines.
	if len(h.clients) == 0 && h.sweepCancel != nil && h.validateSession != nil {
		h.sweepCancel()
		h.sweepCancel = nil
	}
	h.mu.Unlock()
}

func (h *Hub) sessionSweeper(ctx context.Context) {
	defer h.wg.Done()
	ticker := time.NewTicker(h.sessionCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.checkSessionsOnce(ctx)
		}
	}
}

func (h *Hub) checkSessionsOnce(ctx context.Context) {
	if h.validateSession == nil {
		return
	}
	h.mu.RLock()
	targets := make([]*client, 0, len(h.clients))
	for cl := range h.clients {
		if cl.sessionID != uuid.Nil {
			targets = append(targets, cl)
		}
	}
	h.mu.RUnlock()
	for _, cl := range targets {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ok := h.validateSession(cctx, cl.userID, cl.sessionID)
		cancel()
		if !ok {
			cl.close()
		}
	}
}

// ServeHTTP registers the client, upgrades the connection and serves until disconnect.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var id identity
	if v, ok := r.Context().Value(identityContextKey).(identity); ok {
		id = v
	}
	cl := &client{
		hub:       h,
		send:      make(chan []byte, h.sendBuffer),
		done:      make(chan struct{}),
		userID:    id.userID,
		sessionID: id.sessionID,
	}
	if !h.register(cl) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"service_unavailable","message":"too many websocket connections"}}`))
		return
	}

	var pumpDone chan struct{}
	defer func() {
		// Order: close socket/done -> wait for writePump exit -> unregister -> wg.Done.
		// Because h.closed prevents further wg.Add under h.mu, Close's wg.Wait sees all handlers.
		cl.close()
		if pumpDone != nil {
			<-pumpDone
		}
		h.unregister(cl)
		h.wg.Done()
	}()

	conn, err := h.up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	if !cl.setConn(conn) {
		return
	}

	conn.SetReadLimit(4 << 10) // 4 KiB read limit
	_ = conn.SetReadDeadline(time.Now().Add(h.pongWait))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(h.pongWait))
		return nil
	})

	pumpDone = make(chan struct{})
	go func() {
		defer close(pumpDone)
		h.writePump(cl, conn)
	}()

	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(h.pongWait))
	}
}

func (h *Hub) writePump(cl *client, conn *websocket.Conn) {
	ticker := time.NewTicker(h.pingInterval)
	defer ticker.Stop()
	defer cl.close()

	for {
		select {
		case msg := <-cl.send:
			_ = conn.SetWriteDeadline(time.Now().Add(h.writeWait))
			if err := conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = conn.SetWriteDeadline(time.Now().Add(h.writeWait))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-cl.done:
			return
		}
	}
}

// enqueue pushes msg without blocking; slow consumers whose queue is full are disconnected.
func (h *Hub) enqueue(cl *client, msg []byte) {
	select {
	case <-cl.done:
		return
	default:
	}
	select {
	case cl.send <- msg:
	default:
		cl.close()
	}
}

// Publish broadcasts a global event (library/catalog/scan events only) to all connected clients.
func (h *Hub) Publish(eventType string, payload any) {
	msg, err := marshalEvent(eventType, payload)
	if err != nil {
		return
	}
	h.mu.RLock()
	targets := make([]*client, 0, len(h.clients))
	for cl := range h.clients {
		targets = append(targets, cl)
	}
	h.mu.RUnlock()
	for _, cl := range targets {
		h.enqueue(cl, msg)
	}
}

// PublishTo sends an event only to connected sessions belonging to userID.
func (h *Hub) PublishTo(userID uuid.UUID, eventType string, payload any) {
	if userID == uuid.Nil {
		return
	}
	msg, err := marshalEvent(eventType, payload)
	if err != nil {
		return
	}
	h.mu.RLock()
	set := h.byUser[userID]
	targets := make([]*client, 0, len(set))
	for cl := range set {
		targets = append(targets, cl)
	}
	h.mu.RUnlock()
	for _, cl := range targets {
		h.enqueue(cl, msg)
	}
}

func marshalEvent(eventType string, payload any) ([]byte, error) {
	return json.Marshal(Event{Type: eventType, Payload: payload, TS: time.Now().UTC().Format(time.RFC3339Nano)})
}

// CloseSession closes all WebSocket connections bound to sessionID.
func (h *Hub) CloseSession(sessionID uuid.UUID) {
	if sessionID == uuid.Nil {
		return
	}
	h.mu.RLock()
	set := h.bySession[sessionID]
	targets := make([]*client, 0, len(set))
	for cl := range set {
		targets = append(targets, cl)
	}
	h.mu.RUnlock()
	for _, cl := range targets {
		cl.close()
	}
}

// CloseUserSessions closes all WebSocket connections belonging to userID.
func (h *Hub) CloseUserSessions(userID uuid.UUID) {
	if userID == uuid.Nil {
		return
	}
	h.mu.RLock()
	set := h.byUser[userID]
	targets := make([]*client, 0, len(set))
	for cl := range set {
		targets = append(targets, cl)
	}
	h.mu.RUnlock()
	for _, cl := range targets {
		cl.close()
	}
}

// ClientCount returns the number of active WebSocket connections.
func (h *Hub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

// Close shuts down all client connections and background goroutines.
func (h *Hub) Close() error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	if h.sweepCancel != nil {
		h.sweepCancel()
		h.sweepCancel = nil
	}
	targets := make([]*client, 0, len(h.clients))
	for cl := range h.clients {
		targets = append(targets, cl)
	}
	h.mu.Unlock()

	for _, cl := range targets {
		cl.close()
	}
	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		h.logger.Warn("websocket hub close timed out waiting for client pumps")
	}
	return nil
}

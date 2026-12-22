package webdisplays

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// CloseRevoked tells the browser client its token was revoked or deleted so it clears
// local credentials and returns to the PIN pairing screen.
const CloseRevoked websocket.StatusCode = 4001

type wsConn struct {
	displayID string
	zoneID    string
	ws        *websocket.Conn
	send      chan []byte
	mu        sync.Mutex
	closed    bool
}

func newWSConn(displayID, zoneID string, ws *websocket.Conn) *wsConn {
	return &wsConn{
		displayID: displayID,
		zoneID:    zoneID,
		ws:        ws,
		send:      make(chan []byte, 32),
	}
}

func (c *wsConn) zone() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.zoneID
}

func (c *wsConn) setZone(z string) {
	c.mu.Lock()
	c.zoneID = z
	c.mu.Unlock()
}

func (c *wsConn) enqueue(b []byte) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	select {
	case c.send <- b:
	default:
		// Slow client: drop stale notification (client resyncs on next ping/poll).
	}
	c.mu.Unlock()
}

func (c *wsConn) closeWith(code websocket.StatusCode, reason string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	close(c.send)
	c.mu.Unlock()
	_ = c.ws.Close(code, reason)
}

// hub tracks active browser WebSockets (multiple concurrent tabs/TVs per display allowed)
// plus a small cache of latest manifest blob SHAs per zone to eliminate publish races.
type hub struct {
	mu       sync.RWMutex
	conns    map[string]map[*wsConn]struct{}
	lastSeen map[string]time.Time
	// zoneBlobs maps zoneID -> set of sha256 hashes from the most recently served manifest.
	zoneBlobs map[string]map[string]bool
}

func newHub() *hub {
	return &hub{
		conns:     map[string]map[*wsConn]struct{}{},
		lastSeen:  map[string]time.Time{},
		zoneBlobs: map[string]map[string]bool{},
	}
}

func (h *hub) add(c *wsConn) (first bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.conns[c.displayID]
	if set == nil {
		set = map[*wsConn]struct{}{}
		h.conns[c.displayID] = set
		first = true
	}
	set[c] = struct{}{}
	return first
}

func (h *hub) remove(c *wsConn) (last bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.conns[c.displayID]
	if set == nil {
		return false
	}
	delete(set, c)
	if len(set) == 0 {
		delete(h.conns, c.displayID)
		return true
	}
	return false
}

func (h *hub) status(displayID string) (online bool, count int) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	n := len(h.conns[displayID])
	return n > 0, n
}

func (h *hub) shouldRecordSeen(displayID string, now time.Time, force bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !force {
		if prev, ok := h.lastSeen[displayID]; ok && now.Sub(prev) < seenThrottle {
			return false
		}
	}
	h.lastSeen[displayID] = now
	return true
}

func (h *hub) setZone(displayID, zoneID string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.conns[displayID] {
		c.setZone(zoneID)
	}
}

func (h *hub) notifyDisplay(displayID string, msg any) {
	b, err := json.Marshal(msg)
	if err != nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.conns[displayID] {
		c.enqueue(b)
	}
}

func (h *hub) notifyZone(zoneID string, msg any) {
	b, err := json.Marshal(msg)
	if err != nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, set := range h.conns {
		for c := range set {
			if zoneID == "" || c.zone() == zoneID {
				c.enqueue(b)
			}
		}
	}
}

func (h *hub) revoke(displayID string) {
	h.mu.Lock()
	set := h.conns[displayID]
	delete(h.conns, displayID)
	delete(h.lastSeen, displayID)
	h.mu.Unlock()
	for c := range set {
		c.closeWith(CloseRevoked, "revoked")
	}
}

func (h *hub) closeAll(code websocket.StatusCode, reason string) {
	h.mu.Lock()
	all := make([]*wsConn, 0)
	for id, set := range h.conns {
		for c := range set {
			all = append(all, c)
		}
		delete(h.conns, id)
	}
	h.mu.Unlock()
	for _, c := range all {
		c.closeWith(code, reason)
	}
}

func (h *hub) recordZoneBlobs(zoneID string, shas []string) {
	if zoneID == "" {
		return
	}
	set := make(map[string]bool, len(shas))
	for _, s := range shas {
		set[s] = true
	}
	h.mu.Lock()
	h.zoneBlobs[zoneID] = set
	h.mu.Unlock()
}

func (h *hub) hasZoneBlob(zoneID, sha string) bool {
	if zoneID == "" {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.zoneBlobs[zoneID][sha]
}

// recordSeen updates last_seen_at in SQLite without blocking hot loops.
func (m *Module) recordSeen(displayID string, force bool) {
	now := time.Now()
	if !m.hub.shouldRecordSeen(displayID, now, force) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = m.app.DB.W.ExecContext(ctx, `UPDATE web_displays SET last_seen_at = ? WHERE id = ?`, ts(now), displayID)
}

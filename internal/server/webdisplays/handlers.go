package webdisplays

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"opensignage/internal/common/ids"
	"opensignage/internal/contracts"
	"opensignage/internal/server/core"
	"opensignage/internal/server/devices"
	"opensignage/internal/server/devices/deploy"
	"opensignage/internal/server/httpx"
	"opensignage/internal/server/zoneeval"
)

// ---------------------------------------------------------------- admin API

func (m *Module) list(w http.ResponseWriter, r *http.Request, p *core.Principal) error {
	rows, err := m.app.DB.R.QueryContext(r.Context(), selectSQL+` ORDER BY wd.name COLLATE NOCASE, wd.id`)
	if err != nil {
		return err
	}
	list, err := scanRows(rows)
	if err != nil {
		return err
	}
	out := make([]View, 0, len(list))
	for _, row := range list {
		if row.ZoneID != "" && p.Restricted() && !p.CanViewZone(row.ZoneID) {
			continue
		}
		out = append(out, m.toView(row))
	}
	return httpx.OK(w, map[string]any{"webDisplays": out})
}

type createReq struct {
	Name      string  `json:"name"`
	ZoneID    *string `json:"zoneId"`
	GroupID   *string `json:"groupId"`
	Position  int     `json:"position"`
	ScaleMode string  `json:"scaleMode"`
	Rotation  int     `json:"rotation"`
}

func (m *Module) create(w http.ResponseWriter, r *http.Request, p *core.Principal) error {
	var req createReq
	if err := httpx.Decode(w, r, 0, &req); err != nil {
		return err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > 100 || !printable(name, 400) {
		return httpx.Invalid("name", "invalid")
	}
	scale := req.ScaleMode
	if scale == "" {
		scale = m.app.Settings.Get().DeviceDefaults.ScaleMode
	}
	if !validScaleMode(scale) {
		return httpx.Invalid("scaleMode", "invalid")
	}
	if !validRotation(req.Rotation) {
		return httpx.Invalid("rotation", "invalid")
	}
	zoneID, groupID := "", ""
	if req.ZoneID != nil {
		zoneID = strings.TrimSpace(*req.ZoneID)
	}
	if req.GroupID != nil {
		groupID = strings.TrimSpace(*req.GroupID)
	}
	pos := req.Position
	if pos <= 0 {
		pos = 1
	}
	if err := m.checkZoneAndGroup(r.Context(), zoneID, groupID); err != nil {
		return err
	}
	id := ids.New()
	token := ids.Token(32)
	now := ts(time.Now())
	err := m.app.DB.Tx(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), `INSERT INTO web_displays(id, name, zone_id, group_id, position, scale_mode, rotation, blackout, token_hash, created_at, updated_at)
			VALUES (?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, ?, ?, 0, ?, ?, ?)`,
			id, name, zoneID, groupID, pos, scale, req.Rotation, hashToken(token), now, now); err != nil {
			return err
		}
		return core.Audit(r.Context(), tx, p, clientIP(r), core.AuditEntry{
			Action: "web_display.created", ObjectType: "web_display", ObjectID: id, ObjectName: name, ZoneID: zoneID,
			New: map[string]any{"name": name, "zoneId": zoneID, "scaleMode": scale, "rotation": req.Rotation},
		})
	})
	if err != nil {
		return err
	}
	row, err := m.loadByID(r.Context(), m.app.DB.R, id)
	if err != nil || row == nil {
		return httpx.ErrInternal.Wrap(err)
	}
	m.app.Bus.Publish(core.Event{Topic: core.TopicDevices, Kind: devices.EvUpdated, ID: id, ZoneID: zoneID, Data: map[string]any{"kind": "web_display"}})
	return httpx.OK(w, map[string]any{
		"webDisplay": m.toView(row),
		"token":      token,
		"url":        displayURL(r, token),
	})
}

type patchReq struct {
	Name      *string `json:"name"`
	ZoneID    *string `json:"zoneId"`
	GroupID   *string `json:"groupId"`
	Position  *int    `json:"position"`
	ScaleMode *string `json:"scaleMode"`
	Rotation  *int    `json:"rotation"`
	Blackout  *bool   `json:"blackout"`
}

func (m *Module) patch(w http.ResponseWriter, r *http.Request, p *core.Principal) error {
	id := r.PathValue("id")
	cur, err := m.loadByID(r.Context(), m.app.DB.R, id)
	if err != nil {
		return err
	}
	if cur == nil {
		return httpx.ErrNotFound
	}
	if p.Restricted() && (cur.ZoneID == "" || !p.CanEditZone(cur.ZoneID)) {
		return httpx.ErrForbidden
	}
	var req patchReq
	if err := httpx.Decode(w, r, 0, &req); err != nil {
		return err
	}
	name, zoneID, groupID := cur.Name, cur.ZoneID, cur.GroupID
	pos, scale, rot, blackout := cur.Position, cur.ScaleMode, cur.Rotation, cur.Blackout
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
		if name == "" || utf8.RuneCountInString(name) > 100 || !printable(name, 400) {
			return httpx.Invalid("name", "invalid")
		}
	}
	if req.ZoneID != nil {
		if p.Restricted() && strings.TrimSpace(*req.ZoneID) != cur.ZoneID {
			return httpx.ErrForbidden
		}
		zoneID = strings.TrimSpace(*req.ZoneID)
		if zoneID != cur.ZoneID && req.GroupID == nil {
			groupID = ""
		}
	}
	if req.GroupID != nil {
		groupID = strings.TrimSpace(*req.GroupID)
	}
	if req.Position != nil {
		if *req.Position < 1 || *req.Position > contracts.MaxPlaylistScreens {
			return httpx.Invalid("position", "invalid")
		}
		pos = *req.Position
	}
	if req.ScaleMode != nil {
		if !validScaleMode(*req.ScaleMode) {
			return httpx.Invalid("scaleMode", "invalid")
		}
		scale = *req.ScaleMode
	}
	if req.Rotation != nil {
		if !validRotation(*req.Rotation) {
			return httpx.Invalid("rotation", "invalid")
		}
		rot = *req.Rotation
	}
	if req.Blackout != nil {
		blackout = *req.Blackout
	}
	if err := m.checkZoneAndGroup(r.Context(), zoneID, groupID); err != nil {
		return err
	}
	now := ts(time.Now())
	err = m.app.DB.Tx(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), `UPDATE web_displays SET name = ?, zone_id = NULLIF(?, ''), group_id = NULLIF(?, ''),
			position = ?, scale_mode = ?, rotation = ?, blackout = ?, updated_at = ? WHERE id = ?`,
			name, zoneID, groupID, pos, scale, rot, boolToInt(blackout), now, id); err != nil {
			return err
		}
		return core.Audit(r.Context(), tx, p, clientIP(r), core.AuditEntry{
			Action: "web_display.updated", ObjectType: "web_display", ObjectID: id, ObjectName: name, ZoneID: zoneID,
		})
	})
	if err != nil {
		return err
	}
	row, err := m.loadByID(r.Context(), m.app.DB.R, id)
	if err != nil || row == nil {
		return httpx.ErrInternal.Wrap(err)
	}
	m.hub.setZone(id, row.ZoneID)
	m.hub.notifyDisplay(id, map[string]any{"topic": "display", "kind": "updated"})
	m.app.Bus.Publish(core.Event{Topic: core.TopicDevices, Kind: devices.EvUpdated, ID: id, ZoneID: row.ZoneID, Data: map[string]any{"kind": "web_display"}})
	return httpx.OK(w, m.toView(row))
}

func (m *Module) rotateToken(w http.ResponseWriter, r *http.Request, p *core.Principal) error {
	id := r.PathValue("id")
	cur, err := m.loadByID(r.Context(), m.app.DB.R, id)
	if err != nil {
		return err
	}
	if cur == nil {
		return httpx.ErrNotFound
	}
	token := ids.Token(32)
	now := ts(time.Now())
	err = m.app.DB.Tx(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), `UPDATE web_displays SET token_hash = ?, updated_at = ? WHERE id = ?`,
			hashToken(token), now, id); err != nil {
			return err
		}
		return core.Audit(r.Context(), tx, p, clientIP(r), core.AuditEntry{
			Action: "web_display.token_rotated", ObjectType: "web_display", ObjectID: id, ObjectName: cur.Name, ZoneID: cur.ZoneID,
		})
	})
	if err != nil {
		return err
	}
	m.hub.revoke(id)
	row, _ := m.loadByID(r.Context(), m.app.DB.R, id)
	return httpx.OK(w, map[string]any{
		"webDisplay": m.toView(row),
		"token":      token,
		"url":        displayURL(r, token),
	})
}

func (m *Module) reloadDisplay(w http.ResponseWriter, r *http.Request, p *core.Principal) error {
	id := r.PathValue("id")
	cur, err := m.loadByID(r.Context(), m.app.DB.R, id)
	if err != nil {
		return err
	}
	if cur == nil {
		return httpx.ErrNotFound
	}
	if p.Restricted() && (cur.ZoneID == "" || !p.CanEditZone(cur.ZoneID)) {
		return httpx.ErrForbidden
	}
	m.hub.notifyDisplay(id, map[string]any{"topic": "cmd", "kind": "reload"})
	return httpx.NoContent(w)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request, p *core.Principal) error {
	id := r.PathValue("id")
	var name, zoneID string
	err := m.app.DB.Tx(r.Context(), func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(r.Context(), `SELECT name, COALESCE(zone_id, '') FROM web_displays WHERE id = ?`, id).Scan(&name, &zoneID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return httpx.ErrNotFound
			}
			return err
		}
		if _, err := tx.ExecContext(r.Context(), `DELETE FROM web_displays WHERE id = ?`, id); err != nil {
			return err
		}
		return core.Audit(r.Context(), tx, p, clientIP(r), core.AuditEntry{
			Action: "web_display.deleted", ObjectType: "web_display", ObjectID: id, ObjectName: name, ZoneID: zoneID,
		})
	})
	if err != nil {
		return err
	}
	m.hub.revoke(id)
	m.app.Bus.Publish(core.Event{Topic: core.TopicDevices, Kind: devices.EvDeleted, ID: id, ZoneID: zoneID, Data: map[string]any{"kind": "web_display"}})
	return httpx.NoContent(w)
}

func (m *Module) checkZoneAndGroup(ctx context.Context, zoneID, groupID string) error {
	if zoneID != "" {
		var n int
		if err := m.app.DB.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM zones WHERE id = ?`, zoneID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return httpx.Invalid("zoneId", "unknown_zone")
		}
	}
	if groupID != "" {
		if zoneID == "" {
			return httpx.Invalid("groupId", "no_zone")
		}
		var n int
		if err := m.app.DB.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM display_groups WHERE id = ? AND zone_id = ?`, groupID, zoneID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return httpx.Invalid("groupId", "unknown_group")
		}
	}
	return nil
}

func displayURL(r *http.Request, token string) string {
	scheme := "https"
	if r.TLS == nil && !(os.Getenv("OS_TRUST_PROXY") == "1" && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")) {
		scheme = "http"
	}
	return scheme + "://" + r.Host + "/display?token=" + token
}

// ---------------------------------------------------------------- TV browser API

func (m *Module) authDisplay(r *http.Request) (*Row, error) {
	tok := extractToken(r)
	if tok == "" {
		return nil, httpx.ErrUnauthorized
	}
	row, err := m.loadByToken(r.Context(), tok)
	if err != nil {
		return nil, httpx.ErrInternal.Wrap(err)
	}
	if row == nil {
		return nil, httpx.ErrUnauthorized
	}
	return row, nil
}

// createSession exchanges a display token for a 1-year HttpOnly cookie so <img>, <video>,
// @font-face and WebSocket requests authenticate without putting tokens in asset URLs.
func (m *Module) createSession(w http.ResponseWriter, r *http.Request) error {
	tok := extractToken(r)
	if tok == "" {
		var body struct {
			Token string `json:"token"`
		}
		if err := httpx.Decode(w, r, 4096, &body); err != nil {
			return err
		}
		tok = strings.TrimSpace(body.Token)
	}
	row, err := m.loadByToken(r.Context(), tok)
	if err != nil {
		return err
	}
	if row == nil {
		clearDisplayCookie(w, r)
		return httpx.ErrUnauthorized
	}
	setDisplayCookie(w, r, tok)
	return httpx.OK(w, map[string]any{"ok": true, "displayId": row.ID})
}

type displayMeta struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ZoneID    string `json:"zoneId,omitempty"`
	ZoneName  string `json:"zoneName,omitempty"`
	GroupID   string `json:"groupId,omitempty"`
	Position  int    `json:"position"`
	ScaleMode string `json:"scaleMode"`
	Rotation  int    `json:"rotation"`
	Blackout  bool   `json:"blackout"`
}

// displayState returns everything the browser display needs to render right now.
func (m *Module) displayState(w http.ResponseWriter, r *http.Request) error {
	row, err := m.authDisplay(r)
	if err != nil {
		return err
	}
	// If token arrived via query param, also refresh the HttpOnly cookie automatically.
	if r.URL.Query().Get("token") != "" {
		setDisplayCookie(w, r, r.URL.Query().Get("token"))
	}
	m.recordSeen(row.ID, false)

	now := time.Now()
	loc := m.app.Settings.Location()
	meta := displayMeta{
		ID: row.ID, Name: row.Name, ZoneID: row.ZoneID, ZoneName: row.ZoneName,
		GroupID: row.GroupID, Position: row.Position, ScaleMode: row.ScaleMode,
		Rotation: row.Rotation, Blackout: row.Blackout,
	}
	if row.ZoneID == "" {
		return httpx.OK(w, map[string]any{
			"display":    meta,
			"serverTime": now.UTC().Format(time.RFC3339Nano),
			"timezone":   loc.String(),
			"noZone":     true,
		})
	}

	snap, err := zoneeval.Evaluate(r.Context(), m.app.DB, m.builder, row.ZoneID, zoneeval.Options{
		At:       now,
		Location: loc,
	})
	if errors.Is(err, zoneeval.ErrZoneNotFound) {
		return httpx.OK(w, map[string]any{
			"display":    meta,
			"serverTime": now.UTC().Format(time.RFC3339Nano),
			"timezone":   loc.String(),
			"noZone":     true,
		})
	}
	if err != nil {
		return err
	}
	// Cache the manifest's blob SHAs immediately so fresh uploads/publishes never 404.
	m.hub.recordZoneBlobs(row.ZoneID, snap.Manifest.BlobHashes())

	res := snap.EvalGroup(row.GroupID)
	since := ""
	if res.Since != nil {
		since = res.Since.In(loc).Format(time.RFC3339Nano)
	}
	return httpx.OK(w, map[string]any{
		"display":    meta,
		"zoneState":  snap.ZoneState,
		"at":         snap.At.In(loc).Format(time.RFC3339),
		"timezone":   loc.String(),
		"serverTime": now.UTC().Format(time.RFC3339Nano),
		"manifest":   snap.Manifest,
		"live":       snap.Live,
		"prices":     snap.Prices,
		"ticker":     snap.Ticker,
		"images":     snap.Images,
		"screen": map[string]any{
			"kind":       res.Kind,
			"playlistId": res.PlaylistID,
			"ruleId":     res.RuleID,
			"since":      since,
			"position":   row.Position,
			"items":      res.Items,
		},
	})
}

// serveWS handles GET /api/v1/display/ws.
// Multiple concurrent connections per display are allowed so an extra tab never kicks a TV offline.
func (m *Module) serveWS(w http.ResponseWriter, r *http.Request) error {
	row, err := m.authDisplay(r)
	if err != nil {
		return err
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return nil
	}
	ws.SetReadLimit(4096)
	c := newWSConn(row.ID, row.ZoneID, ws)
	first := m.hub.add(c)
	m.recordSeen(row.ID, first)
	if first {
		m.app.Bus.Publish(core.Event{Topic: core.TopicDevices, Kind: devices.EvOnline, ID: row.ID, ZoneID: row.ZoneID, Data: map[string]any{"kind": "web_display"}})
	}

	c.enqueue(mustJSON(map[string]any{
		"topic":      "hello",
		"displayId":  row.ID,
		"serverTime": time.Now().UTC().Format(time.RFC3339Nano),
	}))
	go m.pumpWS(c)
	return nil
}

func (m *Module) pumpWS(c *wsConn) {
	ctx, cancel := context.WithCancel(m.baseCtx())
	defer func() {
		cancel()
		last := m.hub.remove(c)
		m.recordSeen(c.displayID, last)
		if last {
			m.app.Bus.Publish(core.Event{Topic: core.TopicDevices, Kind: devices.EvOffline, ID: c.displayID, ZoneID: c.zone(), Data: map[string]any{"kind": "web_display"}})
		}
		c.closeWith(websocket.StatusNormalClosure, "")
	}()
	go func() {
		for {
			if _, _, err := c.ws.Read(ctx); err != nil {
				cancel()
				return
			}
		}
	}()
	ping := time.NewTicker(m.PingInterval)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			if m.baseCtx().Err() != nil {
				c.closeWith(websocket.StatusGoingAway, "server shutdown")
			}
			return
		case b, ok := <-c.send:
			if !ok {
				return
			}
			wctx, done := context.WithTimeout(ctx, 10*time.Second)
			err := c.ws.Write(wctx, websocket.MessageText, b)
			done()
			if err != nil {
				return
			}
		case <-ping.C:
			pctx, done := context.WithTimeout(ctx, 10*time.Second)
			err := c.ws.Ping(pctx)
			done()
			if err != nil {
				return
			}
			m.recordSeen(c.displayID, false)
		}
	}
}

// serveBlob serves GET /api/v1/display/blobs/{sha256} with Range support (images, video,
// audio, custom fonts), strictly limited to blobs belonging to the display's zone.
func (m *Module) serveBlob(w http.ResponseWriter, r *http.Request) error {
	row, err := m.authDisplay(r)
	if err != nil {
		return err
	}
	sha := r.PathValue("sha256")
	if !deploy.ValidSHA256(sha) || row.ZoneID == "" {
		return httpx.ErrNotFound
	}
	var mimeType string
	err = m.app.DB.R.QueryRowContext(r.Context(), `SELECT b.mime FROM deployment_blobs db
		JOIN deployments d ON d.id = db.deployment_id
		JOIN blobs b ON b.sha256 = db.sha256
		WHERE db.sha256 = ? AND d.zone_id = ? LIMIT 1`, sha, row.ZoneID).Scan(&mimeType)
	if errors.Is(err, sql.ErrNoRows) {
		if !m.hub.hasZoneBlob(row.ZoneID, sha) {
			return httpx.ErrNotFound
		}
		err = m.app.DB.R.QueryRowContext(r.Context(), `SELECT mime FROM blobs WHERE sha256 = ?`, sha).Scan(&mimeType)
		if errors.Is(err, sql.ErrNoRows) {
			return httpx.ErrNotFound
		}
	}
	if err != nil {
		return err
	}
	f, err := os.Open(deploy.BlobPath(m.app.Cfg.DataDir, sha))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return httpx.ErrNotFound
		}
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", mimeType)
	h.Set("ETag", `"`+sha+`"`)
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", fi.ModTime(), f)
	return nil
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"opensignage/internal/server/devices/deploy"
	"opensignage/internal/server/webdisplays"
)

func TestWebDisplaysDirectLifecycleAndSecurity(t *testing.T) {
	e := catSetup(t)
	c := e.admin
	// Start the webdisplays background runner (newTestServer does not call srv.Run).
	bgCtx, bgCancel := context.WithCancel(context.Background())
	t.Cleanup(bgCancel)
	for _, mod := range e.srv.modules {
		if wd, ok := mod.(*webdisplays.Module); ok {
			go wd.Run(bgCtx)
		}
	}
	time.Sleep(25 * time.Millisecond)
	zBar := e.zone("Bar")
	zOther := e.zone("Terrace")
	cat := e.category("Drinks", "")
	cola := e.product("Cola", cat, 300)

	// Publish a minimal playlist + default schedule for Bar.
	pl := asStr(e.expect(c, "POST", "/api/v1/playlists", map[string]any{"name": "Main"}, 200, "")["id"])
	e.expect(c, "POST", "/api/v1/playlists/"+pl+"/publish", nil, 200, "")
	e.expect(c, "POST", "/api/v1/schedules", map[string]any{"name": "Default", "scope": "default", "zoneId": zBar, "playlistId": pl, "prices": []any{}}, 200, "")

	// Direct-link creation returns display + token + url once.
	created := e.expect(c, "POST", "/api/v1/web-displays", map[string]any{
		"name": "Bar TV", "zoneId": zBar, "scaleMode": "cover", "rotation": 90,
	}, 200, "")
	tok := asStr(created["token"])
	wd := asMap(created["webDisplay"])
	wdID := asStr(wd["id"])
	if tok == "" || !strings.Contains(asStr(created["url"]), "/display?token="+tok) {
		t.Fatalf("unexpected create response: %v", created)
	}
	if wd["scaleMode"] != "cover" || asNum(wd["rotation"]) != 90 || wd["kind"] != "web_display" {
		t.Fatalf("unexpected webDisplay: %v", wd)
	}

	// Anonymous HTTP client (no admin cookie!).
	tvHTTP := e.ts.Client()

	// Invalid token rejected with 401.
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/v1/display/state?token=badtoken", nil)
	resp, err := tvHTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("expected 401 for bad token, got %d", resp.StatusCode)
	}

	// Valid token returns full zone snapshot + sets HttpOnly os_display cookie.
	req, _ = http.NewRequest("GET", e.ts.URL+"/api/v1/display/state?token="+tok, nil)
	resp, err = tvHTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("display state: %d %s", resp.StatusCode, body)
	}
	var cookie *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == webdisplays.CookieName {
			cookie = ck
		}
	}
	if cookie == nil || !cookie.HttpOnly {
		t.Fatalf("expected HttpOnly %s cookie, got %+v", webdisplays.CookieName, resp.Cookies())
	}
	var state map[string]any
	if err := json.Unmarshal(body, &state); err != nil {
		t.Fatal(err)
	}
	if asMap(state["display"])["id"] != wdID || asMap(state["screen"])["playlistId"] != pl {
		t.Fatalf("unexpected display state: %v", state)
	}

	// Cookie auth works without ?token=.
	req, _ = http.NewRequest("GET", e.ts.URL+"/api/v1/display/state", nil)
	req.AddCookie(cookie)
	resp, err = tvHTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 using cookie auth, got %d", resp.StatusCode)
	}

	// Display token MUST NOT access admin routes.
	req, _ = http.NewRequest("GET", e.ts.URL+"/api/v1/web-displays", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.AddCookie(cookie)
	resp, err = tvHTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("display token must not access admin routes, got %d", resp.StatusCode)
	}

	// Zone-scoped blob access: Bar blob allowed (200), Terrace blob blocked (404).
	putBlob := func(zoneID string, data []byte) string {
		sum := sha256.Sum256(data)
		sha := hex.EncodeToString(sum[:])
		p := deploy.BlobPath(e.srv.App.Cfg.DataDir, sha)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := e.srv.App.DB.W.Exec(`INSERT OR IGNORE INTO blobs(sha256, size, mime, created_at) VALUES (?, ?, 'text/plain', '2026-01-01T00:00:00Z')`, sha, len(data))
		if err != nil {
			t.Fatal(err)
		}
		depID := "dep-" + zoneID
		_, err = e.srv.App.DB.W.Exec(`INSERT OR IGNORE INTO deployments(id, zone_id, hash, manifest, built_at) VALUES (?, ?, 'h', '{}', '2026-01-01T00:00:00Z')`, depID, zoneID)
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.srv.App.DB.W.Exec(`INSERT OR IGNORE INTO deployment_blobs(deployment_id, sha256) VALUES (?, ?)`, depID, sha)
		if err != nil {
			t.Fatal(err)
		}
		return sha
	}
	barBlob := putBlob(zBar, []byte("hello-bar-blob"))
	otherBlob := putBlob(zOther, []byte("secret-other-zone"))

	req, _ = http.NewRequest("GET", e.ts.URL+"/api/v1/display/blobs/"+barBlob, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Range", "bytes=0-4")
	resp, err = tvHTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 206 || string(part) != "hello" {
		t.Fatalf("expected 206 Range 'hello', got %d %q", resp.StatusCode, part)
	}

	req, _ = http.NewRequest("GET", e.ts.URL+"/api/v1/display/blobs/"+otherBlob, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = tvHTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("expected 404 for cross-zone blob, got %d", resp.StatusCode)
	}

	// WebSocket: two concurrent tabs stay connected simultaneously (no kick!).
	wsURL := "ws" + strings.TrimPrefix(e.ts.URL, "http") + "/api/v1/display/ws?token=" + tok
	if strings.HasPrefix(e.ts.URL, "https") {
		wsURL = "wss" + strings.TrimPrefix(e.ts.URL, "https") + "/api/v1/display/ws?token=" + tok
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	opts := &websocket.DialOptions{HTTPClient: tvHTTP}
	ws1, _, err := websocket.Dial(ctx, wsURL, opts)
	if err != nil {
		t.Fatalf("ws1 dial: %v", err)
	}
	defer ws1.CloseNow()
	ws2, _, err := websocket.Dial(ctx, wsURL, opts)
	if err != nil {
		t.Fatalf("ws2 dial: %v", err)
	}
	defer ws2.CloseNow()

	// Both receive hello.
	readMsg := func(conn *websocket.Conn) map[string]any {
		t.Helper()
		_, b, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("ws read: %v", err)
		}
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return m
	}
	if m := readMsg(ws1); m["topic"] != "hello" || m["serverTime"] == nil {
		t.Fatalf("ws1 hello: %v", m)
	}
	if m := readMsg(ws2); m["topic"] != "hello" {
		t.Fatalf("ws2 hello: %v", m)
	}

	// Admin list shows Online with 2 connections.
	listed := e.expect(c, "GET", "/api/v1/web-displays", nil, 200, "")
	first := asMap(asList(listed["webDisplays"])[0])
	if first["online"] != true || asNum(first["connections"]) != 2 {
		t.Fatalf("expected online=true connections=2, got %v", first)
	}

	// Toggling product SOLD_OUT pushes a live event to BOTH sockets.
	e.expect(c, "POST", "/api/v1/live/products/"+cola+"/status", map[string]any{"status": "SOLD_OUT", "zoneId": zBar}, 200, "")
	if m := readMsg(ws1); m["topic"] != "live" {
		t.Fatalf("ws1 expected live event, got %v", m)
	}
	if m := readMsg(ws2); m["topic"] != "live" {
		t.Fatalf("ws2 expected live event, got %v", m)
	}

	// Remote reload pushes cmd=reload.
	e.expect(c, "POST", "/api/v1/web-displays/"+wdID+"/reload", nil, 204, "")
	if m := readMsg(ws1); m["topic"] != "cmd" || m["kind"] != "reload" {
		t.Fatalf("ws1 expected reload cmd, got %v", m)
	}

	// Rotate token revokes old sockets with 4001 and invalidates old token.
	rotated := e.expect(c, "POST", "/api/v1/web-displays/"+wdID+"/rotate-token", nil, 200, "")
	newTok := asStr(rotated["token"])
	if newTok == "" || newTok == tok {
		t.Fatalf("expected new rotated token")
	}
	_, _, err = ws1.Read(ctx)
	if websocket.CloseStatus(err) != webdisplays.CloseRevoked {
		t.Fatalf("expected ws1 close 4001 revoked, got %v (status=%d)", err, websocket.CloseStatus(err))
	}
	req, _ = http.NewRequest("GET", e.ts.URL+"/api/v1/display/state?token="+tok, nil)
	resp, err = tvHTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("old token should be 401 after rotation, got %d", resp.StatusCode)
	}

	// Delete display cleans up.
	e.expect(c, "DELETE", "/api/v1/web-displays/"+wdID, nil, 204, "")
	empty := e.expect(c, "GET", "/api/v1/web-displays", nil, 200, "")
	if len(asList(empty["webDisplays"])) != 0 {
		t.Fatalf("expected empty list after delete, got %v", empty)
	}
}

func TestWebDisplayUnifiedPINAutoDetection(t *testing.T) {
	e := catSetup(t)
	c := e.admin
	// Start the webdisplays background runner (newTestServer does not call srv.Run).
	bgCtx, bgCancel := context.WithCancel(context.Background())
	t.Cleanup(bgCancel)
	for _, mod := range e.srv.modules {
		if wd, ok := mod.(*webdisplays.Module); ok {
			go wd.Run(bgCtx)
		}
	}
	time.Sleep(25 * time.Millisecond)
	zBar := e.zone("Bar")
	tvHTTP := e.ts.Client()

	// 1. Browser requests a 6-digit PIN (no login needed).
	postJSON := func(path string, v any) map[string]any {
		b, _ := json.Marshal(v)
		resp, err := tvHTTP.Post(e.ts.URL+path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode != 200 {
			t.Fatalf("POST %s: %d %v", path, resp.StatusCode, out)
		}
		return out
	}
	pr := postJSON("/api/v1/display/pair/request", map[string]any{"clientId": "tv-living-room", "userAgent": "Mozilla/5.0 (SMART-TV; LINUX; Tizen 7.0)"})
	pairID := asStr(pr["pairingId"])
	pin := asStr(pr["pin"])
	secret := asStr(pr["secret"])
	if len(pin) != 6 || secret == "" {
		t.Fatalf("invalid pair response: %v", pr)
	}

	// Repeating request for same client_id reuses the same PIN.
	pr2 := postJSON("/api/v1/display/pair/request", map[string]any{"clientId": "tv-living-room", "userAgent": "Mozilla/5.0 (SMART-TV; LINUX; Tizen 7.0)"})
	if asStr(pr2["pin"]) != pin {
		t.Fatalf("expected PIN reuse, got %s vs %s", pr2["pin"], pin)
	}
	pairID = asStr(pr2["pairingId"])
	secret = asStr(pr2["secret"])

	// 2. Unified pairing list on /api/v1/devices/pairing includes the browser badged web_display.
	list := e.expect(c, "GET", "/api/v1/devices/pairing", nil, 200, "")
	reqs := asList(list["pairingRequests"])
	if len(reqs) != 1 || asMap(reqs[0])["kind"] != "web_display" || asMap(reqs[0])["hostname"] != "Samsung TV" {
		t.Fatalf("expected unified pairing list with Samsung TV web_display, got %v", reqs)
	}

	// 3. Unified claim on /api/v1/devices/claim auto-detects the PIN as web_display (no mode arg!).
	claimed := e.expect(c, "POST", "/api/v1/devices/claim", map[string]any{
		"pin": pin, "name": "Counter TV", "zoneId": zBar, "scaleMode": "contain",
	}, 200, "")
	if claimed["kind"] != "web_display" || asMap(claimed["webDisplay"])["name"] != "Counter TV" {
		t.Fatalf("expected auto-detected web_display claim, got %v", claimed)
	}

	// 4. Browser polls pair/status once → receives token; second poll does NOT leak token again.
	poll := func() map[string]any {
		resp, err := tvHTTP.Get(e.ts.URL + "/api/v1/display/pair/status?id=" + pairID + "&secret=" + secret)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	s1 := poll()
	if s1["state"] != "claimed" || asStr(s1["token"]) == "" {
		t.Fatalf("first poll expected token, got %v", s1)
	}
	s2 := poll()
	if s2["state"] != "claimed" || asStr(s2["token"]) != "" {
		t.Fatalf("second poll must not return token again, got %v", s2)
	}

	// 5. Token immediately works for /api/v1/display/state.
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/v1/display/state", nil)
	req.Header.Set("Authorization", "Bearer "+asStr(s1["token"]))
	resp, err := tvHTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 with claimed token, got %d", resp.StatusCode)
	}

	// 6. Dismissing a web display pairing works through unified DELETE /api/v1/devices/pairing/{id}.
	pr3 := postJSON("/api/v1/display/pair/request", map[string]any{"clientId": "tablet-2"})
	e.expect(c, "DELETE", "/api/v1/devices/pairing/"+asStr(pr3["pairingId"]), nil, 204, "")
	afterDismiss := e.expect(c, "GET", "/api/v1/devices/pairing", nil, 200, "")
	if len(asList(afterDismiss["pairingRequests"])) != 0 {
		t.Fatalf("expected empty pairing list after dismiss, got %v", afterDismiss)
	}
}

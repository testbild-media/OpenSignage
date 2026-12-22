package webdisplays

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"opensignage/internal/server/devices/deploy"
)

const (
	// CookieName is the long-lived HttpOnly cookie storing a display's auth token.
	CookieName    = "os_display"
	cookieMaxAge  = 365 * 24 * 60 * 60 // 1 year
	pairingMaxAge = 24 * time.Hour
	seenThrottle  = 5 * time.Minute
)

// Row represents a row in web_displays joined with its zone and group names.
type Row struct {
	ID         string
	Name       string
	ZoneID     string
	ZoneName   string
	GroupID    string
	GroupName  string
	Position   int
	ScaleMode  string
	Rotation   int
	Blackout   bool
	tokenHash  string
	LastSeenAt string
	CreatedAt  string
	UpdatedAt  string
}

// View is the API representation of a web display.
type View struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"` // always "web_display"
	Name        string  `json:"name"`
	ZoneID      *string `json:"zoneId"`
	ZoneName    string  `json:"zoneName"`
	GroupID     *string `json:"groupId"`
	GroupName   string  `json:"groupName"`
	Position    int     `json:"position"`
	ScaleMode   string  `json:"scaleMode"`
	Rotation    int     `json:"rotation"`
	Blackout    bool    `json:"blackout"`
	Online      bool    `json:"online"`
	Connections int     `json:"connections"`
	LastSeenAt  *string `json:"lastSeenAt"`
	CreatedAt   string  `json:"createdAt"`
	UpdatedAt   string  `json:"updatedAt"`
}

const selectSQL = `SELECT wd.id, wd.name, COALESCE(wd.zone_id, ''), COALESCE(z.name, ''),
	COALESCE(wd.group_id, ''), COALESCE(g.name, ''), COALESCE(wd.position, 1),
	wd.scale_mode, wd.rotation, wd.blackout, wd.token_hash,
	COALESCE(wd.last_seen_at, ''), wd.created_at, wd.updated_at
	FROM web_displays wd
	LEFT JOIN zones z ON z.id = wd.zone_id
	LEFT JOIN display_groups g ON g.id = wd.group_id`

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func scanRows(rows *sql.Rows) ([]*Row, error) {
	defer rows.Close()
	var out []*Row
	for rows.Next() {
		var r Row
		var bo int
		if err := rows.Scan(&r.ID, &r.Name, &r.ZoneID, &r.ZoneName, &r.GroupID, &r.GroupName, &r.Position,
			&r.ScaleMode, &r.Rotation, &bo, &r.tokenHash, &r.LastSeenAt, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Blackout = bo != 0
		if r.Position <= 0 {
			r.Position = 1
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

func (m *Module) loadByID(ctx context.Context, q querier, id string) (*Row, error) {
	rows, err := q.QueryContext(ctx, selectSQL+` WHERE wd.id = ?`, id)
	if err != nil {
		return nil, err
	}
	list, err := scanRows(rows)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func (m *Module) loadByToken(ctx context.Context, tok string) (*Row, error) {
	if tok == "" || len(tok) > 256 {
		return nil, nil
	}
	h := hashToken(tok)
	rows, err := m.app.DB.R.QueryContext(ctx, selectSQL+` WHERE wd.token_hash = ?`, h)
	if err != nil {
		return nil, err
	}
	list, err := scanRows(rows)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func (m *Module) toView(r *Row) View {
	online, conns := m.hub.status(r.ID)
	return View{
		ID:          r.ID,
		Kind:        "web_display",
		Name:        r.Name,
		ZoneID:      strPtr(r.ZoneID),
		ZoneName:    r.ZoneName,
		GroupID:     strPtr(r.GroupID),
		GroupName:   r.GroupName,
		Position:    r.Position,
		ScaleMode:   r.ScaleMode,
		Rotation:    r.Rotation,
		Blackout:    r.Blackout,
		Online:      online,
		Connections: conns,
		LastSeenAt:  strPtr(r.LastSeenAt),
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}

func hashToken(tok string) string {
	s := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(s[:])
}

// extractToken reads the display credential from Authorization Bearer header,
// ?token= query parameter, or the HttpOnly os_display cookie.
func extractToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		if t := strings.TrimSpace(h[7:]); t != "" {
			return t
		}
	}
	if t := strings.TrimSpace(r.URL.Query().Get("token")); t != "" {
		return t
	}
	if c, err := r.Cookie(CookieName); err == nil {
		if t := strings.TrimSpace(c.Value); t != "" {
			return t
		}
	}
	return ""
}

func setDisplayCookie(w http.ResponseWriter, r *http.Request, tok string) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    tok,
		Path:     "/",
		MaxAge:   cookieMaxAge,
		HttpOnly: true,
		Secure:   r.TLS != nil || (os.Getenv("OS_TRUST_PROXY") == "1" && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")),
		SameSite: http.SameSiteLaxMode,
	})
}

func clearDisplayCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   r.TLS != nil || (os.Getenv("OS_TRUST_PROXY") == "1" && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")),
		SameSite: http.SameSiteLaxMode,
	})
}

// clientIP returns the client IP; when OS_TRUST_PROXY=1 it honours X-Forwarded-For / X-Real-IP.
func clientIP(r *http.Request) string {
	if os.Getenv("OS_TRUST_PROXY") == "1" {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			first, _, _ := strings.Cut(xff, ",")
			if ip := strings.TrimSpace(first); ip != "" {
				return ip
			}
		}
		if rip := strings.TrimSpace(r.Header.Get("X-Real-IP")); rip != "" {
			return rip
		}
	}
	host := r.RemoteAddr
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	return strings.Trim(host, "[]")
}

func validScaleMode(s string) bool { return s == "contain" || s == "cover" || s == "none" }
func validRotation(n int) bool     { return n == 0 || n == 90 || n == 180 || n == 270 }

func printable(s string, max int) bool {
	if len(s) > max || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func ts(t time.Time) string { return t.UTC().Format(deploy.TimeFormat) }

func parseTS(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return t, err == nil
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ipLimiter is a bounded fixed-window request counter per client IP.
type ipLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	max    int
	m      map[string]*ipWindow
}

type ipWindow struct {
	start time.Time
	n     int
}

func newIPLimiter(limit int, window time.Duration, max int) *ipLimiter {
	return &ipLimiter{limit: limit, window: window, max: max, m: map[string]*ipWindow{}}
}

func (l *ipLimiter) allow(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.m[ip]
	if w == nil || now.Sub(w.start) >= l.window {
		if w == nil && len(l.m) >= l.max {
			for k, v := range l.m {
				if now.Sub(v.start) >= l.window {
					delete(l.m, k)
				}
			}
			if len(l.m) >= l.max {
				return false
			}
		}
		l.m[ip] = &ipWindow{start: now, n: 1}
		return true
	}
	w.n++
	return w.n <= l.limit
}

var errNoRow = errors.New("not found")

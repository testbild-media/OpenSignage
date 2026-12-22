// Package webdisplays implements browser-only TV displays (/display): PIN pairing
// (unified with agent devices via devices.ExtraPairingProvider), direct shareable URLs,
// triple-tier auth (HttpOnly cookie / Bearer / query token), zone-scoped immutable blob
// serving, and resilient live WebSocket notifications.
package webdisplays

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"opensignage/internal/server/core"
	"opensignage/internal/server/devices"
	"opensignage/internal/server/devices/deploy"
)

// Module is the web displays module.
type Module struct {
	app     *core.App
	log     *slog.Logger
	hub     *hub
	builder *deploy.Builder
	pairRL  *ipLimiter

	mu   sync.Mutex
	base context.Context

	PingInterval     time.Duration
	MaxOpenPairings  int
	MaxPairingsPerIP int
}

// New creates the module.
func New(a *core.App) *Module {
	log := a.Log
	if log == nil {
		log = slog.Default()
	}
	return &Module{
		app:              a,
		log:              log.With("module", "webdisplays"),
		hub:              newHub(),
		builder:          &deploy.Builder{DB: a.DB, DataDir: a.Cfg.DataDir, Log: log.With("module", "deploy")},
		pairRL:           newIPLimiter(30, time.Minute, 4096),
		PingInterval:     20 * time.Second,
		MaxOpenPairings:  500,
		MaxPairingsPerIP: 5,
	}
}

// Routes registers admin API routes and public (display-token-authenticated) TV endpoints,
// and plugs this module into devices for unified PIN auto-detection.
func (m *Module) Routes(rt *core.Router) {
	if dm := devices.For(m.app); dm != nil {
		dm.SetExtraPairing(m)
	}

	// Admin routes (session + CSRF + role checks)
	rt.Role("GET /api/v1/web-displays", core.RoleUser, m.list)
	rt.Role("POST /api/v1/web-displays", core.RoleOperator, m.create)
	rt.Scoped("PATCH /api/v1/web-displays/{id}", core.RoleOperator, m.patch)
	rt.Role("POST /api/v1/web-displays/{id}/rotate-token", core.RoleOperator, m.rotateToken)
	rt.Scoped("POST /api/v1/web-displays/{id}/reload", core.RoleOperator, m.reloadDisplay)
	rt.Role("DELETE /api/v1/web-displays/{id}", core.RoleOperator, m.remove)

	// TV browser routes (rate-limited pairing or display-token auth; zero admin access)
	rt.Public("POST /api/v1/display/pair/request", m.pairRequest)
	rt.Public("GET /api/v1/display/pair/status", m.pairStatus)
	rt.Public("POST /api/v1/display/session", m.createSession)
	rt.Public("GET /api/v1/display/state", m.displayState)
	rt.Public("GET /api/v1/display/ws", m.serveWS)
	rt.Public("GET /api/v1/display/blobs/{sha256}", m.serveBlob)
}

func (m *Module) baseCtx() context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.base == nil {
		return context.Background()
	}
	return m.base
}

// Run forwards relevant bus events to connected web displays and cleans up expired pairings.
func (m *Module) Run(ctx context.Context) {
	m.mu.Lock()
	m.base = ctx
	m.mu.Unlock()

	sub := m.app.Bus.Subscribe(256)
	defer sub.Close()
	cleanup := time.NewTicker(time.Minute)
	defer cleanup.Stop()

	for {
		select {
		case <-ctx.Done():
			m.hub.closeAll(1001, "server shutdown")
			return
		case <-cleanup.C:
			_, _ = m.app.DB.W.ExecContext(ctx, `DELETE FROM web_display_pairings WHERE expires_at <= ?`, ts(time.Now()))
		case ev := <-sub.C:
			if sub.TakeOverflow() {
				m.hub.notifyZone("", map[string]any{"topic": "resync"})
				continue
			}
			switch ev.Topic {
			case core.TopicLive:
				if ev.Kind == "pushed" {
					continue // devices already emitted the final state
				}
				m.hub.notifyZone(ev.ZoneID, map[string]any{"topic": ev.Topic, "kind": ev.Kind})
			case core.TopicProducts, core.TopicContent, core.TopicSettings:
				m.hub.notifyZone("", map[string]any{"topic": ev.Topic, "kind": ev.Kind})
			case core.TopicZones:
				m.hub.notifyZone(ev.ZoneID, map[string]any{"topic": ev.Topic, "kind": ev.Kind})
			}
		}
	}
}

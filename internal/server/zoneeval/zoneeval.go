// Package zoneeval builds and evaluates a zone's deployment manifest, live state and
// schedule at a given moment. Shared by the admin zone preview and browser web displays
// so both always match the agent player's playback logic.
package zoneeval

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"opensignage/internal/common/version"
	"opensignage/internal/contracts"
	"opensignage/internal/schedule"
	"opensignage/internal/server/db"
	"opensignage/internal/server/devices/deploy"
	"opensignage/internal/server/devices/live"
)

// ErrZoneNotFound is returned when the requested zone does not exist.
var ErrZoneNotFound = errors.New("zone not found")

// Ticker is the active schedule ticker overlay with resolved template.
type Ticker struct {
	Text     string                   `json:"text"`
	Template contracts.TickerTemplate `json:"template"`
	RuleID   string                   `json:"ruleId"`
}

// ActiveRule summarises a schedule rule active at the evaluated moment.
type ActiveRule struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Scope string `json:"scope"`
}

// Snapshot holds everything needed to render any screen of a zone at a moment in time.
type Snapshot struct {
	ZoneID      string
	ZoneName    string
	ZoneState   string // OPEN | CLOSED (real or overridden)
	ClosedSince time.Time
	At          time.Time
	Location    *time.Location
	Manifest    *contracts.Manifest
	Live        *contracts.LiveState
	Prices      map[string]contracts.Money
	Ticker      *Ticker
	Images      map[string]string
	ActiveRules []ActiveRule
	Deployment  schedule.Deployment
	// Tracks maps playlist id -> screen count (for multi-screen menu walls).
	Tracks map[string]int
}

// Options configures Evaluate.
type Options struct {
	// At is the instant to evaluate (zero = time.Now()).
	At time.Time
	// StateOverride forces OPEN or CLOSED when non-empty.
	StateOverride string
	// Location is the server time zone (nil = time.UTC).
	Location *time.Location
}

// Evaluate builds the current manifest and live state for zoneID and evaluates schedule
// rules at opts.At.
func Evaluate(ctx context.Context, d *db.DB, builder *deploy.Builder, zoneID string, opts Options) (*Snapshot, error) {
	loc := opts.Location
	if loc == nil {
		loc = time.UTC
	}
	at := opts.At
	if at.IsZero() {
		at = time.Now()
	}
	var name, state, changedAt string
	err := d.R.QueryRowContext(ctx, `SELECT name, state, COALESCE(state_changed_at, '') FROM zones WHERE id = ?`, zoneID).
		Scan(&name, &state, &changedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrZoneNotFound
	}
	if err != nil {
		return nil, err
	}
	var closedSince time.Time
	if changedAt != "" {
		closedSince, _ = time.Parse(time.RFC3339Nano, changedAt)
	}
	if opts.StateOverride != "" && opts.StateOverride != state {
		state, closedSince = opts.StateOverride, at
	}

	man, err := builder.Build(ctx, zoneID, loc.String(), version.Version)
	if errors.Is(err, deploy.ErrZoneNotFound) {
		return nil, ErrZoneNotFound
	}
	if err != nil {
		return nil, err
	}
	states, err := live.Compute(ctx, d.R, []string{zoneID}, time.Now())
	if err != nil {
		return nil, err
	}
	st := states[zoneID]
	if st == nil {
		return nil, ErrZoneNotFound
	}
	st.Zone.State = state

	dep, tracks := DeploymentFromManifest(zoneID, man)
	closed := state == contracts.ZoneClosed
	top := dep.Evaluate(schedule.Screen{GroupID: "", ZoneClosed: closed, ClosedSince: closedSince}, at, loc)

	prices := top.Prices
	if prices == nil {
		prices = map[string]contracts.Money{}
	}
	images := top.Images
	if images == nil {
		images = map[string]string{}
	}
	rules := make(map[string]contracts.Rule, len(man.Rules))
	for _, ru := range man.Rules {
		rules[ru.ID] = ru
	}
	active := make([]ActiveRule, 0, len(top.ActiveRuleIDs))
	for _, id := range top.ActiveRuleIDs {
		active = append(active, ActiveRule{ID: id, Name: rules[id].Name, Scope: rules[id].Scope})
	}
	var ticker *Ticker
	if t := top.Ticker; t != nil {
		tpl := contracts.DefaultTickerTemplate()
		if t.Template != nil {
			tpl = *t.Template
		}
		ticker = &Ticker{Text: t.Text, Template: tpl, RuleID: top.TickerRuleID}
	}

	return &Snapshot{
		ZoneID:      zoneID,
		ZoneName:    name,
		ZoneState:   state,
		ClosedSince: closedSince,
		At:          at,
		Location:    loc,
		Manifest:    man,
		Live:        st,
		Prices:      prices,
		Ticker:      ticker,
		Images:      images,
		ActiveRules: active,
		Deployment:  dep,
		Tracks:      tracks,
	}, nil
}

// EvalGroup evaluates the snapshot for a specific display group ("" = ungrouped).
func (s *Snapshot) EvalGroup(groupID string) schedule.Result {
	return s.Deployment.Evaluate(schedule.Screen{
		GroupID:     groupID,
		ZoneClosed:  s.ZoneState == contracts.ZoneClosed,
		ClosedSince: s.ClosedSince,
	}, s.At, s.Location)
}

// DeploymentFromManifest builds the schedule.Deployment index and playlist track counts
// from a built manifest.
func DeploymentFromManifest(zoneID string, man *contracts.Manifest) (schedule.Deployment, map[string]int) {
	dep := schedule.Deployment{
		ZoneID:           zoneID,
		Rules:            man.Rules,
		ClosedPlaylistID: man.ClosedPlaylistID,
		Groups:           man.Groups,
		Playlists:        map[string]bool{},
		Items:            map[string][]schedule.Item{},
	}
	tracks := map[string]int{}
	for _, raw := range man.Playlists {
		var pl struct {
			ID      string `json:"id"`
			Screens int    `json:"screens"`
			Items   []struct {
				ID     string            `json:"id"`
				Window *contracts.Window `json:"window"`
			} `json:"items"`
		}
		if json.Unmarshal(raw, &pl) == nil && pl.ID != "" {
			dep.Playlists[pl.ID] = true
			tracks[pl.ID] = pl.Screens
			items := make([]schedule.Item, 0, len(pl.Items))
			windowed := false
			for _, it := range pl.Items {
				items = append(items, schedule.Item{ID: it.ID, Window: it.Window})
				windowed = windowed || it.Window != nil
			}
			if windowed {
				dep.Items[pl.ID] = items
			}
		}
	}
	return dep, tracks
}

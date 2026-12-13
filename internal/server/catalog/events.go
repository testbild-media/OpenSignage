package catalog

// Events (ARCHITECTURE §5.4): one time window with several changes – e.g. zones 1–3 get
// playlist A, zone 4 playlist B with a ticker. Each change is stored as rules (one per zone,
// or one global rule for all zones) that share the event's window, name and switch, so
// screens, the zone preview and the overlap checks see ordinary rules. Rules of an event are
// written only here; the schedule page lists events and standalone rules as entries.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"opensignage/internal/common/ids"
	"opensignage/internal/contracts"
	"opensignage/internal/server/core"
	"opensignage/internal/server/db"
	"opensignage/internal/server/httpx"
	"opensignage/internal/server/modkit"
)

var errPartOfEvent = httpx.E(http.StatusConflict, "part_of_event", "the rule belongs to an event; change the event instead")

// scheduleEntry is one line of the schedule page: an event, or a standalone rule with a
// time window shown as an event with one change (Kind "rule", ID = the rule's id).
type scheduleEntry struct {
	Kind string `json:"kind"` // event | rule
	contracts.Event
	// Editable: the user may change every zone the entry changes.
	Editable bool `json:"editable"`
}

type eventReq struct {
	Revision int64                    `json:"revision"`
	Name     *string                  `json:"name"`
	Window   *contracts.Window        `json:"window"`
	Enabled  *bool                    `json:"enabled"`
	Changes  *[]contracts.EventChange `json:"changes"`
	// ReplaceRule turns a standalone rule into the new event (create only): the rule is
	// replaced in the same transaction and keeps its id for the first zone it still changes.
	ReplaceRule *struct {
		ID       string `json:"id"`
		Revision int64  `json:"revision"`
	} `json:"replaceRule"`
}

// apply sets the given fields; changes are cleaned like rule fields.
func (req *eventReq) apply(e *contracts.Event) error {
	if req.Name != nil {
		name, ok := modkit.CleanName(*req.Name, contracts.MaxRuleNameRunes)
		if !ok && name != "" {
			return httpx.Invalid("name", "too_long")
		}
		e.Name = name
	}
	if req.Window != nil {
		e.Window = *req.Window
		e.Window.Days = append([]int(nil), req.Window.Days...)
		sort.Ints(e.Window.Days)
	}
	if req.Enabled != nil {
		e.Enabled = *req.Enabled
	}
	if req.Changes != nil {
		e.Changes = nil
		for _, ch := range *req.Changes {
			c := contracts.EventChange{ZoneIDs: []string{}, AllZones: ch.AllZones, PlaylistID: ch.PlaylistID,
				Prices: append([]contracts.PriceOverride{}, ch.Prices...)}
			for _, z := range ch.ZoneIDs {
				c.ZoneIDs = append(c.ZoneIDs, strings.TrimSpace(z))
			}
			for _, g := range ch.GroupPlaylists {
				c.GroupPlaylists = append(c.GroupPlaylists, contracts.GroupPlaylist{GroupID: strings.TrimSpace(g.GroupID), PlaylistID: g.PlaylistID})
			}
			if ch.Ticker != nil {
				c.Ticker = &contracts.RuleTicker{Hide: ch.Ticker.Hide, Text: strings.TrimSpace(ch.Ticker.Text), TemplateID: ch.Ticker.TemplateID}
			}
			for _, im := range ch.Images {
				c.Images = append(c.Images, contracts.ImageOverride{Slot: contracts.SlotName(im.Slot), AssetID: im.AssetID})
			}
			e.Changes = append(e.Changes, c)
		}
	}
	return nil
}

// eventOf rebuilds an event from its rules (any order).
func eventOf(id, name string, revision int64, rules []contracts.Rule) contracts.Event {
	sort.SliceStable(rules, func(i, j int) bool { return rules[i].EventPart < rules[j].EventPart })
	ev := contracts.Event{ID: id, Revision: revision, Name: name, Changes: []contracts.EventChange{}}
	parts := map[int]int{}
	for i, r := range rules {
		if i == 0 {
			if r.Window != nil {
				ev.Window = *copyWindow(r.Window)
			}
			ev.Enabled = r.Enabled
		}
		idx, ok := parts[r.EventPart]
		if !ok {
			ch := contracts.EventChange{ZoneIDs: []string{}, AllZones: r.Scope == contracts.ScopeGlobal, PlaylistID: r.PlaylistID,
				GroupPlaylists: r.GroupPlaylists, Prices: r.Prices, Ticker: r.Ticker, Images: r.Images}
			if ch.Prices == nil {
				ch.Prices = []contracts.PriceOverride{}
			}
			idx = len(ev.Changes)
			parts[r.EventPart] = idx
			ev.Changes = append(ev.Changes, ch)
		}
		if r.Scope != contracts.ScopeGlobal {
			ev.Changes[idx].ZoneIDs = append(ev.Changes[idx].ZoneIDs, r.ZoneID)
		}
	}
	for i := range ev.Changes {
		if len(ev.Changes[i].ZoneIDs) != 1 {
			ev.Changes[i].GroupPlaylists = nil
		}
	}
	return ev
}

// ruleEntry shows a standalone rule with a window as an event with one change.
func ruleEntry(r contracts.Rule) contracts.Event {
	ev := eventOf(r.ID, r.Name, r.Revision, []contracts.Rule{r})
	return ev
}

// loadEvent reads an event and its rules.
func loadEvent(ctx context.Context, q modkit.Queryer, id string) (contracts.Event, []contracts.Rule, error) {
	var name string
	var revision int64
	err := q.QueryRowContext(ctx, `SELECT name, revision FROM schedule_events WHERE id = ?`, id).Scan(&name, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return contracts.Event{}, nil, httpx.ErrNotFound
	}
	if err != nil {
		return contracts.Event{}, nil, err
	}
	rules, err := loadRules(ctx, q, `WHERE event_id = ?`, id)
	if err != nil {
		return contracts.Event{}, nil, err
	}
	return eventOf(id, name, revision, append([]contracts.Rule(nil), rules...)), rules, nil
}

// visibleEntry limits an entry to what a user limited to zones may see: the zones they can
// view (changes of other zones only are left out). ok = something is left.
func visibleEntry(p *core.Principal, ev contracts.Event) (contracts.Event, bool) {
	if p.Unrestricted() {
		return ev, true
	}
	out := ev
	out.Changes = nil
	for _, ch := range ev.Changes {
		if ch.AllZones {
			if len(p.Zones) > 0 {
				out.Changes = append(out.Changes, ch)
			}
			continue
		}
		c := ch
		c.ZoneIDs = nil
		for _, z := range ch.ZoneIDs {
			if p.CanViewZone(z) {
				c.ZoneIDs = append(c.ZoneIDs, z)
			}
		}
		if len(c.ZoneIDs) > 0 {
			out.Changes = append(out.Changes, c)
		}
	}
	return out, len(out.Changes) > 0
}

// listEntries serves GET /api/v1/schedule-entries: the events and standalone rules with a
// time window (sorted by start time) and the default rules of the zones.
func (m *Module) listEntries(w http.ResponseWriter, r *http.Request, p *core.Principal) error {
	ctx := r.Context()
	rules, err := loadRules(ctx, m.app.DB.R, "")
	if err != nil {
		return err
	}
	type meta struct {
		name     string
		revision int64
	}
	events := map[string]meta{}
	rows, err := m.app.DB.R.QueryContext(ctx, `SELECT id, name, revision FROM schedule_events`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var mt meta
		if err := rows.Scan(&id, &mt.name, &mt.revision); err != nil {
			rows.Close()
			return err
		}
		events[id] = mt
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	byEvent := map[string][]contracts.Rule{}
	entries := []scheduleEntry{}
	defaults := []contracts.Rule{}
	for _, ru := range rules {
		switch {
		case ru.Scope == contracts.ScopeDefault:
			if ruleVisible(p, &ru) {
				defaults = append(defaults, ru)
			}
		case ru.EventID != "":
			byEvent[ru.EventID] = append(byEvent[ru.EventID], ru)
		default:
			if ev, ok := visibleEntry(p, ruleEntry(ru)); ok {
				entries = append(entries, scheduleEntry{Kind: "rule", Event: ev, Editable: ruleEditable(p, &ru)})
			}
		}
	}
	for id, rs := range byEvent {
		mt := events[id]
		editable := true
		for i := range rs {
			editable = editable && ruleEditable(p, &rs[i])
		}
		if ev, ok := visibleEntry(p, eventOf(id, mt.name, mt.revision, rs)); ok {
			entries = append(entries, scheduleEntry{Kind: "event", Event: ev, Editable: editable})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		a, b := entries[i].Window, entries[j].Window
		if a.Start != b.Start {
			return a.Start < b.Start
		}
		if a.End != b.End {
			return a.End < b.End
		}
		if na, nb := strings.ToLower(entries[i].Name), strings.ToLower(entries[j].Name); na != nb {
			return na < nb
		}
		return entries[i].ID < entries[j].ID
	})
	return httpx.OK(w, map[string]any{"entries": entries, "defaults": defaults})
}

// changeErr names the change (and zone) of an error of one of the event's rules.
func changeErr(err error, r *contracts.Rule) error {
	var ae *httpx.Error
	var fe *contracts.FieldError
	switch {
	case errors.As(err, &fe):
		return httpx.Invalid(fmt.Sprintf("changes[%d].%s", r.EventPart, fe.Field), fe.Code).With("zoneId", r.ZoneID)
	case errors.As(err, &ae):
		out := ae.With("part", r.EventPart).With("zoneId", r.ZoneID)
		if f, ok := ae.Params["field"].(string); ok && !strings.HasPrefix(f, "changes[") {
			out = out.With("field", fmt.Sprintf("changes[%d].%s", r.EventPart, f))
		}
		return out
	}
	return err
}

func ruleKey(r contracts.Rule) string { return fmt.Sprintf("%d|%s|%s", r.EventPart, r.Scope, r.ZoneID) }

// writeEvent stores the event's rules instead of old (the event's rules before, or the
// standalone rule it replaces): a rule for the same change and zone keeps its id. Every rule
// is checked like a rule of its own (rights, references, overlaps – also with the event's
// other rules).
func writeEvent(ctx context.Context, tx *sql.Tx, p *core.Principal, ev *contracts.Event, old []contracts.Rule, currency string) ([]contracts.Rule, error) {
	if err := ev.Validate(); err != nil {
		return nil, err
	}
	next := ev.Rules()
	oldByKey := map[string]contracts.Rule{}
	for _, o := range old {
		if !ruleEditable(p, &o) {
			return nil, httpx.ErrForbidden
		}
		oldByKey[ruleKey(o)] = o
	}
	// A standalone rule that is replaced keeps its id for its first change of the same zone.
	if len(old) == 1 && old[0].EventID == "" {
		for i := range next {
			if next[i].Scope == old[0].Scope && next[i].ZoneID == old[0].ZoneID {
				delete(oldByKey, ruleKey(old[0]))
				k := old[0]
				k.EventPart = next[i].EventPart
				oldByKey[ruleKey(k)] = old[0]
				break
			}
		}
	}
	for _, o := range old {
		if _, err := tx.ExecContext(ctx, `DELETE FROM schedule_rules WHERE id = ?`, o.ID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM content_refs WHERE owner_type = 'schedule' AND owner_id = ?`, o.ID); err != nil {
			return nil, err
		}
	}
	for i := range next {
		r := &next[i]
		var prev *contracts.Rule
		if o, ok := oldByKey[ruleKey(*r)]; ok {
			prev = &o
			r.ID, r.Revision = o.ID, o.Revision+1
		} else {
			r.ID, r.Revision = ids.New(), 1
		}
		if err := checkRuleRights(ctx, tx, p, prev, r); err != nil {
			return nil, changeErr(err, r)
		}
		if err := validateRule(ctx, tx, r, currency); err != nil {
			return nil, changeErr(err, r)
		}
		if err := insertRule(ctx, tx, r); err != nil {
			return nil, err
		}
	}
	return next, nil
}

// zonesOf lists the zones rules affect ("" = all zones, for global rules).
func zonesOf(rules ...[]contracts.Rule) []string {
	var out []string
	for _, rs := range rules {
		for _, r := range rs {
			out = append(out, r.ZoneID)
		}
	}
	return out
}

func hasPrices(rules ...[]contracts.Rule) bool {
	for _, rs := range rules {
		for _, r := range rs {
			if len(r.Prices) > 0 {
				return true
			}
		}
	}
	return false
}

func (m *Module) createEvent(w http.ResponseWriter, r *http.Request, p *core.Principal) error {
	var req eventReq
	if err := httpx.Decode(w, r, 0, &req); err != nil {
		return err
	}
	switch {
	case req.Name == nil:
		return httpx.Invalid("name", "required")
	case req.Window == nil:
		return httpx.Invalid("window", "required")
	case req.Changes == nil:
		return httpx.Invalid("changes", "required")
	}
	ev := contracts.Event{ID: ids.New(), Revision: 1, Enabled: true}
	if err := req.apply(&ev); err != nil {
		return err
	}
	var old, next []contracts.Rule
	var out contracts.Event
	err := m.app.DB.Tx(r.Context(), func(tx *sql.Tx) error {
		if rr := req.ReplaceRule; rr != nil {
			o, err := loadRule(r.Context(), tx, rr.ID)
			if err != nil {
				return err
			}
			switch {
			case o.EventID != "":
				return errPartOfEvent
			case o.Revision != rr.Revision:
				return conflictWithRevision(o.Revision)
			case o.Window == nil:
				return httpx.Invalid("replaceRule", "invalid") // default rules stay rules
			}
			old = []contracts.Rule{o}
		}
		now := db.Now()
		if _, err := tx.ExecContext(r.Context(), `INSERT INTO schedule_events(id, name, revision, created_at, updated_at) VALUES (?, ?, 1, ?, ?)`,
			ev.ID, ev.Name, now, now); err != nil {
			return err
		}
		var err error
		if next, err = writeEvent(r.Context(), tx, p, &ev, old, m.app.Settings.Get().Currency); err != nil {
			return err
		}
		if out, _, err = loadEvent(r.Context(), tx, ev.ID); err != nil {
			return err
		}
		entry := core.AuditEntry{Action: "schedule.event.created", ObjectType: "schedule_event", ObjectID: out.ID, ObjectName: out.Name, New: out}
		if len(old) == 1 {
			entry.Old = old[0]
		}
		return audit(r.Context(), tx, r, p, entry)
	})
	if err != nil {
		return err
	}
	m.ruleChanged("schedule.event.created", out.ID, zonesOf(old, next), hasPrices(old, next))
	return httpx.OK(w, scheduleEntry{Kind: "event", Event: out, Editable: true})
}

func (m *Module) updateEvent(w http.ResponseWriter, r *http.Request, p *core.Principal) error {
	id := r.PathValue("id")
	var req eventReq
	if err := httpx.Decode(w, r, 0, &req); err != nil {
		return err
	}
	if req.Revision <= 0 {
		return httpx.Invalid("revision", "required")
	}
	if req.ReplaceRule != nil {
		return httpx.Invalid("replaceRule", "must_be_empty")
	}
	var before, out contracts.Event
	var old, next []contracts.Rule
	err := m.app.DB.Tx(r.Context(), func(tx *sql.Tx) error {
		var err error
		if before, old, err = loadEvent(r.Context(), tx, id); err != nil {
			return err
		}
		if before.Revision != req.Revision {
			return conflictWithRevision(before.Revision)
		}
		ev := before
		if err := req.apply(&ev); err != nil {
			return err
		}
		if next, err = writeEvent(r.Context(), tx, p, &ev, old, m.app.Settings.Get().Currency); err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), `UPDATE schedule_events SET name = ?, revision = revision + 1, updated_at = ? WHERE id = ?`,
			ev.Name, db.Now(), id); err != nil {
			return err
		}
		if out, _, err = loadEvent(r.Context(), tx, id); err != nil {
			return err
		}
		return audit(r.Context(), tx, r, p, core.AuditEntry{Action: "schedule.event.updated", ObjectType: "schedule_event",
			ObjectID: id, ObjectName: out.Name, Old: before, New: out})
	})
	if err != nil {
		return err
	}
	m.ruleChanged("schedule.event.updated", id, zonesOf(old, next), hasPrices(old, next))
	return httpx.OK(w, scheduleEntry{Kind: "event", Event: out, Editable: true})
}

func (m *Module) deleteEvent(w http.ResponseWriter, r *http.Request, p *core.Principal) error {
	id := r.PathValue("id")
	var before contracts.Event
	var old []contracts.Rule
	err := m.app.DB.Tx(r.Context(), func(tx *sql.Tx) error {
		var err error
		if before, old, err = loadEvent(r.Context(), tx, id); err != nil {
			return err
		}
		for i := range old {
			if !ruleEditable(p, &old[i]) {
				return httpx.ErrForbidden
			}
			if _, err := tx.ExecContext(r.Context(), `DELETE FROM content_refs WHERE owner_type = 'schedule' AND owner_id = ?`, old[i].ID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(r.Context(), `DELETE FROM schedule_events WHERE id = ?`, id); err != nil {
			return err // its rules go with it (ON DELETE CASCADE)
		}
		return audit(r.Context(), tx, r, p, core.AuditEntry{Action: "schedule.event.deleted", ObjectType: "schedule_event",
			ObjectID: id, ObjectName: before.Name, Old: before})
	})
	if err != nil {
		return err
	}
	m.ruleChanged("schedule.event.deleted", id, zonesOf(old), hasPrices(old))
	return httpx.NoContent(w)
}

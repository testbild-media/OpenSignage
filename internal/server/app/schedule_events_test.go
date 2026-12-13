package app

import (
	"slices"
	"sort"
	"testing"
)

// An event changes several zones in one time window: zones 1 and 2 get playlist A, zone 3
// playlist B with a ticker. It is stored as ordinary rules (the screens and the zone preview
// see them), listed as one entry, and only changed through the event.
func TestScheduleEvents(t *testing.T) {
	e := catSetup(t)
	c := e.admin
	z1, z2, z3 := e.zone("Bar"), e.zone("Terrace"), e.zone("Hall")
	mk := func(name string) string {
		id := asStr(e.expect(c, "POST", "/api/v1/playlists", map[string]any{"name": name}, 200, "")["id"])
		e.expect(c, "POST", "/api/v1/playlists/"+id+"/publish", nil, 200, "")
		return id
	}
	plA, plB := mk("A"), mk("B")
	window := map[string]any{"days": []int{5, 6}, "start": "20:00", "end": "23:00"}
	created := e.expect(c, "POST", "/api/v1/schedule-events", map[string]any{"name": "Party", "window": window, "changes": []any{
		map[string]any{"zoneIds": []string{z1, z2}, "playlistId": plA, "prices": []any{}},
		map[string]any{"zoneIds": []string{z3}, "playlistId": plB, "prices": []any{}, "ticker": map[string]any{"text": "Party tonight!"}},
	}}, 200, "")
	evID := asStr(created["id"])
	if created["kind"] != "event" || len(asList(created["changes"])) != 2 || created["enabled"] != true {
		t.Fatalf("created: %v", created)
	}

	// Stored as three zone rules of the event.
	rules := asList(e.expect(c, "GET", "/api/v1/schedules", nil, 200, "")["schedules"])
	byZone := map[string]map[string]any{}
	for _, r := range rules {
		m := asMap(r)
		if m["eventId"] == evID {
			byZone[asStr(m["zoneId"])] = m
		}
	}
	if len(byZone) != 3 || byZone[z1]["playlistId"] != plA || byZone[z3]["playlistId"] != plB || byZone[z3]["ticker"] == nil || byZone[z1]["name"] != "Party" {
		t.Fatalf("rules: %v", byZone)
	}
	// One entry on the schedule page.
	entries := asList(e.expect(c, "GET", "/api/v1/schedule-entries", nil, 200, "")["entries"])
	if len(entries) != 1 || asMap(entries[0])["id"] != evID || asMap(entries[0])["editable"] != true {
		t.Fatalf("entries: %v", entries)
	}
	// The zones play what the event sets (2026-12-11 is a Friday).
	screen := func(z, at string) map[string]any {
		r := e.expect(c, "GET", "/api/v1/zones/"+z+"/preview?at="+at, nil, 200, "")
		s := asMap(asList(r["screens"])[0])
		s["ticker"] = r["ticker"]
		return s
	}
	if s := screen(z2, "2026-12-11T21:00"); s["playlistId"] != plA {
		t.Fatalf("zone 2: %v", s)
	}
	if s := screen(z3, "2026-12-11T21:00"); s["playlistId"] != plB || asMap(s["ticker"])["text"] != "Party tonight!" {
		t.Fatalf("zone 3: %v", s)
	}

	// Its rules are changed through the event only.
	ruleID := asStr(byZone[z1]["id"])
	e.expect(c, "PATCH", "/api/v1/schedules/"+ruleID, map[string]any{"revision": byZone[z1]["revision"], "enabled": false}, 409, "part_of_event")
	e.expect(c, "DELETE", "/api/v1/schedules/"+ruleID, nil, 409, "part_of_event")

	// New window, zone 2 leaves change 1: the rule of zone 1 keeps its id, zone 2 has none.
	upd := e.expect(c, "PATCH", "/api/v1/schedule-events/"+evID, map[string]any{"revision": created["revision"],
		"window": map[string]any{"days": []int{6}, "start": "21:00", "end": "02:00"},
		"changes": []any{
			map[string]any{"zoneIds": []string{z1}, "playlistId": plA, "prices": []any{}},
			map[string]any{"zoneIds": []string{z3}, "playlistId": plB, "prices": []any{}, "ticker": map[string]any{"text": "Party tonight!"}},
		}}, 200, "")
	ids := map[string]string{}
	for _, r := range asList(e.expect(c, "GET", "/api/v1/schedules", nil, 200, "")["schedules"]) {
		if m := asMap(r); m["eventId"] == evID {
			ids[asStr(m["zoneId"])] = asStr(m["id"])
			if asMap(m["window"])["start"] != "21:00" {
				t.Fatalf("window not moved: %v", m)
			}
		}
	}
	if len(ids) != 2 || ids[z1] != ruleID || ids[z2] != "" {
		t.Fatalf("rules after update: %v", ids)
	}
	// Switching off only.
	off := e.expect(c, "PATCH", "/api/v1/schedule-events/"+evID, map[string]any{"revision": upd["revision"], "enabled": false}, 200, "")
	if off["enabled"] != false || len(asList(off["changes"])) != 2 {
		t.Fatalf("switched off: %v", off)
	}
	e.expect(c, "PATCH", "/api/v1/schedule-events/"+evID, map[string]any{"revision": upd["revision"], "enabled": true}, 409, "conflict")

	// Checks name the change.
	bad := func(changes []any, code, field string) {
		t.Helper()
		status, r := c.do("POST", "/api/v1/schedule-events", map[string]any{"name": "x", "window": window, "changes": changes})
		params := asMap(asMap(r["error"])["params"])
		if status < 400 {
			t.Errorf("%v: accepted", changes)
			return
		}
		if asStr(asMap(r["error"])["code"]) != code || (field != "" && asStr(params["field"]) != field) {
			t.Errorf("%v: %v", changes, r)
		}
	}
	bad([]any{map[string]any{"zoneIds": []string{}, "playlistId": plA, "prices": []any{}}}, "invalid_field", "changes[0].zoneIds")
	bad([]any{map[string]any{"zoneIds": []string{z1}, "prices": []any{}}}, "invalid_field", "changes[0].playlistId")
	bad([]any{map[string]any{"zoneIds": []string{z1, z2}, "groupPlaylists": []any{map[string]any{"groupId": "ungrouped", "playlistId": plA}}, "prices": []any{}}},
		"invalid_field", "changes[0].groupPlaylists")
	bad([]any{map[string]any{"zoneIds": []string{"nope"}, "playlistId": plA, "prices": []any{}}}, "invalid_field", "changes[0].zoneId")
	// Two changes may not set the same thing in one zone.
	bad([]any{
		map[string]any{"zoneIds": []string{z2}, "playlistId": plA, "prices": []any{}},
		map[string]any{"zoneIds": []string{z2, z3}, "playlistId": plB, "prices": []any{}},
	}, "window_overlap", "")
	// All zones: a global rule.
	all := e.expect(c, "POST", "/api/v1/schedule-events", map[string]any{"name": "Closing", "window": map[string]any{"days": []int{1}, "start": "01:00", "end": "02:00"},
		"changes": []any{map[string]any{"zoneIds": []string{}, "allZones": true, "playlistId": plB, "prices": []any{}}}}, 200, "")
	if ch := asMap(asList(all["changes"])[0]); ch["allZones"] != true {
		t.Fatalf("all zones: %v", all)
	}

	// A standalone rule becomes an event (it keeps its id) – e.g. to add more zones.
	single := e.expect(c, "POST", "/api/v1/schedules", map[string]any{"name": "Brunch", "scope": "zone", "zoneId": z2, "playlistId": plB, "prices": []any{},
		"window": map[string]any{"days": []int{7}, "start": "10:00", "end": "13:00"}}, 200, "")
	conv := e.expect(c, "POST", "/api/v1/schedule-events", map[string]any{"name": "Brunch", "window": map[string]any{"days": []int{7}, "start": "10:00", "end": "13:00"},
		"replaceRule": map[string]any{"id": single["id"], "revision": single["revision"]},
		"changes":     []any{map[string]any{"zoneIds": []string{z1, z2}, "playlistId": plB, "prices": []any{}}}}, 200, "")
	var brunch []string
	for _, r := range asList(e.expect(c, "GET", "/api/v1/schedules", nil, 200, "")["schedules"]) {
		if m := asMap(r); m["eventId"] == conv["id"] {
			brunch = append(brunch, asStr(m["id"]))
		}
	}
	if len(brunch) != 2 || !slices.Contains(brunch, asStr(single["id"])) {
		t.Fatalf("converted rule: %v (was %v)", brunch, single["id"])
	}
	kinds := []string{}
	for _, en := range asList(e.expect(c, "GET", "/api/v1/schedule-entries", nil, 200, "")["entries"]) {
		kinds = append(kinds, asStr(asMap(en)["name"])+":"+asStr(asMap(en)["kind"]))
	}
	sort.Strings(kinds)
	if len(kinds) != 3 || kinds[0] != "Brunch:event" {
		t.Fatalf("entries: %v", kinds)
	}

	// Deleting the event removes its rules.
	e.expect(c, "DELETE", "/api/v1/schedule-events/"+evID, nil, 204, "")
	for _, r := range asList(e.expect(c, "GET", "/api/v1/schedules", nil, 200, "")["schedules"]) {
		if asMap(r)["eventId"] == evID {
			t.Fatalf("rule left: %v", r)
		}
	}

	// Operators limited to zones: they see their part only and cannot change an event that
	// also changes other zones.
	party := e.expect(c, "POST", "/api/v1/schedule-events", map[string]any{"name": "Party 2", "window": window, "changes": []any{
		map[string]any{"zoneIds": []string{z1, z2}, "playlistId": plA, "prices": []any{}},
	}}, 200, "")
	op := e.rightsUser("op", map[string]any{"scope": "zones", "media": "use", "products": "view",
		"zones": []any{map[string]any{"zoneId": z1, "access": "edit"}}})
	var mine map[string]any
	for _, en := range asList(e.expect(op, "GET", "/api/v1/schedule-entries", nil, 200, "")["entries"]) {
		if asMap(en)["id"] == party["id"] {
			mine = asMap(en)
		}
	}
	if mine == nil || mine["editable"] != false || len(asList(asMap(asList(mine["changes"])[0])["zoneIds"])) != 1 {
		t.Fatalf("operator's view: %v", mine)
	}
	e.expect(op, "PATCH", "/api/v1/schedule-events/"+asStr(party["id"]), map[string]any{"revision": party["revision"], "enabled": false}, 403, "")
	// An event of their own zone is theirs.
	e.expect(op, "POST", "/api/v1/schedule-events", map[string]any{"name": "Mine", "window": map[string]any{"days": []int{2}, "start": "10:00", "end": "11:00"},
		"changes": []any{map[string]any{"zoneIds": []string{z1}, "playlistId": plA, "prices": []any{}}}}, 200, "")
	e.expect(op, "POST", "/api/v1/schedule-events", map[string]any{"name": "Theirs", "window": map[string]any{"days": []int{2}, "start": "10:00", "end": "11:00"},
		"changes": []any{map[string]any{"zoneIds": []string{z2}, "playlistId": plA, "prices": []any{}}}}, 403, "")
}

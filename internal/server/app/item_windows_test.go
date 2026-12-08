package app

import (
	"testing"
)

// Items with a time window: the playlist keeps them, the server checks the window like the
// window of a rule, and the zone preview names the items that play at the moment and
// anchors the playback at the last start or end of an item window.
func TestPlaylistItemWindows(t *testing.T) {
	e := catSetup(t)
	c := e.admin
	z := e.zone("Bar")
	img1, img2 := e.seedAsset("image"), e.seedAsset("image")
	special := func(id, ref, start, end string) map[string]any {
		return rvItem(id, "media", ref, map[string]any{"window": map[string]any{"days": []int{5, 6}, "start": start, "end": end}})
	}
	pl := e.rvPlaylist("Bar", true, rvItem("drinks", "media", img1, nil), special("sp18", img2, "18:00", "19:00"), special("sp19", img1, "19:00", "20:00"))
	e.expect(c, "POST", "/api/v1/schedules", map[string]any{"name": "Default", "scope": "default", "zoneId": z, "playlistId": pl, "prices": []any{}}, 200, "")

	screen := func(at string) map[string]any {
		r := e.expect(c, "GET", "/api/v1/zones/"+z+"/preview?at="+at, nil, 200, "")
		return asMap(asList(r["screens"])[0])
	}
	items := func(s map[string]any) []string {
		var out []string
		for _, x := range asList(s["items"]) {
			out = append(out, asStr(x))
		}
		return out
	}
	// Friday 2026-12-11.
	if s := screen("2026-12-11T18:30"); len(items(s)) != 2 || items(s)[1] != "sp18" || s["since"] != "2026-12-11T18:00:00+01:00" {
		t.Fatalf("18:30: %v", s)
	}
	if s := screen("2026-12-11T19:05"); len(items(s)) != 2 || items(s)[1] != "sp19" || s["since"] != "2026-12-11T19:00:00+01:00" {
		t.Fatalf("19:05: %v", s)
	}
	if s := screen("2026-12-11T12:00"); len(items(s)) != 1 || items(s)[0] != "drinks" || s["since"] != "2026-12-11T00:00:00+01:00" {
		t.Fatalf("noon: %v", s)
	}

	// Invalid windows are refused with the item's path.
	for _, c2 := range []struct {
		window map[string]any
		field  string
	}{
		{map[string]any{"days": []int{}, "start": "18:00", "end": "19:00"}, "items[0].window.days"},
		{map[string]any{"days": []int{8}, "start": "18:00", "end": "19:00"}, "items[0].window.days"},
		{map[string]any{"days": []int{5}, "start": "18", "end": "19:00"}, "items[0].window.start"},
		{map[string]any{"days": []int{5}, "start": "18:00", "end": "19:00", "from": "2026-12-12", "until": "2026-12-11"}, "items[0].window.until"},
	} {
		r := e.expect(c, "PUT", "/api/v1/playlists/"+pl+"/draft", map[string]any{"revision": e.plRevision(pl),
			"doc": map[string]any{"id": pl, "name": "Bar", "items": []any{rvItem("x", "media", img1, map[string]any{"window": c2.window})}}}, 422, "")
		if f := asStr(asMap(asMap(r["error"])["params"])["field"]); f != c2.field {
			t.Errorf("%v: field %q, want %q (%v)", c2.window, f, c2.field, r)
		}
	}
}

// plRevision is the current draft revision of a playlist.
func (e *catEnv) plRevision(id string) float64 {
	e.t.Helper()
	return asNum(e.expect(e.admin, "GET", "/api/v1/playlists/"+id, nil, 200, "")["draftRevision"])
}

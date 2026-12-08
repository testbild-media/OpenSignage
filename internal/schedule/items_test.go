package schedule

import (
	"slices"
	"testing"
	"time"

	"opensignage/internal/contracts"
)

// A drinks list that always plays and a special of the hour after it: one playlist, the
// special changes every hour (2026-12-11 is a Friday).
func TestActiveItems(t *testing.T) {
	loc := berlin(t)
	hour := func(start, end string) *contracts.Window {
		return &contracts.Window{Days: []int{5, 6}, Start: start, End: end}
	}
	items := []Item{
		{ID: "drinks"},
		{ID: "sp18", Window: hour("18:00", "19:00")},
		{ID: "sp19", Window: hour("19:00", "20:00")},
		{ID: "late", Window: hour("23:00", "01:00")},
	}
	midnight := at(loc, "2026-12-11 00:00")
	for _, c := range []struct {
		now    string
		since  time.Time
		active []string
		anchor string
	}{
		{"2026-12-11 17:30", midnight, []string{"drinks"}, "2026-12-11 00:00"},
		{"2026-12-11 18:00", midnight, []string{"drinks", "sp18"}, "2026-12-11 18:00"},
		{"2026-12-11 18:59", midnight, []string{"drinks", "sp18"}, "2026-12-11 18:00"},
		{"2026-12-11 19:00", midnight, []string{"drinks", "sp19"}, "2026-12-11 19:00"},
		{"2026-12-11 20:30", midnight, []string{"drinks"}, "2026-12-11 20:00"},
		{"2026-12-11 23:30", midnight, []string{"drinks", "late"}, "2026-12-11 23:00"},
		// After midnight: the default rule starts the day over, the late window still runs.
		{"2026-12-12 00:30", at(loc, "2026-12-12 00:00"), []string{"drinks", "late"}, "2026-12-12 00:00"},
		{"2026-12-12 01:30", at(loc, "2026-12-12 00:00"), []string{"drinks"}, "2026-12-12 01:00"},
		// A rule window from 17:00: its start anchors until the first item window starts.
		{"2026-12-11 17:45", at(loc, "2026-12-11 17:00"), []string{"drinks"}, "2026-12-11 17:00"},
		{"2026-12-11 18:10", at(loc, "2026-12-11 17:00"), []string{"drinks", "sp18"}, "2026-12-11 18:00"},
		// Thursday: no special at all.
		{"2026-12-10 18:30", at(loc, "2026-12-10 00:00"), []string{"drinks"}, "2026-12-10 00:00"},
	} {
		active, anchor := ActiveItems(items, c.since, at(loc, c.now), loc)
		if !slices.Equal(active, c.active) || !anchor.Equal(at(loc, c.anchor)) {
			t.Errorf("%s: %v from %s, want %v from %s", c.now, active, anchor.In(loc).Format("2006-01-02 15:04"), c.active, c.anchor)
		}
	}

	// Without item windows everything plays from the playlist's own anchor.
	if active, anchor := ActiveItems([]Item{{ID: "a"}, {ID: "b"}}, midnight, at(loc, "2026-12-11 18:30"), loc); active != nil || !anchor.Equal(midnight) {
		t.Errorf("no windows: %v %v", active, anchor)
	}
	// Only windowed items and none in its window: nothing plays (empty, not nil).
	if active, _ := ActiveItems(items[1:3], midnight, at(loc, "2026-12-11 12:00"), loc); active == nil || len(active) != 0 {
		t.Errorf("none active: %#v", active)
	}
	// A period of dates: only on that Friday.
	dated := []Item{{ID: "drinks"}, {ID: "x", Window: &contracts.Window{Days: []int{5}, Start: "18:00", End: "19:00", From: "2026-12-18", Until: "2026-12-18"}}}
	if active, _ := ActiveItems(dated, midnight, at(loc, "2026-12-11 18:30"), loc); !slices.Equal(active, []string{"drinks"}) {
		t.Errorf("before the period: %v", active)
	}
	if active, anchor := ActiveItems(dated, at(loc, "2026-12-18 00:00"), at(loc, "2026-12-18 18:30"), loc); !slices.Equal(active, []string{"drinks", "x"}) || !anchor.Equal(at(loc, "2026-12-18 18:00")) {
		t.Errorf("in the period: %v %v", active, anchor)
	}
}

// Closed content anchored days ago: the last change of an item window anchors, the same on
// every screen and stable until the next change.
func TestActiveItemsOldAnchor(t *testing.T) {
	loc := berlin(t)
	items := []Item{{ID: "a"}, {ID: "b", Window: &contracts.Window{Days: []int{1, 2, 3, 4, 5, 6, 7}, Start: "06:00", End: "10:00"}}}
	since := at(loc, "2026-12-01 15:00")
	for now, want := range map[string]string{
		"2026-12-11 07:00": "2026-12-11 06:00",
		"2026-12-11 12:00": "2026-12-11 10:00",
		"2026-12-12 05:59": "2026-12-11 10:00",
	} {
		if _, anchor := ActiveItems(items, since, at(loc, now), loc); !anchor.Equal(at(loc, want)) {
			t.Errorf("%s: anchor %s, want %s", now, anchor.In(loc).Format("2006-01-02 15:04"), want)
		}
	}
}

func TestDeploymentEvaluateItems(t *testing.T) {
	loc := berlin(t)
	d := Deployment{
		ZoneID:    "z",
		Rules:     []contracts.Rule{{ID: "base", Scope: contracts.ScopeDefault, ZoneID: "z", PlaylistID: "bar", Enabled: true}},
		Playlists: map[string]bool{"bar": true},
		Items: map[string][]Item{"bar": {
			{ID: "drinks"},
			{ID: "sp18", Window: &contracts.Window{Days: []int{5}, Start: "18:00", End: "19:00"}},
		}},
	}
	res := d.Evaluate(Screen{}, at(loc, "2026-12-11 18:20"), loc)
	if !slices.Equal(res.Items, []string{"drinks", "sp18"}) || res.Since == nil || !res.Since.Equal(at(loc, "2026-12-11 18:00")) {
		t.Fatalf("with windows: %+v", res)
	}
	d.Items = nil
	if res := d.Evaluate(Screen{}, at(loc, "2026-12-11 18:20"), loc); res.Items != nil || !res.Since.Equal(at(loc, "2026-12-11 00:00")) {
		t.Fatalf("without: %+v", res)
	}
}

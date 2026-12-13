package contracts

import (
	"errors"
	"strings"
	"testing"
)

func TestParseHHMM(t *testing.T) {
	good := map[string]int{"00:00": 0, "09:05": 545, "23:59": 1439, "12:30": 750}
	for s, want := range good {
		if got, err := ParseHHMM(s); err != nil || got != want {
			t.Errorf("%q: %d %v (want %d)", s, got, err, want)
		}
	}
	// Exactly two ASCII digits per side: signs, spaces and other digit forms are rejected.
	for _, s := range []string{"+1:00", "-0:00", "01:+5", "00:-0", " 1:00", "1 :00", "1:00", "01:0", "24:00", "23:60",
		"0x:00", "١٢:٠٠", "01:00:00", "0100", "", ":", "aa:bb"} {
		if _, err := ParseHHMM(s); err == nil {
			t.Errorf("%q must be rejected", s)
		}
	}
}

func TestRuleValidatePricesAndName(t *testing.T) {
	base := func() Rule {
		return Rule{Name: "Happy hour", Scope: ScopeGlobal, Window: &Window{Days: []int{1}, Start: "17:00", End: "19:00"},
			Prices: []PriceOverride{{ProductID: "p1", Price: Money{Amount: 250, Currency: "EUR"}}}}
	}
	r := base()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		mutate      func(r *Rule)
		field, code string
	}{
		"negative":             {func(r *Rule) { r.Prices[0].Price.Amount = -1 }, "prices[0].price.amount", "out_of_range"},
		"too large":            {func(r *Rule) { r.Prices[0].Price.Amount = MaxMoneyAmount + 1 }, "prices[0].price.amount", "out_of_range"},
		"lower currency":       {func(r *Rule) { r.Prices[0].Price.Currency = "eur" }, "prices[0].price.currency", "invalid"},
		"digit currency":       {func(r *Rule) { r.Prices[0].Price.Currency = "E1R" }, "prices[0].price.currency", "invalid"},
		"name too long":        {func(r *Rule) { r.Name = strings.Repeat("ä", MaxRuleNameRunes+1) }, "name", "too_long"},
		"sign in window":       {func(r *Rule) { r.Window.Start = "+1:00" }, "window.start", "invalid"},
		"product and category": {func(r *Rule) { r.Prices[0].CategoryID = "c1" }, "prices", "invalid"},
		"neither":              {func(r *Rule) { r.Prices[0].ProductID = "" }, "prices", "invalid"},
		"category twice": {func(r *Rule) {
			r.Prices = []PriceOverride{{CategoryID: "c1", Price: r.Prices[0].Price}, {CategoryID: "c1", Price: r.Prices[0].Price}}
		}, "prices", "invalid"},
	}
	for name, tc := range cases {
		r := base()
		tc.mutate(&r)
		field, code := fieldOf(t, r.Validate())
		if field != tc.field || code != tc.code {
			t.Errorf("%s: %s/%s (want %s/%s)", name, field, code, tc.field, tc.code)
		}
	}
	r = base()
	r.Prices = append(r.Prices, PriceOverride{CategoryID: "p1", Price: r.Prices[0].Price}) // ids of different kinds
	if err := r.Validate(); err != nil {
		t.Errorf("product and category price: %v", err)
	}
	r = base()
	r.Name = strings.Repeat("ä", MaxRuleNameRunes) // runes, not bytes
	if err := r.Validate(); err != nil {
		t.Errorf("200 runes are allowed: %v", err)
	}
}

// An event is stored as one rule per zone of every change (or one global rule).
func TestEventRules(t *testing.T) {
	ev := Event{ID: "ev", Name: "Party", Enabled: true, Window: Window{Days: []int{5}, Start: "20:00", End: "23:00"}, Changes: []EventChange{
		{ZoneIDs: []string{"a", "b"}, PlaylistID: "pl-a", Prices: []PriceOverride{}},
		{ZoneIDs: []string{"c"}, PlaylistID: "pl-b", Prices: []PriceOverride{}, Ticker: &RuleTicker{Text: "Hi"},
			GroupPlaylists: []GroupPlaylist{{GroupID: NoGroupID, PlaylistID: "pl-c"}}},
		{AllZones: true, Prices: []PriceOverride{}, Ticker: &RuleTicker{Hide: true}},
	}}
	if err := ev.Validate(); err != nil {
		t.Fatal(err)
	}
	rs := ev.Rules()
	if len(rs) != 4 || rs[0].ZoneID != "a" || rs[1].ZoneID != "b" || rs[2].EventPart != 1 || rs[3].Scope != ScopeGlobal || rs[3].EventPart != 2 {
		t.Fatalf("rules: %+v", rs)
	}
	if rs[0].EventID != "ev" || rs[0].Name != "Party" || rs[0].Window.Start != "20:00" || len(rs[2].GroupPlaylists) != 1 || rs[2].Ticker.Text != "Hi" {
		t.Fatalf("content: %+v", rs)
	}
	rs[0].Window.Days[0] = 1
	if ev.Window.Days[0] != 5 || rs[1].Window.Days[0] != 5 {
		t.Fatal("rules share the window")
	}
	for _, c := range []struct {
		ch    EventChange
		field string
	}{
		{EventChange{PlaylistID: "x"}, "changes[0].zoneIds"},
		{EventChange{AllZones: true, ZoneIDs: []string{"a"}, PlaylistID: "x"}, "changes[0].zoneIds"},
		{EventChange{ZoneIDs: []string{"a", "a"}, PlaylistID: "x"}, "changes[0].zoneIds"},
		{EventChange{ZoneIDs: []string{"a"}}, "changes[0].playlistId"},
	} {
		bad := Event{Name: "x", Window: ev.Window, Changes: []EventChange{c.ch}}
		var fe *FieldError
		if err := bad.Validate(); !errors.As(err, &fe) || fe.Field != c.field {
			t.Errorf("%+v: %v", c.ch, err)
		}
	}
}

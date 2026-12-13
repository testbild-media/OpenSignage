package contracts

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Money is an amount in minor units (e.g. cents) plus ISO 4217 currency code.
type Money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

// MaxRuleNameRunes bounds the name of a schedule rule.
const MaxRuleNameRunes = 200

// Rule scopes.
const (
	ScopeZone    = "zone"
	ScopeGlobal  = "global"
	ScopeDefault = "default"
)

// Window is a recurring weekly time window. Days are ISO weekdays (1=Mon..7=Sun) of the
// day the window starts. End <= Start means the window crosses midnight; End == Start
// means 24 hours. From and Until limit it to a period of dates (YYYY-MM-DD in the server time
// zone, inclusive, "" = open): an occurrence counts when it starts on a day of the period –
// a window from 22:00 to 02:00 on the 7th runs until 02:00 on the 8th.
type Window struct {
	Days  []int  `json:"days"`
	Start string `json:"start"`
	End   string `json:"end"`
	From  string `json:"from,omitempty"`
	Until string `json:"until,omitempty"`
}

// DayNumber parses a date "YYYY-MM-DD" into days since 1970-01-01.
func DayNumber(s string) (int, error) {
	if len(s) != 10 {
		return 0, fmt.Errorf("invalid date %q (expected YYYY-MM-DD)", s)
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return 0, fmt.Errorf("invalid date %q (expected YYYY-MM-DD)", s)
	}
	return int(t.Unix() / 86400), nil
}

// ISOWeekdayOfDay is the ISO weekday (1=Mon..7=Sun) of a day number (1970-01-01 = Thursday).
func ISOWeekdayOfDay(day int) int {
	return ((day%7+7)%7+3)%7 + 1
}

// PriceOverride replaces the base price of one product, or of every product of a category
// and its subcategories (exactly one of ProductID and CategoryID), while the rule is active.
// Within a rule a product price wins over a subcategory price, which wins over a category
// price. Deployments carry product prices only (schedule.ExpandPrices).
type PriceOverride struct {
	ProductID  string `json:"productId,omitempty"`
	CategoryID string `json:"categoryId,omitempty"`
	Price      Money  `json:"price"`
}

// MaxTickerRunes bounds a ticker text.
const MaxTickerRunes = 2000

// RuleTicker is a ticker shown over the content of every screen of the zone while the
// rule is active, e.g. "Happy Hour" without a ticker in the presentation.
// Hide instead hides the ticker of a lower rule while this rule is active.
type RuleTicker struct {
	Hide bool   `json:"hide,omitempty"`
	Text string `json:"text"`
	// TemplateID chooses the ticker template; "" = the template of the zone (or the default).
	TemplateID string `json:"templateId,omitempty"`
	// Template is the resolved style, set in deployment manifests only.
	Template *TickerTemplate `json:"template,omitempty"`
}

// MaxSlotRunes bounds the name of an image placeholder.
const MaxSlotRunes = 60

// MaxRuleImages bounds the images one rule swaps.
const MaxRuleImages = 50

// SlotName is the name of an image placeholder as it counts: without leading and trailing
// spaces ("" = no placeholder).
func SlotName(s string) string { return strings.TrimSpace(s) }

// ImageOverride shows another image in every image placeholder named Slot (Element.Slot)
// of the zone's presentations while the rule is active.
type ImageOverride struct {
	Slot    string `json:"slot"`
	AssetID string `json:"assetId"`
}

// NoGroupID targets the screens of a zone that are in no display group.
const NoGroupID = "ungrouped"

// GroupPlaylist sets the playlist of one display group of the zone (or NoGroupID).
type GroupPlaylist struct {
	GroupID    string `json:"groupId"`
	PlaylistID string `json:"playlistId"`
}

// Rule is a time schedule rule (see ARCHITECTURE §5.4). A rule changes only what it sets:
// the playlist of all screens, the playlist of single display groups,
// prices, showing or hiding the ticker; everything else stays as lower rules have it.
type Rule struct {
	ID         string  `json:"id"`
	Revision   int64   `json:"revision"`
	Name       string  `json:"name"`
	Scope      string  `json:"scope"`
	ZoneID     string  `json:"zoneId,omitempty"`
	Window     *Window `json:"window,omitempty"`
	PlaylistID string  `json:"playlistId,omitempty"`
	// GroupPlaylists: playlists of single display groups (zone and default rules only).
	GroupPlaylists []GroupPlaylist `json:"groupPlaylists,omitempty"`
	Prices         []PriceOverride `json:"prices"`
	Ticker         *RuleTicker     `json:"ticker,omitempty"`
	// Images swapped in the placeholders of the zone's presentations.
	Images  []ImageOverride `json:"images,omitempty"`
	Enabled bool            `json:"enabled"`
	// EventID and EventPart: the event the rule belongs to and the number of its change
	// ("" = a standalone rule). Rules of an event are written through the event only.
	EventID   string `json:"eventId,omitempty"`
	EventPart int    `json:"eventPart,omitempty"`
}

// validate checks a window; field errors are reported under path (e.g. "window" or
// "items[2].window"): weekdays, start and end, and the period.
func (w *Window) validate(path string) error {
	if len(w.Days) == 0 {
		return fieldErr(path+".days", "required")
	}
	seen := map[int]bool{}
	for _, d := range w.Days {
		if d < 1 || d > 7 || seen[d] {
			return fieldErr(path+".days", "invalid")
		}
		seen[d] = true
	}
	if _, err := ParseHHMM(w.Start); err != nil {
		return fieldErr(path+".start", "invalid")
	}
	if _, err := ParseHHMM(w.End); err != nil {
		return fieldErr(path+".end", "invalid")
	}
	return w.validatePeriod(path)
}

// validatePeriod checks From and Until: valid dates, Until not before From, and – for a
// period shorter than a week – at least one of the weekdays inside it (else the window
// would never apply).
func (w *Window) validatePeriod(path string) error {
	from, until := -1, -1
	if w.From != "" {
		d, err := DayNumber(w.From)
		if err != nil {
			return fieldErr(path+".from", "invalid")
		}
		from = d
	}
	if w.Until != "" {
		d, err := DayNumber(w.Until)
		if err != nil {
			return fieldErr(path+".until", "invalid")
		}
		until = d
	}
	if from < 0 || until < 0 {
		return nil
	}
	if until < from {
		return fieldErr(path+".until", "before_from")
	}
	if until-from < 6 {
		for d := from; d <= until; d++ {
			for _, x := range w.Days {
				if x == ISOWeekdayOfDay(d) {
					return nil
				}
			}
		}
		return fieldErr(path+".days", "no_day_in_range")
	}
	return nil
}

// ParseHHMM parses "HH:MM" (00:00..23:59) into minutes since midnight. Exactly two ASCII
// digits are required on each side: no signs, spaces or other number forms.
func ParseHHMM(s string) (int, error) {
	h, m, ok := strings.Cut(s, ":")
	if !ok || !twoDigits(h) || !twoDigits(m) {
		return 0, fmt.Errorf("invalid time %q (expected HH:MM)", s)
	}
	hh := int(h[0]-'0')*10 + int(h[1]-'0')
	mm := int(m[0]-'0')*10 + int(m[1]-'0')
	if hh > 23 || mm > 59 {
		return 0, fmt.Errorf("invalid time %q (expected HH:MM)", s)
	}
	return hh*60 + mm, nil
}

func twoDigits(s string) bool {
	return len(s) == 2 && s[0] >= '0' && s[0] <= '9' && s[1] >= '0' && s[1] <= '9'
}

// Validate checks the structural validity of a rule (not overlaps, not references).
func (r *Rule) Validate() error {
	if strings.TrimSpace(r.Name) == "" {
		return fieldErr("name", "required")
	}
	if utf8.RuneCountInString(r.Name) > MaxRuleNameRunes {
		return fieldErr("name", "too_long")
	}
	switch r.Scope {
	case ScopeZone:
		if r.ZoneID == "" {
			return fieldErr("zoneId", "required")
		}
		if r.Window == nil {
			return fieldErr("window", "required")
		}
	case ScopeGlobal:
		if r.ZoneID != "" {
			return fieldErr("zoneId", "must_be_empty")
		}
		if r.Window == nil {
			return fieldErr("window", "required")
		}
	case ScopeDefault:
		if r.ZoneID == "" {
			return fieldErr("zoneId", "required")
		}
		if r.Window != nil {
			return fieldErr("window", "must_be_empty")
		}
	default:
		return fieldErr("scope", "invalid")
	}
	if r.Window != nil {
		if err := r.Window.validate("window"); err != nil {
			return err
		}
	}
	if r.PlaylistID == "" && len(r.GroupPlaylists) == 0 && len(r.Prices) == 0 && r.Ticker == nil && len(r.Images) == 0 {
		return fieldErr("playlistId", "playlist_prices_or_ticker_required")
	}
	if len(r.Images) > MaxRuleImages {
		return fieldErr("images", "too_many")
	}
	slots := map[string]bool{}
	for i, im := range r.Images {
		slot := SlotName(im.Slot)
		switch {
		case slot == "":
			return fieldErr(fmt.Sprintf("images[%d].slot", i), "required")
		case utf8.RuneCountInString(slot) > MaxSlotRunes:
			return fieldErr(fmt.Sprintf("images[%d].slot", i), "too_long")
		case slots[slot]:
			return fieldErr(fmt.Sprintf("images[%d].slot", i), "duplicate")
		case im.AssetID == "":
			return fieldErr(fmt.Sprintf("images[%d].assetId", i), "required")
		}
		slots[slot] = true
	}
	if len(r.GroupPlaylists) > 0 && r.Scope == ScopeGlobal {
		return fieldErr("groupPlaylists", "must_be_empty") // groups belong to a zone
	}
	groups := map[string]bool{}
	for _, g := range r.GroupPlaylists {
		if g.GroupID == "" || g.PlaylistID == "" || groups[g.GroupID] {
			return fieldErr("groupPlaylists", "invalid")
		}
		groups[g.GroupID] = true
	}
	if r.Ticker != nil {
		if r.Ticker.Hide {
			if r.Ticker.Text != "" || r.Ticker.TemplateID != "" {
				return fieldErr("ticker.text", "must_be_empty")
			}
		} else {
			if strings.TrimSpace(r.Ticker.Text) == "" {
				return fieldErr("ticker.text", "required")
			}
			if utf8.RuneCountInString(r.Ticker.Text) > MaxTickerRunes {
				return fieldErr("ticker.text", "too_long")
			}
		}
	}
	seen := map[string]bool{}
	for i, p := range r.Prices {
		key := "p:" + p.ProductID
		if p.CategoryID != "" {
			key = "c:" + p.CategoryID
		}
		if (p.ProductID == "") == (p.CategoryID == "") || seen[key] {
			return fieldErr("prices", "invalid")
		}
		seen[key] = true
		if err := p.Price.Validate(fmt.Sprintf("prices[%d].price", i)); err != nil {
			return err
		}
	}
	return nil
}

// FieldError describes an invalid input field; Code is translated by the UI.
type FieldError struct {
	Field string `json:"field"`
	Code  string `json:"code"`
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Code }

func fieldErr(field, code string) error { return &FieldError{Field: field, Code: code} }

// MaxEventChanges bounds the changes of one event.
const MaxEventChanges = 50

// Event is one time window with several changes (ARCHITECTURE §5.4): every change sets
// things for some zones (or for all zones). The server stores each change as rules that
// share the event's window, name and switch (Rule.EventID, Rule.EventPart); screens see
// ordinary rules.
type Event struct {
	ID       string        `json:"id"`
	Revision int64         `json:"revision"`
	Name     string        `json:"name"`
	Window   Window        `json:"window"`
	Enabled  bool          `json:"enabled"`
	Changes  []EventChange `json:"changes"`
}

// EventChange is what an event changes in some zones: the same as a rule changes.
type EventChange struct {
	// ZoneIDs are the zones it changes; AllZones changes every zone (a global rule).
	ZoneIDs  []string `json:"zoneIds"`
	AllZones bool     `json:"allZones,omitempty"`
	// PlaylistID is the playlist of all screens of the zones.
	PlaylistID string `json:"playlistId,omitempty"`
	// GroupPlaylists: playlists of single display groups (a change of one zone only).
	GroupPlaylists []GroupPlaylist `json:"groupPlaylists,omitempty"`
	Prices         []PriceOverride `json:"prices"`
	Ticker         *RuleTicker     `json:"ticker,omitempty"`
	Images         []ImageOverride `json:"images,omitempty"`
}

// Rules are the rules an event is stored as (ids empty): one per zone of every change, or
// one global rule for a change of all zones. Validate the event first.
func (e *Event) Rules() []Rule {
	var out []Rule
	for i, ch := range e.Changes {
		base := Rule{Name: e.Name, Scope: ScopeZone, Window: copyWindow(e.Window), PlaylistID: ch.PlaylistID,
			Prices: append([]PriceOverride{}, ch.Prices...), Images: append([]ImageOverride(nil), ch.Images...),
			Enabled: e.Enabled, EventID: e.ID, EventPart: i}
		if ch.Ticker != nil {
			t := *ch.Ticker
			base.Ticker = &t
		}
		if ch.AllZones {
			base.Scope = ScopeGlobal
			out = append(out, base)
			continue
		}
		for _, z := range ch.ZoneIDs {
			r := base
			r.ZoneID = z
			r.Window = copyWindow(e.Window)
			r.Prices = append([]PriceOverride{}, ch.Prices...)
			r.Images = append([]ImageOverride(nil), ch.Images...)
			if len(ch.ZoneIDs) == 1 {
				r.GroupPlaylists = append([]GroupPlaylist(nil), ch.GroupPlaylists...)
			}
			out = append(out, r)
		}
	}
	return out
}

// Validate checks an event: name, window, changes and what every change sets (the rules it
// is stored as). Field errors name the change, e.g. "changes[1].zoneIds".
func (e *Event) Validate() error {
	if strings.TrimSpace(e.Name) == "" {
		return fieldErr("name", "required")
	}
	if utf8.RuneCountInString(e.Name) > MaxRuleNameRunes {
		return fieldErr("name", "too_long")
	}
	if err := e.Window.validate("window"); err != nil {
		return err
	}
	if len(e.Changes) == 0 {
		return fieldErr("changes", "required")
	}
	if len(e.Changes) > MaxEventChanges {
		return fieldErr("changes", "too_many")
	}
	for i, ch := range e.Changes {
		path := fmt.Sprintf("changes[%d]", i)
		switch {
		case ch.AllZones && len(ch.ZoneIDs) > 0:
			return fieldErr(path+".zoneIds", "must_be_empty")
		case !ch.AllZones && len(ch.ZoneIDs) == 0:
			return fieldErr(path+".zoneIds", "required")
		case len(ch.GroupPlaylists) > 0 && len(ch.ZoneIDs) != 1:
			return fieldErr(path+".groupPlaylists", "must_be_empty") // groups belong to one zone
		}
		seen := map[string]bool{}
		for _, z := range ch.ZoneIDs {
			if z == "" || seen[z] {
				return fieldErr(path+".zoneIds", "invalid")
			}
			seen[z] = true
		}
	}
	for _, r := range e.Rules() {
		if err := r.Validate(); err != nil {
			var fe *FieldError
			if errors.As(err, &fe) {
				return fieldErr(fmt.Sprintf("changes[%d].%s", r.EventPart, fe.Field), fe.Code)
			}
			return err
		}
	}
	return nil
}

func copyWindow(w Window) *Window {
	c := w
	c.Days = append([]int(nil), w.Days...)
	return &c
}

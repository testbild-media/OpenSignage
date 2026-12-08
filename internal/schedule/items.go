package schedule

import (
	"time"

	"opensignage/internal/contracts"
)

// Item is a playlist item as far as the schedule is concerned: its id and its time window
// (nil = it always plays).
type Item struct {
	ID     string
	Window *contracts.Window
}

// boundaryDays is how far back the start of the current item set is looked for. Item
// windows repeat every week, so one week (plus the day of a window over midnight) holds
// the last change of every weekly window; older changes only matter while the anchor of
// the playlist itself (a zone closed for longer) lies even further back.
const boundaryDays = 8

// ActiveItems returns the items of a playlist that play at now and the anchor of the
// synchronous playback. Items without a window always play; an item with a window only
// inside it. When the items that play change (a window starts or ends), the playlist starts
// over from its first playing item: the anchor is the latest such change after since (the
// anchor of the playlist itself). active is nil when no item has a window (all play) and
// an empty, non-nil slice when none plays now.
func ActiveItems(items []Item, since, now time.Time, loc *time.Location) (active []string, anchor time.Time) {
	if loc == nil {
		loc = time.UTC
	}
	anchor = since
	windowed := false
	for _, it := range items {
		if it.Window != nil {
			windowed = true
			break
		}
	}
	if !windowed {
		return nil, anchor
	}
	local := now.In(loc)
	active = []string{}
	for _, it := range items {
		if it.Window == nil || WindowActive(*it.Window, local) {
			active = append(active, it.ID)
		}
		if it.Window != nil {
			if b, ok := lastBoundary(*it.Window, local, since); ok && b.After(anchor) {
				anchor = b
			}
		}
	}
	return active, anchor
}

// lastBoundary is the latest start or end of an occurrence of the window that lies after
// since and not after now (local wall clock, as WindowActive sees it).
func lastBoundary(w contracts.Window, now, since time.Time) (time.Time, bool) {
	start, err1 := contracts.ParseHHMM(w.Start)
	if err1 != nil {
		return time.Time{}, false
	}
	_, length := span(w)
	var best time.Time
	found := false
	today := midnight(now)
	for k := 0; k <= boundaryDays; k++ {
		day := today.AddDate(0, 0, -k)
		if day.AddDate(0, 0, 2).Before(since) {
			break // occurrences starting this early end before since (a window is at most 24 h)
		}
		if !hasDay(w.Days, isoWeekday(day)) || !InPeriod(w, day) {
			continue
		}
		for _, b := range []time.Time{
			time.Date(day.Year(), day.Month(), day.Day(), 0, start, 0, 0, now.Location()),
			time.Date(day.Year(), day.Month(), day.Day(), 0, start+length, 0, 0, now.Location()),
		} {
			if !b.After(now) && b.After(since) && (!found || b.After(best)) {
				best, found = b, true
			}
		}
	}
	return best, found
}

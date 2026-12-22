package devices

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"opensignage/internal/contracts"
	"opensignage/internal/server/core"
	"opensignage/internal/server/httpx"
	"opensignage/internal/server/zoneeval"
)

// previewScreen is one screen of the zone in the preview: a device, or a display group (or
// the zone) without device, with what the schedule plays there.
type previewScreen struct {
	DeviceID  string `json:"deviceId,omitempty"`
	Name      string `json:"name,omitempty"`
	Online    bool   `json:"online"`
	GroupID   string `json:"groupId,omitempty"`
	GroupName string `json:"groupName,omitempty"`
	Position  int    `json:"position"`
	// Width/Height: the screen as the content sees it (after rotation); ScaleMode as configured.
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	ScaleMode string `json:"scaleMode"`
	// Kind: closed | rule | cleared; PlaylistID with the anchor of the synchronous playback.
	Kind       string `json:"kind"`
	PlaylistID string `json:"playlistId,omitempty"`
	RuleID     string `json:"ruleId,omitempty"`
	Since      string `json:"since,omitempty"`
	// Items of the playlist that play at the moment (null = all; items with a time window
	// outside of it are left out).
	Items []string `json:"items"`
}

type previewResult struct {
	ZoneID    string `json:"zoneId"`
	ZoneName  string `json:"zoneName"`
	At        string `json:"at"`
	Timezone  string `json:"timezone"`
	ZoneState string `json:"zoneState"` // the state the preview shows (real or chosen)
	// Manifest is the deployment the screens get (built now, so it contains what is published).
	Manifest *contracts.Manifest        `json:"manifest"`
	Live     *contracts.LiveState       `json:"live"`
	Prices   map[string]contracts.Money `json:"prices"`
	Ticker   *zoneeval.Ticker           `json:"ticker"`
	// Images that active rules swap into image placeholders (slot -> asset id).
	Images      map[string]string     `json:"images"`
	ActiveRules []zoneeval.ActiveRule `json:"activeRules"`
	Screens     []previewScreen       `json:"screens"`
}

// zonePreview answers "what do the screens of this zone show" – now or at another moment
// (`at`: RFC 3339, or local date and time "2006-01-02T15:04" in the server's time zone), with
// the real zone state or a chosen one (`state`: OPEN | CLOSED). Every screen is evaluated
// from the deployment manifest exactly as its player does it, so the preview works without
// a single device online.
func (m *Module) zonePreview(w http.ResponseWriter, r *http.Request, p *core.Principal) error {
	ctx := r.Context()
	zoneID := r.PathValue("id")
	if !visible(p, zoneID) {
		return httpx.ErrNotFound
	}
	q := r.URL.Query()
	loc := m.app.Settings.Location()
	at := time.Now()
	if v := q.Get("at"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			t, err = time.ParseInLocation("2006-01-02T15:04", v, loc)
		}
		if err != nil {
			return httpx.Invalid("at", "invalid")
		}
		at = t
	}
	stateOverride := ""
	switch v := q.Get("state"); v {
	case "":
	case contracts.ZoneOpen, contracts.ZoneClosed:
		stateOverride = v
	default:
		return httpx.Invalid("state", "invalid_value")
	}

	snap, err := zoneeval.Evaluate(ctx, m.app.DB, m.builder, zoneID, zoneeval.Options{
		At:            at,
		StateOverride: stateOverride,
		Location:      loc,
	})
	if errors.Is(err, zoneeval.ErrZoneNotFound) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}

	out := previewResult{
		ZoneID:      snap.ZoneID,
		ZoneName:    snap.ZoneName,
		At:          snap.At.In(loc).Format(time.RFC3339),
		Timezone:    loc.String(),
		ZoneState:   snap.ZoneState,
		Manifest:    snap.Manifest,
		Live:        snap.Live,
		Prices:      snap.Prices,
		Ticker:      snap.Ticker,
		Images:      snap.Images,
		ActiveRules: snap.ActiveRules,
		Screens:     []previewScreen{},
	}

	screen := func(s previewScreen) previewScreen {
		res := snap.EvalGroup(s.GroupID)
		s.Kind, s.PlaylistID, s.RuleID, s.Items = res.Kind, res.PlaylistID, res.RuleID, res.Items
		if res.Since != nil {
			s.Since = res.Since.In(loc).Format(time.RFC3339Nano)
		}
		if s.Width <= 0 || s.Height <= 0 {
			s.Width, s.Height = 1920, 1080
		}
		if s.ScaleMode == "" {
			s.ScaleMode = "contain"
		}
		if s.Position <= 0 {
			s.Position = 1
		}
		return s
	}
	rows, err := m.app.DB.R.QueryContext(ctx, deviceSelect+` WHERE d.zone_id = ?
		ORDER BY g.id IS NULL, g.sort, g.name COLLATE NOCASE, d.position, d.name COLLATE NOCASE, d.id`, zoneID)
	if err != nil {
		return err
	}
	devs, err := scanDevices(rows)
	if err != nil {
		return err
	}
	withDevices := map[string]bool{}
	for _, dv := range devs {
		w, h := screenSize(dv)
		out.Screens = append(out.Screens, screen(previewScreen{DeviceID: dv.ID, Name: dv.Name, Online: m.hub.get(dv.ID) != nil,
			GroupID: dv.GroupID, GroupName: dv.GroupName, Position: dv.Position, Width: w, Height: h, ScaleMode: dv.Config.ScaleMode}))
		withDevices[dv.GroupID] = true
	}
	// Places without a device are shown as well: every display group without device (and, in a
	// zone without any device, the screens without group) with one screen per track of its
	// playlist, so a menu wall can be checked before its players are set up.
	virtual := func(groupID, groupName string) {
		first := screen(previewScreen{GroupID: groupID, GroupName: groupName})
		out.Screens = append(out.Screens, first)
		for pos := 2; pos <= snap.Tracks[first.PlaylistID] && pos <= contracts.MaxPlaylistScreens; pos++ {
			out.Screens = append(out.Screens, screen(previewScreen{GroupID: groupID, GroupName: groupName, Position: pos}))
		}
	}
	for _, g := range snap.Manifest.Groups {
		if !withDevices[g.ID] {
			virtual(g.ID, g.Name)
		}
	}
	if len(devs) == 0 {
		virtual("", "")
	}
	return httpx.OK(w, out)
}

// screenSize is the screen as the content sees it: the size the device reported, else the
// configured display mode (rotated), else 0 (unknown).
func screenSize(d *deviceRow) (int, int) {
	var st contracts.DeviceStatus
	if len(d.LastStatus) > 0 && json.Unmarshal(d.LastStatus, &st) == nil && st.Display != nil && st.Display.Width > 0 && st.Display.Height > 0 {
		return st.Display.Width, st.Display.Height
	}
	c := d.Config.Display
	if c.Width > 0 && c.Height > 0 {
		if c.Rotation == 90 || c.Rotation == 270 {
			return c.Height, c.Width
		}
		return c.Width, c.Height
	}
	return 0, 0
}

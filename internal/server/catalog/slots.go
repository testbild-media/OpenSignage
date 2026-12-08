package catalog

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"opensignage/internal/contracts"
	"opensignage/internal/server/access"
	"opensignage/internal/server/core"
	"opensignage/internal/server/httpx"
)

// slotInfo is one image placeholder name and the presentations that use it.
type slotInfo struct {
	Name          string     `json:"name"`
	Presentations []namedRef `json:"presentations"`
}

// listSlots serves GET /api/v1/schedules/slots: the names of the image placeholders in the
// presentations the user can see (drafts of presentations that are not deleted), for the
// images of a time schedule rule.
func (m *Module) listSlots(w http.ResponseWriter, r *http.Request, p *core.Principal) error {
	ctx := r.Context()
	rows, err := m.app.DB.R.QueryContext(ctx, `SELECT id, name, draft FROM presentations WHERE archived_at IS NULL
		ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return err
	}
	type pres struct{ id, name, draft string }
	var all []pres
	for rows.Next() {
		var x pres
		if err := rows.Scan(&x.id, &x.name, &x.draft); err != nil {
			rows.Close()
			return err
		}
		if strings.Contains(x.draft, `"slot"`) {
			all = append(all, x)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var u *access.Usage
	if !p.Unrestricted() && len(all) > 0 {
		if u, err = access.Load(ctx, m.app.DB.R); err != nil {
			return err
		}
	}
	byName := map[string]*slotInfo{}
	for _, x := range all {
		if u != nil {
			by, err := access.Creator(ctx, m.app.DB.R, "presentations", x.id)
			if err != nil {
				return err
			}
			zones, global := u.PresentationZones(x.id)
			if !access.Decide(p, zones, global, by).View {
				continue
			}
		}
		var doc contracts.Presentation
		if json.Unmarshal([]byte(x.draft), &doc) != nil {
			continue
		}
		seen := map[string]bool{}
		for _, s := range doc.Slides {
			for _, e := range s.Elements {
				name := contracts.SlotName(e.Slot)
				if e.Type != contracts.ElImage || name == "" || seen[name] {
					continue
				}
				seen[name] = true
				si := byName[name]
				if si == nil {
					si = &slotInfo{Name: name, Presentations: []namedRef{}}
					byName[name] = si
				}
				si.Presentations = append(si.Presentations, namedRef{ID: x.id, Name: x.name})
			}
		}
	}
	out := make([]slotInfo, 0, len(byName))
	for _, si := range byName {
		out = append(out, *si)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].Name < out[j].Name
	})
	return httpx.OK(w, map[string]any{"slots": out})
}

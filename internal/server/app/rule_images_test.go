package app

import (
	"testing"

	"opensignage/internal/contracts"
	"opensignage/internal/server/devices/devtest"
)

// A rule swaps the image of a placeholder: the presentation names an image element as the
// placeholder, the rule sets another image for that name while it is active. The server
// checks the images, refuses overlapping rules that swap the same placeholder, lists the
// placeholders for the rule dialog and shows the rule as a user of the image.
func TestRuleImages(t *testing.T) {
	e := catSetup(t)
	c := e.admin
	z := e.zone("Bar")
	own, special, video := e.seedAsset("image"), e.seedAsset("image"), e.seedAsset("video")
	// The swapped image is shipped to the screens: it needs its file.
	sha := devtest.Blob(t, e.srv.App.DB, e.srv.App.Cfg.DataDir, "special image", "image/png")
	if _, err := e.srv.App.DB.W.Exec(`UPDATE media_assets SET blob_sha256 = ? WHERE id = ?`, sha, special); err != nil {
		t.Fatal(err)
	}

	// A presentation with a placeholder "Special" (spaces around the name do not count).
	pid, created := e.newPres("Drinks", 1920, 1080)
	doc := cntDoc(t, created)
	doc.Slides[0].Elements = append(doc.Slides[0].Elements, contracts.Element{ID: "img-special", Type: contracts.ElImage, Name: "Special",
		X: 100, Y: 100, W: 400, H: 300, Opacity: 1, AssetID: own, Fit: "contain", Slot: " Special "})
	e.savePres(pid, 1, doc)
	e.expect(c, "POST", "/api/v1/presentations/"+pid+"/publish", nil, 200, "")
	// Only images can be placeholders.
	bad := doc
	bad.Slides = []contracts.Slide{doc.Slides[0]}
	bad.Slides[0].Elements = []contracts.Element{{ID: "v", Type: contracts.ElVideo, X: 0, Y: 0, W: 10, H: 10, Opacity: 1, AssetID: video, Fit: "contain", Slot: "x"}}
	r := e.expect(c, "PUT", "/api/v1/presentations/"+pid+"/draft", map[string]any{"revision": 2, "doc": bad}, 422, "")
	if p := asList(asMap(asMap(r["error"])["params"])["problems"]); len(p) != 1 || p[0] != "slides[0].elements[0].slot: must_be_empty" {
		t.Fatalf("slot on a video: %v", r)
	}

	slots := asList(e.expect(c, "GET", "/api/v1/schedules/slots", nil, 200, "")["slots"])
	if len(slots) != 1 || asMap(slots[0])["name"] != "Special" || asMap(asList(asMap(slots[0])["presentations"])[0])["name"] != "Drinks" {
		t.Fatalf("slots: %v", slots)
	}

	pl := e.rvPlaylist("Bar", true, rvItem("drinks", "presentation", pid, map[string]any{"play": map[string]any{"mode": "repeat", "count": 1}}))
	e.expect(c, "POST", "/api/v1/schedules", map[string]any{"name": "Default", "scope": "default", "zoneId": z, "playlistId": pl, "prices": []any{}}, 200, "")
	window := map[string]any{"days": []int{5}, "start": "18:00", "end": "19:00"}
	hour := e.expect(c, "POST", "/api/v1/schedules", map[string]any{"name": "Special 18", "scope": "zone", "zoneId": z, "window": window, "prices": []any{},
		"images": []any{map[string]any{"slot": " Special ", "assetId": special}}}, 200, "")
	if im := asList(hour["images"]); len(im) != 1 || asMap(im[0])["slot"] != "Special" || asMap(im[0])["assetId"] != special {
		t.Fatalf("stored images: %v", hour["images"])
	}

	// Checks: unknown image, a video, the same placeholder twice, no name.
	for _, x := range []struct {
		images []any
		field  string
		code   string
	}{
		{[]any{map[string]any{"slot": "A", "assetId": "nope"}}, "images[0].assetId", "unknown_asset"},
		{[]any{map[string]any{"slot": "A", "assetId": video}}, "images[0].assetId", "wrong_asset_kind"},
		{[]any{map[string]any{"slot": "A", "assetId": special}, map[string]any{"slot": "A ", "assetId": own}}, "images[1].slot", "duplicate"},
		{[]any{map[string]any{"slot": " ", "assetId": special}}, "images[0].slot", "required"},
	} {
		r := e.expect(c, "POST", "/api/v1/schedules", map[string]any{"name": "x", "scope": "zone", "zoneId": z,
			"window": map[string]any{"days": []int{1}, "start": "10:00", "end": "11:00"}, "prices": []any{}, "images": x.images}, 422, "")
		params := asMap(asMap(r["error"])["params"])
		if asStr(params["field"]) != x.field || asStr(params["reason"]) != x.code {
			t.Errorf("%v: %v", x.images, r)
		}
	}
	// An image alone is enough for a rule; an overlapping rule may not swap the same placeholder.
	e.expect(c, "POST", "/api/v1/schedules", map[string]any{"name": "Other", "scope": "zone", "zoneId": z,
		"window": map[string]any{"days": []int{5}, "start": "18:30", "end": "20:00"}, "prices": []any{},
		"images": []any{map[string]any{"slot": "Special", "assetId": own}}}, 409, "window_overlap")
	e.expect(c, "POST", "/api/v1/schedules", map[string]any{"name": "Other", "scope": "zone", "zoneId": z,
		"window": map[string]any{"days": []int{5}, "start": "18:30", "end": "20:00"}, "prices": []any{},
		"images": []any{map[string]any{"slot": "Logo", "assetId": own}}}, 200, "")

	// The zone preview swaps the image while the rule is active (2026-12-11 is a Friday).
	in := e.expect(c, "GET", "/api/v1/zones/"+z+"/preview?at=2026-12-11T18:10", nil, 200, "")
	if asMap(in["images"])["Special"] != special {
		t.Fatalf("images at 18:10: %v", in["images"])
	}
	if out := e.expect(c, "GET", "/api/v1/zones/"+z+"/preview?at=2026-12-11T17:10", nil, 200, ""); len(asMap(out["images"])) != 0 {
		t.Fatalf("images at 17:10: %v", out["images"])
	}

	// The media library shows the rule as a user of the image.
	usage := asList(e.expect(c, "GET", "/api/v1/media/"+special, nil, 200, "")["usage"])
	found := false
	for _, u := range usage {
		found = found || (asMap(u)["ownerType"] == "schedule" && asMap(u)["ownerName"] == "Special 18")
	}
	if !found {
		t.Fatalf("usage: %v", usage)
	}
	// Removing the images removes the usage.
	e.expect(c, "PATCH", "/api/v1/schedules/"+asStr(hour["id"]), map[string]any{"revision": hour["revision"], "images": []any{},
		"playlistId": pl}, 200, "")
	for _, u := range asList(e.expect(c, "GET", "/api/v1/media/"+special, nil, 200, "")["usage"]) {
		if asMap(u)["ownerType"] == "schedule" {
			t.Fatalf("usage after removing: %v", u)
		}
	}
}

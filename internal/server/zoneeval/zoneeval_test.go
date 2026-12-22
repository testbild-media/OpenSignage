package zoneeval

import (
	"encoding/json"
	"testing"

	"opensignage/internal/contracts"
)

func TestDeploymentFromManifest(t *testing.T) {
	win := &contracts.Window{Days: []int{1, 2}, Start: "09:00", End: "12:00"}
	wb, err := json.Marshal(win)
	if err != nil {
		t.Fatal(err)
	}
	man := &contracts.Manifest{
		ZoneID:           "z1",
		ClosedPlaylistID: "pl-closed",
		Playlists: []json.RawMessage{
			json.RawMessage(`{"id":"pl-wall","screens":3,"items":[{"id":"i1"},{"id":"i2","window":` + string(wb) + `}]}`),
			json.RawMessage(`{"id":"pl-plain","screens":1,"items":[{"id":"i3"}]}`),
		},
	}
	dep, tracks := DeploymentFromManifest("z1", man)
	if !dep.Playlists["pl-wall"] || !dep.Playlists["pl-plain"] {
		t.Fatalf("expected both playlists indexed: %+v", dep.Playlists)
	}
	if tracks["pl-wall"] != 3 || tracks["pl-plain"] != 1 {
		t.Fatalf("unexpected track counts: %+v", tracks)
	}
	if len(dep.Items["pl-wall"]) != 2 || dep.Items["pl-wall"][1].Window == nil {
		t.Fatalf("expected windowed items preserved: %+v", dep.Items["pl-wall"])
	}
	if _, ok := dep.Items["pl-plain"]; ok {
		t.Fatalf("plain playlist should not populate Items map")
	}
}

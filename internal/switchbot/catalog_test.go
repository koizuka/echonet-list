package switchbot

import (
	api "github.com/nasa9084/go-switchbot/v5"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestZeroCatalog(t *testing.T) {
	var c Catalog
	next, err := c.Merge([]api.Device{{ID: "aabbccddee01", Type: api.Meter}})
	if err != nil || len(next) != 1 {
		t.Fatal(next, err)
	}
}

func TestCatalog(t *testing.T) {
	file := filepath.Join(t.TempDir(), "meters.json")
	fixed := map[string]int{"AA:BB:CC:DD:EE:01": 3}
	c, err := LoadCatalog(file, fixed)
	if err != nil {
		t.Fatal(err)
	}
	next, err := c.Merge([]api.Device{
		{ID: "aabbccddee01", Name: "Room", Type: api.Meter},
		{ID: "aabbccddee03", Name: "Other", Type: api.MeterPlus},
		{ID: "aabbccddee02", Name: "Outside", Type: api.WoIOSensor},
		{ID: "aabbccddee04", Name: "Not a meter", Type: "Smart Lock Ultra"},
	})
	if err != nil || len(next) != 3 || next["AABBCCDDEE01"].Instance != 3 || next["AABBCCDDEE02"].Instance != 1 || next["AABBCCDDEE03"].Instance != 2 {
		t.Fatalf("%+v %v", next, err)
	}
	if err = next.Save(file); err != nil {
		t.Fatal(err)
	}
	stat, err := os.Stat(file)
	if err != nil || stat.Mode().Perm()&0077 != 0 {
		t.Fatal("unprotected catalog")
	}
	loaded, err := LoadCatalog(file, fixed)
	if err != nil || !maps.Equal(loaded, next) {
		t.Fatal("catalog did not persist")
	}
	renamed, err := loaded.Merge([]api.Device{{ID: "aabbccddee02", Type: api.WoIOSensor, Name: "New"}})
	if err != nil || renamed["AABBCCDDEE02"] != (Meter{Instance: 1, Name: "New"}) || len(renamed) != 3 || loaded["AABBCCDDEE02"].Name != "Outside" {
		t.Fatal("rename or missing device mishandled")
	}
	if _, err := LoadCatalog(file, map[string]int{"aabbccddee01": 1}); err == nil {
		t.Fatal("accepted instance reassignment")
	}
	if _, err := loaded.Refresh(t.Context(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing credentials accepted")
	}
}

func TestHub2Catalog(t *testing.T) {
	const id = "AABBCCDDEE02"
	c := Catalog{"AABBCCDDEE01": {Instance: 1, Name: "Meter"}}
	next, err := c.Merge([]api.Device{{ID: id, Type: api.Hub2, Name: "Hub"}, {ID: "AABBCCDDEE03", Type: "Hub Mini"}})
	if err != nil || len(next) != 2 || next[id] != (Meter{Hub2: true, Instance: 2, Name: "Hub"}) {
		t.Fatalf("%+v %v", next, err)
	}
	renamed, err := next.Merge([]api.Device{{ID: id, Type: api.Hub2, Name: "Room"}})
	if err != nil || renamed[id] != (Meter{Hub2: true, Instance: 2, Name: "Room"}) {
		t.Fatalf("%+v %v", renamed, err)
	}
}

func TestBlindCatalog(t *testing.T) {
	c := Catalog{"AABBCCDDEE01": {Instance: 1}}
	next, err := c.Merge([]api.Device{{ID: "aabbccddee02", Type: api.BlindTilt, Name: "Slats"}})
	if err != nil || next["AABBCCDDEE02"] != (Meter{Instance: 2, Blind: true, Name: "Slats"}) {
		t.Fatal(next, err)
	}
	if _, err := next.Merge([]api.Device{{ID: "aabbccddee02", Type: api.Meter}}); err == nil {
		t.Fatal("retyped blind")
	}
}

func TestBlindReading(t *testing.T) {
	m := []byte{0, 0, 0, 0, 0, 0, 0, 1, 128 + 36, 0x1f}
	if v := blindReading(100, m); v == nil || *v != (BlindReading{Position: 36, Battery: 100, Light: 1, Calibrated: true, Moving: true}) {
		t.Fatal(v)
	}
	if blindReading(101, m) != nil || blindReading(1, m[:9]) != nil {
		t.Fatal("invalid packet")
	}
	m[8] = 101
	if blindReading(1, m) != nil {
		t.Fatal("invalid position")
	}
}

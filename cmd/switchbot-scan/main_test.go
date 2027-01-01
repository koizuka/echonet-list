package main

import (
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestDecode(t *testing.T) {
	for _, tc := range []struct {
		name string
		s, m []byte
		want string
	}{
		{"empty", nil, nil, "Unknown"},
		{"unknown", []byte{1, 0, 50, 1, 128, 50}, nil, "Unknown(0x01)"},
		{"flags", []byte{0xd4, 0, 0xda, 0xf5, 0x97, 0xb0}, nil, "Meter 23.5 48 90"},
		{"negative", []byte{'i', 0, 100, 2, 3, 45}, nil, "MeterPlus -3.2 45 100"},
		{"short", []byte{'T', 0, 50, 1}, nil, "Meter - - 50"},
		{"bad fraction", []byte{'T', 0, 127, 10, 130, 22}, nil, "Meter - - -"},
		{"bad humidity", []byte{'i', 0, 70, 2, 130, 127}, nil, "MeterPlus - - 70"},
		{"outdoor", []byte{'w', 0, 40}, append(make([]byte, 8), 7, 0x84, 88), "Outdoor 4.7 88 40"},
		{"truncated outdoor", []byte{'w', 0, 40, 0, 0, 0}, make([]byte, 10), "Outdoor - - 40"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.Join(strings.Fields(decode(tc.s, tc.m)), " "); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCollect(t *testing.T) {
	seen := map[dbus.ObjectPath]props{}
	path := dbus.ObjectPath(adapter + "/dev_AA_BB_CC_DD_EE_FF")
	collect(seen, &dbus.Signal{Name: manager + ".InterfacesAdded", Body: []any{path, map[string]props{device: {"RSSI": dbus.MakeVariant(int16(-80))}}}})
	for _, p := range []dbus.ObjectPath{path, "/org/bluez/hci1/dev_AA"} {
		collect(seen, &dbus.Signal{Path: p, Name: properties + ".PropertiesChanged", Body: []any{device, props{"ServiceData": dbus.MakeVariant(map[string]dbus.Variant{}), "Name": dbus.MakeVariant("private")}, []string{}}})
	}
	if len(seen) != 1 || len(seen[path]) != 2 || seen[path]["RSSI"].Value() != int16(-80) || seen[path]["ServiceData"].Value() == nil {
		t.Fatalf("unexpected scan data: %v", seen)
	}
}

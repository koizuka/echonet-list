package switchbot

import (
	"strings"
	"testing"
	"time"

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
	stats := map[dbus.ObjectPath]timing{}
	start := time.Unix(0, 0)
	initial := props{"RSSI": dbus.MakeVariant(int16(-80))}
	collect(seen, &dbus.Signal{Name: manager + ".InterfacesAdded", Body: []any{path, map[string]props{device: initial}}}, stats, start)
	if len(stats) != 0 {
		t.Fatal("RSSI-only update counted")
	}
	data := props{
		"ServiceData":      dbus.MakeVariant(map[string]dbus.Variant{"0000fd3d-0000-1000-8000-00805f9b34fb": dbus.MakeVariant([]byte{'T'})}),
		"ManufacturerData": dbus.MakeVariant(map[uint16]dbus.Variant{0x0969: dbus.MakeVariant([]byte{1})}),
		"Name":             dbus.MakeVariant("private"),
	}
	for _, p := range []dbus.ObjectPath{path, "/org/bluez/hci1/dev_AA"} {
		collect(seen, &dbus.Signal{Path: p, Name: properties + ".PropertiesChanged", Body: []any{device, data, []string{}}}, stats, start.Add(time.Second))
	}
	collect(seen, &dbus.Signal{Path: path, Name: properties + ".PropertiesChanged", Body: []any{device, props{"RSSI": dbus.MakeVariant(int16(-75))}, []string{}}}, stats, start.Add(2*time.Second))
	if len(seen) != 1 || len(seen[path]) != 3 || seen[path]["RSSI"].Value() != int16(-75) || seen[path]["Name"].Value() != nil {
		t.Fatalf("unexpected scan data: %v", seen)
	}
	if len(stats) != 1 || stats[path].count != 1 {
		t.Fatalf("expected one event: %v", stats)
	}
}

func TestTiming(t *testing.T) {
	var sample timing
	start := time.Unix(0, 0)
	end := start.Add(30 * time.Second)
	check := func(want string) {
		t.Helper()
		if got := strings.Join(strings.Fields(sample.summary(start, end)), " "); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	sample.record(start.Add(3 * time.Second))
	check("1 3.0 - 27.0")
	sample.record(start.Add(20 * time.Second))
	sample.record(start.Add(21 * time.Second))
	check("3 3.0 17.0 9.0")
}

func TestAlternateIDs(t *testing.T) {
	m := append(make([]byte, 8), 4, 0x82, 61)
	if got := decode(nil, m); got != "Unknown" {
		t.Fatalf("company ID alone cannot identify a meter: %s", got)
	}
	for _, ids := range [][2]byte{{'T', 't'}, {'i', 'I'}, {'w', 'W'}, {'4', 0x14}, {'5', 0x15}} {
		for _, payload := range [][]byte{nil, m} {
			read := func(id byte) string { return decode([]byte{id, 0, 80, 3, 0x85, 60}, payload) }
			if got, want := read(ids[1]), read(ids[0]); got != want || strings.HasPrefix(got, "Unknown") {
				t.Errorf("%x: got %s, want %s", ids, got, want)
			}
		}
	}
}

func TestManufacturerOnly(t *testing.T) {
	m := append(make([]byte, 8), 4, 0x82, 61)
	for _, tc := range []struct {
		s, m      []byte
		confirmed bool
		want      string
	}{
		{nil, m, true, "Unknown 2.4 61 -"},
		{nil, m, false, "Unknown"},
		{nil, m[:10], true, "Unknown"},
		{[]byte{0x76}, m, true, "Hub2 - - -"},
		{[]byte{0x01}, m, true, "Unknown(0x01)"},
		{nil, append(make([]byte, 8), 12, 0x82, 61), true, "Unknown - - -"},
	} {
		if got := strings.Join(strings.Fields(decodeCandidate(tc.s, tc.m, tc.confirmed)), " "); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestHub2Advertisement(t *testing.T) {
	// Include plausible meter data at offset 8 to catch accidental fallback.
	m := []byte{0, 0, 0, 0, 0, 0, 0, 0, 1, 0x91, 30, 0, 6, 9, 0x99, 43, 0}
	for _, tc := range []struct {
		s, m []byte
		want string
	}{
		{[]byte{0x76, 0}, m, "Hub2 25.9 43 -"},
		{[]byte{0x56, 0}, m, "Hub2 25.9 43 -"},
		{[]byte{0xd6, 0}, m, "Hub2 25.9 43 -"},
		{[]byte{0xf6, 0, 60}, m[:16], "Hub2 25.9 43 -"},
		{[]byte{0x76}, m[:15], "Hub2 - - -"},
		{[]byte{0x76}, make([]byte, 16), "Hub2 - - -"},
	} {
		if got := strings.Join(strings.Fields(decode(tc.s, tc.m)), " "); got != tc.want {
			t.Errorf("got %q want %q", got, tc.want)
		}
	}
	for _, d := range [][]byte{{10, 0x99, 43}, {9, 0x99, 101}, {0, 0x80, 0}} {
		copy(m[13:], d)
		if _, ok := measurement("Hub2", nil, m); ok {
			t.Errorf("accepted invalid sample %x", d)
		}
	}
	copy(m[13:], []byte{2, 3, 0xe4})
	if got, ok := measurement("Hub2", nil, m); !ok || got != (Reading{-32, 100}) {
		t.Fatalf("bad split advertisement: %+v %v", got, ok)
	}
}

func TestMeterBattery(t *testing.T) {
	for _, model := range []byte{'T', 'i', 'w', '4', '5'} {
		for _, level := range []byte{0, 20, 100} {
			if v, ok := meterBattery([]byte{model, 0, 128 | level}); !ok || v != level {
				t.Fatalf("model %x: %d, %v", model, v, ok)
			}
		}
	}
	for _, s := range [][]byte{nil, {'T', 0}, {'i', 0, 101}, {'v', 0, 50}, {'x', 0, 10}} {
		if _, ok := meterBattery(s); ok {
			t.Fatal(s)
		}
	}
}

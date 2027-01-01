package switchbot

import "testing"

func TestMeterConfiguration(t *testing.T) {
	const key = "aabbccddeeff"
	m, err := NewMeters(map[string]int{key: 4})
	if err != nil || m[adapter+"/dev_AA_BB_CC_DD_EE_FF"] != 4 {
		t.Fatalf("invalid mapping: %v", err)
	}
	for _, entries := range []map[string]int{
		{key: 0}, {key: 128}, {"ggbbccddeeff": 1}, {key: 1, "AA:BB:CC:DD:EE:FF": 2}, {key: 1, "000000000001": 1},
	} {
		if _, err := NewMeters(entries); err == nil {
			t.Errorf("accepted invalid mapping %v", entries)
		}
	}
}

func TestHumidifierReading(t *testing.T) {
	b := make([]byte, 17)
	if humidifierReading(b[:16]) != nil {
		t.Fatal("accepted truncated frame")
	}
	b[7], b[9], b[11], b[16] = 0x86, 128+37, 0x91, 128+50
	for _, tc := range []struct{ mode, target, water, wantTarget, wantWater int }{
		{6, 178, 0x91, 50, 1}, {5, 60, 2, 60, 2}, {1, 50, 3, -1, 3}, {8, 50, 0, -1, 0}, {6, 101, 1, -1, 1}, {6, 0, 0, 0, 0},
	} {
		b[7], b[16], b[11] = 128+byte(tc.mode), byte(tc.target), byte(tc.water)
		got := humidifierReading(b)
		if !got.On || int(got.Mode) != tc.mode || got.Target != tc.wantTarget || got.Water != tc.wantWater {
			t.Fatalf("%+v: %+v", tc, got)
		}
	}
	b[8] = 4
	if humidifierReading(b).Water != -1 {
		t.Fatal("removed tank appears empty")
	}
}

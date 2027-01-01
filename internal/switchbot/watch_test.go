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

package server

import (
	"context"
	"echonet-list/echonet_lite"
	"echonet-list/echonet_lite/handler"
	"echonet-list/internal/switchbot"
	"echonet-list/protocol"
	"encoding/json"
	"testing"
	"time"
)

func TestMeterHistory(t *testing.T) {
	h, err := handler.NewECHONETLiteHandler(context.Background(), handler.ECHONETLieHandlerOptions{TestMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ws := &WebSocketServer{handler: h, deviceResolver: h.GetDataManagementHandler().IsKnownDevice}
	d := h.GetDataManagementHandler()
	d.RegisterSensors([]byte{2, 1})
	d.UpdateSensors(1, -34, 45)
	d.UpdateSensors(1, -34, 45)
	d.UpdateSensors(1, -33, 45)
	d.UpdateSensors(2, 230, 55)
	if len(h.PropertyChangeCh) != 5 {
		t.Fatalf("unexpected change count %d", len(h.PropertyChangeCh))
	}
	for len(h.PropertyChangeCh) > 0 {
		ws.recordPropertyChange(<-h.PropertyChangeCh)
	}
	now := time.Now()
	expireMeters(d, map[byte]time.Time{1: now.Add(-meterTimeout), 2: now}, now)
	count := 0
	for _, entry := range d.ListDevices(handler.FilterCriteria{}) {
		dev := entry.Device
		if dev.EOJ == echonet_lite.NodeProfileObject {
			continue
		}
		count++
		if h.GetIDString(dev) == "" {
			t.Fatal("missing stable ID")
		}
		if !d.HasEPCInPropertyMap(dev, handler.GetPropertyMap, 0xe0) || d.HasEPCInPropertyMap(dev, handler.SetPropertyMap, 0xe0) {
			t.Fatal("invalid property map")
		}
		wire := protocol.DeviceToProtocol(dev, h.GetIDString(dev), entry.Properties, h.GetLastUpdateTime(dev), h.IsOffline(dev))
		want := map[string]string{"0011:1": "-3.3℃", "0012:1": "45%", "0011:2": "23.0℃", "0012:2": "55%"}
		if wire.Properties["E0"].String != want[wire.EOJ] || wire.IsOffline != (wire.EOJ == "0011:1" || wire.EOJ == "0012:1") {
			t.Fatalf("unexpected device %+v", wire)
		}
		all := false
		payload, err := json.Marshal(protocol.GetDeviceHistoryPayload{Target: dev.Specifier(), SettableOnly: &all})
		if err != nil {
			t.Fatal(err)
		}
		result := ws.handleGetDeviceHistoryFromClient(&protocol.Message{Type: protocol.MessageTypeGetDeviceHistory, Payload: payload})
		if !result.Success {
			t.Fatal(result.Error)
		}
		var response protocol.DeviceHistoryResponse
		if err := json.Unmarshal(result.Data, &response); err != nil {
			t.Fatal(err)
		}
		rows := response.Entries
		expected := 1
		if wire.EOJ == "0011:1" {
			expected = 2
		}
		if len(rows) != expected || rows[0].Settable || rows[0].Value.String != want[wire.EOJ] {
			t.Fatalf("history %+v", rows)
		}
	}
	if count != 4 {
		t.Fatalf("sensor count %d", count)
	}
	d.UpdateSensors(1, -33, 45)
	for _, entry := range d.ListDevices(handler.FilterCriteria{}) {
		if h.IsOffline(entry.Device) {
			t.Fatal("failed to recover")
		}
	}
}

func TestHumidifierBLEExpiry(t *testing.T) {
	h, err := handler.NewECHONETLiteHandler(t.Context(), handler.ECHONETLieHandlerOptions{TestMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.ConfigureHumidifiers(map[byte]handler.Humidifier{1: {Name: "Mist", Location: []byte{10}}})
	d := h.GetDataManagementHandler()
	d.RegisterSensors([]byte{1})
	d.UpdateSensors(1, 240, 37)
	now := time.Now()
	samples := make(humidifierSamples)
	v := switchbot.HumidifierReading{Target: 50, Water: 1}
	samples.update(d, 1, v, now)
	var found bool
	for _, entry := range d.ListDevices(handler.FilterCriteria{}) {
		dev := entry.Device
		if dev.EOJ.ClassCode() != echonet_lite.Humidifier_ClassCode {
			if dev.EOJ.ClassCode() == echonet_lite.HumiditySensor_ClassCode {
				p, ok := d.GetProperty(dev, 0xe0)
				if !ok || p.EDT[0] != 37 {
					t.Fatal("meter overwritten")
				}
			}
			continue
		}
		found = true
		if !d.IsOffline(dev) {
			t.Fatal("BLE marked cloud online")
		}
		d.SetOffline(dev, false)
		for epc, want := range map[echonet_lite.EPCType]string{0xc0: "50%", 0xc5: "low"} {
			p, ok := d.GetProperty(dev, epc)
			if !ok || protocol.MakePropertyData(dev.EOJ.ClassCode(), *p).String != want || !d.HasEPCInPropertyMap(dev, handler.GetPropertyMap, epc) || d.HasEPCInPropertyMap(dev, handler.SetPropertyMap, epc) {
				t.Fatalf("invalid property %x", epc)
			}
		}
		samples.update(d, 1, v, now.Add(time.Minute))
		samples.expire(d, now.Add(meterTimeout))
		if len(samples) != 1 {
			t.Fatal("identical reading did not renew freshness")
		}
		samples.expire(d, now.Add(time.Minute+meterTimeout))
		for _, epc := range []echonet_lite.EPCType{0xc0, 0xc5} {
			p, ok := d.GetProperty(dev, epc)
			if !ok || len(p.EDT) != 0 || d.IsOffline(dev) {
				t.Fatal("expiry affected cloud state or retained old data")
			}
		}
	}
	if !found {
		t.Fatal("missing humidifier")
	}
}

func TestValidateMeterAddresses(t *testing.T) {
	humidifiers, err := switchbot.NewMeters(map[string]int{"AA:BB:CC:DD:EE:FF": 1})
	if err != nil {
		t.Fatal(err)
	}
	if validateMeterAddresses(switchbot.Catalog{"aabbccddeeff": {Instance: 2}}, humidifiers) == nil {
		t.Fatal("duplicate physical device accepted")
	}
	if err := validateMeterAddresses(switchbot.Catalog{"aabbccddee00": {Instance: 1}}, humidifiers); err != nil {
		t.Fatal(err)
	}
}
